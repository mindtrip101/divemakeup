//go:build !linux

package main

import (
	"fmt"
	"log/slog"
	"os"
)

func runMonitorProbe(_ *slog.Logger, _, _ string) int {
	fmt.Fprintln(os.Stderr, "probe-monitor: linux x11 only")
	return 2
}
