package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const sessionRiskDecisionReason = "session risk score exceeds threshold"

// recordSessionRiskDecision appends the missing policy-decision event for a
// helper-side session-risk deny. Adapters write their own rule decision before
// the helper sees the output; without this correction the endpoint actually
// blocks while the control plane still records the earlier would_block.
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
	ruleID, targetID := latestDecisionContext(opts.SpoolPath, string(product), sessionID, eventName)
	if targetID == "" {
		targetID = hashPayload(payload)
	}
	now := time.Now().UTC()
	action, execStatus := runtime.DecisionLabelsFor(string(product), runtime.Decision{Action: runtime.ActionDeny})
	fields := map[string]any{
		"action":           action,
		"rule_id":          ruleID,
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

// latestDecisionContext finds the rule and target event from the rule decision
// just written by the adapter. It reads only a bounded tail and never returns
// payload content.
func latestDecisionContext(spoolPath, product, sessionID, eventName string) (ruleID, targetID string) {
	if spoolPath == "" {
		return "", ""
	}
	f, err := os.Open(spoolPath)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", ""
	}
	const tail = 256 << 10
	start := info.Size() - tail
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, 0); err != nil {
		return "", ""
	}
	data := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(data, start); err != nil {
		return "", ""
	}
	if start > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			data = nil
		}
	}
	lines := bytes.Split(data, []byte("\n"))
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var rec runtime.EventRecord
		if json.Unmarshal(line, &rec) != nil || rec.AgentProduct != product || rec.NativeSessionID != sessionID {
			continue
		}
		if rec.NativeEventName == "AxivowPolicyDecision" {
			if control, _ := rec.Fields["control_point"].(string); control == eventName {
				if value, _ := rec.Fields["rule_id"].(string); value != "" {
					ruleID = value
				}
				if value, _ := rec.Fields["target_event_id"].(string); value != "" {
					targetID = value
				}
			}
		}
		if rec.NativeEventName == eventName && targetID == "" {
			targetID = rec.EventID
		}
	}
	return ruleID, targetID
}
