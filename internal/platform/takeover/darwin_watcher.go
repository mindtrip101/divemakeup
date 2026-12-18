//go:build darwin

package takeover

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/web-casa/divemakeup/internal/domain"
)

type darwinCGPoint struct {
	X float64
	Y float64
}

const (
	// kCGSessionEventTap works under standard logged-in desktop user privileges (Input Monitoring/AX),
	// whereas kCGHIDEventTap requires root privileges for certain HID event streams.
	kCGSessionEventTap        uint32 = 1
	kCGHeadInsertEventTap     uint32 = 0
	kCGEventTapOptionListen   uint32 = 1 // Listen-only: NEVER mutates or injects OS events.
	kCGEventLeftMouseDown     uint32 = 1
	kCGEventRightMouseDown    uint32 = 3
	kCGEventMouseMoved        uint32 = 5
	kCGEventLeftMouseDragged  uint32 = 6
	kCGEventKeyDown           uint32 = 10
	kCGEventKeyUp             uint32 = 11
	kCGEventScrollWheel       uint32 = 22
	kCGEventOtherMouseDown    uint32 = 25
	kCGEventTapDisabledByTO   uint32 = 0xFFFFFFFE
	kCGEventTapDisabledByUser uint32 = 0xFFFFFFFF

	kCGKeyboardEventAutorepeat uint32 = 8
	kCGKeyboardEventKeycode    uint32 = 9
	kCGEventSourceUserData     uint32 = 42
	kDarwinKeyEscape           int64  = 53

	kCFRunLoopRunFinished int32 = 1
)

type darwinTapSyms struct {
	once    sync.Once
	initErr error

	cgEventTapCreate             func(tap, place, options uint32, eventsOfInterest uint64, callback uintptr, userInfo uintptr) uintptr
	cgEventTapEnable             func(tap uintptr, enable bool)
	cgEventTapIsEnabled          func(tap uintptr) bool
	cgPreflightListenEventAccess func() bool
	axIsProcessTrusted           func() bool
	cgEventGetIntegerValueField  func(event uintptr, field uint32) int64
	cgEventGetLocation           func(event uintptr) darwinCGPoint

	cfMachPortCreateRunLoopSource func(alloc uintptr, port uintptr, order int64) uintptr
	cfRunLoopGetCurrent           func() uintptr
	cfRunLoopAddSource            func(rl uintptr, source uintptr, mode uintptr)
	cfRunLoopRemoveSource         func(rl uintptr, source uintptr, mode uintptr)
	cfRunLoopRunInMode            func(mode uintptr, seconds float64, returnAfterSourceHandled bool) int32
	cfRelease                     func(cf uintptr)
	cfStringCreateWithCString     func(alloc uintptr, cStr *byte, enc uint32) uintptr

	modeCommon uintptr
}

var globalDarwinTap darwinTapSyms

func registerTapFunc(fptr any, lib uintptr, name string) error {
	sym, err := purego.Dlsym(lib, name)
	if err != nil || sym == 0 {
		return fmt.Errorf("darwin takeover: missing symbol %s: %w", name, err)
	}
	purego.RegisterFunc(fptr, sym)
	return nil
}

func (d *darwinTapSyms) init() error {
	d.once.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin takeover: dlopen CoreGraphics: %w", err)
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			d.initErr = fmt.Errorf("darwin takeover: dlopen CoreFoundation: %w", err)
			return
		}

		for _, fn := range []struct {
			dst  any
			lib  uintptr
			name string
		}{
			{&d.cgEventTapCreate, cg, "CGEventTapCreate"},
			{&d.cgEventTapEnable, cg, "CGEventTapEnable"},
			{&d.cgEventTapIsEnabled, cg, "CGEventTapIsEnabled"},
			{&d.cgEventGetIntegerValueField, cg, "CGEventGetIntegerValueField"},
			{&d.cgEventGetLocation, cg, "CGEventGetLocation"},
			{&d.cfMachPortCreateRunLoopSource, cf, "CFMachPortCreateRunLoopSource"},
			{&d.cfRunLoopGetCurrent, cf, "CFRunLoopGetCurrent"},
			{&d.cfRunLoopAddSource, cf, "CFRunLoopAddSource"},
			{&d.cfRunLoopRemoveSource, cf, "CFRunLoopRemoveSource"},
			{&d.cfRunLoopRunInMode, cf, "CFRunLoopRunInMode"},
			{&d.cfRelease, cf, "CFRelease"},
			{&d.cfStringCreateWithCString, cf, "CFStringCreateWithCString"},
		} {
			if err := registerTapFunc(fn.dst, fn.lib, fn.name); err != nil {
				d.initErr = err
				return
			}
		}

		if sym, err := purego.Dlsym(cg, "CGPreflightListenEventAccess"); err == nil && sym != 0 {
			purego.RegisterFunc(&d.cgPreflightListenEventAccess, sym)
		}
		if appSvc, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err == nil && appSvc != 0 {
			if sym, sErr := purego.Dlsym(appSvc, "AXIsProcessTrusted"); sErr == nil && sym != 0 {
				purego.RegisterFunc(&d.axIsProcessTrusted, sym)
			}
		}

		if sym, err := purego.Dlsym(cf, "kCFRunLoopDefaultMode"); err == nil && sym != 0 {
			d.modeCommon = *(*uintptr)(unsafe.Pointer(sym))
		}
		if d.modeCommon == 0 {
			rawMode := append([]byte("kCFRunLoopDefaultMode"), 0)
			d.modeCommon = d.cfStringCreateWithCString(0, &rawMode[0], 0x08000100)
		}
	})
	return d.initErr
}

