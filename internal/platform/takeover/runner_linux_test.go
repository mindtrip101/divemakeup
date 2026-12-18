//go:build linux

package takeover

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/platform/inputecho"
	"github.com/web-casa/divemakeup/internal/platform/xi2wire"
	"github.com/web-casa/divemakeup/internal/ports"
)

type scriptWitness struct {
	attached atomic.Bool
	reason   atomic.Value
}

func (s *scriptWitness) Probe(context.Context) (bool, string) {
	reason, _ := s.reason.Load().(string)
	return s.attached.Load(), reason
}

func TestLinuxFrameIngressLatchAndDisconnect(t *testing.T) {
	frames := make(chan xi2wire.Event, 8)
	witness := &scriptWitness{}
	witness.attached.Store(true)
	latch := &inputecho.StopLatch{}
	w := New(Options{
		LinuxXI2: &LinuxXI2Config{
			Frames:  frames,
			Witness: witness,
			Latch:   latch,
		},
	})
	sigCh := make(chan ports.TakeoverSignal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		w.Wait()
	}()
	go func() {
		frames <- xi2wire.Event{Type: xi2wire.TypeReady, Seq: 1}
		frames <- xi2wire.Event{Type: xi2wire.TypeHeartbeat, Seq: 2}
		frames <- xi2wire.Event{Type: xi2wire.TypeHeartbeat, Seq: 3}
	}()
	if err := w.Start(ctx, func(sig ports.TakeoverSignal) { sigCh <- sig }); err != nil {
		t.Fatal(err)
	}
	if !w.Healthy() {
		t.Fatal("expected healthy helper heartbeats")
	}
	frames <- xi2wire.Event{
		Type: xi2wire.TypeMotion, Seq: 4, Source: 10, Edge: xi2wire.EdgeMotion,
	}
	select {
	case sig := <-sigCh:
		if sig.Reason != domain.RevokeHumanTakeover {
			t.Fatalf("%+v", sig)
		}
	case <-time.After(time.Second):
		t.Fatal("human motion was not delivered")
	}
	if !latch.Tripped() {
		t.Fatal("stop latch must trip at ingress")
	}
	witness.attached.Store(false)
	witness.reason.Store("xrdp_listener_only")
	deadline := time.Now().Add(300 * time.Millisecond)
	for w.Healthy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if w.Healthy() {
		t.Fatal("disconnect witness must fail closed within 300ms")
	}
}

func TestLinuxSequenceGapFailsClosed(t *testing.T) {
	frames := make(chan xi2wire.Event, 4)
	w := New(Options{
		LinuxXI2: &LinuxXI2Config{
			Frames:  frames,
			Witness: attachedWitness(),
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		w.Wait()
	}()
	go func() {
		frames <- xi2wire.Event{Type: xi2wire.TypeReady, Seq: 1}
		frames <- xi2wire.Event{Type: xi2wire.TypeHeartbeat, Seq: 3}
	}()
	err := w.Start(ctx, func(ports.TakeoverSignal) {})
	if err == nil {
		t.Fatal("sequence gap must fail startup or latch")
	}
}

func attachedWitness() *scriptWitness {
	w := &scriptWitness{}
	w.attached.Store(true)
	return w
}

func TestDefaultLinuxRunnerIsUnsupported(t *testing.T) {
	w := New(Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := w.Start(ctx, func(ports.TakeoverSignal) {})
	if err == nil {
		t.Fatal("nil XI2 config must stay unsupported")
	}
}
