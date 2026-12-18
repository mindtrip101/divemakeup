//go:build linux

package observe

import (
	"context"
	"errors"
	"testing"
)

func TestLinuxSlice1ACaptureFailClosed(t *testing.T) {
	b := newPlatformBackend()
	if b.Name() != "linux-slice1a-readonly" {
		t.Fatal(b.Name())
	}
	_, err := b.Displays(context.Background())
	if !errors.Is(err, ErrUnsupportedPlatform) || !errors.Is(err, ErrLinuxCaptureDisabled) {
		t.Fatal(err)
	}
	if IsAccessibilityTrusted() {
		t.Fatal("accessibility must stay off in slice 1A")
	}
	if _, err := SnapshotUIElements(context.Background(), nil, 1); !errors.Is(err, ErrAXUnsupported) {
		t.Fatal(err)
	}
}
