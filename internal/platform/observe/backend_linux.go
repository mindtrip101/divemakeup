//go:build linux

package observe

import (
	"context"
	"fmt"
	"runtime"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/privacy"
)

// ErrLinuxCaptureDisabled keeps Slice 1A capture fail-closed. Overlay and pixels land in later slices.
var ErrLinuxCaptureDisabled = fmt.Errorf("%w: slice 1A capture compiled off", ErrUnsupportedPlatform)

func hostOS() string   { return runtime.GOOS }
func hostArch() string { return runtime.GOARCH }

type linuxBackend struct{}

func newPlatformBackend() platformBackend { return linuxBackend{} }

func (linuxBackend) Name() string { return "linux-slice1a-readonly" }

func (linuxBackend) Displays(context.Context) ([]domain.DisplayInfo, error) {
	return nil, ErrLinuxCaptureDisabled
}

func (linuxBackend) ActiveWindow(context.Context, []int) (domain.WindowIdentity, *domain.WindowIdentity, error) {
	return domain.WindowIdentity{}, nil, ErrLinuxCaptureDisabled
}

func (linuxBackend) ActiveDisplayID(context.Context, []domain.DisplayInfo, domain.WindowIdentity) string {
	return ""
}

func (linuxBackend) CaptureDisplays(context.Context, []domain.DisplayInfo, []int, []uint64, SensitiveClassifier) ([]privacy.RawDisplayFrame, error) {
	return nil, ErrLinuxCaptureDisabled
}

func (linuxBackend) Close() error { return nil }
