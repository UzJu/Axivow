// WorkBuddy Hook 的 spool 记录：把已脱敏的观测事件、策略决定和覆盖缺口追加到
// 本地事件文件，供 Agent daemon 上报。契约见 docs/architecture/workbuddy-adapter-hooks.md。
//
// 记录顺序固定为：DLP 脱敏 → 超限截断 → 写 spool。截断只发生在脱敏之后，避免
// 未检查内容被截断保留；原始载荷在解析成功后另行脱敏，无法解析时直接丢弃。
//
// 与 Codex 的差异：WorkBuddy 不存在 turn_id，轮次关联使用 generation_id；缺失时
// 记录 _axivow_generation_missing，不伪造轮次。

package workbuddy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// 事件名与字段标记。Axivow 自有元数据字段以 _axivow_ 前缀命名，不进入契约
// 字段集（KnownFieldNames），也不冒充原生字段。
const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"

	dlpMetadataField  = "_axivow_dlp"
	generationIDField = "generation_id"
	// generationIDMissingField 标记事件缺少 generation_id，后端按事件序配对。
	generationIDMissingField = "_axivow_generation_missing"
	// truncatedField 标记 tool_response 已被截断为前缀。
	truncatedField = "_axivow_truncated"

	toolResponseField    = "tool_response"
	coverageTruncated    = runtime.CoverageState("truncated")
	maxToolResponseBytes = 64 << 10
	// gapDetailMaxRunes 限制 coverage gap 的 detail 长度（字符数）。
	gapDetailMaxRunes = 200
)

// recordHookEvents 把一个观测事件和（命中规则时的）策略决定写入 spool。
// 传入字段必须是 DLP 脱敏后的结果；原始载荷只以脱敏形式记录。redacted 是
// 调用方生成的 updatedInput，用于确认 redact 是否真的能输出改写。findings/
// ruleCoverage 来自共享 ruleexec，命中写入决定记录，覆盖缺口并入事件。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, d runtime.Decision, redacted json.RawMessage, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, agentInstanceID string) {
	if agentInstanceID == "" {
		agentInstanceID = InstanceID("")
	}
	emitted := emittedDecision(e, d, redacted)
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+3)
	for k, v := range dlp.Fields {
		fields[k] = v
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	if _, ok := fields[generationIDField]; !ok {
		fields[generationIDMissingField] = true
	}
	coverage := ruleexec.AppendCoverage(append([]runtime.FieldCoverage{}, dlp.Coverage...), ruleCoverage)
	coverage = truncateToolResponse(fields, coverage)
	sessionID, sessionSource := sessionIdentity(e)
	// 记录产生事件的进程，供按会话的 Kill Switch 校验 PID。
	_ = runtime.RecordSessionPID(spoolPath, sessionID, "workbuddy", os.Getpid(), runtime.PIDKindHook)

	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), raw)
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		NativeAgentID:   e.AgentID,
		NativeToolID:    nativeToolID(e),
		AgentProduct:    string(ProductID),
		AdapterVersion:  AdapterVersion,
		Surface:         runtime.DetectSurfaceFor(string(ProductID)),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, obs)
	if d.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(string(ProductID), emitted)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          d.RuleID,
		"policy_version":   policy.Version,
		"control_point":    e.HookEventName,
		"reason":           emitted.Reason,
		"execution_status": execStatus,
		"target_event_id":  obs.EventID,
		"detected":         categoriesOf(dlp),
	}
	if rendered := ruleexec.FindingsField(findings); len(rendered) > 0 {
		decisionFields["findings"] = rendered
	}
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: policyDecisionEventName,
		NativeAgentID:   e.AgentID,
		NativeToolID:    nativeToolID(e),
		AgentProduct:    string(ProductID),
		AdapterVersion:  AdapterVersion,
		Surface:         runtime.DetectSurfaceFor(string(ProductID)),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写错误概述，不写原始
