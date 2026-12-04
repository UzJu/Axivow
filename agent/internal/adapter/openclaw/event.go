package openclaw

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"
	dlpMetadataField        = "_axivow_dlp"
)

// recordBridgeEvents appends the scrubbed observation and, when self-protection
// fired, the policy decision. Raw payloads are scrubbed before storage;
// unparsable payloads are dropped.
func recordBridgeEvents(spoolPath string, event BridgeEvent, normalized adapter.RuntimeEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, decision runtime.Decision, instanceID string) {
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(false); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), raw)
	if !ok {
		scrubbedRaw = nil
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected,
			Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}

	observation := runtime.EventRecord{
		EventID:             normalized.ID,
		NativeEventName:     normalized.NativeEventName,
		AgentProduct:        productID,
		NativeSchemaVersion: event.Schema,
		AdapterVersion:      adapterVersion,
		Surface:             runtime.DetectSurfaceFor(productID),
		NativeSessionID:     normalized.NativeSessionID,
		SessionSource:       normalized.SessionSource,
		NativeAgentID:       normalized.NativeAgentID,
		NativeToolID:        normalized.NativeToolID,
		AgentInstanceID:     instanceID,
		OSUserID:            runtime.OSUserID(),
		Fields:              fields,
		Raw:                 scrubbedRaw,
		Coverage:            coverage,
		ObservedAt:          now,
	}
	_ = runtime.AppendEventRecord(spoolPath, observation)

	if decision.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, decision)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          decision.RuleID,
		"policy_version":   policy.Version,
		"control_point":    event.EventName,
		"reason":           decision.Reason,
		"execution_status": execStatus,
		"target_event_id":  observation.EventID,
		"detected":         categoriesOf(dlp),
	}
	decisionRecord := runtime.EventRecord{
		EventID:             newEventID(),
		NativeEventName:     policyDecisionEventName,
		AgentProduct:        productID,
		NativeSchemaVersion: event.Schema,
		AdapterVersion:      adapterVersion,
		Surface:             runtime.DetectSurfaceFor(productID),
		NativeSessionID:     normalized.NativeSessionID,
		SessionSource:       normalized.SessionSource,
		NativeAgentID:       normalized.NativeAgentID,
		NativeToolID:        normalized.NativeToolID,
		AgentInstanceID:     instanceID,
		OSUserID:            runtime.OSUserID(),
		Fields:              decisionFields,
		ObservedAt:          now,
	}
	_ = runtime.AppendEventRecord(spoolPath, decisionRecord)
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
