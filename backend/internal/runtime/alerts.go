package runtime

import (
	"errors"
	"time"
)

// ErrInvalidAlertPatch is returned when an alert triage request carries an
// unknown status or an assignee outside the caller's organization.
var ErrInvalidAlertPatch = errors.New("runtime: invalid alert triage")

// ErrAlertConflict is returned when triage would create a second active alert
// for the same dedup key in one organization.
var ErrAlertConflict = errors.New("runtime: alert conflict")

// SelfProtectionProtectionID marks alerts raised by the endpoint's always-on
// self-protection interlock. These alerts record a deterministic denial of an
// attempt to modify or remove Axivow, not an AI judgment; they never carry a
// judgment summary.
const SelfProtectionProtectionID = "runtime.self-protection"

// AlertStatus is the triage lifecycle state of a runtime alert. The vocabulary
// is shared with assessment findings on purpose; alerts do not invent a second
// lifecycle.
type AlertStatus string

const (
	AlertOpen                 AlertStatus = "open"
	AlertTriaged              AlertStatus = "triaged"
	AlertRemediationRequested AlertStatus = "remediation_requested"
	AlertAcceptedRisk         AlertStatus = "accepted_risk"
	AlertFalsePositive        AlertStatus = "false_positive"
	AlertResolved             AlertStatus = "resolved"
)

// AlertStatuses is the ordered, closed set accepted by triage.
var AlertStatuses = []AlertStatus{
	AlertOpen, AlertTriaged, AlertRemediationRequested,
	AlertAcceptedRisk, AlertFalsePositive, AlertResolved,
}

// ActiveAlertStatuses are the states that hold the organization-scoped dedup
// key. Closing an alert releases the key so a later hit starts a new alert.
var ActiveAlertStatuses = []AlertStatus{
	AlertOpen, AlertTriaged, AlertRemediationRequested,
}

