package helper

import (
	"encoding/json"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const sessionRiskDecisionReason = "session risk score exceeds threshold"

// recordSessionRiskDecision appends the missing policy-decision event for a
// helper-side session-risk deny. The adapter's deterministic output only covers
// always-on self-protection, so the helper records the actual execution result
// itself.
func recordSessionRiskDecision(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID, alertID string) {
	if opts.SpoolPath == "" {
		return
	}
	var event map[string]any
	if json.Unmarshal(payload, &event) != nil {
		return
	}
	eventName, _ := event["hook_event_name"].(string)
	if eventName == "" {
		return
	}
	sessionID := sessionIDFor(product, event)
	targetID := hashPayload(payload)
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
	_ = runtime.AppendEventRecord(opts.SpoolPath, runtime.EventRecord{
		EventID:         hashPayload(append(append([]byte(nil), payload...), byte(now.UnixNano()))),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    string(product),
		Surface:         runtime.DetectSurfaceFor(string(product)),
		NativeSessionID: sessionID,
		SessionSource:   "payload.session_id",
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
func recordContextualDecision(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID, alertID, judgmentID, effectiveAction, semanticsVersion string, shadow bool, reason string) {
	if opts.SpoolPath == "" || alertID == "" {
		return
	}
	var event map[string]any
	if json.Unmarshal(payload, &event) != nil {
		return
	}
	eventName, _ := event["hook_event_name"].(string)
	if eventName == "" {
		return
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
		"target_event_id":   hashPayload(payload),
	}
	_ = runtime.AppendEventRecord(opts.SpoolPath, runtime.EventRecord{
		EventID:         hashPayload(append(append([]byte(nil), payload...), []byte(now.Format(time.RFC3339Nano))...)),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    string(product),
		Surface:         runtime.DetectSurfaceFor(string(product)),
		NativeSessionID: sessionIDFor(product, event),
		SessionSource:   "payload.session_id",
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          fields,
		ObservedAt:      now,
	})
}