// Package-level static CGEventTap callback (permanently consumes exactly 1 purego callback slot).
type darwinTapState struct {
	syms   *darwinTapSyms
	tap    atomic.Uintptr
	emit   func(rawInputEvent)
	report func(monitorStatus)
}

var (
	darwinTapRegMu   sync.RWMutex
	darwinTapNextID  atomic.Uintptr
	darwinTapEntries = make(map[uintptr]*darwinTapState)
	darwinTapCBOnce  sync.Once
	darwinTapCBAddr  uintptr
)

func getDarwinTapCallback() uintptr {
	darwinTapCBOnce.Do(func() {
		darwinTapCBAddr = purego.NewCallback(darwinEventTapThunk)
	})
	return darwinTapCBAddr
}

func darwinEventTapThunk(_ uintptr, evType uint32, event uintptr, userInfo uintptr) uintptr {
	darwinTapRegMu.RLock()
	st := darwinTapEntries[userInfo]
	darwinTapRegMu.RUnlock()
	if st == nil {
		return event
	}

	switch evType {
	case kCGEventTapDisabledByUser:
		// User/system explicitly revoked tap: NEVER silently re-enable; latch fail-closed fault!
		st.report(monitorStatus{
			LoopAlive:            false,
			KeyboardMonitorValid: false,
			PointerMonitorValid:  false,
			FaultReason:          "darwin event tap disabled by user input",
		})
		return event

	case kCGEventTapDisabledByTO:
		// First notify unhealthy (fail-closed), then attempt best-effort re-enable for diagnostics.
		st.report(monitorStatus{
			LoopAlive:            true,
			KeyboardMonitorValid: false,
			PointerMonitorValid:  false,
			FaultReason:          "darwin event tap disabled by timeout",
		})
		if tap := st.tap.Load(); tap != 0 {
			st.syms.cgEventTapEnable(tap, true)
		}
		return event

	case kCGEventKeyDown:
		kc := st.syms.cgEventGetIntegerValueField(event, kCGKeyboardEventKeycode)
		tag := uint64(st.syms.cgEventGetIntegerValueField(event, kCGEventSourceUserData))
		isRepeat := st.syms.cgEventGetIntegerValueField(event, kCGKeyboardEventAutorepeat) != 0
		if kc == kDarwinKeyEscape {
			st.emit(rawInputEvent{kind: rawEscapeDown, sourceTag: tag, isRepeat: isRepeat, detail: "darwin Esc key"})
		} else if !isRepeat {
			st.emit(rawInputEvent{kind: rawKeyDown, sourceTag: tag, detail: "darwin physical key"})
		}

	case kCGEventKeyUp:
		kc := st.syms.cgEventGetIntegerValueField(event, kCGKeyboardEventKeycode)
		if kc == kDarwinKeyEscape {
			st.emit(rawInputEvent{kind: rawEscapeUp})
		}

	case kCGEventLeftMouseDown, kCGEventRightMouseDown, kCGEventOtherMouseDown:
		tag := uint64(st.syms.cgEventGetIntegerValueField(event, kCGEventSourceUserData))
		pt := st.syms.cgEventGetLocation(event)
		st.emit(rawInputEvent{
			kind:      rawMouseClick,
			sourceTag: tag,
			hasPoint:  true,
			point:     domain.Point{X: pt.X, Y: pt.Y},
			detail:    "darwin physical mouse click",
		})

	case kCGEventScrollWheel:
		tag := uint64(st.syms.cgEventGetIntegerValueField(event, kCGEventSourceUserData))
		st.emit(rawInputEvent{kind: rawMouseWheel, sourceTag: tag, detail: "darwin physical scroll wheel"})

	case kCGEventMouseMoved:
		tag := uint64(st.syms.cgEventGetIntegerValueField(event, kCGEventSourceUserData))
		pt := st.syms.cgEventGetLocation(event)
		st.emit(rawInputEvent{
			kind:      rawPointerMove,
			sourceTag: tag,
			hasPoint:  true,
			point:     domain.Point{X: pt.X, Y: pt.Y},
			detail:    "darwin physical pointer movement",
		})

	case kCGEventLeftMouseDragged:
		tag := uint64(st.syms.cgEventGetIntegerValueField(event, kCGEventSourceUserData))
		pt := st.syms.cgEventGetLocation(event)
		st.emit(rawInputEvent{
			kind:      rawMouseDrag,
			sourceTag: tag,
			hasPoint:  true,
			point:     domain.Point{X: pt.X, Y: pt.Y},
			detail:    "darwin physical mouse drag",
		})
	}
	return event
}

