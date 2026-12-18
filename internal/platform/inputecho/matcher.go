// Package inputecho matches broker XTest echoes and xorgxrdp lock-key replays.
// A deadline is necessary for an echo and never sufficient on its own.
package inputecho

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/web-casa/divemakeup/internal/platform/xi2wire"
)

const (
	// EchoBudget is the initial upper bound for one expected XTest echo.
	EchoBudget = 75 * time.Millisecond
)

var (
	ErrBadExpectation   = errors.New("inputecho: expectation needs source, edge, generation, and deadline")
	ErrExpectationBusy  = errors.New("inputecho: one echo expectation is already pending")
	ErrAmbiguousDevices = errors.New("inputecho: device topology is ambiguous")
	ErrUncalibrated     = errors.New("inputecho: runtime is not calibrated")
)

// Class is the only decision the matcher returns. It never suppresses an event
// just because it arrived inside a time window.
type Class uint8

const (
	ClassHuman Class = iota + 1
	ClassEcho
	ClassLockReplay
	ClassUnhealthy
)

// Decision is the classification of one raw event.
type Decision struct {
	Class  Class
	Reason string
}

// Event is the subset of a helper frame the matcher is allowed to see.
// Detail is a keycode or button number and must not be logged by callers.
type Event struct {
	Seq        uint64
	Source     uint32
	Edge       uint32
	Detail     uint32
	Flags      uint32
	Generation uint64
	At         time.Time
}

// Expectation is the single echo registered before one XTest request.
type Expectation struct {
	Source     uint32
	Edge       uint32
	Detail     uint32
	Generation uint64
	Deadline   time.Time
}

// Device is one XI2 device discovered at start. Name is a device name, not a key.
type Device struct {
	ID   uint32
	Name string
	Use  uint32
}

// Calibration is the reviewed device map. Reviewed is not execution permission.
type Calibration struct {
	Generation        uint64
	Devices           []Device
	XTestKeyboard     []uint32
	XTestPointer      []uint32
	HumanKeyboard     []uint32
	HumanPointer      []uint32
	LockReplaySources []uint32
	ExtraLockReplay   []uint32
	Ambiguous         bool
	Reviewed          bool
	Note              string
}

// ClassifyDevices splits master, slave, and XTEST devices.
// xorgxrdp LED sync is attributed to XTEST keyboards only. A human slave keyboard
// is never placed on the lock-replay list by this function.
func ClassifyDevices(devs []Device) Calibration {
	var cal Calibration
	cal.Devices = append([]Device(nil), devs...)
	for _, d := range devs {
		use := d.Use
		name := strings.ToLower(d.Name)
		if strings.Contains(name, "xtest") {
			switch use {
			case xi2wire.UseSlavePointer, xi2wire.UseMasterPointer, xi2wire.UseXTestPointer:
				use = xi2wire.UseXTestPointer
			default:
				use = xi2wire.UseXTestKeyboard
			}
		}
		switch use {
		case xi2wire.UseXTestKeyboard:
			cal.XTestKeyboard = append(cal.XTestKeyboard, d.ID)
			cal.LockReplaySources = append(cal.LockReplaySources, d.ID)
		case xi2wire.UseXTestPointer:
			cal.XTestPointer = append(cal.XTestPointer, d.ID)
		case xi2wire.UseSlaveKeyboard:
			cal.HumanKeyboard = append(cal.HumanKeyboard, d.ID)
		case xi2wire.UseSlavePointer:
			cal.HumanPointer = append(cal.HumanPointer, d.ID)
		}
	}
	if len(cal.HumanKeyboard) > 1 || len(cal.HumanPointer) > 1 {
		cal.Ambiguous = true
	}
	return cal
}

// MarkReviewed stamps a non-zero generation after the operator accepts the device map.
// It does not authorize injection. Slice 1A keeps execution compiled off.
func MarkReviewed(cal Calibration, note string) (Calibration, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return Calibration{}, errors.New("inputecho: calibration note required")
	}
	if cal.Ambiguous {
		return Calibration{}, ErrAmbiguousDevices
	}
	if len(cal.XTestKeyboard) == 0 && len(cal.XTestPointer) == 0 {
		return Calibration{}, errors.New("inputecho: XTEST device was not discovered")
	}
	cal.Reviewed = true
	cal.Note = note
	cal.Generation = generationOf(cal)
	if cal.Generation == 0 {
		cal.Generation = 1
	}
	return cal, nil
}

func generationOf(cal Calibration) uint64 {
	var g uint64 = 1469598103934665603
	mix := func(id uint32) {
		g ^= uint64(id)
		g *= 1099511628211
	}
	for _, id := range cal.XTestKeyboard {
		mix(id)
	}
	for _, id := range cal.XTestPointer {
		mix(id)
	}
	for _, id := range cal.HumanKeyboard {
		mix(id)
	}
	for _, id := range cal.HumanPointer {
		mix(id)
	}
	for _, id := range cal.ExtraLockReplay {
		mix(id)
	}
	return g
}

// StopLatch is tripped synchronously at event ingress, before queued handling.
type StopLatch struct {
	tripped atomic.Bool
}

func (s *StopLatch) Trip() {
	if s != nil {
		s.tripped.Store(true)
	}
}

