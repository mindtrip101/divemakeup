package inputecho

import (
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/platform/xi2wire"
)

func reviewed(t *testing.T, devs []Device, extra []uint32) (*Matcher, Calibration) {
	t.Helper()
	cal := ClassifyDevices(devs)
	cal.ExtraLockReplay = extra
	cal, err := MarkReviewed(cal, "unit")
	if err != nil {
		t.Fatal(err)
	}
	m := NewMatcher()
	if err := m.Apply(cal); err != nil {
		t.Fatal(err)
	}
	return m, cal
}

func TestEchoRequiresIdentityNotTimeWindow(t *testing.T) {
	m, cal := reviewed(t, []Device{
		{ID: 3, Name: "Virtual core XTEST keyboard", Use: xi2wire.UseXTestKeyboard},
		{ID: 4, Name: "Virtual core XTEST pointer", Use: xi2wire.UseXTestPointer},
		{ID: 9, Name: "xrdpKeyboard", Use: xi2wire.UseSlaveKeyboard},
		{ID: 10, Name: "xrdpPointer", Use: xi2wire.UseSlavePointer},
	}, nil)
	now := time.Unix(0, 0)
	exp := Expectation{
		Source: 3, Edge: xi2wire.EdgePress, Detail: 38,
		Generation: cal.Generation, Deadline: now.Add(EchoBudget),
	}
	if err := m.Register(exp); err != nil {
		t.Fatal(err)
	}
	// Same deadline, wrong detail, XTEST source: not an echo.
	wrong := m.Observe(Event{
		Seq: 1, Source: 3, Edge: xi2wire.EdgePress, Detail: 40,
		Flags: xi2wire.FlagXTest, Generation: cal.Generation, At: now.Add(10 * time.Millisecond),
	})
	if wrong.Class != ClassUnhealthy || wrong.Reason != "unexpected_synthetic" {
		t.Fatalf("wrong detail must not match on time alone: %+v", wrong)
	}
}

func TestXorgxrdpLockReplayIsNotAnEchoWindow(t *testing.T) {
	m, cal := reviewed(t, []Device{
		{ID: 3, Name: "Virtual core XTEST keyboard", Use: xi2wire.UseXTestKeyboard},
		{ID: 4, Name: "Virtual core XTEST pointer", Use: xi2wire.UseXTestPointer},
		{ID: 9, Name: "xrdpKeyboard", Use: xi2wire.UseSlaveKeyboard},
		{ID: 10, Name: "xrdpPointer", Use: xi2wire.UseSlavePointer},
	}, []uint32{9})
	now := time.Unix(0, 0)
	if err := m.Register(Expectation{
		Source: 3, Edge: xi2wire.EdgePress, Detail: 38,
		Generation: cal.Generation, Deadline: now.Add(EchoBudget),
	}); err != nil {
		t.Fatal(err)
	}
	// Caps/Num/Scroll replay from the calibrated XTEST keyboard inside the echo deadline
	// must not consume the pending 'a' echo and must not be treated as human.
	replay := m.Observe(Event{
		Seq: 1, Source: 3, Edge: xi2wire.EdgePress, Detail: 66,
		Flags:      xi2wire.FlagXTest | xi2wire.FlagLockKey,
		Generation: cal.Generation, At: now.Add(5 * time.Millisecond),
	})
	if replay.Class != ClassLockReplay {
		t.Fatalf("xtest lock replay: %+v", replay)
	}
	// The same lock key from the xrdp slave is human, even though source 9 is also
	// listed as an extra replay source — only the lock flag selects replay.
	// Source 9 is an extra lock-replay source, so a lock flag there is replay.
	// A non-lock key from that same source is human and cancels the echo wait.
	humanKey := m.Observe(Event{
		Seq: 2, Source: 9, Edge: xi2wire.EdgePress, Detail: 38,
		Generation: cal.Generation, At: now.Add(6 * time.Millisecond),
	})
	if humanKey.Class != ClassHuman {
		t.Fatalf("non-lock xrdp key must stay human: %+v", humanKey)
	}
	// Pending echo was cancelled by the human key, so a late matching XTEST 'a' is not swallowed.
	late := m.Observe(Event{
		Seq: 3, Source: 3, Edge: xi2wire.EdgePress, Detail: 38,
		Flags: xi2wire.FlagXTest, Generation: cal.Generation, At: now.Add(7 * time.Millisecond),
	})
	if late.Class != ClassUnhealthy {
		t.Fatalf("cancelled echo must not match later: %+v", late)
	}
}

func TestHumanLockKeyOnSlaveIsTakeover(t *testing.T) {
	m, cal := reviewed(t, []Device{
		{ID: 3, Name: "Virtual core XTEST keyboard", Use: xi2wire.UseXTestKeyboard},
		{ID: 4, Name: "Virtual core XTEST pointer", Use: xi2wire.UseXTestPointer},
		{ID: 9, Name: "xrdpKeyboard", Use: xi2wire.UseSlaveKeyboard},
		{ID: 10, Name: "xrdpPointer", Use: xi2wire.UseSlavePointer},
	}, nil)
	now := time.Unix(0, 0)
	got := m.Observe(Event{
		Seq: 1, Source: 9, Edge: xi2wire.EdgePress, Detail: 66,
		Flags: xi2wire.FlagLockKey, Generation: cal.Generation, At: now,
	})
	if got.Class != ClassHuman {
		t.Fatalf("human caps lock must stop automation: %+v", got)
	}
	if m.Unhealthy() {
		t.Fatal("human event must not latch the matcher unhealthy")
	}
}

