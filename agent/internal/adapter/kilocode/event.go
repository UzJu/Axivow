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
