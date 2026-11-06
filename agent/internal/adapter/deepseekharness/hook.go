package deepseekharness

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// HandleHook evaluates one bridge envelope. Observation events always record to
// the spool; only agent/pre-step and tools/pre-execute can emit a denial.
// Malformed input becomes a coverage gap and is never treated as a safe
// observation.
//
// source is the product-neutral policy snapshot the helper and the CLI fallback
// both pass. Accepting runtime.PolicySource keeps DeepSeek on the same seam as
// every other adapter; legacy runtime.Policy snapshots still work through
// Policy.AsPolicyBundle.
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, instanceID string) error {
	return handleHook(stdin, stdout, source, spoolPath, instanceID, true, synchronousDecision)
}

// HandleHook evaluates one envelope with the deployment's enabled switch. A
// disabled integration keeps discovery but returns an explicit allow, so the
// plugin does not fall into its fail_closed branch merely because the
// integration was switched off.
func (a *Adapter) HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, instanceID string) error {
	return handleHook(stdin, stdout, source, spoolPath, instanceID, a.Enabled(), synchronousDecision)
}

// hookEvaluator is the synchronous decision seam. Tests inject a deny-capable
// evaluator so the deny output is exercised end to end without inventing a
// DeepSeek self-protection mapping (there is none yet; an unknown product must
// not be guessed at).
type hookEvaluator func(adapter.RuntimeEvent) (runtime.Decision, bool)

// synchronousDecision is the production evaluator: always-on self-protection,
// independent of the downloaded policy mode. Contextual AI judgment is applied
// by the per-user helper after this handler returns.
func synchronousDecision(e adapter.RuntimeEvent) (runtime.Decision, bool) {
	return runtime.SynchronousDecision(e, false)
}

func handleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, instanceID string, enabled bool, decide hookEvaluator) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookBytes {
		recordCoverageGap(spoolPath, "", "载荷超过 1 MiB，已丢弃", instanceID, "", "")
		return nil
	}
	event, err := parseBridgeEvent(data)
	if err != nil {
		recordCoverageGap(spoolPath, "", err.Error(), instanceID, "", "")
		return nil
	}
	effectiveInstance := eventInstanceID(event, instanceID)
	if event.EventName == coverageGapEventName {
		recordPluginCoverageGap(spoolPath, event, effectiveInstance)
		return nil
	}
	// Runtime inventory observations are internal facts, not policy events:
	// they must never reach the decision path or fabricate a Session.
	if event.EventName == inventoryObservationEventName {
		observation, parseErr := parseInventoryObservation(event)
		if parseErr != nil {
			recordCoverageGap(spoolPath, event.EventName, parseErr.Error(), effectiveInstance, event.EventID, event.NativeSchemaVersion())
			return nil
		}
		recordInventoryObservation(spoolPath, effectiveInstance, event, observation)
		return nil
	}
	if !enabled {
		recordGapForEvent(spoolPath, event.EventName, "integrations.deepseek_harness.enabled=false", effectiveInstance, event)
		return writeDisabledDecision(stdout, event.EventName)
	}

	policy := source.AsPolicyBundle()
	normalized := normalize(event)
	// DLP detectors live in the sensitive section; a legacy single-section
	// snapshot is wrapped into the same shape by AsPolicyBundle.
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	// Local detection rules are removed. Only always-on self-protection can
	// produce a deterministic decision; contextual judgment is applied by the
	// per-user helper when the product is wired to it.
	decision, _ := decide(normalized)

	recordBridgeEvents(spoolPath, event, normalized, data, policy.Sensitive, dlp, decision, effectiveInstance)
	return writeDecision(stdout, event.EventName, decision)
}

// eventInstanceID prefers the profile/home reported by the running bundle. The
// deployment configuration can change while a Harness process keeps running;
// events must stay attributed to the installation that produced them.
func eventInstanceID(event BridgeEvent, fallback string) string {
	ctx := decodeObject(event.Ctx)
	home := firstString(ctx["harness_home"])
	profile := firstString(event.Profile, ctx["profile"])
	if home == "" || profile == "" {
		return fallback
	}
	return instanceID(home, profile)
}

// recordPluginCoverageGap records the plugin's own delivery gap. The reason is
// a fixed token chosen by the plugin; any payload text is discarded. v2 keeps
// the envelope identity so helper and CLI deliveries collapse to one record.
func recordPluginCoverageGap(spoolPath string, event BridgeEvent, instanceID string) {
	ev := decodeObject(event.Event)
	reason := firstString(ev["reason"])
	if len(reason) > 160 {
		reason = reason[:160]
	}
	if reason == "" {
		reason = "plugin_reported_gap"
	}
	recordGapForEvent(spoolPath, "plugin", reason, instanceID, event)
}

// recordGapForEvent carries the envelope identity/version for v2 sources; v1
// gaps have no stable id and stay random with a v1 marker.
func recordGapForEvent(spoolPath, eventName, reason, instanceID string, event BridgeEvent) {
	eventID := ""
	if event.BridgeV2() {
		eventID = event.EventID
	}
	recordCoverageGap(spoolPath, eventName, reason, instanceID, eventID, event.NativeSchemaVersion())
}

// hookResponse is the bundle-facing decision. rule_id lets the plugin correlate
// the final tool outcome with the deterministic self-protection decision.
type hookResponse struct {
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
	RuleID string `json:"rule_id,omitempty"`
}

// writeDisabledDecision answers the two synchronous control points with an
// explicit allow when the deployment disabled the integration. Without it the
// plugin cannot distinguish "disabled" from "no answer" and a configured
// fail_closed would keep denying.
func writeDisabledDecision(w io.Writer, eventName string) error {
	switch eventName {
	case "tools/pre-execute", "agent/pre-step":
	default:
		return nil
	}
	return json.NewEncoder(w).Encode(hookResponse{Action: "allow", Reason: "integrations.deepseek_harness.enabled=false"})
}

// writeDecision emits the bundle's typed decision for the two synchronous
// control points. Non-gate events produce no output. Arguments are already
// parsed, frozen and logged before the tool gate, so the product offers no
// argument rewriting.
func writeDecision(w io.Writer, eventName string, d runtime.Decision) error {
	switch eventName {
	case "tools/pre-execute", "agent/pre-step":
	default:
		return nil
	}
	response := hookResponse{
		Action: "allow",
		RuleID: d.RuleID,
	}
	if d.Action == runtime.ActionDeny {
		response.Action = "deny"
		response.Reason = strings.TrimSpace(d.Reason)
		if response.Reason == "" {
			response.Reason = "被 Axivow 策略拒绝"
		}
	}
	return json.NewEncoder(w).Encode(response)
}
