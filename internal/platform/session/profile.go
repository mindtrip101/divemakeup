package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/web-casa/divemakeup/internal/platform/inputecho"
)

const ProfileName = "hermes-divemakeup"
const ProfileSlice = "1A"

var (
	// ErrExecutionDisabled is returned for every execution request in Slice 1A.
	ErrExecutionDisabled = errors.New("session: execution is compiled off for slice 1A")
	ErrProfileInvalid    = errors.New("session: companion profile rejected")
)

// CompanionProfile is the immutable local Hermes profile. AllowInject and AllowCapture
// are rejected even if a file sets them: Slice 1A does not implement those paths.
type CompanionProfile struct {
	Name                    string `json:"name"`
	Slice                   string `json:"slice"`
	AllowMonitor            bool   `json:"allow_monitor"`
	AllowCapture            bool   `json:"allow_capture"`
	AllowInject             bool   `json:"allow_inject"`
	RequireXRDPWitness      bool   `json:"require_xrdp_witness"`
	RejectUnattendedConsent bool   `json:"reject_unattended_consent"`
}

// LoadProfile reads a local JSON profile and rejects world-writable files and unknown fields.
func LoadProfile(path string) (CompanionProfile, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return CompanionProfile{}, err
	}
	if fi.Mode().Perm()&0o002 != 0 {
		return CompanionProfile{}, fmt.Errorf("%w: world-writable", ErrProfileInvalid)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return CompanionProfile{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p CompanionProfile
	if err := dec.Decode(&p); err != nil {
		return CompanionProfile{}, fmt.Errorf("%w: %v", ErrProfileInvalid, err)
	}
	if err := p.Validate(); err != nil {
		return CompanionProfile{}, err
	}
	return p, nil
}

// Validate enforces the Slice 1A pilot shape. Injection and capture cannot be turned on here.
func (p CompanionProfile) Validate() error {
	if p.Name != ProfileName || p.Slice != ProfileSlice {
		return fmt.Errorf("%w: name or slice", ErrProfileInvalid)
	}
	if p.AllowInject || p.AllowCapture {
		return fmt.Errorf("%w: capture and inject stay off in slice 1A", ErrProfileInvalid)
	}
	if !p.RejectUnattendedConsent {
		return fmt.Errorf("%w: unattended consent is rejected", ErrProfileInvalid)
	}
	return nil
}

// ExecutionPermitted never returns nil in Slice 1A. A reviewed calibration is not a grant.
func ExecutionPermitted(profile CompanionProfile, cal inputecho.Calibration) error {
	if err := profile.Validate(); err != nil {
		return err
	}
	if !cal.Reviewed || cal.Generation == 0 {
		return inputecho.ErrUncalibrated
	}
	return ErrExecutionDisabled
}

// ReasonCode keeps diagnostic strings to a short token.
func ReasonCode(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return "unspecified"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 48 {
			break
		}
	}
	if b.Len() == 0 {
		return "unspecified"
	}
	return b.String()
}
