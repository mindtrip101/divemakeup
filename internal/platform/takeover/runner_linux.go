//go:build linux

package takeover

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/web-casa/divemakeup/internal/platform/inputecho"
	"github.com/web-casa/divemakeup/internal/platform/session"
	"github.com/web-casa/divemakeup/internal/platform/xi2wire"
	"golang.org/x/sys/unix"
)

type xi2Runner struct {
	opts Options
}

func newNativeRunner(opts Options) nativeRunner {
	return &xi2Runner{opts: opts}
}

func (r *xi2Runner) Run(ctx context.Context, emit func(rawInputEvent), report func(monitorStatus)) error {
	cfg := r.opts.LinuxXI2
	if cfg == nil || (cfg.HelperPath == "" && cfg.Frames == nil) {
		return ErrTakeoverUnsupported
	}
	if cfg.HelperPath != "" && cfg.Frames != nil {
		return errors.New("takeover: xi2 helper and frame source are mutually exclusive")
	}
	matcher := cfg.Matcher
	if matcher == nil {
		matcher = inputecho.NewMatcher()
	}
	latch := cfg.Latch
	if latch == nil {
		latch = &inputecho.StopLatch{}
	}
	witness := cfg.Witness
	if witness == nil && cfg.Display != "" {
		binding, err := session.BindEnv(map[string]string{"DISPLAY": cfg.Display}, "")
		if err != nil {
			report(monitorStatus{FaultReason: "bad_display"})
			return err
		}
		witness = session.DisplayProber{SocketPath: binding.SocketPath}
	}

	var conn net.Conn
	var cmd *exec.Cmd
	var childFile *os.File
	if cfg.Frames == nil {
		var err error
		conn, cmd, childFile, err = startHelper(ctx, cfg)
		if err != nil {
			report(monitorStatus{FaultReason: "helper_start"})
			return err
		}
		defer func() {
			if conn != nil {
				_ = conn.Close()
			}
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
				_, _ = cmd.Process.Wait()
			}
		}()
		if childFile != nil {
			_ = childFile.Close()
		}
	}

	var lastSeq uint64
	ready := false
	lastBeat := time.Now()
	buf := make([]byte, xi2wire.EventSize)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if witness != nil {
			ok, reason := witness.Probe(ctx)
			if !ok {
				if reason == "" {
					reason = "detached"
				}
				latch.Trip()
				report(monitorStatus{FaultReason: session.ReasonCode(reason)})
				return errors.New("takeover: attachment lost")
			}
		}
		ev, err := readEvent(ctx, cfg.Frames, conn, buf)
		if err != nil {
			if errors.Is(err, errReadTimeout) {
				if ready && time.Since(lastBeat) > 300*time.Millisecond {
					latch.Trip()
					report(monitorStatus{FaultReason: "stale_helper"})
					return errors.New("takeover: helper heartbeat stale")
				}
				continue
			}
			latch.Trip()
			report(monitorStatus{FaultReason: "helper_exit"})
			return err
		}
		if ev.Seq != lastSeq+1 {
			latch.Trip()
			report(monitorStatus{FaultReason: "sequence_gap"})
			return errors.New("takeover: xi2 sequence gap")
		}
		lastSeq = ev.Seq
		switch ev.Type {
		case xi2wire.TypeDevice:
			continue
		case xi2wire.TypeReady:
			ready = true
			continue
		case xi2wire.TypeHeartbeat:
			if !ready {
				continue
			}
			lastBeat = time.Now()
			if matcher.Unhealthy() {
				latch.Trip()
				report(monitorStatus{FaultReason: "matcher_unhealthy"})
				return errors.New("takeover: matcher unhealthy")
			}
			report(monitorStatus{LoopAlive: true, KeyboardMonitorValid: true, PointerMonitorValid: true})
			continue
		case xi2wire.TypeFault:
			latch.Trip()
			report(monitorStatus{FaultReason: xi2wire.FaultReason(ev.Detail)})
			return errors.New("takeover: xi2 helper fault")
		case xi2wire.TypeHierarchy:
			latch.Trip()
			matcher.CancelPending()
			report(monitorStatus{FaultReason: "hierarchy_changed"})
			return errors.New("takeover: xi2 hierarchy changed")
		}

		raw, ok := mapRaw(ev)
		if !ok {
			continue
		}
		decision := matcher.Observe(inputecho.Event{
			Seq:        ev.Seq,
			Source:     ev.Source,
			Edge:       ev.Edge,
			Detail:     ev.Detail,
			Flags:      ev.Flags,
			Generation: matcher.Generation(),
			At:         time.Now(),
		})
		switch decision.Class {
		case inputecho.ClassEcho, inputecho.ClassLockReplay:
			continue
		case inputecho.ClassUnhealthy:
			latch.Trip()
			matcher.CancelPending()
			report(monitorStatus{FaultReason: session.ReasonCode(decision.Reason)})
			return errors.New("takeover: xi2 matcher latched")
		default:
			latch.Trip()
			matcher.CancelPending()
			emit(raw)
		}
	}
}