// ValidAlertStatus reports whether status is in the closed triage set.
func ValidAlertStatus(status AlertStatus) bool {
	for _, s := range AlertStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// IsActiveAlertStatus reports whether an alert in this state owns its dedup key.
func IsActiveAlertStatus(status AlertStatus) bool {
	for _, s := range ActiveAlertStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// AlertScope records where an aggregated alert was observed. SessionID is the
// adapter-native session id; it is empty when the source reported none.
// RuntimeSessionID is the Backend's internal agent_sessions id used by the
// trace routes and is empty when the event could not be correlated.
type AlertScope struct {
	EndpointID       string `json:"endpoint_id,omitempty"`
	SessionID        string `json:"session_id,omitempty"`
	RuntimeSessionID string `json:"runtime_session_id,omitempty"`
	AgentProduct     string `json:"agent_product,omitempty"`
	AgentInstanceID  string `json:"agent_instance_id,omitempty"`
	OSUserID         string `json:"os_user_id,omitempty"`
}

// AlertJudgmentSummary is the latest AI judgment attached to an alert. It is
// a bounded projection for list/detail views; the full rationale, evidence and
// model metadata stay behind the judgment detail endpoint.
type AlertJudgmentSummary struct {
	ID                string    `json:"judgment_id"`
	Status            string    `json:"status"`
	Verdict           string    `json:"verdict,omitempty"`
	RiskScore         int       `json:"risk_score"`
	Confidence        float64   `json:"confidence"`
	RecommendedAction string    `json:"recommended_action,omitempty"`
	TriggerKind       string    `json:"trigger_kind,omitempty"`
	ErrorCode         string    `json:"error_code,omitempty"`
	Shadow            bool      `json:"shadow"`
	CreatedAt         time.Time `json:"created_at"`
	// Stale reports that the judgment predates the alert's last hit, so a
	// newer event may not have been adjudicated yet.
	Stale bool `json:"stale"`
}

// AlertDetection explains why an alert was raised without requiring the client
// to reinterpret AI verdicts or category codes. Source is ai or unknown; the
// remaining fields are the exact strings the console displays. Reason is
// omitted when the caller may not read the underlying AI judgment.
type AlertDetection struct {
	Source            string `json:"source"`
	Shadow            bool   `json:"shadow"`
	SourceLabel       string `json:"source_label"`
	SourceNote        string `json:"source_note"`
	DisplayTitle      string `json:"display_title"`
	BasisTitle        string `json:"basis_title"`
	Name              string `json:"name"`
	Category          string `json:"category,omitempty"`
	CategoryLabel     string `json:"category_label,omitempty"`
	Reason            string `json:"reason,omitempty"`
	HitObject         string `json:"hit_object"`
	EvidenceLabel     string `json:"evidence_label"`
	EmptyEvidenceNote string `json:"empty_evidence_note,omitempty"`
	ReasonLabel       string `json:"reason_label"`
	Explanation       string `json:"explanation"`
}

// Alert is an organization-scoped aggregation of repeated protection hits for
// one dedup key. It never carries secret values, only references to evidence
// events.
type Alert struct {
	ID             string `json:"alert_id"`
	OrganizationID string `json:"-"`
	DedupKey       string `json:"dedup_key"`
	ProtectionID   string `json:"protection_id"`
	// DetectionName is a short display name generated by the AI judgment.
	DetectionName string `json:"detection_name,omitempty"`
	// AggregationVersion 2 separates alerts from detection instances. Version 1
	// is retained for historical rows only.
	AggregationVersion int    `json:"aggregation_version,omitempty"`
	DetectionKey       string `json:"detection_key,omitempty"`
	// ExperimentID and Arm attribute the alert to a runtime detection rollout.
	// Both are empty for alerts outside any experiment; experiment alerts use a
	// distinct dedup key so they never merge with non-experiment history.
	ExperimentID        string `json:"experiment_id,omitempty"`
	Arm                 string `json:"arm,omitempty"`
	Shadow              bool   `json:"shadow"`
	PeakSeverity        string `json:"peak_severity,omitempty"`
	FirstDetectionName  string `json:"first_detection_name,omitempty"`
	LatestDetectionName string `json:"latest_detection_name,omitempty"`
	LatestJudgmentID    string `json:"latest_judgment_id,omitempty"`
	// Detection is the backend-derived detection explanation shown by the
	// console. Detection semantics and user-facing labels are computed once on
	// the server so every client renders the same source, basis and reason.
	Detection        *AlertDetection `json:"detection,omitempty"`
	Severity         string          `json:"severity"`
	Category         string          `json:"category"`
	ControlPoint     string          `json:"control_point"`
	DecisionAction   string          `json:"decision_action"`
	Reason           string          `json:"reason"`
	Evidence         []string        `json:"evidence"`
	Status           AlertStatus     `json:"status"`
	AssigneeID       *string         `json:"assignee_id"`
	Count            int64           `json:"count"`
	FirstSeen        time.Time       `json:"first_seen"`
	LastSeen         time.Time       `json:"last_seen"`
	EvidenceEventIDs []string        `json:"evidence_event_ids"`
	EffectStatus     string          `json:"effect_status"`
	PolicyVersion    string          `json:"policy_version"`
	ModelVersion     string          `json:"model_version"`
	Scope            AlertScope      `json:"scope"`
	// EndpointOwner is the registered owner of Scope.EndpointID, decorated by
	// the HTTP layer from the endpoint inventory. Nil means the endpoint is
	// unknown or has no registered owner.
	EndpointOwner *EndpointOwner `json:"endpoint_owner"`
	ExceptionID   *string        `json:"exception_id"`
	Comment       string         `json:"comment"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	// Asset linkage inherited from the triggering event. Empty values are
	// unknown, not evidence that no asset was involved.
	AssetID         string `json:"asset_id"`
	AssetVersionID  string `json:"asset_version_id"`
	AssetLinkSource string `json:"asset_link_source"`
	// Judgment is the newest judgment for this alert, or nil when none exists
	// or the caller may not read judgments.
	Judgment *AlertJudgmentSummary `json:"judgment,omitempty"`
}

// AlertDetectionEvent is one detection instance attached to an alert. It is
// immutable and keeps the name, category, severity, shadow flag and reason that
// were observed at that time.
type AlertDetectionEvent struct {
	ID            string    `json:"detection_id"`
	AlertID       string    `json:"alert_id"`
	JudgmentID    string    `json:"judgment_id,omitempty"`
	DetectionName string    `json:"detection_name,omitempty"`
	Category      string    `json:"category,omitempty"`
	CategoryLabel string    `json:"category_label,omitempty"`
	Severity      string    `json:"severity,omitempty"`
	Shadow        bool      `json:"shadow"`
	Reason        string    `json:"reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// AlertQuickFilter is a named console shortcut that narrows the alert list.
// Every selected shortcut must match (AND), mirroring the console's quick
// filter tags.
type AlertQuickFilter string

const (
	// AlertQuickOpen keeps alerts still waiting for a triage decision.
	AlertQuickOpen AlertQuickFilter = "open"
	// AlertQuickMalicious keeps alerts whose latest AI judgment succeeded with
	// the malicious verdict.
	AlertQuickMalicious AlertQuickFilter = "malicious"
	// AlertQuickExecutionPending keeps alerts from tool control points whose
	// tool result still needs review: the action was not blocked before the
	// tool call, so a tool return may exist but has not been read.
	AlertQuickExecutionPending AlertQuickFilter = "execution_pending"
)

// ValidAlertQuickFilter reports whether value names a supported shortcut.
func ValidAlertQuickFilter(value string) bool {
	switch AlertQuickFilter(value) {
	case AlertQuickOpen, AlertQuickMalicious, AlertQuickExecutionPending:
		return true
	}
	return false
}

// AlertFilter narrows the alert listing. Limit/Offset are page controls, not
// filters; the store applies defaults and upper bounds.
type AlertFilter struct {
	Status       AlertStatus
	Severity     string
	EndpointID   string
	SessionID    string
	ProtectionID string
	// ExperimentID and Arm narrow alerts to one rollout attribution. Empty
	// values mean "all" and include non-experiment alerts.
	ExperimentID string
	Arm          string
	// AgentProduct and AgentInstanceID match the alert scope's agent identity.
	AgentProduct    string
	AgentInstanceID string
	// From and To bound LastSeen inclusively; zero values mean unbounded. The
	// console's "hit time" filter maps to these bounds.
	From time.Time
	To   time.Time
	// Quick holds console shortcuts that must all match.
	Quick []AlertQuickFilter
	// Query is a case-insensitive substring search across alert identity,
	// detection names, reason and the scope's endpoint/session/product fields.
	// Empty means no text filter.
	Query  string
	Limit  int
	Offset int
}

// AlertPage is the offset-paginated alert list response.
type AlertPage struct {
	Items  []Alert `json:"items"`
	Total  int     `json:"total"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
}

// AlertTriage carries a triage mutation. A nil AssigneeID leaves the current
// assignee unchanged; an empty string clears it. A nil Comment leaves the last
// triage comment unchanged.
type AlertTriage struct {
	Status     AlertStatus
	AssigneeID *string
	Comment    *string
}

// Detection finding status values that participate in alert/finding triage
// synchronization. They are spelled as strings because runtime/detection
// imports this package; importing it back would create a cycle. The values must
// stay identical to detection.FindingStatus.
const (
	findingStatusConfirmed     = "confirmed"
	findingStatusFalsePositive = "false_positive"
)

// FindingStatusForAlertTriage maps a human alert triage decision onto the
// detection-finding status it implies for the same organization, internal
// runtime session and risk family (alert category).
//
// Only decisions that change the risk conclusion propagate. triaged,
// remediation_requested and open describe the alert workflow only; they never
// re-label or re-open findings.
//
// overwriteHuman reports whether the mapped status replaces every finding
// status in scope, including a previous human conclusion. That is reserved for
// false_positive, where the newest explicit human decision wins and therefore
// also replaces an earlier confirmed finding. For confirmed mappings
// (resolved/accepted_risk) storage only updates findings without a human
// conclusion (open/needs_review/insufficient_context/conflict) and keeps
// confirmed/false_positive unchanged, so an earlier human rejection is never
// silently overturned by closing the alert.
func FindingStatusForAlertTriage(status AlertStatus) (findingStatus string, overwriteHuman bool, ok bool) {
	switch status {
	case AlertFalsePositive:
		return findingStatusFalsePositive, true, true
	case AlertResolved, AlertAcceptedRisk:
		// resolved: the risk was fixed; accepted_risk: the risk is real but
		// accepted. Both mean a human agreed the finding describes a real
		// risk, so findings become confirmed, while false_positive findings
		// (an explicit "not a risk" decision) stay untouched.
		return findingStatusConfirmed, false, true
	default:
		return "", false, false
	}
}

// AlertStatusForFindingTriage maps a human detection-finding triage decision
// onto the alert status it implies for the same organization, internal runtime
// session and risk family (alert category). Finding statuses outside
// confirmed/false_positive (open/needs_review/insufficient_context/conflict)
// leave alerts untouched.
//
// false_positive replaces every matching alert status because the newest human
// decision wins. confirmed resolves matching alerts, except alerts a human has
// explicitly marked false_positive: the alert-side conclusion is the more
// specific record and is kept.
func AlertStatusForFindingTriage(findingStatus string) (status AlertStatus, ok bool) {
	switch findingStatus {
	case findingStatusFalsePositive:
		return AlertFalsePositive, true
	case findingStatusConfirmed:
		return AlertResolved, true
	default:
		return "", false
	}
}
