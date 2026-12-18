//go:build linux

// Command xi2calibrate prints a read-only XI2 census: device ids, class counts, and reason codes.
// It does not print keycodes, inject input, or mark execution healthy.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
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

type report struct {
	Devices             []deviceReport `json:"devices"`
	Ambiguous           bool           `json:"ambiguous"`
	Reviewed            bool           `json:"reviewed"`
	ExecutionPermitted  bool           `json:"execution_permitted"`
	HumanKey            int            `json:"human_key"`
	HumanLockKey        int            `json:"human_lock_key"`
	HumanButton         int            `json:"human_button"`
	HumanMotion         int            `json:"human_motion"`
	HumanWheel          int            `json:"human_wheel"`
	HumanEscape         int            `json:"human_escape"`
	LockReplay          int            `json:"lock_replay"`
	UnexpectedSynthetic int            `json:"unexpected_synthetic"`
	Hierarchy           int            `json:"hierarchy"`
	Heartbeats          int            `json:"heartbeats"`
	Reason              string         `json:"reason,omitempty"`
}

type deviceReport struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Use  uint32 `json:"use"`
}

func main() {
	helper := flag.String("helper", "", "absolute path to dive-xi2")
	seconds := flag.Int("seconds", 15, "passive listen window")
	flag.Parse()
	if *helper == "" || (*helper)[0] != '/' {
		fmt.Fprintln(os.Stderr, "xi2calibrate: absolute --helper required")
		os.Exit(2)
	}
	if *seconds < 1 || *seconds > 120 {
		fmt.Fprintln(os.Stderr, "xi2calibrate: seconds out of range")
		os.Exit(2)
	}
	rep, err := listen(*helper, time.Duration(*seconds)*time.Second)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err != nil {
		rep.Reason = session.ReasonCode(err.Error())
	}
	rep.ExecutionPermitted = false
	if encErr := enc.Encode(rep); encErr != nil {
		fmt.Fprintln(os.Stderr, "encode failed")
		os.Exit(1)
	}
	if err != nil {
		os.Exit(1)
	}
}

func listen(helper string, window time.Duration) (report, error) {
	var rep report
	binding, err := session.BindEnv(map[string]string{"DISPLAY": os.Getenv("DISPLAY")}, "/run/systemd/sessions")
	if err != nil {
		return rep, err
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET, 0)
	if err != nil {
		return rep, err
	}
	unix.CloseOnExec(fds[0])
	parent := os.NewFile(uintptr(fds[0]), "parent")
	child := os.NewFile(uintptr(fds[1]), "child")
	conn, err := net.FileConn(parent)
	_ = parent.Close()
	if err != nil {
		_ = child.Close()
		return rep, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), window+2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper)
	cmd.ExtraFiles = []*os.File{child}
	cmd.Env = []string{"DIVE_XI2_EVENT_FD=3", "DISPLAY=" + binding.Display, "PATH=/usr/bin:/bin"}
	if xa := os.Getenv("XAUTHORITY"); xa != "" {
		cmd.Env = append(cmd.Env, "XAUTHORITY="+xa)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		_ = child.Close()
		return rep, err
	}
	_ = child.Close()
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	var devs []inputecho.Device
	deadline := time.Now().Add(window)
	buf := make([]byte, xi2wire.EventSize)
	var matcher *inputecho.Matcher
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := conn.Read(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return rep, err
		}
		if n != xi2wire.EventSize {
			return rep, fmt.Errorf("short_frame")
		}
		ev, err := xi2wire.Decode(buf[:n])
		if err != nil {
			return rep, err
		}
		switch ev.Type {
		case xi2wire.TypeDevice:
			devs = append(devs, inputecho.Device{ID: ev.Source, Name: ev.Name, Use: ev.Use})
		case xi2wire.TypeReady:
			classified := inputecho.ClassifyDevices(devs)
			rep.Ambiguous = classified.Ambiguous
			cal, err := inputecho.MarkReviewed(classified, "passive")
			if err != nil {
				return rep, err
			}
			rep.Reviewed = cal.Reviewed
			rep.Ambiguous = cal.Ambiguous
			matcher = inputecho.NewMatcher()
			if err := matcher.Apply(cal); err != nil {
				return rep, err
			}
			for _, d := range cal.Devices {
				rep.Devices = append(rep.Devices, deviceReport{ID: d.ID, Name: d.Name, Use: d.Use})
			}
		case xi2wire.TypeHeartbeat:
			rep.Heartbeats++
		case xi2wire.TypeHierarchy:
			rep.Hierarchy++
			return rep, fmt.Errorf("hierarchy_changed")
		case xi2wire.TypeFault:
			return rep, fmt.Errorf("%s", xi2wire.FaultReason(ev.Detail))
		case xi2wire.TypeKey, xi2wire.TypeButton, xi2wire.TypeMotion:
			if matcher == nil {
				return rep, fmt.Errorf("event_before_ready")
			}
			decision := matcher.Observe(inputecho.Event{
				Seq: ev.Seq, Source: ev.Source, Edge: ev.Edge, Detail: ev.Detail,
				Flags: ev.Flags, Generation: matcher.Generation(), At: time.Now(),
			})
			switch decision.Class {
			case inputecho.ClassLockReplay:
				rep.LockReplay++
			case inputecho.ClassEcho:
				rep.UnexpectedSynthetic++
			case inputecho.ClassUnhealthy:
				rep.UnexpectedSynthetic++
			default:
				countHuman(&rep, ev)
			}
		}
	}
	if matcher == nil {
		return rep, fmt.Errorf("helper_not_ready")
	}
	return rep, nil
}

func countHuman(rep *report, ev xi2wire.Event) {
	if ev.Flags&xi2wire.FlagEscape != 0 {
		rep.HumanEscape++
		return
	}
	if ev.Flags&xi2wire.FlagLockKey != 0 {
		rep.HumanLockKey++
	}
	switch ev.Type {
	case xi2wire.TypeKey:
		rep.HumanKey++
	case xi2wire.TypeButton:
		if ev.Flags&xi2wire.FlagScroll != 0 {
			rep.HumanWheel++
			return
		}
		rep.HumanButton++
	case xi2wire.TypeMotion:
		if ev.Flags&xi2wire.FlagScroll != 0 {
			rep.HumanWheel++
			return
		}
		rep.HumanMotion++
	}
}
