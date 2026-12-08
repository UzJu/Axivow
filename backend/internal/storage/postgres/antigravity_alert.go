package postgres

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/jackc/pgx/v5"
)

// Record reports of actual deny output. Decisions associated with an existing
// backend alert already travel through recordAlertExecution.
func recordAntigravityDenial(ctx context.Context, tx pgx.Tx, orgID, sessionID string, event runtime.Event) error {
	if event.NativeEventName != decisionEventName {
		return nil
	}
	var fields struct {
		Action       string `json:"action"`
		Status       string `json:"execution_status"`
		ControlPoint string `json:"control_point"`
		AlertID      string `json:"alert_id"`
		RuleID       string `json:"rule_id"`
		Reason       string `json:"reason"`
	}
	if json.Unmarshal(event.NormalizedJSON, &fields) != nil || fields.Action != "denied" ||
		fields.Status != "emitted_deny" || fields.AlertID != "" {
		return nil
	}
	var dedupPrefix, detectionName, defaultReason string
	switch event.AgentProduct {
	case "antigravity":
		if fields.ControlPoint != "PreToolUse" {
			return nil
		}
		dedupPrefix = "antigravity-hook-deny"
		detectionName = "Antigravity 工具调用被阻断"
		defaultReason = "Antigravity Hook 已返回拒绝决策"
	case "deepseek-harness":
		if fields.RuleID != "self-protection" {
			return nil
		}
		switch fields.ControlPoint {
		case "tools/pre-execute", "agent/pre-step":
		default:
			return nil
		}
		dedupPrefix = "deepseek-harness-hook-deny"
		detectionName = "DeepSeek Harness 工具调用被阻断"
		defaultReason = "DeepSeek Harness Hook 已返回拒绝决策"
	default:
		return nil
	}
	scope := sessionID
	if scope == "" {
		scope = event.InstallationID + ":" + event.AgentInstanceID
	}
	protection, category := "runtime."+event.AgentProduct+"-hook", "runtime_policy"
	if fields.RuleID == "self-protection" {
		protection, category = "self-protection", "self_protection"
	}
	reason := strings.TrimSpace(fields.Reason)
	if reason == "" {
		reason = defaultReason
	}
	args, err := alertArgs(orgID, runtime.Alert{
		DedupKey:         strings.Join([]string{dedupPrefix, event.EndpointID, scope, protection}, ":"),
		ProtectionID:     protection,
		DetectionName:    detectionName,
		Severity:         "medium",
		Category:         category,
		ControlPoint:     fields.ControlPoint,
		DecisionAction:   "denied",
		Reason:           reason,
		FirstSeen:        event.ObservedAt,
		LastSeen:         event.ObservedAt,
		EvidenceEventIDs: []string{event.EventID},
		Scope: runtime.AlertScope{
			EndpointID: event.EndpointID, RuntimeSessionID: sessionID, SessionID: event.NativeSessionID,
			AgentProduct: event.AgentProduct, AgentInstanceID: event.AgentInstanceID, OSUserID: event.OSUserID,
		},
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, alertUpsertSQL, args...)
	return err
}
