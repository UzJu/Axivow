// Package judgment implements contextual runtime risk adjudication.
//
// Judgment is deliberately advisory: deterministic rules and policy remain the
// authority for blocking. A model verdict can add context and raise an alert,
// but it can never turn a rule deny into an allow.
package judgment

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Verdict is the bounded semantic conclusion returned by the adjudicator.
type Verdict string

const (
	VerdictBenign       Verdict = "benign"
	VerdictSuspicious   Verdict = "suspicious"
	VerdictMalicious    Verdict = "malicious"
	VerdictUndetermined Verdict = "undetermined"
)

// Status is the persistence state of one judgment execution.
type Status string

const (
	StatusSucceeded    Status = "succeeded"
	StatusFailed       Status = "failed"
	StatusUndetermined Status = "undetermined"
	StatusSkipped      Status = "skipped_budget"
)

// TriggerKind records why a judgment job was enqueued. It is part of the
// idempotency key so different trigger policies cannot silently collapse into
// each other.
type TriggerKind string

const (
	TriggerPolicyDecision TriggerKind = "policy_decision"
	// TriggerSessionEvent marks a continuous adjudication of one ordinary
	// session event (prompt, tool call or tool result) that has no alert.
	TriggerSessionEvent   TriggerKind = "session_event"
	TriggerUserPrompt     TriggerKind = "user_prompt"
	TriggerSampling       TriggerKind = "sampling"
	TriggerInterval       TriggerKind = "interval"
	TriggerSessionEnd     TriggerKind = "session_end"
	TriggerSessionTimeout TriggerKind = "session_timeout"
)

// DataPolicy controls how much event content may be sent to a model.
type DataPolicy string

const (
	// DataPolicyMetadataOnly sends structural metadata and rule signals only.
	DataPolicyMetadataOnly DataPolicy = "metadata_only"
	// DataPolicyRedactedExcerpt sends bounded, DLP-scrubbed prompt/tool excerpts.
	DataPolicyRedactedExcerpt DataPolicy = "redacted_excerpt"
	// DataPolicyLocalOnly is reserved for a local model provider. The current
	// modelprovider only supports remote HTTP providers, so this fails closed.
	DataPolicyLocalOnly DataPolicy = "local_only"
)

// Evidence references a bounded quote from one context event.
type Evidence struct {
	EventID string `json:"event_id"`
	Quote   string `json:"quote"`
}

