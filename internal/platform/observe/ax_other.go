//go:build !darwin && !windows && !linux

package observe

import "context"

// IsAccessibilityTrusted returns false on hosts without native AX/UIA bindings.
func IsAccessibilityTrusted() bool { return false }

// SnapshotUIElements returns ErrAXUnsupported on hosts without native AX/UIA bindings.
func SnapshotUIElements(_ context.Context, _ *BoundedAXRunner, _ int) (AXSnapshot, error) {
	return AXSnapshot{}, ErrAXUnsupported
}
