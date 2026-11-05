package deepseekharness

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// HandleHook evaluates one bridge envelope. Observation events always record to
// the spool; only agent/pre-step and tools/pre-execute can emit a denial.
// Malformed input becomes a coverage gap and is never treated as a safe
// observation.
func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.PolicySource, spoolPath, instanceID string) error {
	// The package-level entry keeps the conservative default: control points are
	// only treated as verified through explicit Adapter configuration.
	return handleHook(stdin, stdout, p, spoolPath, instanceID, true, false)
}

// HandleHook evaluates one envelope with the deployment's enabled switch. A
// disabled integration keeps discovery but returns an explicit allow, so the
// plugin does not fall into its fail_closed branch merely because the
// integration was switched off.
func (a *Adapter) HandleHook(stdin io.Reader, stdout io.Writer, p runtime.PolicySource, spoolPath, instanceID string) error {
	return handleHook(stdin, stdout, p, spoolPath, instanceID, a.Enabled(), a.RulesVerified())
}

func handleHook(stdin io.Reader, stdout io.Writer, p runtime.PolicySource, spoolPath, instanceID string, enabled, rulesVerified bool) error {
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
	// they must never reach Decide or fabricate a Session.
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

	normalized := normalize(event)
	bundle := p.AsPolicyBundle()
	dlp := runtime.ScrubFieldsWithFor(bundle.Sensitive.DetectorSet(), productID, normalized.Fields)
	// 规则只能看到同一次 DLP 的输出视图，避免原文另送规则或日志。
	normalized.Fields = dlp.Fields
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}

	decision, findings, ruleCoverage := evaluateWithReceipt(spoolPath, event, data, normalized, bundle, dlp, stateDir, rulesVerified)
	recordBridgeEvents(spoolPath, event, normalized, data, bundle, dlp, decision, decision, findings, ruleCoverage, effectiveInstance)
	return writeDecision(stdout, event.EventName, decision)
}

// evaluateWithReceipt 让同一 v2 信封在 helper 与 CLI 回退之间只执行一次规则。
// 首次评估写持久回执；重投复用首次决定与命中，不再读写规则状态，避免预算、
// usage 与污点被重复累计。
func evaluateWithReceipt(spoolPath string, event BridgeEvent, data []byte, normalized adapter.RuntimeEvent, p runtime.PolicyBundle, dlp runtime.DLPResult, stateDir string, rulesVerified bool) (runtime.Decision, []rulepack.Finding, []runtime.FieldCoverage) {
	dir := receiptDir(spoolPath)
	digest := receiptDigest(data)
	// 只有会读写会话状态或构成同步决策的事件需要回执。普通观察事件（tool/call、
	// tool/result 等）保持原样，避免每个事件写一次回执文件。
	receiptsUsable := event.BridgeV2() && event.EventID != "" && dir != "" && needsEvaluationReceipt(event.EventName)
	var coverage []runtime.FieldCoverage
	if receiptsUsable {
		unlock, err := acquireReceiptLock(dir, event.EventID)
		if err != nil {
			receiptsUsable = false
			coverage = append(coverage, runtime.FieldCoverage{
				Path: "evaluation_receipt", State: runtime.CoverageNotObserved,
				Reason: "回执锁不可用（" + err.Error() + "），重投可能重复执行规则",
			})
		} else {
			defer unlock()
			receipt, loadErr := loadReceipt(dir, event.EventID)
			switch {
			case loadErr != nil:
				coverage = append(coverage, runtime.FieldCoverage{
					Path: "evaluation_receipt", State: runtime.CoverageNotObserved,
					Reason: "回执无法读取，重放是否已处理未知",
				})
			case receipt != nil && receipt.Digest == digest:
				return receipt.Decision, receipt.Findings, append(coverage, receipt.Coverage...)
			case receipt != nil:
				// 同一事件 ID 配不同输入：拒绝复用，也不覆盖既有回执。
				receiptsUsable = false
				coverage = append(coverage, runtime.FieldCoverage{
					Path: "evaluation_receipt", State: runtime.CoverageNotCollected,
					Reason: "同 event_id 的输入摘要不一致，拒绝复用回执",
				})
			}
		}
	}

	rules := ruleexec.Evaluate(normalized, p, ruleexec.Options{
		Matches:   dlp.Matches,
		SessionID: normalized.NativeSessionID,
		StateDir:  stateDir,
		// 默认不声称控制点已验证；部署在目标 Harness 版本上完成实机验证后，
		// 可通过 integrations.deepseek_harness.trust_control_points 显式启用
		// 真实拒绝。fail_closed 与自保护不受该开关影响。
		RulesUnverified: !rulesVerified,
		Now:             time.Now(),
	})
	coverage = ruleexec.AppendCoverage(coverage, rules.Coverage)
	if receiptsUsable {
		receipt := evaluationReceipt{
			SchemaVersion: receiptSchemaVersion,
			EventID:       event.EventID,
			Digest:        digest,
			PolicyVersion: p.Version,
			Decision:      rules.Decision,
			Findings:      rules.Findings,
			Coverage:      rules.Coverage,
			CreatedAt:     time.Now().UTC(),
		}
		if err := storeReceipt(dir, receipt); err != nil {
			coverage = append(coverage, runtime.FieldCoverage{
				Path: "evaluation_receipt", State: runtime.CoverageNotCollected,
				Reason: "回执写入失败，重投可能重复执行规则",
			})
		}
	}
	return rules.Decision, rules.Findings, coverage
}

// needsEvaluationReceipt reports whether an event can change session state or
// emit a synchronous decision. Pure observations do not need a receipt.
func needsEvaluationReceipt(eventName string) bool {
	switch eventName {
	case "agent/pre-step", "tools/pre-execute",
		"assistant/message", "session/created", "user/message":
		return true
	default:
		return false
	}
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

// hookResponse is the bundle-facing decision. rule_id/would_action let the
// plugin correlate the final tool outcome with the rule that matched without
// duplicating the tool-call observation.
type hookResponse struct {
	Action      string `json:"action"`
	Reason      string `json:"reason,omitempty"`
	RuleID      string `json:"rule_id,omitempty"`
	WouldAction string `json:"would_action,omitempty"`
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
// control points. Non-gate events produce no output.
// Arguments are already parsed, frozen and logged before the tool gate, so the
// product offers no argument rewriting: a redact intent is reported as
// would_redact by runtime.Decide and is never presented as applied.
func writeDecision(w io.Writer, eventName string, d runtime.Decision) error {
	switch eventName {
	case "tools/pre-execute", "agent/pre-step":
	default:
		return nil
	}
	response := hookResponse{
		Action:      "allow",
		RuleID:      d.RuleID,
		WouldAction: string(d.WouldAction),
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
