//go:build linux

package takeover

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/web-casa/divemakeup/internal/ports"
)

func TestXvfbHelperHeartbeatAndDisplayDrop(t *testing.T) {
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb not installed")
	}
	bin := buildHelper(t)
	display, kill, socket := startXvfb(t)
	defer kill()

	w := New(Options{LinuxXI2: &LinuxXI2Config{
		Display:    display,
		HelperPath: bin,
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		w.Wait()
	}()
	if err := w.Start(ctx, func(ports.TakeoverSignal) {}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !w.Healthy() || w.BeatCount() < 1 {
		t.Fatalf("healthy=%v beats=%d", w.Healthy(), w.BeatCount())
	}
	kill()
	_ = os.Remove(socket)
	deadline := time.Now().Add(300 * time.Millisecond)
	for w.Healthy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if w.Healthy() {
		t.Fatal("display drop must fail closed within 300ms")
	}
}

func TestXvfbSyntheticMotionIsNotIgnored(t *testing.T) {
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb not installed")
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		t.Skip("xdotool not installed")
	}
	bin := buildHelper(t)
	display, kill, _ := startXvfb(t)
	defer kill()
	w := New(Options{LinuxXI2: &LinuxXI2Config{
		Display:    display,
		HelperPath: bin,
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		w.Wait()
	}()
	if err := w.Start(ctx, func(ports.TakeoverSignal) {}); err != nil {
		t.Fatal(err)
	}
	// xdotool's absolute mousemove often warps without an XI raw motion.
	// A synthetic key is delivered on the XTEST slave and must latch uncalibrated.
	cmd := exec.Command("xdotool", "key", "a")
	cmd.Env = append(os.Environ(), "DISPLAY="+display)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for w.Healthy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if w.Healthy() {
		t.Fatal("uncalibrated XTEST motion must latch unhealthy rather than fall into a time window")
	}
}

func buildHelper(t *testing.T) string {
	t.Helper()
	root := moduleRoot(t)
	cmd := exec.Command("bash", filepath.Join(root, "native/linux/dive-xi2/build.sh"))
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}
	return filepath.Join(root, "native/linux/dive-xi2/dive-xi2")
}

func startXvfb(t *testing.T) (display string, kill func(), socket string) {
	t.Helper()
	var cmd *exec.Cmd
	for n := 180; n < 200; n++ {
		socket = filepath.Join("/tmp/.X11-unix", "X"+itoa(n))
		if _, err := os.Stat(socket); err == nil {
			continue
		}
		display = ":" + itoa(n)
		cmd = exec.Command("Xvfb", display, "-screen", "0", "1280x720x24", "-nolisten", "tcp", "-ac")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			fi, err := os.Stat(socket)
			if err == nil && fi.Mode()&os.ModeSocket != 0 {
				kill = func() {
					_ = cmd.Process.Kill()
					_, _ = cmd.Process.Wait()
				}
				return display, kill, socket
			}
			time.Sleep(20 * time.Millisecond)
		}
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	t.Fatal("no free Xvfb display")
	return "", func() {}, ""
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
