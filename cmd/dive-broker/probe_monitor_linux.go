//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/web-casa/divemakeup/internal/platform/inputecho"
	"github.com/web-casa/divemakeup/internal/platform/session"
	"github.com/web-casa/divemakeup/internal/platform/takeover"
	"github.com/web-casa/divemakeup/internal/ports"
)

func runMonitorProbe(logger *slog.Logger, profilePath, helperPath string) int {
	if profilePath == "" {
		fmt.Fprintln(os.Stderr, "probe-monitor: companion profile required")
		return 2
	}
	profile, err := session.LoadProfile(profilePath)
	if err != nil {
		logger.Error("companion profile rejected", "err", err)
		return 2
	}
	if !profile.AllowMonitor {
		fmt.Fprintln(os.Stderr, "probe-monitor: profile does not select the monitor")
		return 2
	}
	env := map[string]string{}
	for _, e := range os.Environ() {
		for i := 0; i < len(e); i++ {
			if e[i] == '=' {
				env[e[:i]] = e[i+1:]
				break
			}
		}
	}
	binding, err := session.BindEnv(env, "/run/systemd/sessions")
	if err != nil {
		logger.Error("session bind refused", "err", err)
		return 2
	}
	parts := []session.Prober{session.DisplayProber{SocketPath: binding.SocketPath}}
	if profile.RequireXRDPWitness {
		parts = append(parts, session.XRDPProber{DisplayN: binding.DisplayN})
	}
	helper := helperPath
	if helper == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			helper = filepath.Join(filepath.Dir(exe), "dive-xi2")
		}
	}
	if helper == "" || !filepath.IsAbs(helper) {
		fmt.Fprintln(os.Stderr, "probe-monitor: absolute dive-xi2 path required")
		return 2
	}
	watcher := takeover.New(takeover.Options{LinuxXI2: &takeover.LinuxXI2Config{
		Display:    binding.Display,
		HelperPath: helper,
		Witness:    session.Chain{Parts: parts},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	watchErr := watcher.Start(ctx, func(ports.TakeoverSignal) {})
	var beats uint64
	if watchErr == nil {
		deadline := time.Now().Add(400 * time.Millisecond)
		for time.Now().Before(deadline) {
			if watcher.BeatCount() >= 2 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		beats = watcher.BeatCount()
	}
	healthy := watchErr == nil && watcher.Healthy() && beats >= 2
	cancel()
	watcher.Wait()
	attached, reason := session.Chain{Parts: parts}.Probe(context.Background())
	caps := session.Capabilities(profile, binding, attached, reason, inputecho.Calibration{})
	out := struct {
		MonitorHealthy bool                      `json:"monitor_healthy"`
		Beats          uint64                    `json:"beats"`
		Capabilities   ports.DesktopCapabilities `json:"capabilities"`
		Err            string                    `json:"err,omitempty"`
	}{
		MonitorHealthy: healthy,
		Beats:          beats,
		Capabilities:   caps,
	}
	if watchErr != nil {
		out.Err = session.ReasonCode(watchErr.Error())
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		logger.Error("encode monitor probe failed", "err", err)
		return 1
	}
	if !healthy || caps.Inject || caps.Capture || !attached {
		return 1
	}
	return 0
}
