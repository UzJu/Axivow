package judgment

import (
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/control"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// ErrSettingsVersionConflict reports a stale optimistic write of the
// simplified protection settings.
var ErrSettingsVersionConflict = errors.New("settings_version_conflict")

// PlanForProduct returns the effective plan for one agent product. See
// detection.PlanForProduct: overrides are snapshots, never merged onto the
// base plan.
func (s Settings) PlanForProduct(product string) detection.Plan {
	return detection.PlanForProduct(s.DetectionPlan, s.DetectionProductPlans, product)
}

// EffectivePolicyForProduct resolves the synchronous effective policy for one
// agent product from the persisted settings. The synchronous lane is the only
// one that can become enforceable.
func (s Settings) EffectivePolicyForProduct(product string) control.EffectivePolicy {
	return s.effectivePolicy(control.LaneSync, product)
}

// EffectiveAsyncPolicyForProduct resolves the asynchronous effective policy for
// one agent product from the persisted settings.
func (s Settings) EffectiveAsyncPolicyForProduct(product string) control.EffectivePolicy {
	return s.effectivePolicy(control.LaneAsync, product)
}

func (s Settings) effectivePolicy(lane control.Lane, product string) control.EffectivePolicy {
	return control.Resolve(control.Input{
		Lane:                     lane,
		AsyncEnabled:             s.AsyncEnabled,
		SyncEnabled:              s.Enabled,
		SyncShadow:               s.Shadow,
		AsyncShadow:              s.ShadowEnabled,
		SemanticDetectionEnabled: s.SemanticDetectionEnabled,
		DetectionPlan:            s.DetectionPlan,
		ProductPlans:             s.DetectionProductPlans,
		Product:                  product,
		MinConfidence:            s.MinConfidence,
	})
}

// PlanForProduct resolves the per-product plan for this runner configuration.
func (c Config) PlanForProduct(product string) detection.Plan {
	return detection.PlanForProduct(c.DetectionPlan, c.DetectionProductPlans, product)
}

// EffectivePolicyForProduct resolves the synchronous effective policy for one
// agent product from this runner configuration.
func (c Config) EffectivePolicyForProduct(product string) control.EffectivePolicy {
	return c.effectivePolicy(control.LaneSync, product)
}

// EffectiveAsyncPolicyForProduct resolves the asynchronous effective policy for
// one agent product from this runner configuration.
func (c Config) EffectiveAsyncPolicyForProduct(product string) control.EffectivePolicy {
	return c.effectivePolicy(control.LaneAsync, product)
}

func (c Config) effectivePolicy(lane control.Lane, product string) control.EffectivePolicy {
	return control.Resolve(control.Input{
		Lane:                     lane,
		AsyncEnabled:             c.AsyncEnabled,
		SyncEnabled:              c.SyncEnabled,
		SyncShadow:               c.Shadow,
		AsyncShadow:              c.ShadowEnabled,
		SemanticDetectionEnabled: c.SemanticDetectionEnabled,
		DetectionPlan:            c.DetectionPlan,
		ProductPlans:             c.DetectionProductPlans,
		Product:                  product,
		MinConfidence:            c.MinConfidence,
	})
}

// PlanForProduct resolves the effective detection plan for one agent product.
func (r *Runner) PlanForProduct(product string) detection.Plan {
	return r.Config.PlanForProduct(product)
}

// EffectivePolicyForProduct resolves the synchronous effective policy for one
// agent product. The runner uses it so the plan, mode and enforcement rules are
// read from the same control derivation as the console.
func (r *Runner) EffectivePolicyForProduct(product string) control.EffectivePolicy {
	return r.Config.EffectivePolicyForProduct(product)
}

// EffectiveAsyncPolicyForProduct resolves the asynchronous effective policy for
// one agent product. The asynchronous lane never enforces.
func (r *Runner) EffectiveAsyncPolicyForProduct(product string) control.EffectivePolicy {
	return r.Config.EffectiveAsyncPolicyForProduct(product)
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

// ProtectionRoute is the server-derived effective behavior of the customer
// switches. A disabled async pipeline keeps the saved shadow preference for a
// later enable. BlockingState reports whether synchronous adjudication is
// configured to block: only the full combination (sync enabled, sync shadow
// off, semantic detection on and the primary detection plan) blocks.
type ProtectionRoute struct {
	AsyncEnabled    bool     `json:"async_enabled"`
	ShadowEnabled   bool     `json:"shadow_enabled"`
	Mode            string   `json:"mode"`           // disabled | shadow | active
	BlockingState   string   `json:"blocking_state"` // off | observe | block
	BlockingReasons []string `json:"blocking_reasons"`
	SettingsVersion int64    `json:"settings_version"`
	ModelAuthorized bool     `json:"model_authorized"`
	Reasons         []string `json:"reasons"`
}

// Route derives the effective route. modelAuthorized reports whether an
// organization-level model profile is authorized for egress.
func (s Settings) Route(modelAuthorized bool) ProtectionRoute {
	state, blockingReasons := s.blockingState()
	route := ProtectionRoute{
		AsyncEnabled: s.AsyncEnabled, ShadowEnabled: s.ShadowEnabled,
		SettingsVersion: s.SettingsVersion, ModelAuthorized: modelAuthorized,
		BlockingState: state, BlockingReasons: blockingReasons,
		Reasons: []string{},
	}
	switch {
	case !s.AsyncEnabled:
		route.Mode = "disabled"
		route.Reasons = append(route.Reasons, "async_disabled")
	case s.ShadowEnabled:
		route.Mode = "shadow"
		route.Reasons = append(route.Reasons, "shadow_mode")
	default:
		route.Mode = "active"
	}
	if !modelAuthorized {
		route.Reasons = append(route.Reasons, "model_not_authorized")
	}
	return route
}

// blockingState derives the synchronous blocking state from persisted fields.
// Reasons are stable codes the console maps to localized copy.
func (s Settings) blockingState() (string, []string) {
	reasons := []string{}
	if !s.Enabled {
		return "off", append(reasons, "blocking_disabled")
	}
	if !s.SemanticDetectionEnabled {
		reasons = append(reasons, "semantic_detection_disabled")
	}
	if s.Shadow {
		reasons = append(reasons, "sync_shadow_mode")
	}
	if s.DetectionPlan.Mode != "primary" {
		reasons = append(reasons, "detection_plan_shadow")
	}
	if len(reasons) > 0 {
		return "observe", reasons
	}
	return "block", reasons
}

// ShadowEnabled preference is preserved while async is off; this helper only
// reports whether shadow is currently in effect.
func (s Settings) ShadowInEffect() bool { return s.AsyncEnabled && s.ShadowEnabled }

type Settings struct {
	// Enabled controls synchronous fallback only; AsyncEnabled controls the
	// asynchronous alert-judgment worker and the case pipeline.
	Enabled      bool `json:"enabled"`
	AsyncEnabled bool `json:"async_enabled"`
	// ShadowEnabled is the customer-facing shadow switch for the asynchronous
	// pipeline: the AI alert channel and the case pipeline. It marks async
	// judgments and alerts informational and suppresses case publication; it
	// never affects synchronous enforcement. It is meaningful only while
	// AsyncEnabled is true; disabling async preserves this preference for the
	// next enable.
	ShadowEnabled bool `json:"shadow_enabled"`
	// SettingsVersion fences concurrent writes of the simplified protection
	// settings. Zero is accepted for legacy clients.
	SettingsVersion    int64    `json:"settings_version,omitempty"`
	Events             []string `json:"events"`
	TimeoutMS          int      `json:"timeout_ms"`
	MinConfidence      float64  `json:"min_confidence"`
	FailureMode        string   `json:"failure_mode"`
	RiskBlockThreshold float64  `json:"risk_block_threshold"`
	CanaryPercent      int      `json:"canary_percent"`
	// Shadow is the synchronous blocking shadow: it makes sync judgments
	// observe-only. It does not mark or suppress asynchronous alerts, which
	// follow ShadowEnabled instead.
	Shadow    bool   `json:"shadow"`
	ProfileID string `json:"profile_id"`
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

// DefaultSettings enables asynchronous detection and shadow mode for new
// organizations: deterministic facts and cases are produced locally, but no
// formal alert is published until an administrator turns shadow off. Model
// egress remains unauthorized until a profile is explicitly configured.
// Synchronous adjudication and blocking stay off; they are managed by their
// existing policy entries and keep their previous defaults.
func DefaultSettings() Settings {
	return Settings{
		Enabled: false, AsyncEnabled: true,
		ShadowEnabled: true, SettingsVersion: 1,
		Events:    []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"},
		TimeoutMS: 3000, MinConfidence: 0.8, FailureMode: "observe",
		RiskBlockThreshold: 0, CanaryPercent: 100, Shadow: false,
		ProfileID: "", DataPolicy: "redacted_excerpt",
		ContextProfile: "balanced", ContentSources: DefaultContentSources(),
		MaxEvents: 40, MaxInputTokens: 0,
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
