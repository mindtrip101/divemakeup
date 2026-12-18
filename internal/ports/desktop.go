package ports

// DesktopCapabilities is the Slice 1A readiness record. Each flag is independent.
// Inject stays false while XTest execution is compiled off. Reasons are bounded
// codes (no paths, titles, keycodes, or secrets).
type DesktopCapabilities struct {
	Capture       bool     `json:"capture"`
	Overlay       bool     `json:"overlay"`
	Accessibility bool     `json:"accessibility"`
	Monitor       bool     `json:"monitor"`
	Inject        bool     `json:"inject"`
	Attached      bool     `json:"attached"`
	Unlocked      bool     `json:"unlocked"`
	Reasons       []string `json:"reasons,omitempty"`
}
