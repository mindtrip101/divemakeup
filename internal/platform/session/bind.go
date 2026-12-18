package session

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrBadDisplay       = errors.New("session: display must be a local :N[.screen]")
	ErrForwardedDisplay = errors.New("session: forwarded display refused")
	ErrWayland          = errors.New("session: wayland or xwayland refused for the x11 profile")
	ErrGreeter          = errors.New("session: greeter session refused")
	ErrLocked           = errors.New("session: session is locked")
)

var displayRE = regexp.MustCompile(`^:([0-9]+)(\.[0-9]+)?$`)

// Binding is the local X11 login the monitor is allowed to watch.
// Unlocked is false when logind does not prove an unlocked session.
type Binding struct {
	Display    string
	DisplayN   int
	SocketPath string
	UID        int
	LockKnown  bool
	Unlocked   bool
	SessionID  string
}

// BindEnv applies the Slice 1A session rules to an environment snapshot.
// sessionsDir is the logind session directory, usually /run/systemd/sessions.
func BindEnv(env map[string]string, sessionsDir string) (Binding, error) {
	get := func(k string) string {
		if env == nil {
			return ""
		}
		return strings.TrimSpace(env[k])
	}
	if get("WAYLAND_DISPLAY") != "" || strings.EqualFold(get("XDG_SESSION_TYPE"), "wayland") {
		return Binding{}, ErrWayland
	}
	if strings.EqualFold(get("XDG_SESSION_CLASS"), "greeter") {
		return Binding{}, ErrGreeter
	}
	raw := get("DISPLAY")
	if raw == "" {
		return Binding{}, ErrBadDisplay
	}
	if strings.Contains(raw, "/") || strings.Contains(raw, " ") {
		return Binding{}, ErrBadDisplay
	}
	// host:display and unix:display are forwarded or non-local forms.
	if !strings.HasPrefix(raw, ":") {
		return Binding{}, ErrForwardedDisplay
	}
	m := displayRE.FindStringSubmatch(raw)
	if m == nil {
		return Binding{}, ErrBadDisplay
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return Binding{}, ErrBadDisplay
	}
	b := Binding{
		Display:    raw,
		DisplayN:   n,
		SocketPath: filepath.Join("/tmp/.X11-unix", "X"+m[1]),
		SessionID:  get("XDG_SESSION_ID"),
	}
	if uid := get("UID"); uid != "" {
		if v, err := strconv.Atoi(uid); err == nil && v >= 0 {
			b.UID = v
		}
	}
	if sessType := strings.ToLower(get("XDG_SESSION_TYPE")); sessType != "" && sessType != "x11" {
		return Binding{}, fmt.Errorf("%w: session type %s", ErrBadDisplay, ReasonCode(sessType))
	}
	if b.SessionID != "" && sessionsDir != "" {
		locked, known, err := readLockHint(filepath.Join(sessionsDir, filepath.Base(b.SessionID)))
		if err != nil {
			b.LockKnown = false
		} else {
			b.LockKnown = known
			b.Unlocked = known && !locked
			if known && locked {
				return Binding{}, ErrLocked
			}
		}
	}
	return b, nil
}

func readLockHint(path string) (locked bool, known bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, nil
		}
		return false, false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "LOCKED_HINT=") {
			continue
		}
		v := strings.TrimPrefix(line, "LOCKED_HINT=")
		switch v {
		case "0", "no", "false":
			return false, true, nil
		case "1", "yes", "true":
			return true, true, nil
		default:
			return false, false, nil
		}
	}
	return false, false, sc.Err()
}
