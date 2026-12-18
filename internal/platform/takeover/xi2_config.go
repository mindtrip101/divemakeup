package takeover

import (
	"github.com/web-casa/divemakeup/internal/platform/inputecho"
	"github.com/web-casa/divemakeup/internal/platform/session"
	"github.com/web-casa/divemakeup/internal/platform/xi2wire"
)

// LinuxXI2Config starts the read-only dive-xi2 helper. Frames is a test-only
// event source and must not be set together with HelperPath.
type LinuxXI2Config struct {
	Display    string
	HelperPath string
	Matcher    *inputecho.Matcher
	Witness    session.Prober
	Frames     <-chan xi2wire.Event
	Latch      *inputecho.StopLatch
}
