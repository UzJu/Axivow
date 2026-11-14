package helper

import (
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const sessionRiskDecisionReason = "session risk score exceeds threshold"

// noAlertReasonSyncJudgment 标记一次同步拒绝没有可回写的 AI 告警 ID。控制面可以
// 据此统计“拒绝有证据/无告警”的比例，而不是把空 alert_id 静默丢弃。
const noAlertReasonSyncJudgment = "sync_judgment_without_alert"

// recordSessionRiskDecision appends the missing policy-decision event for a
// helper-side session-risk deny. The adapter's deterministic output only covers
// always-on self-protection, so the helper records the actual execution result
// itself.
func recordSessionRiskDecision(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID, alertID string, targetEventID ...string) {
	if opts.SpoolPath == "" {
		return
	}
	envelope, _ := normalizePayload(payload)
	if envelope.CoverageGap != "" {
		recordEnvelopeCoverageGap(opts, string(product), instanceID, envelope)
		return
	}
	eventName := envelope.EventName
	targetID := hashPayload(payload)
	if len(targetEventID) > 0 && targetEventID[0] != "" {
		targetID = targetEventID[0]
	}
	now := time.Now().UTC()
	action, execStatus := runtime.DecisionLabelsFor(string(product), runtime.Decision{Action: runtime.ActionDeny})
	fields := map[string]any{
		"action":           action,
		"rule_id":          "",
		"alert_id":         alertID,
		"policy_version":   policy.Version,
		"control_point":    eventName,
		"reason":           sessionRiskDecisionReason,
		"execution_status": execStatus,
		"target_event_id":  targetID,
	}
	if alertID == "" {
		// 会话风险缓存可能没有关联告警；仍然记录实际执行结果，并标明原因。
		fields["no_alert_reason"] = noAlertReasonSyncJudgment
	}
	_ = runtime.AppendEventRecord(opts.SpoolPath, runtime.EventRecord{
		EventID:         hashPayload(append(append([]byte(nil), payload...), byte(now.UnixNano()))),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    string(product),
		Surface:         runtime.DetectSurfaceFor(string(product)),
		NativeSessionID: envelope.SessionID,
		SessionSource:   envelope.SessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          fields,
		ObservedAt:      now,
	})
}

// recordContextualDecision appends the policy-decision event for a synchronous
// contextual block. The AI alert already exists on the control plane; alert_id
// lets ingestion write the endpoint's actual execution result back to that
// alert instead of creating a second, rule-less alert.
//
// 没有 alert_id 时不再静默丢弃：仍然写出决策（alert_id 为空），附
// no_alert_reason 并记录覆盖缺口，便于后端统计“拒绝无告警证据”。
func recordContextualDecision(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID, alertID, judgmentID, effectiveAction, semanticsVersion string, shadow bool, reason string, targetEventID ...string) {
	if opts.SpoolPath == "" {
		return
	}
	envelope, _ := normalizePayload(payload)
	if envelope.CoverageGap != "" {
		recordEnvelopeCoverageGap(opts, string(product), instanceID, envelope)
		return
	}
	eventName := envelope.EventName
	targetID := hashPayload(payload)
	if len(targetEventID) > 0 && targetEventID[0] != "" {
		targetID = targetEventID[0]
	}
	action, execStatus := runtime.DecisionLabelsFor(string(product), runtime.Decision{Action: runtime.ActionDeny})
	now := time.Now().UTC()
	fields := map[string]any{
		"action":            action,
		"rule_id":           "",
		"alert_id":          alertID,
		"judgment_id":       judgmentID,
		"effective_action":  effectiveAction,
		"semantics_version": semanticsVersion,
		"shadow":            shadow,
		"policy_version":    policy.Version,
		"control_point":     eventName,
		"reason":            "contextual risk: " + reason,
		"execution_status":  execStatus,
		"target_event_id":   targetID,
	}
	if alertID == "" {
		fields["no_alert_reason"] = noAlertReasonSyncJudgment
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, noAlertReasonSyncJudgment,
			"同步研判拒绝未返回 alert_id，端点执行结果无法回写原 AI 告警")
	}
	_ = runtime.AppendEventRecord(opts.SpoolPath, runtime.EventRecord{
		EventID:         hashPayload(append(append([]byte(nil), payload...), []byte(now.Format(time.RFC3339Nano))...)),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    string(product),
		Surface:         runtime.DetectSurfaceFor(string(product)),
		NativeSessionID: envelope.SessionID,
		SessionSource:   envelope.SessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          fields,
		ObservedAt:      now,
	})
}