func (s *StopLatch) Tripped() bool {
	return s != nil && s.tripped.Load()
}

type echoSig struct {
	source uint32
	edge   uint32
	detail uint32
	gen    uint64
}

// Matcher consumes at most one pending echo and latches unhealthy on uncertainty.
type Matcher struct {
	mu         sync.Mutex
	generation uint64
	xtest      map[uint32]struct{}
	lockSrc    map[uint32]struct{}
	pending    *Expectation
	lastEcho   echoSig
	hadEcho    bool
	unhealthy  bool
	reason     string
	lastSeq    uint64
	haveSeq    bool
}

func NewMatcher() *Matcher {
	return &Matcher{}
}

// Apply installs a reviewed calibration. An ambiguous or unreviewed map is rejected
// so a diagnostic path cannot mark the runtime calibrated by accident.
func (m *Matcher) Apply(cal Calibration) error {
	if !cal.Reviewed || cal.Generation == 0 {
		return ErrUncalibrated
	}
	if cal.Ambiguous {
		return ErrAmbiguousDevices
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generation = cal.Generation
	m.xtest = make(map[uint32]struct{})
	m.lockSrc = make(map[uint32]struct{})
	for _, id := range cal.XTestKeyboard {
		m.xtest[id] = struct{}{}
		m.lockSrc[id] = struct{}{}
	}
	for _, id := range cal.XTestPointer {
		m.xtest[id] = struct{}{}
	}
	for _, id := range cal.LockReplaySources {
		m.lockSrc[id] = struct{}{}
	}
	for _, id := range cal.ExtraLockReplay {
		m.lockSrc[id] = struct{}{}
	}
	return nil
}

func (m *Matcher) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.generation
}

func (m *Matcher) Unhealthy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unhealthy
}

// Register arms one echo. Identity fields are mandatory; the deadline cannot stand alone.
func (m *Matcher) Register(exp Expectation) error {
	if exp.Source == 0 || exp.Edge == 0 || exp.Generation == 0 || exp.Deadline.IsZero() {
		return ErrBadExpectation
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unhealthy {
		return errors.New("inputecho: matcher is latched unhealthy")
	}
	if m.pending != nil {
		return ErrExpectationBusy
	}
	cp := exp
	m.pending = &cp
	return nil
}

// CancelPending drops an in-flight echo wait. Human ingress calls this immediately.
func (m *Matcher) CancelPending() {
	m.mu.Lock()
	m.pending = nil
	m.mu.Unlock()
}

// Observe classifies one event. Escape is always human. Lock-key replay matches only
// a calibrated source plus the lock-key flag, including when it arrives inside an
// unrelated echo deadline.
func (m *Matcher) Observe(ev Event) Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unhealthy {
		return Decision{Class: ClassUnhealthy, Reason: m.reason}
	}
	if ev.Seq == 0 || (m.haveSeq && ev.Seq <= m.lastSeq) {
		return m.latch("sequence")
	}
	m.lastSeq = ev.Seq
	m.haveSeq = true

	if ev.Flags&xi2wire.FlagEscape != 0 {
		m.pending = nil
		return Decision{Class: ClassHuman, Reason: "escape"}
	}
	if m.pending != nil && m.identity(*m.pending, ev) {
		if ev.At.IsZero() || !ev.At.Before(m.pending.Deadline) {
			return m.latch("missing_echo")
		}
		m.lastEcho = echoSig{source: ev.Source, edge: ev.Edge, detail: ev.Detail, gen: ev.Generation}
		m.hadEcho = true
		m.pending = nil
		return Decision{Class: ClassEcho, Reason: "echo"}
	}
	if m.isLockReplay(ev) {
		return Decision{Class: ClassLockReplay, Reason: "xorgxrdp_lock_replay"}
	}
	if ev.Flags&xi2wire.FlagXTest != 0 || m.isXTest(ev.Source) {
		reason := "unexpected_synthetic"
		if m.hadEcho && m.lastEcho.source == ev.Source && m.lastEcho.edge == ev.Edge && m.lastEcho.detail == ev.Detail && m.lastEcho.gen == ev.Generation {
			reason = "duplicate_echo"
		}
		return m.latch(reason)
	}
	m.pending = nil
	return Decision{Class: ClassHuman, Reason: "human"}
}

func (m *Matcher) identity(exp Expectation, ev Event) bool {
	if exp.Source != ev.Source || exp.Edge != ev.Edge || exp.Generation != ev.Generation {
		return false
	}
	if exp.Edge == xi2wire.EdgeMotion && exp.Detail == 0 {
		return true
	}
	return exp.Detail == ev.Detail
}

func (m *Matcher) isLockReplay(ev Event) bool {
	if ev.Flags&xi2wire.FlagLockKey == 0 {
		return false
	}
	if _, ok := m.lockSrc[ev.Source]; ok {
		return true
	}
	return false
}

func (m *Matcher) isXTest(source uint32) bool {
	_, ok := m.xtest[source]
	return ok
}

func (m *Matcher) latch(reason string) Decision {
	m.unhealthy = true
	m.reason = reason
	m.pending = nil
	return Decision{Class: ClassUnhealthy, Reason: reason}
}
