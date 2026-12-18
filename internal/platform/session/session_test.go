package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/platform/inputecho"
	"github.com/web-casa/divemakeup/internal/platform/xi2wire"
)

func TestBindRefusesForwardedWaylandGreeterAndLock(t *testing.T) {
	if _, err := BindEnv(map[string]string{"DISPLAY": "localhost:10"}, ""); !errors.Is(err, ErrForwardedDisplay) {
		t.Fatalf("forwarded: %v", err)
	}
	if _, err := BindEnv(map[string]string{"DISPLAY": ":1", "WAYLAND_DISPLAY": "wayland-0"}, ""); !errors.Is(err, ErrWayland) {
		t.Fatalf("xwayland: %v", err)
	}
	if _, err := BindEnv(map[string]string{"DISPLAY": ":1", "XDG_SESSION_CLASS": "greeter"}, ""); !errors.Is(err, ErrGreeter) {
		t.Fatalf("greeter: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "7"), []byte("LOCKED_HINT=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := BindEnv(map[string]string{"DISPLAY": ":1", "XDG_SESSION_ID": "7"}, dir); !errors.Is(err, ErrLocked) {
		t.Fatalf("locked: %v", err)
	}
	b, err := BindEnv(map[string]string{"DISPLAY": ":12.0"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.DisplayN != 12 || b.LockKnown || b.SocketPath != "/tmp/.X11-unix/X12" {
		t.Fatalf("%+v", b)
	}
}

func TestProfileRejectsInjectAndExecutionStaysOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.json")
	body := []byte(`{"name":"hermes-divemakeup","slice":"1A","allow_monitor":true,"allow_capture":false,"allow_inject":false,"require_xrdp_witness":true,"reject_unattended_consent":true}`)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	cal := inputecho.ClassifyDevices([]inputecho.Device{DeviceSample()})
	cal, err = inputecho.MarkReviewed(cal, "unit")
	if err != nil {
		t.Fatal(err)
	}
	if err := ExecutionPermitted(p, cal); !errors.Is(err, ErrExecutionDisabled) {
		t.Fatalf("reviewed profile must still refuse execution: %v", err)
	}
	if err := ExecutionPermitted(p, inputecho.Calibration{}); !errors.Is(err, inputecho.ErrUncalibrated) {
		t.Fatalf("uncalibrated: %v", err)
	}
	bad := p
	bad.AllowInject = true
	if err := bad.Validate(); err == nil {
		t.Fatal("inject flag must be rejected")
	}
	os.Chmod(path, 0o666)
	if _, err := LoadProfile(path); err == nil {
		t.Fatal("world-writable profile must be rejected")
	}
}

func DeviceSample() inputecho.Device {
	return inputecho.Device{ID: 3, Name: "Virtual core XTEST keyboard", Use: xi2wire.UseXTestKeyboard}
}

func TestXRDPWitnessRequiresConnectedPeer(t *testing.T) {
	rows := []UnixSock{
		{State: 0x01, Path: "/tmp/.xrdp/xrdp_display_10"},
	}
	ok, reason := XRDPConnected(rows, 10)
	if ok || reason != "xrdp_listener_only" {
		t.Fatalf("listener only: ok=%v %s", ok, reason)
	}
	rows = append(rows, UnixSock{State: 0x03, Path: "/tmp/.xrdp/xrdp_display_10"})
	ok, reason = XRDPConnected(rows, 10)
	if !ok || reason != "" {
		t.Fatalf("connected: ok=%v %s", ok, reason)
	}
	ok, reason = XRDPConnected(rows, 11)
	if ok || reason != "xrdp_witness_absent" {
		t.Fatalf("other display: ok=%v %s", ok, reason)
	}
	// Display 1 must not match xrdp_display_10.
	ok, reason = XRDPConnected(rows, 1)
	if ok || reason != "xrdp_witness_absent" {
		t.Fatalf("prefix: ok=%v %s", ok, reason)
	}
}

func TestDisplayWitnessFailClosedOnDrop(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "X7")
	ln, err := listenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	p := DisplayProber{SocketPath: path}
	ok, reason := p.Probe(context.Background())
	if !ok {
		t.Fatalf("expected attached socket, %s", reason)
	}
	ln.Close()
	os.Remove(path)
	ok, reason = p.Probe(context.Background())
	if ok || reason != "display_socket_missing" {
		t.Fatalf("drop: ok=%v %s", ok, reason)
	}
}

func TestCapabilitiesKeepInjectOff(t *testing.T) {
	p := CompanionProfile{
		Name: ProfileName, Slice: ProfileSlice, AllowMonitor: true, RejectUnattendedConsent: true,
	}
	b := Binding{Display: ":1", LockKnown: false}
	caps := Capabilities(p, b, true, "", inputecho.Calibration{})
	if caps.Inject || caps.Capture || caps.Overlay || caps.Accessibility {
		t.Fatalf("write caps must stay off: %+v", caps)
	}
	if !caps.Monitor || caps.Unlocked {
		t.Fatalf("%+v", caps)
	}
	joined := strings.Join(caps.Reasons, " ")
	if strings.Contains(joined, "/tmp") || strings.Contains(joined, ":1") {
		t.Fatalf("reasons leaked a path: %v", caps.Reasons)
	}
}
