package executor

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/domain"
)

var (
	// ErrExecutorUnsupported indicates native OS input injection is unavailable on this OS.
	ErrExecutorUnsupported = errors.New("executor: native OS input executor unsupported on this platform")

	// ErrInputBlockedUIPI indicates the OS rejected synthetic input (e.g. elevated UIPI target or Accessibility denied).
	ErrInputBlockedUIPI = errors.New("executor: OS rejected synthetic input (UIPI elevation or permission denied)")

	// ErrReleaseOnly indicates a supervisor release-only executor was asked to perform general Execute.
	ErrReleaseOnly = errors.New("executor: release-only recovery executor forbids Execute")

	// ErrExecutionDisabled keeps Hermes Slice 1A from dispatching XTest or any other injection.
	ErrExecutionDisabled = errors.New("executor: input injection is compiled off (hermes slice 1A)")
)

// Options configures the broker-exclusive OS input executor.
type Options struct {
	// SourceTag is the per-process CSPRNG correlation tag shared strictly with takeover.Watcher.
	SourceTag uint64
	// OnAutomationState toggles takeover.Watcher.SetAutomationActive around OS event submission.
	OnAutomationState func(active bool)
	// StepIntervalOverride allows deterministic tests to customize movement step intervals.
	StepIntervalOverride time.Duration
}

// New constructs the host-platform OS input executor (strictly owned by cmd/dive-broker).
func New(opts Options) broker.Executor {
	return newNativeExecutor(opts)
}

// NewReleaseOnly returns a restricted executor for cmd/dive-supervisor crash recovery that
// ONLY allows ReleaseKey and ReleaseButton, failing closed on any Execute call.
func NewReleaseOnly(sourceTag uint64) broker.Executor {
	return &releaseOnlyExecutor{inner: newNativeExecutor(Options{SourceTag: sourceTag})}
}

type releaseOnlyExecutor struct {
	inner broker.Executor
}

func (r *releaseOnlyExecutor) Execute(_ context.Context, _ domain.Action) (domain.Outcome, error) {
	return domain.OutcomeRejected, ErrReleaseOnly
}

func (r *releaseOnlyExecutor) ReleaseKey(key string) error {
	return r.inner.ReleaseKey(key)
}

func (r *releaseOnlyExecutor) ReleaseButton(button string) error {
	return r.inner.ReleaseButton(button)
}

// InterpolatePath generates a smooth, logarithmic-paced pointer path from `from` to `to`
// (deliberate / balanced / fast) so pointer movement is natural and cancellable mid-flight.
func InterpolatePath(from, to domain.Point, preset domain.SpeedPreset) ([]domain.Point, time.Duration) {
	dx := to.X - from.X
	dy := to.Y - from.Y
	dist := math.Hypot(dx, dy)
	if !isFinite(dist) || dist < 1.0 {
		return []domain.Point{to}, 0
	}

	// Logarithmic duration scaling: base + scale * ln(1 + dist).
	var totalMS float64
	var minSteps, maxSteps int
	switch preset {
	case domain.SpeedDeliberate:
		totalMS = 65 + 42*math.Log1p(dist)
		minSteps, maxSteps = 8, 28
	case domain.SpeedFast:
		totalMS = 18 + 14*math.Log1p(dist)
		minSteps, maxSteps = 3, 12
	default: // SpeedBalanced
		totalMS = 35 + 26*math.Log1p(dist)
		minSteps, maxSteps = 5, 20
	}

	steps := int(math.Round(totalMS / 12.0))
	if steps < minSteps {
		steps = minSteps
	}
	if steps > maxSteps {
		steps = maxSteps
	}

	pts := make([]domain.Point, 0, steps)
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		// Smoothstep ease-in-out curve for natural pointer deceleration on target.
		eased := t * t * (3 - 2*t)
		pts = append(pts, domain.Point{
			X: from.X + dx*eased,
			Y: from.Y + dy*eased,
		})
	}
	pts[len(pts)-1] = to
	stepDelay := time.Duration(totalMS/float64(steps)) * time.Millisecond
	if stepDelay < time.Millisecond {
		stepDelay = time.Millisecond
	}
	return pts, stepDelay
}

// PeriodSubstitutionSegments splits text on consecutive spaces ("  ") so macOS double-space
// auto-period substitution is cleanly broken via explicit boundary pauses WITHOUT mutating
// global persistent user preferences (safe across process crashes — ADR-0003).
func PeriodSubstitutionSegments(text string) []string {
	if text == "" {
		return nil
	}
	var segs []string
	var cur strings.Builder
	prevSpace := false
	for _, r := range text {
		if r == ' ' && prevSpace {
			if cur.Len() > 0 {
				segs = append(segs, cur.String())
				cur.Reset()
			}
			cur.WriteRune(r)
			prevSpace = true
			continue
		}
		cur.WriteRune(r)
		prevSpace = (r == ' ')
	}
	if cur.Len() > 0 {
		segs = append(segs, cur.String())
	}
	return segs
}

// NormalizeVirtualDesktopCoords maps physical virtual-desktop pixel coordinates (supporting
// multi-monitor negative X/Y origins) into Windows SendInput absolute [0..65535] coordinates.
func NormalizeVirtualDesktopCoords(pt domain.Point, vx, vy, vw, vh int) (int32, int32, error) {
	if !isFinite(pt.X) || !isFinite(pt.Y) {
		return 0, 0, errors.New("executor: non-finite target coordinates")
	}
	if vw <= 1 || vh <= 1 {
		return 0, 0, errors.New("executor: invalid virtual desktop bounds")
	}
	nx := math.Round(((pt.X - float64(vx)) * 65535.0) / float64(vw-1))
	ny := math.Round(((pt.Y - float64(vy)) * 65535.0) / float64(vh-1))
	if nx < 0 {
		nx = 0
	} else if nx > 65535 {
		nx = 65535
	}
	if ny < 0 {
		ny = 0
	} else if ny > 65535 {
		ny = 65535
	}
	return int32(nx), int32(ny), nil
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
