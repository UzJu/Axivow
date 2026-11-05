package openclaw

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"
	dlpMetadataField        = "_axivow_dlp"
)

// recordBridgeEvents appends the scrubbed observation and, when a rule fired,
// the policy decision. Raw payloads are scrubbed before storage; unparsable
// payloads are dropped. findings/ruleCoverage come from the shared ruleexec
// evaluation and are recorded alongside the decision.
func recordBridgeEvents(spoolPath string, event BridgeEvent, normalized adapter.RuntimeEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, emitted, original runtime.Decision, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, instanceID string) {
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := ruleexec.AppendCoverage(append([]runtime.FieldCoverage{}, dlp.Coverage...), ruleCoverage)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), raw)
	if !ok {
		scrubbedRaw = nil
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected,
			Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}

	observation := runtime.EventRecord{
		EventID:         normalized.ID,
		NativeEventName: normalized.NativeEventName,
		AgentProduct:    productID,
		ProductVersion:  normalized.ProductVersion,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		NativeSessionID: normalized.NativeSessionID,
		SessionSource:   normalized.SessionSource,
		NativeAgentID:   normalized.NativeAgentID,
		NativeToolID:    normalized.NativeToolID,
		AgentInstanceID: instanceID,
		OSUserID:        runtime.OSUserID(),
		Fields:          fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, observation)

	if original.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, emitted)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          original.RuleID,
		"policy_version":   policy.Version,
		"control_point":    event.EventName,
		"reason":           emitted.Reason,
		"execution_status": execStatus,
		"target_event_id":  observation.EventID,
		"detected":         categoriesOf(dlp),
	}
	if rendered := ruleexec.FindingsField(findings); len(rendered) > 0 {
		decisionFields["findings"] = rendered
	}
	decision := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: policyDecisionEventName,
		AgentProduct:    productID,
		ProductVersion:  normalized.ProductVersion,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		NativeSessionID: normalized.NativeSessionID,
		SessionSource:   normalized.SessionSource,
		NativeAgentID:   normalized.NativeAgentID,
		NativeToolID:    normalized.NativeToolID,
		AgentInstanceID: instanceID,
		OSUserID:        runtime.OSUserID(),
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, decision)
}

// recordCoverageGap records why an envelope could not be observed. It never
// fabricates a policy decision.
func recordCoverageGap(spoolPath, eventName, reason, instanceID string) {
	if spoolPath == "" {
		return
	}
	rec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		AgentInstanceID: instanceID,
		Fields: map[string]any{
			"reason":       "bridge_payload_rejected",
			"native_event": eventName,
			"error":        reason,
		},
		Coverage: []runtime.FieldCoverage{{
			Path: "bridge_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	}
	_ = runtime.AppendEventRecord(spoolPath, rec)
}

func categoriesOf(dlp runtime.DLPResult) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(dlp.Detections))
	for _, detection := range dlp.Detections {
		if seen[detection.Category] {
			continue
		}
		seen[detection.Category] = true
		out = append(out, detection.Category)
	}
	return out
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
