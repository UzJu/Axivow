package judgment

import "time"

// SessionMemorySummarySettings bounds the semantic summary worker. The summary
// is an index over original events and never replaces source evidence.
type SessionMemorySummarySettings struct {
	Enabled            bool   `json:"enabled"`
	ProfileID          string `json:"profile_id"`
	SegmentEvents      int    `json:"segment_events"`
	SegmentBytes       int    `json:"segment_bytes"`
	MaxCallsPerSession int    `json:"max_calls_per_session"`
	MaxInputTokens     int    `json:"max_input_tokens"`
	IdleTimeoutSeconds int    `json:"idle_timeout_seconds"`
}

// SessionMemorySettings bounds the deterministic memory snapshot used by
// continuous judgment. DataPolicy is owned at the top level so memory and
// judgment cannot silently disagree about content capture.
type SessionMemorySettings struct {
	Enabled            bool                         `json:"enabled"`
	RecentWindowEvents int                          `json:"recent_window_events"`
	RelevanceLimit     int                          `json:"relevance_limit"`
	MaxInputTokens     int                          `json:"max_input_tokens"`
	Summary            SessionMemorySummarySettings `json:"summary"`
}

// Settings is the organization-owned runtime security configuration exposed
// to the console. It is stored separately from the rule policy so enabling AI
// adjudication cannot be mistaken for changing a deterministic rule mode.
type Settings struct {
	// Enabled controls synchronous fallback only; AsyncEnabled controls the
	// asynchronous alert-judgment worker.
	Enabled            bool                  `json:"enabled"`
	AsyncEnabled       bool                  `json:"async_enabled"`
	Events             []string              `json:"events"`
	TimeoutMS          int                   `json:"timeout_ms"`
	MinConfidence      float64               `json:"min_confidence"`
	FailureMode        string                `json:"failure_mode"`
	RiskBlockThreshold float64               `json:"risk_block_threshold"`
	CanaryPercent      int                   `json:"canary_percent"`
	Shadow             bool                  `json:"shadow"`
	ProfileID          string                `json:"profile_id"`
	DataPolicy         string                `json:"data_policy"`
	MaxEvents          int                   `json:"max_events"`
	MaxInputTokens     int                   `json:"max_input_tokens"`
	SessionMemory      SessionMemorySettings `json:"session_memory"`
	UpdatedAt          time.Time             `json:"updated_at,omitempty"`
}

// DefaultSettings keeps both synchronous and asynchronous adjudication off and
// all three verified control points selected. Timeout matches the Agent's
// reserved sync-model budget. Memory and summaries are off until shadow
// validation succeeds.
func DefaultSettings() Settings {
	return Settings{
		Enabled: false, AsyncEnabled: false,
		Events:    []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"},
		TimeoutMS: 2500, MinConfidence: 0.8, FailureMode: "observe",
		RiskBlockThreshold: 0, CanaryPercent: 100, Shadow: false,
		ProfileID: "", DataPolicy: "redacted_excerpt", MaxEvents: 40, MaxInputTokens: 8000,
		SessionMemory: SessionMemorySettings{
			Enabled: false, RecentWindowEvents: 20, RelevanceLimit: 20, MaxInputTokens: 12000,
			Summary: SessionMemorySummarySettings{
				Enabled: false, ProfileID: "", SegmentEvents: 50, SegmentBytes: 65536,
				MaxCallsPerSession: 40, MaxInputTokens: 12000, IdleTimeoutSeconds: 1800,
			},
		},
	}
}
