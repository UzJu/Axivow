// Kilo Code Hook 的事件落地与决策输出：把已脱敏的观测事件、策略决定和覆盖缺口
// 追加到本地事件文件，并把 axivow.kilocode.decision/v1 写给薄插件。契约见
// docs/architecture/kilocode-adapter-hooks.md §4、§6、§7。
//
// 记录顺序固定为 normalize → DLP → 写 spool。Kilo 信封原始载荷永不写入 spool：
// EventRecord.Raw 恒为 nil，字段只含 normalize 白名单与 Axivow 自有元数据。

package kilocode

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"

	// Axivow 自有元数据以 _axivow_ 前缀命名，不进入契约字段集，也不冒充原生字段。
	dlpMetadataField     = "_axivow_dlp"
	truncatedField       = "_axivow_truncated"
	promptTruncatedField = "_axivow_prompt_truncated"

	promptField       = "prompt"
	toolResponseField = "tool_response"

	coverageTruncated = runtime.CoverageState("truncated")

	gapReasonOversize          = "oversize_hook_input"
	gapReasonUnparseable       = "unparseable_hook_input"
	gapReasonRedactFailed      = "redact_serialize_failed"
	gapReasonAfterShapeSkipped = "after_shape_skipped"
)

const (
	gapDetailOversize          = "输入超过 1 MiB 上限，已拒绝解析且不保留原始载荷"
	gapDetailUnparseable       = "信封不是有效 JSON 或 schema 不匹配，已丢弃原始载荷"
	gapDetailRedactFailed      = "改写载荷无法序列化，已放行并记录覆盖缺口"
	gapDetailAfterShapeSkipped = "tool.execute.after 输出形状不支持原地改写（after_shape_skipped）"
)

// recordHookEvent 写入一条已脱敏观测事件；命中策略规则时再写一条
// AxivowPolicyDecision。传入字段必须是 DLP 脱敏后的结果。
func recordHookEvent(spoolPath string, e HookEvent, policy runtime.Policy, dlp runtime.DLPResult, decision runtime.Decision, instanceID string) {
	if strings.TrimSpace(spoolPath) == "" {
		return
	}
	if instanceID == "" {
		instanceID = InstanceID("")
	}
	now := observedAt(e)
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(decision.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	coverage = appendTruncationCoverage(coverage, fields)

	observed := runtime.EventRecord{
		EventID:             newEventID(),
		NativeEventName:     e.Event,
		AgentProduct:        productID,
		ProductVersion:      e.PluginVersion,
		AdapterVersion:      adapterVersion,
		Surface:             surfaceOf(e.Surface),
		NativeSessionID:     e.SessionID,
		SessionSource:       sessionSource(e.SessionID),
		NativeToolID:        e.CallID,
		NativeSchemaVersion: e.Schema,
		OSUserID:            runtime.OSUserID(),
		AgentInstanceID:     instanceID,
		Fields:              fields,
		// Kilo 信封原始载荷不落盘：即使 DLP 漏检也不能从 Raw 泄漏内容。
		Raw:        nil,
		Coverage:   coverage,
		ObservedAt: now,
	}
	_ = runtime.AppendEventRecord(spoolPath, observed)

	if decision.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, decision)
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:             newEventID(),
		NativeEventName:     policyDecisionEventName,
		AgentProduct:        productID,
		ProductVersion:      e.PluginVersion,
		AdapterVersion:      adapterVersion,
		Surface:             surfaceOf(e.Surface),
		NativeSessionID:     e.SessionID,
		SessionSource:       sessionSource(e.SessionID),
		NativeToolID:        e.CallID,
		NativeSchemaVersion: e.Schema,
		OSUserID:            runtime.OSUserID(),
		AgentInstanceID:     instanceID,
		Fields: map[string]any{
			"action":           action,
			"rule_id":          decision.RuleID,
			"policy_version":   policy.Version,
			"control_point":    e.Event,
			"reason":           decision.Reason,
			"execution_status": execStatus,
			"target_event_id":  observed.EventID,
			"detected":         categoriesOf(dlp),
		},
		ObservedAt: now,
	})
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写固定概述，绝不携带
// 原始载荷；写入失败不影响 Hook 的 fail-open 语义。
func recordCoverageGap(spoolPath, reason, detail, instanceID string) {
	if strings.TrimSpace(spoolPath) == "" {
		return
	}
	if instanceID == "" {
		instanceID = InstanceID("")
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         defaultSurface,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields: map[string]any{
			"reason": reason,
			"detail": detail,
		},
		Coverage: []runtime.FieldCoverage{{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	})
}

// appendTruncationCoverage 把 normalize 阶段的截断显式写入覆盖声明，避免把前缀
// 当成完整字段上报。
func appendTruncationCoverage(coverage []runtime.FieldCoverage, fields map[string]any) []runtime.FieldCoverage {
	if fields[truncatedField] == true {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: toolResponseField, State: coverageTruncated, Reason: "字段超过 32 KiB，已截断为前缀",
		})
	}
	if fields[promptTruncatedField] == true {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: promptField, State: coverageTruncated, Reason: "prompt 超过 32 KiB，已截断为前缀",
		})
	}
	return coverage
}

