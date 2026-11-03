// Qoder Hook 的 spool 记录：把已脱敏的观测事件、策略决定和覆盖缺口追加到本地
// 事件文件，供 Agent daemon 上报。
//
// 记录顺序固定为：DLP 脱敏 → 超限截断 → 写 spool。截断只发生在脱敏之后，避免
// 未检查内容被截断保留；原始载荷在解析成功后另行脱敏，无法解析时直接丢弃。
package qoder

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

const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"

	dlpMetadataField = "_axivow_dlp"
	truncatedField   = "_axivow_truncated"

	toolResponseField    = "tool_response"
	coverageTruncated    = runtime.CoverageState("truncated")
	maxToolResponseBytes = 64 << 10
	gapDetailMaxRunes    = 200
)

// recordHookEvents 把一个观测事件和（命中规则时的）策略决定写入 spool。
// 传入字段必须是 DLP 脱敏后的结果。findings/ruleCoverage 来自共享 ruleexec：
// 内置规则命中写入决定记录，规则覆盖缺口并入事件覆盖声明。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, d runtime.Decision, redacted json.RawMessage, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, agentInstanceID string, v Variant) {
	if agentInstanceID == "" {
		agentInstanceID = InstanceID("", v)
	}
	emitted := emittedDecision(e, d, redacted)
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+2)
	for k, val := range dlp.Fields {
		fields[k] = val
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := ruleexec.AppendCoverage(append([]runtime.FieldCoverage{}, dlp.Coverage...), ruleCoverage)
	coverage = truncateToolResponse(fields, coverage)
	sessionID, sessionSource := sessionIdentity(e)
	// 记录产生事件的进程，供按会话的 Kill Switch 沿 PPID 解析真正的 Qoder 客户端。
	_ = runtime.RecordSessionPID(spoolPath, sessionID, v.id(), os.Getpid(), runtime.PIDKindHook)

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
		NativeToolID:    e.ToolUseID,
		AgentProduct:    v.id(),
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(v.id()),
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
	action, execStatus := runtime.DecisionLabelsFor(v.id(), emitted)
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
		NativeToolID:    e.ToolUseID,
		AgentProduct:    v.id(),
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(v.id()),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口，只写错误概述。
func recordCoverageGap(spoolPath, reason string, cause error, agentInstanceID string, v Variant) {
	if spoolPath == "" {
		return
	}
	if agentInstanceID == "" {
		agentInstanceID = InstanceID("", v)
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    v.id(),
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(v.id()),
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

// truncateToolResponse 在 DLP 之后把超过上限的 tool_response 截断为前缀，
// 并追加 truncated 覆盖记录。
func truncateToolResponse(fields map[string]any, coverage []runtime.FieldCoverage) []runtime.FieldCoverage {
	value, ok := fields[toolResponseField]
	if !ok {
		return coverage
	}
	data, err := json.Marshal(value)
	if err != nil || len(data) <= maxToolResponseBytes {
		return coverage
	}
	fields[toolResponseField] = prefixString(string(data), maxToolResponseBytes)
	fields[truncatedField] = true
	return append(coverage, runtime.FieldCoverage{
		Path: toolResponseField, State: coverageTruncated, Reason: "字段超过 64 KiB，已截断为前缀",
	})
}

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

// emittedDecision 返回 writeDecision 实际会输出的决策。redact 在无法生成合法
// updatedInput（审批模式、缺少 tool_name、不可序列化等）时会显式降级为 deny，
// 事件记录必须与真实输出一致。
func emittedDecision(e HookEvent, d runtime.Decision, redacted json.RawMessage) runtime.Decision {
	if d.Action != runtime.ActionRedact {
		return d
	}
	if reason := updatedInputRejection(e, redacted); reason != "" {
		return runtime.Decision{
			Action: runtime.ActionDeny,
			RuleID: d.RuleID,
			Reason: reason,
		}
	}
	return d
}

// sessionIdentity 返回原生 session id；缺失时用 transcript_path 派生稳定
// synthetic key（只哈希路径，不读取文件内容）；两者都没有时退化为进程内 key。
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

var syntheticSessionID = newEventID()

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
