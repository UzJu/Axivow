package runtime

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrInvalidAlertPatch is returned when an alert triage request carries an
// unknown status or an assignee outside the caller's organization.
var ErrInvalidAlertPatch = errors.New("runtime: invalid alert triage")

// ErrAlertConflict is returned when triage would create a second active alert
// for the same dedup key in one organization.
var ErrAlertConflict = errors.New("runtime: alert conflict")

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
// to reinterpret rule IDs, AI verdicts or category codes. Source is rule, ai,
// rule+ai or unknown; the remaining fields are the exact strings the console
// displays. Reason is omitted when the caller may not read the underlying AI
// judgment.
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
	RuleID            string `json:"rule_id,omitempty"`
	RuleTitle         string `json:"rule_title,omitempty"`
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
	RuleID         string `json:"rule_id"`
	// ExecutionAlertID is set on a policy-decision event that reports the
	// endpoint's actual execution result for an existing AI alert. It is not
	// stored as a column; ingestion uses it to update that alert in place.
	ExecutionAlertID string `json:"-"`
	// DetectionName is a short display name generated by the AI judgment for
	// AI-context hits; rule hits use the rule catalog title instead.
	DetectionName string `json:"detection_name,omitempty"`
	// AggregationVersion 2 separates alerts from detection instances. Version 1
	// is retained for historical rows only.
	AggregationVersion  int    `json:"aggregation_version,omitempty"`
	DetectionKey        string `json:"detection_key,omitempty"`
	Shadow              bool   `json:"shadow"`
	PeakSeverity        string `json:"peak_severity,omitempty"`
	FirstDetectionName  string `json:"first_detection_name,omitempty"`
	LatestDetectionName string `json:"latest_detection_name,omitempty"`
	LatestJudgmentID    string `json:"latest_judgment_id,omitempty"`
	// Detection is the backend-derived detection explanation shown by the
	// console. Detection semantics and user-facing labels are computed once on
	// the server so every client renders the same source, basis and reason.
	Detection *AlertDetection `json:"detection,omitempty"`
	Severity  string          `json:"severity"`
	// RuleSeverity is the built-in rule's own severity. Severity is the
	// effective alert severity (the higher of the rule severity and the
	// action floor), so an observe-mode hit of a high rule is still high.
	RuleSeverity     string      `json:"rule_severity"`
	Category         string      `json:"category"`
	ControlPoint     string      `json:"control_point"`
	DecisionAction   string      `json:"decision_action"`
	RuleMode         string      `json:"rule_mode"`
	Reason           string      `json:"reason"`
	Evidence         []string    `json:"evidence"`
	Status           AlertStatus `json:"status"`
	AssigneeID       *string     `json:"assignee_id"`
	Count            int64       `json:"count"`
	FirstSeen        time.Time   `json:"first_seen"`
	LastSeen         time.Time   `json:"last_seen"`
	EvidenceEventIDs []string    `json:"evidence_event_ids"`
	EffectStatus     string      `json:"effect_status"`
	PolicyVersion    string      `json:"policy_version"`
	ModelVersion     string      `json:"model_version"`
	Scope            AlertScope  `json:"scope"`
	ExceptionID      *string     `json:"exception_id"`
	Comment          string      `json:"comment"`
	CreatedAt        time.Time   `json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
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

// AlertFilter narrows the alert listing. Limit/Offset are page controls, not
// filters; the store applies defaults and upper bounds.
type AlertFilter struct {
	Status       AlertStatus
	Severity     string
	EndpointID   string
	SessionID    string
	ProtectionID string
	Limit        int
	Offset       int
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

// alertDecisionEventName is the agent-reported policy decision event name.
const alertDecisionEventName = "AxivowPolicyDecision"

type policyDecisionPayload struct {
	Action          string                 `json:"action"`
	RuleID          string                 `json:"rule_id"`
	ProtectionID    string                 `json:"protection_id"`
	PolicyVersion   string                 `json:"policy_version"`
	ModelVersion    string                 `json:"model_version"`
	AlertID         string                 `json:"alert_id"`
	ExecutionStatus string                 `json:"execution_status"`
	TargetEventID   string                 `json:"target_event_id"`
	ControlPoint    string                 `json:"control_point"`
	Reason          string                 `json:"reason"`
	Findings        []policyFindingPayload `json:"findings"`
}

// policyFindingPayload is the bounded finding projection the agent includes in
// a decision event. Evidence strings are already redacted by the adapter.
type policyFindingPayload struct {
	RuleID       string   `json:"rule_id"`
	Category     string   `json:"category"`
	ControlPoint string   `json:"control_point"`
	Severity     string   `json:"severity"`
	Mode         string   `json:"mode"`
	Action       string   `json:"action"`
	Reason       string   `json:"reason"`
	Evidence     []string `json:"evidence"`
}

const (
	maxAlertReasonBytes   = 1000
	maxAlertEvidenceItems = 5
	maxAlertEvidenceBytes = 300
)

// severityRank orders rule/action severities. Unknown values rank below info.
func severityRank(severity string) int {
	switch severity {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	case "info":
		return 0
	default:
		return -1
	}
}

func maxSeverity(left, right string) string {
	if severityRank(right) > severityRank(left) {
		return right
	}
	return left
}

// primaryFinding picks the finding that produced the decision. A matching
// rule_id wins; otherwise the first finding that names an enforcement action.
func primaryFinding(d policyDecisionPayload) (policyFindingPayload, bool) {
	for _, finding := range d.Findings {
		if finding.RuleID != "" && finding.RuleID == d.RuleID {
			return finding, true
		}
	}
	for _, finding := range d.Findings {
		switch finding.Action {
		case "deny", "would_deny", "redact", "would_redact":
			return finding, true
		}
	}
	if len(d.Findings) > 0 {
		return d.Findings[0], true
	}
	return policyFindingPayload{}, false
}

func boundedAlertText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

func boundedAlertEvidence(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = boundedAlertText(value, maxAlertEvidenceBytes)
		if value == "" {
			continue
		}
		out = append(out, value)
		if len(out) == maxAlertEvidenceItems {
			break
		}
	}
	return out
}

// alertSeverityForAction maps a policy decision action to alert severity. An
// action that does not require human handling returns ok=false.
func alertSeverityForAction(action string) (string, bool) {
	switch action {
	case "denied":
		return "high", true
	case "redacted":
		return "medium", true
	case "would_block", "would_redact":
		return "low", true
	default:
		// detected and unknown actions never raise an M1 alert.
		return "", false
	}
}

// AlertFromEvent derives the aggregate alert for a policy-decision event. It is
// pure so both ingestion and tests share one mapping. runtimeSessionID is the
// Backend-internal session row id, or "" when the event is not correlated.
// ok=false means the event is not a decision that raises an alert (including
// action=detected).
func AlertFromEvent(orgID string, e Event, runtimeSessionID string) (Alert, bool) {
	if e.NativeEventName != alertDecisionEventName || len(e.NormalizedJSON) == 0 {
		return Alert{}, false
	}
	var d policyDecisionPayload
	if err := json.Unmarshal(e.NormalizedJSON, &d); err != nil || d.Action == "" {
		return Alert{}, false
	}
	severity, ok := alertSeverityForAction(d.Action)
	if !ok {
		return Alert{}, false
	}
	protectionID := d.ProtectionID
	if protectionID == "" {
		protectionID = d.RuleID
	}
	evidence := []string{e.EventID}
	if d.TargetEventID != "" && d.TargetEventID != e.EventID {
		evidence = append(evidence, d.TargetEventID)
	}
	seen := e.ObservedAt
	if seen.IsZero() {
		seen = time.Now().UTC()
	}
	// Aggregate by endpoint/session/rule/control point, not by action: a rule
	// first records would_block and a later verified decision (for example
	// session-risk deny) must update the same alert instead of creating a
	// second one. decision_action/effect_status on the row reflect the latest
	// decision.
	alert := Alert{
		OrganizationID:   orgID,
		ExecutionAlertID: strings.TrimSpace(d.AlertID),
		DedupKey:         strings.Join([]string{e.EndpointID, e.NativeSessionID, d.RuleID, d.ControlPoint}, "|"),
		ProtectionID:     protectionID,
		RuleID:           d.RuleID,
		Severity:         severity,
		DecisionAction:   d.Action,
		ControlPoint:     d.ControlPoint,
		Reason:           boundedAlertText(d.Reason, maxAlertReasonBytes),
		Evidence:         []string{},
		Status:           AlertOpen,
		Count:            1,
		FirstSeen:        seen,
		LastSeen:         seen,
		EvidenceEventIDs: evidence,
		EffectStatus:     d.ExecutionStatus,
		PolicyVersion:    d.PolicyVersion,
		ModelVersion:     d.ModelVersion,
		Scope: AlertScope{
			EndpointID:       e.EndpointID,
			SessionID:        e.NativeSessionID,
			RuntimeSessionID: runtimeSessionID,
			AgentProduct:     e.AgentProduct,
			AgentInstanceID:  e.AgentInstanceID,
			OSUserID:         e.OSUserID,
		},
		AssetID:         e.AssetID,
		AssetVersionID:  e.AssetVersionID,
		AssetLinkSource: e.AssetLinkSource,
	}
	if finding, ok := primaryFinding(d); ok {
		alert.RuleSeverity = finding.Severity
		alert.Category = finding.Category
		alert.RuleMode = finding.Mode
		if finding.ControlPoint != "" {
			alert.ControlPoint = finding.ControlPoint
		}
		if finding.Reason != "" {
			alert.Reason = boundedAlertText(finding.Reason, maxAlertReasonBytes)
		}
		alert.Evidence = boundedAlertEvidence(finding.Evidence)
		// The rule's own severity must not be hidden behind the action floor:
		// an observe-mode hit of a high rule is still a high-risk alert.
		alert.Severity = maxSeverity(alert.Severity, finding.Severity)
	}
	alert.AggregationVersion = 1
	alert.PeakSeverity = alert.Severity
	return alert, true
}