func TestMatchingEchoConsumedOnce(t *testing.T) {
	m, cal := reviewed(t, []Device{
		{ID: 3, Name: "Virtual core XTEST keyboard", Use: xi2wire.UseXTestKeyboard},
		{ID: 4, Name: "Virtual core XTEST pointer", Use: xi2wire.UseXTestPointer},
	}, nil)
	now := time.Unix(0, 0)
	if err := m.Register(Expectation{
		Source: 3, Edge: xi2wire.EdgeRelease, Detail: 38,
		Generation: cal.Generation, Deadline: now.Add(EchoBudget),
	}); err != nil {
		t.Fatal(err)
	}
	ok := m.Observe(Event{
		Seq: 1, Source: 3, Edge: xi2wire.EdgeRelease, Detail: 38,
		Flags: xi2wire.FlagXTest, Generation: cal.Generation, At: now.Add(20 * time.Millisecond),
	})
	if ok.Class != ClassEcho {
		t.Fatalf("echo: %+v", ok)
	}
	dup := m.Observe(Event{
		Seq: 2, Source: 3, Edge: xi2wire.EdgeRelease, Detail: 38,
		Flags: xi2wire.FlagXTest, Generation: cal.Generation, At: now.Add(21 * time.Millisecond),
	})
	if dup.Class != ClassUnhealthy || dup.Reason != "duplicate_echo" {
		t.Fatalf("duplicate: %+v", dup)
	}
}

func TestOnePixelMotionWheelAndEscape(t *testing.T) {
	m, cal := reviewed(t, []Device{
		{ID: 4, Name: "Virtual core XTEST pointer", Use: xi2wire.UseXTestPointer},
		{ID: 10, Name: "xrdpPointer", Use: xi2wire.UseSlavePointer},
		{ID: 9, Name: "xrdpKeyboard", Use: xi2wire.UseSlaveKeyboard},
	}, nil)
	now := time.Unix(0, 0)
	motion := m.Observe(Event{
		Seq: 1, Source: 10, Edge: xi2wire.EdgeMotion, Detail: 0,
		Generation: cal.Generation, At: now,
	})
	if motion.Class != ClassHuman {
		t.Fatalf("one-pixel motion: %+v", motion)
	}
	m2, cal2 := reviewed(t, []Device{
		{ID: 4, Name: "Virtual core XTEST pointer", Use: xi2wire.UseXTestPointer},
		{ID: 10, Name: "xrdpPointer", Use: xi2wire.UseSlavePointer},
	}, nil)
	wheel := m2.Observe(Event{
		Seq: 1, Source: 10, Edge: xi2wire.EdgePress, Detail: 4,
		Flags: xi2wire.FlagScroll, Generation: cal2.Generation, At: now,
	})
	if wheel.Class != ClassHuman {
		t.Fatalf("wheel: %+v", wheel)
	}
	esc := m2.Observe(Event{
		Seq: 2, Source: 10, Edge: xi2wire.EdgePress, Detail: 9,
		Flags: xi2wire.FlagEscape, Generation: cal2.Generation, At: now,
	})
	if esc.Class != ClassHuman || esc.Reason != "escape" {
		t.Fatalf("escape: %+v", esc)
	}
}

func TestUncalibratedXTestLatchesAndRegisterRejectsTimeOnly(t *testing.T) {
	m := NewMatcher()
	got := m.Observe(Event{
		Seq: 1, Source: 3, Edge: xi2wire.EdgePress, Detail: 66,
		Flags: xi2wire.FlagXTest | xi2wire.FlagLockKey, At: time.Now(),
	})
	if got.Class != ClassUnhealthy {
		t.Fatalf("uncalibrated xtest lock must not be ignored: %+v", got)
	}
	if err := NewMatcher().Register(Expectation{Deadline: time.Now().Add(EchoBudget)}); err == nil {
		t.Fatal("deadline alone must be rejected")
	}
}

func TestDeadlineMissLatches(t *testing.T) {
	m, cal := reviewed(t, []Device{
		{ID: 3, Name: "Virtual core XTEST keyboard", Use: xi2wire.UseXTestKeyboard},
	}, nil)
	now := time.Unix(0, 0)
	if err := m.Register(Expectation{
		Source: 3, Edge: xi2wire.EdgePress, Detail: 38,
		Generation: cal.Generation, Deadline: now.Add(EchoBudget),
	}); err != nil {
		t.Fatal(err)
	}
	got := m.Observe(Event{
		Seq: 1, Source: 3, Edge: xi2wire.EdgePress, Detail: 38,
		Flags: xi2wire.FlagXTest, Generation: cal.Generation, At: now.Add(EchoBudget),
	})
	if got.Class != ClassUnhealthy || got.Reason != "missing_echo" {
		t.Fatalf("%+v", got)
	}
}

func TestAmbiguousTopologyCannotBeReviewed(t *testing.T) {
	cal := ClassifyDevices([]Device{
		{ID: 3, Name: "XTEST keyboard", Use: xi2wire.UseXTestKeyboard},
		{ID: 8, Name: "xrdpKeyboard", Use: xi2wire.UseSlaveKeyboard},
		{ID: 9, Name: "second keyboard", Use: xi2wire.UseSlaveKeyboard},
	})
	if !cal.Ambiguous {
		t.Fatal("expected ambiguous human keyboards")
	}
	if _, err := MarkReviewed(cal, "unit"); err == nil {
		t.Fatal("ambiguous calibration must not be reviewed")
	}
}
