//go:build linux

package observe

import "context"

// IsAccessibilityTrusted is a passive Slice 1A answer. AT-SPI traversal is not in this slice.
func IsAccessibilityTrusted() bool { return false }

// SnapshotUIElements stays fail-closed until the read-only AT-SPI slice.
func SnapshotUIElements(context.Context, *BoundedAXRunner, int) (AXSnapshot, error) {
	return AXSnapshot{}, ErrAXUnsupported
}