// gapDetailFor 为内部原因码选择固定说明，不拼接任何事件内容。
func gapDetailFor(reason string) string {
	switch reason {
	case gapReasonRedactFailed:
		return gapDetailRedactFailed
	case gapReasonAfterShapeSkipped:
		return gapDetailAfterShapeSkipped
	case gapReasonOversize:
		return gapDetailOversize
	case gapReasonUnparseable:
		return gapDetailUnparseable
	default:
		return "覆盖缺口"
	}
}

func sessionSource(sessionID string) string {
	if strings.TrimSpace(sessionID) == "" {
		return ""
	}
	return "native"
}

func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, detection := range dlp.Detections {
		out = append(out, detection.Category)
	}
	return out
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Decision 是 axivow.kilocode.decision/v1。reason/rule_id 必须始终存在（可为空），
// args/output 不适用时为 null。
type Decision struct {
	Schema   string         `json:"schema"`
	Decision string         `json:"decision"`
	Reason   string         `json:"reason"`
	RuleID   string         `json:"rule_id"`
	Args     map[string]any `json:"args"`
	Output   map[string]any `json:"output"`
}

func allowDecision() Decision {
	return Decision{Schema: decisionSchema, Decision: "allow"}
}

// writeDecision 把决策 JSON 写给薄插件；只有决策型 hook 才会调用。
func writeDecision(w io.Writer, d Decision) error {
	if w == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(d)
}

// prepareDecision 计算出实际写给插件的决策和 spool 应记录的决策。返回的
// emitted 必须与真实输出一致：改写无法应用时降级为 would_redact，不伪报已脱敏。
// 第二个返回值 nil 表示该事件只观察、不消费决策。
func prepareDecision(e HookEvent, decision runtime.Decision, dlp runtime.DLPResult) (runtime.Decision, *Decision, string) {
	switch e.Event {
	case eventToolBefore:
		switch decision.Action {
		case runtime.ActionDeny:
			out := Decision{
				Schema: decisionSchema, Decision: "deny",
				Reason: decision.Reason, RuleID: decision.RuleID,
			}
			return decision, &out, ""
		case runtime.ActionRedact:
			if args, ok := redactedObject(dlp.Fields["tool_input"], decision.Replacement); ok {
				out := Decision{
					Schema: decisionSchema, Decision: "redact",
					Reason: decision.Reason, RuleID: decision.RuleID, Args: args,
				}
				return decision, &out, ""
			}
			out := allowDecision()
			return downgradeToWouldRedact(decision), &out, gapReasonRedactFailed
		}
		out := allowDecision()
		return decision, &out, ""

	case eventToolAfter:
		// tool.execute.after 不能 deny；Decide 在非同步事件上也只返回 would_block。
		if decision.Action == runtime.ActionDeny {
			out := allowDecision()
			return downgradeToWouldBlock(decision), &out, ""
		}
		if decision.Action == runtime.ActionRedact {
			if output, ok := redactedOutput(dlp.Fields["tool_response"], decision.Replacement); ok {
				out := Decision{
					Schema: decisionSchema, Decision: "redact",
					Reason: decision.Reason, RuleID: decision.RuleID, Output: output,
				}
				return decision, &out, ""
			}
			// MCP 原始 {content,...} 等形状不盲写，只观察并计数。
			out := allowDecision()
			return downgradeToWouldRedact(decision), &out, gapReasonAfterShapeSkipped
		}
		out := allowDecision()
		return decision, &out, ""
	}
	return decision, nil, ""
}

func downgradeToWouldRedact(decision runtime.Decision) runtime.Decision {
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionRedact,
		RuleID:      decision.RuleID,
		Reason:      "该 payload 形状不支持改写，仅记录 would_redact，未执行脱敏",
	}
}

func downgradeToWouldBlock(decision runtime.Decision) runtime.Decision {
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionDeny,
		RuleID:      decision.RuleID,
		Reason:      "该事件不支持同步阻断，仅记录 would_block",
	}
}

// redactedObject 返回完整替换后的对象；插件必须原地清空并重新赋值字段。
func redactedObject(value any, replacement string) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	if replacement != "" {
		replaced := runtime.ReplaceRedactionPlaceholders(object, replacement)
		object, ok = replaced.(map[string]any)
		if !ok {
			return nil, false
		}
	}
	return cloneObject(object)
}

// redactedOutput 只在 output 含 title/output/metadata 时构造完整替换对象；
// MCP 原始形状返回 false，由调用方跳过并计数。
func redactedOutput(value any, replacement string) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	picked := map[string]any{}
	for _, key := range []string{"title", "output", "metadata"} {
		if field, exists := object[key]; exists {
			picked[key] = field
		}
	}
	if len(picked) == 0 {
		return nil, false
	}
	return redactedObject(picked, replacement)
}

func cloneObject(object map[string]any) (map[string]any, bool) {
	data, err := json.Marshal(object)
	if err != nil {
		return nil, false
	}
	var cloned map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&cloned); err != nil {
		return nil, false
	}
	return cloned, true
}
