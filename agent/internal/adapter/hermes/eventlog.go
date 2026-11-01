// Hermes Hook 的 spool 记录：把已脱敏的观测事件、策略决定和覆盖缺口追加到本地
// 事件文件，供 Agent daemon 上报。契约见 docs/architecture/hermes-adapter-hooks.md
// §4.5 与 §5.5。
//
// 记录顺序固定为：DLP 脱敏 → 原始载荷脱敏 → 写 spool。写入的 Fields 与 Raw 都
// 必须是调用方已脱敏的内容；本文件不再接触原始 stdin。

package hermes

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"

	// eventNameUnknown 是核心未收到可解析事件名时的占位，不猜测事件类型。
	eventNameUnknown = "unknown"

	// dlpMetadataField 是唯一的 Axivow DLP 元数据通道；它只出现在记录中，
	// 绝不出现在 stdout。
	dlpMetadataField = "_axivow_dlp"

	// gapDetailMaxRunes 限制覆盖缺口 detail 的长度（字符数）。
	gapDetailMaxRunes = 200
)

// recordHookEvents 把一个已脱敏的观测事件和（命中规则时的）策略决定写入 spool。
// ev.Raw 已由调用方用 ScrubJSONWith 脱敏；coverage 是最终的字段覆盖声明；
// findings 来自共享 ruleexec 的内置规则评估，命中时随决定记录写入。
func recordHookEvents(spoolPath, instanceID string, e HookEvent, ev adapter.RuntimeEvent, d runtime.Decision, findings []rulepack.Finding, coverage []runtime.FieldCoverage, policyVersion string) error {
	if spoolPath == "" {
		return nil
	}
	if instanceID == "" {
		instanceID = HermesInstanceID("")
	}
	now := time.Now().UTC()
	fields := make(map[string]any, len(ev.Fields))
	for k, v := range ev.Fields {
		fields[k] = v
	}
	sessionSource := sessionSourceFor(e)
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: ev.NativeEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         string(ev.Surface),
		NativeSessionID: ev.NativeSessionID,
		SessionSource:   sessionSource,
		NativeAgentID:   ev.NativeAgentID,
		NativeToolID:    ev.NativeToolID,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          fields,
		Raw:             json.RawMessage(ev.Raw),
		Coverage:        coverage,
		ObservedAt:      now,
	}
	if err := runtime.AppendEventRecord(spoolPath, obs); err != nil {
		return err
	}
	// 成功记录观测事件后，把 hook 的父进程记为会话 PID：Hermes 会为每个 hook
	// 启动独立的 hook 进程，父进程才是需要按会话终止的 Hermes 进程。产品维度
	// 让 Kill Switch 只终止产品校验通过的 PID；hook 记录会在写入时沿 PPID 解析
	// 出真正的 Hermes 客户端。
	_ = runtime.RecordSessionPID(spoolPath, ev.NativeSessionID, productID, os.Getppid(), runtime.PIDKindHook)
	// 没有规则命中也可能有决定：过期策略在 failureMode=closed 时于同步控制点
	// 直接拒绝（RuleID 为空）。只跳过真正的“无意见”决定。
	if d.RuleID == "" && d.Action == runtime.ActionAllow && d.WouldAction == "" {
		return nil
	}
	action, execStatus := decisionLabels(d)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          d.RuleID,
		"policy_version":   policyVersion,
		"control_point":    ev.NativeEventName,
		"reason":           d.Reason,
		"execution_status": execStatus,
		"target_event_id":  obs.EventID,
		"detected":         detectedCategories(fields),
	}
	if rendered := ruleexec.FindingsField(findings); len(rendered) > 0 {
		decisionFields["findings"] = rendered
	}
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: policyDecisionEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         string(ev.Surface),
		NativeSessionID: ev.NativeSessionID,
		SessionSource:   sessionSource,
		NativeAgentID:   ev.NativeAgentID,
		NativeToolID:    ev.NativeToolID,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	return runtime.AppendEventRecord(spoolPath, dec)
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写固定原因与简短概述，
// 不写原始载荷；spoolPath 为空时不记录。写入失败不影响 Hook 的失败语义。
func recordCoverageGap(spoolPath, instanceID, reason, detail string, coverage []runtime.FieldCoverage) {
	if spoolPath == "" {
		return
	}
	if instanceID == "" {
		instanceID = HermesInstanceID("")
	}
	fields := map[string]any{
		"reason": reason,
		"detail": truncateRunes(detail, gapDetailMaxRunes),
	}
	if reason == gapReasonOversize {
		fields["_axivow_truncated"] = true
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          fields,
		Coverage:        coverage,
		ObservedAt:      time.Now().UTC(),
	})
}

// RecordHookGap 记录核心未能交给 adapter 的输入覆盖缺口（stdin 读取失败或超过
// 1 MiB 上限）。eventName 为空时记为 "unknown"；reason 必须是固定文案。记录
// 只含覆盖声明，绝不含载荷字节。
func RecordHookGap(spoolPath, instanceID, eventName, reason string) error {
	if spoolPath == "" {
		return nil
	}
	if instanceID == "" {
		instanceID = HermesInstanceID("")
	}
	if eventName == "" {
		eventName = eventNameUnknown
	}
	return runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: eventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Coverage: []runtime.FieldCoverage{{
			Path: nativePayloadField, State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	})
}

// decisionLabels 把决策映射为 spool 中的 action/execution_status。Hermes 不返回
// 「策略已生效」确认：已执行的决定只记录 emitted_deny/emitted_redact，
// 未执行的决定记录 would_block 或 detected + not_applied；绝不使用 enforced。
//
// action 只使用契约列出的 denied/redacted/would_block/detected：未执行的 redact
// 意图记为 detected，不引入 would_redact。
func decisionLabels(d runtime.Decision) (action, execStatus string) {
	switch d.Action {
	case runtime.ActionDeny:
		return "denied", "emitted_deny"
	case runtime.ActionRedact:
		return "redacted", "emitted_redact"
	}
	if d.WouldAction == runtime.ActionDeny {
		return "would_block", "not_applied"
	}
	if d.WouldAction == runtime.ActionRedact {
		return "would_redact", "not_applied"
	}
	return "detected", "not_applied"
}

// detectedCategories 从 _axivow_dlp 元数据读取命中分类，作为策略决定事件的
// 追溯信息；没有命中时返回空切片。
func detectedCategories(fields map[string]any) []string {
	metadata, ok := fields[dlpMetadataField].(map[string]any)
	if !ok {
		return []string{}
	}
	categories, _ := metadata["categories"].([]string)
	if categories == nil {
		return []string{}
	}
	return categories
}

// sessionSourceFor 返回与 normalize 一致的原生会话来源标记。合成会话 ID 的生成
// 已在 normalize 完成，这里只报告来源。
func sessionSourceFor(e HookEvent) string {
	_, source := sessionIdentity(e)
	return source
}

// truncateRunes 把 detail 截断到最多 limit 个字符，避免诊断文本过长。
func truncateRunes(s string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
