package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// selfProtectionRuleID is the always-on interlock rule the endpoint attaches
// to a denied tampering attempt. The Backend does not execute the rule; it
// only projects the endpoint's denial into a runtime alert.
const selfProtectionRuleID = "self-protection"

// selfProtectionDetectionName is the bounded display name stored on every
// self-protection alert. The console composes the final title from this name
// plus the derived source label.
const selfProtectionDetectionName = "修改或移除 Axivow"

// selfProtectionDecision is the bounded projection of the adapter's
// AxivowPolicyDecision envelope that can raise a self-protection alert.
type selfProtectionDecision struct {
	Action          string `json:"action"`
	RuleID          string `json:"rule_id"`
	PolicyVersion   string `json:"policy_version"`
	ControlPoint    string `json:"control_point"`
	Reason          string `json:"reason"`
	ExecutionStatus string `json:"execution_status"`
	TargetEventID   string `json:"target_event_id"`
}

// selfProtectionAlert maps an always-on self-protection denial onto a runtime
// alert. Only denied and would_block decisions qualify; every other policy
// decision stays an audit-only row. The alert aggregates per endpoint session
// so repeated attempts update one active alert instead of flooding the list.
func selfProtectionAlert(orgID string, e runtime.Event, runtimeSessionID string) (runtime.Alert, bool) {
	if e.NativeEventName != decisionEventName || len(e.NormalizedJSON) == 0 {
		return runtime.Alert{}, false
	}
	var d selfProtectionDecision
	if err := json.Unmarshal(e.NormalizedJSON, &d); err != nil {
		return runtime.Alert{}, false
	}
	if strings.TrimSpace(d.RuleID) != selfProtectionRuleID {
		return runtime.Alert{}, false
	}
	var severity string
	switch d.Action {
	case "denied":
		severity = "high"
	case "would_block":
		severity = "medium"
	default:
		return runtime.Alert{}, false
	}

	seen := clampObservedAt(e.ObservedAt, time.Now())
	reason := strings.TrimSpace(d.Reason)
	if reason == "" {
		reason = "端点自保护拒绝了修改或移除 Axivow 的操作"
	}
	if runes := []rune(reason); len(runes) > 1000 {
		reason = string(runes[:1000])
	}

	sessionKey := strings.TrimSpace(runtimeSessionID)
	if sessionKey == "" {
		if native := strings.TrimSpace(e.NativeSessionID); native != "" {
			sessionKey = "native:" + native
		} else {
			sessionKey = "no-session"
		}
	}
	evidence := make([]string, 0, 2)
	if target := strings.TrimSpace(d.TargetEventID); target != "" {
		evidence = append(evidence, target)
	}
	if e.EventID != "" {
		evidence = append(evidence, e.EventID)
	}

	return runtime.Alert{
		OrganizationID:      orgID,
		DedupKey:            "self-protection|v1|" + e.EndpointID + "|" + sessionKey,
		ProtectionID:        runtime.SelfProtectionProtectionID,
		DetectionName:       selfProtectionDetectionName,
		AggregationVersion:  1,
		DetectionKey:        "self-protection|v1|" + selfProtectionRuleID,
		Severity:            severity,
		Category:            "policy_bypass",
		ControlPoint:        strings.TrimSpace(d.ControlPoint),
		DecisionAction:      d.Action,
		Reason:              reason,
		Status:              runtime.AlertOpen,
		Count:               1,
		FirstSeen:           seen,
		LastSeen:            seen,
		EvidenceEventIDs:    evidence,
		EffectStatus:        strings.TrimSpace(d.ExecutionStatus),
		PolicyVersion:       strings.TrimSpace(d.PolicyVersion),
		FirstDetectionName:  selfProtectionDetectionName,
		LatestDetectionName: selfProtectionDetectionName,
		PeakSeverity:        severity,
		Scope: runtime.AlertScope{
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
	}, true
}

// recordSelfProtectionAlert upserts the aggregated alert and appends the
// immutable detection instance for this attempt. It runs in the ingest
// transaction so an accepted event never produces a half-written alert.
func (s *Store) recordSelfProtectionAlert(ctx context.Context, tx pgx.Tx, orgID, runtimeSessionID string, e runtime.Event) error {
	alert, ok := selfProtectionAlert(orgID, e, runtimeSessionID)
	if !ok {
		return nil
	}
	args, err := alertArgs(orgID, alert)
	if err != nil {
		return err
	}
	var alertID string
	if err := tx.QueryRow(ctx, alertUpsertSQL, args...).Scan(&alertID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO runtime_alert_detections
  (organization_id, alert_id, detection_name, category, severity, shadow, reason, created_at)
VALUES ($1, $2, $3, $4, $5, false, $6, $7)`,
		orgID, alertID, alert.DetectionName, alert.Category, alert.Severity,
		alert.Reason, alert.LastSeen)
	return err
}