var errReadTimeout = errors.New("takeover: xi2 read timeout")

func readEvent(ctx context.Context, frames <-chan xi2wire.Event, conn net.Conn, buf []byte) (xi2wire.Event, error) {
	if frames != nil {
		select {
		case <-ctx.Done():
			return xi2wire.Event{}, ctx.Err()
		case ev, ok := <-frames:
			if !ok {
				return xi2wire.Event{}, io.EOF
			}
			return ev, nil
		case <-time.After(20 * time.Millisecond):
			return xi2wire.Event{}, errReadTimeout
		}
	}
	if err := conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		return xi2wire.Event{}, err
	}
	n, err := conn.Read(buf)
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return xi2wire.Event{}, errReadTimeout
		}
		return xi2wire.Event{}, err
	}
	if n != xi2wire.EventSize {
		return xi2wire.Event{}, errors.New("takeover: short xi2 frame")
	}
	return xi2wire.Decode(buf[:n])
}

func mapRaw(ev xi2wire.Event) (rawInputEvent, bool) {
	detail := "human_input"
	switch ev.Type {
	case xi2wire.TypeKey:
		kind := rawKeyDown
		if ev.Edge == xi2wire.EdgeRelease {
			kind = rawKeyUp
		}
		if ev.Flags&xi2wire.FlagEscape != 0 {
			if ev.Edge == xi2wire.EdgeRelease {
				kind = rawEscapeUp
			} else {
				kind = rawEscapeDown
			}
			detail = "escape"
		} else {
			detail = "human_key"
		}
		return rawInputEvent{kind: kind, sourceTag: uint64(ev.Source), isRepeat: ev.Flags&xi2wire.FlagRepeat != 0, detail: detail}, true
	case xi2wire.TypeButton:
		kind := rawMouseClick
		detail = "human_button"
		if ev.Edge == xi2wire.EdgeRelease {
			kind = rawButtonUp
			detail = "human_button_up"
		}
		if ev.Flags&xi2wire.FlagScroll != 0 {
			kind = rawMouseWheel
			detail = "human_wheel"
		}
		return rawInputEvent{kind: kind, sourceTag: uint64(ev.Source), detail: detail}, true
	case xi2wire.TypeMotion:
		detail = "human_motion"
		if ev.Flags&xi2wire.FlagScroll != 0 {
			detail = "human_wheel"
			return rawInputEvent{kind: rawMouseWheel, sourceTag: uint64(ev.Source), detail: detail}, true
		}
		return rawInputEvent{kind: rawPointerMove, sourceTag: uint64(ev.Source), detail: detail}, true
	default:
		return rawInputEvent{}, false
	}
}

func startHelper(ctx context.Context, cfg *LinuxXI2Config) (net.Conn, *exec.Cmd, *os.File, error) {
	if err := validateHelper(cfg.HelperPath); err != nil {
		return nil, nil, nil, err
	}
	binding, err := session.BindEnv(map[string]string{"DISPLAY": cfg.Display}, "")
	if err != nil {
		return nil, nil, nil, err
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET, 0)
	if err != nil {
		return nil, nil, nil, err
	}
	unix.CloseOnExec(fds[0])
	parent := os.NewFile(uintptr(fds[0]), "xi2-parent")
	child := os.NewFile(uintptr(fds[1]), "xi2-child")
	conn, err := net.FileConn(parent)
	_ = parent.Close()
	if err != nil {
		_ = child.Close()
		return nil, nil, nil, err
	}
	cmd := exec.CommandContext(ctx, cfg.HelperPath)
	cmd.ExtraFiles = []*os.File{child}
	cmd.Env = []string{
		"DIVE_XI2_EVENT_FD=3",
		"DISPLAY=" + binding.Display,
		"PATH=/usr/bin:/bin",
	}
	if xa := os.Getenv("XAUTHORITY"); xa != "" {
		cmd.Env = append(cmd.Env, "XAUTHORITY="+xa)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		_ = conn.Close()
		_ = child.Close()
		return nil, nil, nil, err
	}
	return conn, cmd, child, nil
}

func validateHelper(path string) error {
	if path == "" || path[0] != '/' {
		return errors.New("takeover: xi2 helper path must be absolute")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return errors.New("takeover: xi2 helper must be a regular file")
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return errors.New("takeover: xi2 helper is not executable")
	}
	return nil
}
