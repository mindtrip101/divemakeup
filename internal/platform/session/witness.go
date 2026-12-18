package session

import (
	"bufio"
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/platform/inputecho"
	"github.com/web-casa/divemakeup/internal/ports"
)

// Prober reports whether the desktop attachment is still live.
// A false result fails closed immediately. Reason is a short code.
type Prober interface {
	Probe(ctx context.Context) (attached bool, reason string)
}

// DisplayProber dials the local X11 socket. A missing socket or a refused
// connection is a detach, including when the X server itself has gone away.
type DisplayProber struct {
	SocketPath string
	Timeout    time.Duration
}

func (p DisplayProber) Probe(ctx context.Context) (bool, string) {
	if p.SocketPath == "" || strings.Contains(p.SocketPath, "..") {
		return false, "bad_display"
	}
	fi, err := os.Stat(p.SocketPath)
	if err != nil {
		return false, "display_socket_missing"
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return false, "display_socket_not_socket"
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 50 * time.Millisecond
	}
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "unix", p.SocketPath)
	if err != nil {
		return false, "display_connect_failed"
	}
	_ = c.Close()
	return true, ""
}

// UnixSock is one row of /proc/net/unix.
type UnixSock struct {
	State int
	Path  string
}

// XRDPConnected is true only when an xrdp/xorgxrdp socket for this display
// has a connected peer. A listening socket alone is not attachment.
func XRDPConnected(rows []UnixSock, displayN int) (bool, string) {
	if displayN < 0 {
		return false, "bad_display"
	}
	token := "xrdp_display_" + strconv.Itoa(displayN)
	seen := false
	for _, row := range rows {
		if !pathMatchesDisplay(row.Path, token, displayN) {
			continue
		}
		seen = true
		if row.State == 0x03 {
			return true, ""
		}
	}
	if !seen {
		return false, "xrdp_witness_absent"
	}
	return false, "xrdp_listener_only"
}

func hasBoundedToken(path, token string) bool {
	rest := path
	for {
		i := strings.Index(rest, token)
		if i < 0 {
			return false
		}
		end := i + len(token)
		if end >= len(rest) || rest[end] < '0' || rest[end] > '9' {
			return true
		}
		rest = rest[end:]
	}
}

func pathMatchesDisplay(path, token string, displayN int) bool {
	if path == "" {
		return false
	}
	if hasBoundedToken(path, token) {
		return true
	}
	// xorgxrdp sometimes names the client socket with the display number as a suffix.
	if strings.Contains(strings.ToLower(path), "xorgxrdp") && strings.HasSuffix(path, "_"+strconv.Itoa(displayN)) {
		return true
	}
	return false
}

// XRDPProber reads a /proc/net/unix snapshot. Path defaults to /proc/net/unix.
type XRDPProber struct {
	DisplayN int
	Path     string
	ReadFile func(string) ([]byte, error)
}

func (p XRDPProber) Probe(context.Context) (bool, string) {
	path := p.Path
	if path == "" {
		path = "/proc/net/unix"
	}
	read := p.ReadFile
	if read == nil {
		read = os.ReadFile
	}
	raw, err := read(path)
	if err != nil {
		return false, "xrdp_witness_unreadable"
	}
	rows, err := ParseProcNetUnix(string(raw))
	if err != nil {
		return false, "xrdp_witness_unreadable"
	}
	return XRDPConnected(rows, p.DisplayN)
}

// ParseProcNetUnix parses the kernel unix socket table.
func ParseProcNetUnix(text string) ([]UnixSock, error) {
	var rows []UnixSock
	sc := bufio.NewScanner(strings.NewReader(text))
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if first {
			first = false
			if strings.HasPrefix(line, "Num") {
				continue
			}
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		st, err := strconv.ParseUint(fields[5], 16, 32)
		if err != nil {
			return nil, err
		}
		path := ""
		if len(fields) >= 8 {
			path = fields[7]
		}
		rows = append(rows, UnixSock{State: int(st), Path: path})
	}
	return rows, sc.Err()
}

// Chain fails closed when any prober fails.
type Chain struct {
	Parts []Prober
}

func (c Chain) Probe(ctx context.Context) (bool, string) {
	if len(c.Parts) == 0 {
		return false, "witness_missing"
	}
	for _, p := range c.Parts {
		ok, reason := p.Probe(ctx)
		if !ok {
			if reason == "" {
				reason = "detached"
			}
			return false, ReasonCode(reason)
		}
	}
	return true, ""
}

// Capabilities reports Slice 1A flags. Inject, capture, overlay, and accessibility stay false.
func Capabilities(profile CompanionProfile, binding Binding, attached bool, attachReason string, cal inputecho.Calibration) ports.DesktopCapabilities {
	caps := ports.DesktopCapabilities{}
	var reasons []string
	add := func(code string) {
		if len(reasons) >= 8 {
			return
		}
		reasons = append(reasons, ReasonCode(code))
	}
	if err := profile.Validate(); err != nil {
		add("profile_invalid")
	} else if profile.AllowMonitor {
		caps.Monitor = true
	} else {
		add("monitor_not_selected")
	}
	caps.Attached = attached && binding.Display != ""
	if !caps.Attached {
		if attachReason == "" {
			add("detached")
		} else {
			add(attachReason)
		}
	}
	caps.Unlocked = binding.LockKnown && binding.Unlocked
	if !binding.LockKnown {
		add("lock_unknown")
	} else if !binding.Unlocked {
		add("locked")
	}
	if !cal.Reviewed {
		add("uncalibrated")
		caps.Monitor = caps.Monitor && attached
	}
	add("inject_compiled_off")
	add("capture_not_in_slice")
	caps.Inject = false
	caps.Capture = false
	caps.Overlay = false
	caps.Accessibility = false
	caps.Reasons = reasons
	return caps
}