// 载荷；spoolPath 为空时不记录。写入失败不影响 Hook 的 fail-open 语义。
func recordCoverageGap(spoolPath, reason string, cause error, agentInstanceID string) {
	if spoolPath == "" {
		return
	}
	if agentInstanceID == "" {
		agentInstanceID = InstanceID("")
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    string(ProductID),
		AdapterVersion:  AdapterVersion,
		Surface:         runtime.DetectSurfaceFor(string(ProductID)),
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"reason": reason,
			"detail": errSummary(cause),
		},
		Coverage: []runtime.FieldCoverage{{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	})
}

// errSummary 把错误压缩成单行概述，避免 detail 携带原始载荷或换行。
func errSummary(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if utf8.RuneCountInString(msg) > gapDetailMaxRunes {
		msg = string([]rune(msg)[:gapDetailMaxRunes])
	}
	return msg
}

// truncateToolResponse 在 DLP 之后把超过上限的 tool_response 截断为前缀，并
// 追加 truncated 覆盖记录。只记录前缀而不是丢弃整个事件。
func truncateToolResponse(fields map[string]any, coverage []runtime.FieldCoverage) []runtime.FieldCoverage {
	value, ok := fields[toolResponseField]
	if !ok {
		return coverage
	}
	data, err := json.Marshal(value)
	if err != nil || len(data) <= maxToolResponseBytes {
		return coverage
	}
	// 截断为前缀后以字符串保存：无法再从 JSON 结构断言内容完整。
	fields[toolResponseField] = prefixString(string(data), maxToolResponseBytes)
	fields[truncatedField] = true
	return append(coverage, runtime.FieldCoverage{
		Path: toolResponseField, State: coverageTruncated, Reason: "字段超过 64 KiB，已截断为前缀",
	})
}

// prefixString 截取 s 的前 limit 字节，且不切断 UTF-8 字符。
func prefixString(s string, limit int) string {
	if len(s) <= limit || limit <= 0 {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// emittedDecision 返回 WriteDecision 实际会输出的决策。redact 在无法生成合法
// updatedInput（审批模式、缺少 tool_name、不可序列化等）时会显式降级为 deny，
// 此时事件记录必须与真实输出一致，不能声称已脱敏。
func emittedDecision(e HookEvent, d runtime.Decision, redacted json.RawMessage) runtime.Decision {
	if d.Action != runtime.ActionRedact {
		return d
	}
	if reason := UpdatedInputRejection(e, redacted); reason != "" {
		return runtime.Decision{
			Action: runtime.ActionDeny,
			RuleID: d.RuleID,
			// 策略原因会声称已执行脱敏，与实际输出矛盾，因此只记录真实拒绝原因；
			// 规则归属由 rule_id 保留。
			Reason: reason,
		}
	}
	return d
}

// nativeToolID 复用 Normalize 的规则：tool_use_id 优先，缺失时退回 call_id。
func nativeToolID(e HookEvent) string {
	if e.ToolUseID != "" {
		return e.ToolUseID
	}
	return e.CallID
}

// sessionIdentity 返回原生 session id；客户端未提供时用 transcript_path 派生
// 稳定 synthetic key（只哈希路径，不读取文件内容）；两者都没有时退化为进程内
// synthetic key。synthetic key 不会跨会话合并。
func sessionIdentity(e HookEvent) (string, string) {
	if e.SessionID != "" {
		return e.SessionID, "native"
	}
	if e.TranscriptPath != "" {
		sum := sha256.Sum256([]byte(e.TranscriptPath))
		return "transcript-" + hex.EncodeToString(sum[:8]), "synthetic"
	}
	return "synthetic-" + syntheticSessionID, "synthetic"
}

// syntheticSessionID 在每个 hook 进程内生成一次，只在完全缺少会话证据时使用。
var syntheticSessionID = newEventID()

// categoriesOf 汇总命中分类，供策略决定事件追溯。
func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, d := range dlp.Detections {
		out = append(out, d.Category)
	}
	return out
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
