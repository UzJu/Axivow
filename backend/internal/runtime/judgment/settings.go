package judgment

import "time"

// Settings is the organization-owned sync policy exposed to the console. It is
// stored separately from the rule policy so enabling AI adjudication cannot be
// mistaken for changing a deterministic rule mode.
type Settings struct {
	// Enabled controls synchronous fallback only; AsyncEnabled controls the
	// asynchronous alert-judgment worker.
	Enabled            bool      `json:"enabled"`
	AsyncEnabled       bool      `json:"async_enabled"`
	Events             []string  `json:"events"`
	TimeoutMS          int       `json:"timeout_ms"`
	MinConfidence      float64   `json:"min_confidence"`
	FailureMode        string    `json:"failure_mode"`
	RiskBlockThreshold float64   `json:"risk_block_threshold"`
	CanaryPercent      int       `json:"canary_percent"`
	Shadow             bool      `json:"shadow"`
	UpdatedAt          time.Time `json:"updated_at,omitempty"`
}

// DefaultSettings keeps both synchronous and asynchronous adjudication off and
// all three verified control points selected. Timeout matches the Agent's
// reserved sync-model budget.
func DefaultSettings() Settings {
	return Settings{
		Enabled: false, AsyncEnabled: false,
		Events:    []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"},
		TimeoutMS: 2500, MinConfidence: 0.8, FailureMode: "observe",
		RiskBlockThreshold: 0, CanaryPercent: 100, Shadow: false,
	}
}