type darwinRunner struct {
	syms *darwinTapSyms
}

func newNativeRunner(Options) nativeRunner {
	return &darwinRunner{syms: &globalDarwinTap}
}

// Run installs a listen-only session CGEventTap on a dedicated locked OS thread running a stepped
// CFRunLoop, verifying CGEventTapIsEnabled and CFRunLoopRunInMode status on every tick.
func (r *darwinRunner) Run(ctx context.Context, emit func(rawInputEvent), report func(monitorStatus)) error {
	if err := r.syms.init(); err != nil {
		return err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	regID := darwinTapNextID.Add(1)
	if regID == 0 {
		regID = darwinTapNextID.Add(1)
	}
	state := &darwinTapState{
		syms:   r.syms,
		emit:   emit,
		report: report,
	}
	darwinTapRegMu.Lock()
	darwinTapEntries[regID] = state
	darwinTapRegMu.Unlock()
	defer func() {
		darwinTapRegMu.Lock()
		delete(darwinTapEntries, regID)
		darwinTapRegMu.Unlock()
	}()

	mask := uint64(0)
	mask |= 1 << kCGEventLeftMouseDown
	mask |= 1 << kCGEventRightMouseDown
	mask |= 1 << kCGEventOtherMouseDown
	mask |= 1 << kCGEventMouseMoved
	mask |= 1 << kCGEventLeftMouseDragged
	mask |= 1 << kCGEventScrollWheel
	mask |= 1 << kCGEventKeyDown
	mask |= 1 << kCGEventKeyUp

	tapPort := r.syms.cgEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListen, mask, getDarwinTapCallback(), regID)
	if tapPort == 0 {
		return ErrTapPermissionDenied
	}
	state.tap.Store(tapPort)
	defer func() {
		r.syms.cgEventTapEnable(tapPort, false)
		state.tap.Store(0)
		r.syms.cfRelease(tapPort)
	}()

	src := r.syms.cfMachPortCreateRunLoopSource(0, tapPort, 0)
	if src == 0 {
		return fmt.Errorf("darwin takeover: CFMachPortCreateRunLoopSource failed")
	}
	defer r.syms.cfRelease(src)

	rl := r.syms.cfRunLoopGetCurrent()
	r.syms.cfRunLoopAddSource(rl, src, r.syms.modeCommon)
	defer r.syms.cfRunLoopRemoveSource(rl, src, r.syms.modeCommon)
	r.syms.cgEventTapEnable(tapPort, true)

	if err := r.syms.checkExecutionAccess(); err != nil {
		return err
	}
	if !r.syms.cgEventTapIsEnabled(tapPort) {
		return ErrTapPermissionDenied
	}

	report(monitorStatus{LoopAlive: true, KeyboardMonitorValid: true, PointerMonitorValid: true})
	for ctx.Err() == nil {
		rc := r.syms.cfRunLoopRunInMode(r.syms.modeCommon, 0.2, false)
		if rc == kCFRunLoopRunFinished {
			report(monitorStatus{FaultReason: "darwin CFRunLoop has no active sources"})
			return fmt.Errorf("darwin takeover: CFRunLoop exited unexpectedly (rc=%d)", rc)
		}
		if !r.syms.cgEventTapIsEnabled(tapPort) {
			report(monitorStatus{LoopAlive: true, FaultReason: "darwin CGEventTap is no longer enabled"})
			return fmt.Errorf("darwin takeover: CGEventTap became disabled")
		}
		if err := r.syms.checkExecutionAccess(); err != nil {
			report(monitorStatus{LoopAlive: true, FaultReason: err.Error()})
			return err
		}
		report(monitorStatus{LoopAlive: true, KeyboardMonitorValid: true, PointerMonitorValid: true})
	}
	return ctx.Err()
}

// checkExecutionAccess verifies BOTH macOS Input Monitoring (CGPreflightListenEventAccess)
// AND Accessibility (AXIsProcessTrusted) fail-closed so controlled execution can never start
// healthy while CGEventPost silently drops every click/keystroke (Audit P0-9, Codex P1-23).
func (d *darwinTapSyms) checkExecutionAccess() error {
	if d.cgPreflightListenEventAccess != nil && !d.cgPreflightListenEventAccess() {
		return fmt.Errorf("%w: macos_input_monitoring_required", ErrTapPermissionDenied)
	}
	if d.axIsProcessTrusted != nil && !d.axIsProcessTrusted() {
		return fmt.Errorf("%w: macos_accessibility_required", ErrTapPermissionDenied)
	}
	if d.cgPreflightListenEventAccess == nil && d.axIsProcessTrusted == nil {
		return ErrTapPermissionDenied
	}
	return nil
}

// hasListenEventAccess reports whether both macOS takeover & injection permissions are granted.
func (d *darwinTapSyms) hasListenEventAccess() bool {
	return d.checkExecutionAccess() == nil
}
