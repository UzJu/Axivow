// Kilo Code Hook 的事件落地：把已脱敏的观测事件、策略决定和覆盖缺口追加到
// 本地事件文件。契约见 docs/architecture/kilocode-adapter-hooks.md §4、§6、§7。
//
// 记录顺序固定为 normalize → DLP → 写 spool。Kilo 信封原始载荷永不写入 spool：
// EventRecord.Raw 恒为 nil，字段只含 normalize 白名单与 Axivow 自有元数据。

package kilocode

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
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
// AxivowPolicyDecision。传入字段必须是 DLP 脱敏后的结果。findings 是内置规则
// 的命中（已按同步点重算），ruleCoverage 是规则评估新增的覆盖缺口。返回观测
// 事件 ID，供覆盖缺口与后续记录关联。
func recordHookEvent(spoolPath string, e HookEvent, sessionID string, policy runtime.PolicyBundle, dlp runtime.DLPResult, decision runtime.Decision, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, instanceID string) string {
	if strings.TrimSpace(spoolPath) == "" {
		return ""
	}
	if instanceID == "" {
		instanceID = InstanceID("")
	}
	sessionSource := sessionSourceFor(e)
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
	coverage = ruleexec.AppendCoverage(coverage, ruleCoverage)

	observed := runtime.EventRecord{
		EventID:             newEventID(),
		NativeEventName:     e.Event,
		AgentProduct:        productID,
		ProductVersion:      e.PluginVersion,
		AdapterVersion:      adapterVersion,
		Surface:             surfaceOf(e.Surface),
		NativeSessionID:     sessionID,
		SessionSource:       sessionSource,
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
		return observed.EventID
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, decision)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          decision.RuleID,
		"policy_version":   policy.Version,
		"control_point":    e.Event,
		"reason":           decision.Reason,
		"execution_status": execStatus,
		"target_event_id":  observed.EventID,
		"detected":         categoriesOf(dlp),
	}
	if field := ruleexec.FindingsField(findings); len(field) > 0 {
		decisionFields["findings"] = field
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:             newEventID(),
		NativeEventName:     policyDecisionEventName,
		AgentProduct:        productID,
		ProductVersion:      e.PluginVersion,
		AdapterVersion:      adapterVersion,
		Surface:             surfaceOf(e.Surface),
		NativeSessionID:     sessionID,
		SessionSource:       sessionSource,
		NativeToolID:        e.CallID,
		NativeSchemaVersion: e.Schema,
		OSUserID:            runtime.OSUserID(),
		AgentInstanceID:     instanceID,
		Fields:              decisionFields,
		ObservedAt:          now,
	})
	return observed.EventID
}

// coverageGapContext 携带可用于关联观测/决策记录的上下文；解析失败时这些字段
// 可能为空，只有确实可用的值才写入。
type coverageGapContext struct {
	SessionID         string
	SessionSource     string
	ToolName          string
	TargetEventID     string
	AfterShapeSkipped int
}

// sessionSourceFor 根据信封是否提供原生 session_id 标记 EventRecord 的 session
// 来源；synthetic 由 normalize 使用 instanceID 派生。
func sessionSourceFor(e HookEvent) string {
	if strings.TrimSpace(e.SessionID) != "" {
		return "native"
	}
	return "synthetic"
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写固定概述与可用的关联
// ID，绝不携带原始载荷；写入失败不影响 Hook 的 fail-open 语义。
func recordCoverageGap(spoolPath, reason, detail, instanceID string, context coverageGapContext) {
	if strings.TrimSpace(spoolPath) == "" {
		return
	}
	if instanceID == "" {
		instanceID = InstanceID("")
	}
	fields := map[string]any{
		"reason": reason,
		"detail": detail,
	}
	if context.SessionID != "" {
		fields["native_session_id"] = context.SessionID
	}
	if context.ToolName != "" {
		fields["tool_name"] = context.ToolName
	}
	if context.TargetEventID != "" {
		fields["target_event_id"] = context.TargetEventID
	}
	if reason == gapReasonAfterShapeSkipped {
		fields["after_shape_skipped"] = context.AfterShapeSkipped
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         defaultSurface,
		NativeSessionID: context.SessionID,
		SessionSource:   context.SessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          fields,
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