// Judgment is one immutable adjudication result.
type Judgment struct {
	ID             string  `json:"judgment_id"`
	OrganizationID string  `json:"-"`
	AlertID        string  `json:"alert_id,omitempty"`
	EventID        string  `json:"event_id"`
	SessionID      string  `json:"session_id,omitempty"`
	EndpointID     string  `json:"endpoint_id,omitempty"`
	RuleID         string  `json:"rule_id,omitempty"`
	ControlPoint   string  `json:"control_point,omitempty"`
	Status         Status  `json:"status"`
	Verdict        Verdict `json:"verdict,omitempty"`
	RiskScore      int     `json:"risk_score"`
	Confidence     float64 `json:"confidence"`
	// DetectionName is a short, model-generated Chinese name for this
	// detection, shown as the alert title. It is not a verdict and does not
	// replace the rationale or evidence.
	DetectionName string   `json:"detection_name,omitempty"`
	Categories    []string `json:"categories"`
	// MissingContext is the model's bounded list of fields it needed but did
	// not receive. It is persisted with the judgment and never treated as
	// platform coverage; platform coverage is authoritative.
	MissingContext []string `json:"missing_context,omitempty"`
	// EffectiveAction is derived by the backend, not model output.
	EffectiveAction   string     `json:"effective_action,omitempty"`
	Enforceable       bool       `json:"enforceable"`
	SemanticsVersion  string     `json:"semantics_version,omitempty"`
	Evidence          []Evidence `json:"evidence"`
	Rationale         string     `json:"rationale,omitempty"`
	RecommendedAction string     `json:"recommended_action,omitempty"`
	ModelProfile      string     `json:"model_profile,omitempty"`
	ModelName         string     `json:"model_name,omitempty"`
	ModelRevision     string     `json:"model_revision,omitempty"`
	PromptVersion     string     `json:"prompt_version,omitempty"`
	ContextVersion    string     `json:"context_version,omitempty"`
	PolicyVersion     string     `json:"policy_version,omitempty"`
	ContextHash       string     `json:"context_hash,omitempty"`
	// ContextCoverage is the bounded coverage JSON of the context packet that
	// produced this judgment. It never contains event or prompt originals.
	ContextCoverage json.RawMessage `json:"context_coverage,omitempty"`
	TriggerKind     TriggerKind     `json:"trigger_kind"`
	Shadow          bool            `json:"shadow"`
	// ExperimentID and Arm attribute this judgment to a runtime detection
	// rollout. Both are empty when no experiment applied.
	ExperimentID string `json:"experiment_id,omitempty"`
	Arm          string `json:"arm,omitempty"`
	// AlertProjection is the resolved projection used for the alert decision.
	// It is not persisted separately; it is derived again on replay.
	AlertProjection string `json:"alert_projection,omitempty"`
	// WouldBlock is the rollout's would-block marker. For shadow it is only a
	// marker and never an executable block.
	WouldBlock bool `json:"would_block,omitempty"`
	// AlertSuppressedReason explains why no alert was projected (for example
	// control_no_alert or alert_projection_off). It is not an execution error.
	AlertSuppressedReason string    `json:"alert_suppressed_reason,omitempty"`
	CacheHit              bool      `json:"cache_hit"`
	InputTokens           int       `json:"input_tokens"`
	OutputTokens          int       `json:"output_tokens"`
	LatencyMS             int64     `json:"latency_ms"`
	ErrorCode             string    `json:"error_code,omitempty"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// Job is one outbox row claimed by the judgment worker.
type Job struct {
	ID             string
	OrganizationID string
	JudgmentID     string
	AlertID        string
	EventID        string
	SessionID      string
	TriggerKind    TriggerKind
	PolicyVersion  string
	Attempt        int
	Shadow         bool
}

// SessionJudgmentSummary is the bounded session risk view derived from the
// session's judgments. MaxRiskScore mirrors ListSessions/GetAgentSession: it is
// the highest risk among malicious or suspicious verdicts, so shadow
// judgments still contribute risk without ever driving a block.
type SessionJudgmentSummary struct {
	Count         int        `json:"count"`
	MaxRiskScore  int        `json:"max_risk_score"`
	LatestVerdict string     `json:"latest_verdict,omitempty"`
	LatestAt      *time.Time `json:"latest_at,omitempty"`
}

// StatusSummary is the bounded organization-level activity view used by the
// console status line. It never contains event or prompt content.
type StatusSummary struct {
	WindowHours  int        `json:"window_hours"`
	Total        int        `json:"total"`
	Succeeded    int        `json:"succeeded"`
	Failed       int        `json:"failed"`
	Undetermined int        `json:"undetermined"`
	BudgetPaused int        `json:"budget_paused"`
	SkippedOther int        `json:"skipped_other"`
	LatestAt     *time.Time `json:"latest_at,omitempty"`
}

// Feedback is an append-only human conclusion for one judgment.
type Feedback struct {
	ID             string    `json:"feedback_id"`
	OrganizationID string    `json:"-"`
	JudgmentID     string    `json:"judgment_id"`
	ActorID        string    `json:"actor_id"`
	Verdict        string    `json:"verdict"`
	Note           string    `json:"note,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// Store is the persistence port used by the judgment worker and HTTP layer.
type Store interface {
	// ClaimJob atomically claims one pending job. It returns ErrNoJob when the
	// queue is empty.
	ClaimJob(ctx context.Context) (Job, error)
	Enqueue(ctx context.Context, orgID, alertID, eventID, sessionID string, kind TriggerKind, policyVersion string, shadow bool) error
	GetAlert(ctx context.Context, orgID, alertID string) (runtime.Alert, error)
	SessionEvents(ctx context.Context, orgID, sessionID string) ([]runtime.StoredEvent, error)
	SaveJudgment(ctx context.Context, job Job, j Judgment) error
	// SaveDirect persists a synchronous judgment that has no alert/outbox row.
	SaveDirect(ctx context.Context, j Judgment) (Judgment, error)
	FailJob(ctx context.Context, job Job, code string) error
	ListByAlert(ctx context.Context, orgID, alertID string, limit int) ([]Judgment, error)
	Get(ctx context.Context, orgID, id string) (Judgment, error)
	AddFeedback(ctx context.Context, orgID string, f Feedback) (Feedback, error)
}

// ErrNoJob is returned by Store.ClaimJob when no pending job exists.
var ErrNoJob = errors.New("judgment: no job")
