package judgment

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// PlanForProduct returns the effective plan for one agent product. See
// detection.PlanForProduct: overrides are snapshots, never merged onto the
// base plan.
func (s Settings) PlanForProduct(product string) detection.Plan {
	return detection.PlanForProduct(s.DetectionPlan, s.DetectionProductPlans, product)
}

// PlanForProduct resolves the per-product plan for this runner configuration.
func (c Config) PlanForProduct(product string) detection.Plan {
	return detection.PlanForProduct(c.DetectionPlan, c.DetectionProductPlans, product)
}

// PlanForProduct resolves the effective detection plan for one agent product.
func (r *Runner) PlanForProduct(product string) detection.Plan {
	return r.Config.PlanForProduct(product)
}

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
// ContentSources controls which content classes may enter the context packet.
// Values are off, keys_only, digest, or bounded. Identifiers and enum rule
// metadata are always allowed; this only governs free text.
type ContentSources struct {
	UserPrompt      string `json:"user_prompt"`
	ToolInput       string `json:"tool_input"`
	ToolResult      string `json:"tool_result"`
	MemoryExcerpt   string `json:"memory_excerpt"`
	MemorySummary   string `json:"memory_summary"`
	RuleObservation string `json:"rule_observation"`
}

// DefaultContentSources is the balanced profile: enough context for intent and
// data-flow judgment, while file bodies and full tool output stay off.
func DefaultContentSources() ContentSources {
	return ContentSources{
		UserPrompt:      "bounded",
		ToolInput:       "bounded",
		ToolResult:      "bounded",
		MemoryExcerpt:   "bounded",
		MemorySummary:   "claims_only",
		RuleObservation: "bounded",
	}
}

type Settings struct {
	// Enabled controls synchronous fallback only; AsyncEnabled controls the
	// asynchronous alert-judgment worker.
	Enabled            bool     `json:"enabled"`
	AsyncEnabled       bool     `json:"async_enabled"`
	Events             []string `json:"events"`
	TimeoutMS          int      `json:"timeout_ms"`
	MinConfidence      float64  `json:"min_confidence"`
	FailureMode        string   `json:"failure_mode"`
	RiskBlockThreshold float64  `json:"risk_block_threshold"`
	CanaryPercent      int      `json:"canary_percent"`
	Shadow             bool     `json:"shadow"`
	ProfileID          string   `json:"profile_id"`
	// SyncProfileID selects the model profile for the synchronous judgment
	// path. Empty reuses ProfileID, keeping existing deployments unchanged.
	SyncProfileID  string                `json:"sync_profile_id"`
	DataPolicy     string                `json:"data_policy"`
	ContextProfile string                `json:"context_profile"`
	ContentSources ContentSources        `json:"content_sources"`
	MaxEvents      int                   `json:"max_events"`
	MaxInputTokens int                   `json:"max_input_tokens"`
	SessionMemory  SessionMemorySettings `json:"session_memory"`
	// SemanticDetectionEnabled routes session adjudication through the AI
	// semantic full-chain analyzer. DetectionPlan is the per-organization
	// fast/deep, gating, coverage and budget plan.
	SemanticDetectionEnabled bool           `json:"semantic_detection_enabled"`
	DetectionPlan            detection.Plan `json:"detection_plan"`
	// DetectionProductPlans overrides DetectionPlan per agent product. Keys are
	// normalized agent_product codes; each value is a complete plan snapshot.
	// An empty map keeps the base plan for every product.
	DetectionProductPlans map[string]detection.Plan `json:"detection_product_plans"`
	UpdatedAt             time.Time                 `json:"updated_at,omitempty"`
}

// DefaultSettings keeps both synchronous and asynchronous adjudication off and
// all three verified control points selected. Timeout matches the Agent's
// reserved sync-model budget. Memory and summaries are off until shadow
// validation succeeds.
func DefaultSettings() Settings {
	return Settings{
		Enabled: false, AsyncEnabled: false,
		Events:    []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"},
		TimeoutMS: 3000, MinConfidence: 0.8, FailureMode: "observe",
		RiskBlockThreshold: 0, CanaryPercent: 100, Shadow: false,
		ProfileID: "", DataPolicy: "redacted_excerpt",
		ContextProfile: "balanced", ContentSources: DefaultContentSources(),
		MaxEvents: 40, MaxInputTokens: 8000,
		SessionMemory: SessionMemorySettings{
			Enabled: false, RecentWindowEvents: 20, RelevanceLimit: 20, MaxInputTokens: 12000,
			Summary: SessionMemorySummarySettings{
				Enabled: false, ProfileID: "", SegmentEvents: 50, SegmentBytes: 65536,
				MaxCallsPerSession: 40, MaxInputTokens: 12000, IdleTimeoutSeconds: 1800,
			},
		},
		SemanticDetectionEnabled: false,
		DetectionPlan:            detection.DefaultPlan(),
		DetectionProductPlans:    map[string]detection.Plan{},
	}
}
