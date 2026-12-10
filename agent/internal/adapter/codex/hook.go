// Codex Hook 的事件处理入口、解析、normalize 与 stdout 决策输出。
// 契约见 docs/architecture/codex-adapter-hooks.md。
//
// 本文件包含 HandleHook、stdin 事件解析、normalize 与 writeDecision 及其辅助
// 函数；spool 记录与会话身份推导在同包的 event.go。

package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 官方事件名。只注册契约事件目录中的 12 个官方事件。
const (
	eventPreToolUse        = "PreToolUse"
	eventPermissionRequest = "PermissionRequest"
	eventUserPromptSubmit  = "UserPromptSubmit"
)

// maxHookInput 限制 Hook 输入大小（契约 §6 与 Claude Code 路径一致）。
const maxHookInput = 1 << 20

// 超大输入与解析失败时写入 coverage gap 的原因。detail 只保留错误概述，
// 绝不携带原始载荷。
const (
	gapReasonOversize    = "oversize_hook_input"
	gapReasonUnparseable = "unparseable_hook_input"
)

// 策略没有附加原因时的兜底文案：golden 要求 deny/block 必须带 reason 字段，
// 不能因 omitempty 丢失。
const (
	reasonDenyFallback   = "策略拒绝，无附加原因"
	reasonPromptFallback = "策略阻止，无附加原因"
)

// HookEvent 是 Codex command hook 的 stdin 信封。字段按契约 §4 声明；
// tool_input/tool_response 结构因工具而异，用 json.RawMessage 保留原始值。
// transcript_path/agent_transcript_path 只作路径证据，不读取文件内容。
type HookEvent struct {
	// 公共字段
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	TurnID         string `json:"turn_id"`
	PermissionMode string `json:"permission_mode"`
	// 事件附加字段
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	Trigger              string          `json:"trigger"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	AgentTranscriptPath  string          `json:"agent_transcript_path"`
	StopHookActive       *bool           `json:"stop_hook_active"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	Prompt               string          `json:"prompt"`
	ToolName             string          `json:"tool_name"`
	ToolUseID            string          `json:"tool_use_id"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	RequestStatus        string          `json:"status"`
	RequestError         string          `json:"error"`
	TokenUsage           json.RawMessage `json:"token_usage"`
	// Extra 保留未声明的顶层字段原值，未知字段不静默丢弃；normalize 不使用它，
	// 原始 JSON 仍由调用方脱敏后写入 RuntimeEvent.Raw。
	Extra map[string]json.RawMessage `json:"-"`
}

// hookEventFieldNames 是 HookEvent 已声明的 JSON 字段名集合，从 struct tag 派生，
// 避免字段表与 UnmarshalJSON 两处手工维护导致漂移。
var hookEventFieldNames = func() map[string]bool {
	t := reflect.TypeOf(HookEvent{})
	names := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names[name] = true
		}
	}
	return names
}()

// UnmarshalJSON 把未声明的顶层字段原样保留到 Extra。已知字段仍按 struct 声明
// 解析，未知字段既不报错也不丢弃。
func (e *HookEvent) UnmarshalJSON(data []byte) error {
	type hookEventAlias HookEvent
	var alias hookEventAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for name := range hookEventFieldNames {
		delete(all, name)
	}
	if len(all) > 0 {
		alias.Extra = all
	}
	*e = HookEvent(alias)
	return nil
}

// preToolUseOutput 是 PreToolUse 的 stdout 结构。permissionDecision 位于
// hookSpecificOutput 内，与 promptSubmitOutput 的顶层 decision 字符串分开，
// 避免两种同名但语义不同的字段混淆。
type preToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	} `json:"hookSpecificOutput"`
}

// promptSubmitOutput 是 UserPromptSubmit 的 stdout 结构。
type promptSubmitOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// permissionRequestOutput 是 PermissionRequest 的 stdout 结构。Codex 的 allow
// 会跳过审批，Agent 只输出 deny。
type permissionRequestOutput struct {
	HookSpecificOutput struct {
		HookEventName string `json:"hookEventName"`
		Decision      struct {
			Behavior string `json:"behavior"`
			Message  string `json:"message,omitempty"`
		} `json:"decision"`
	} `json:"hookSpecificOutput"`
}

// parseHookEvent 解析 Codex 写给 command hook 的 stdin JSON。解析失败时返回
// error，调用方必须保持 stdout 为空（契约 §6：fail-open，不把未检查内容上报）。
func parseHookEvent(data []byte) (HookEvent, error) {
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("Codex Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// HandleHook 读取一个 Codex Hook 事件、本地评估策略、向 stdout 写决策，并把
// 脱敏事件与策略决定追加到 spoolPath（为空时不写）。诊断错误返回 error（由
// 调用方写 stderr），此时 stdout 保持为空。
//
// DLP 使用平台策略的规则集：事件字段经 ScrubFieldsWithFor 脱敏，原始载荷经
// ScrubJSONWith 脱敏后再写入 spool。PreToolUse 的 updatedInput 只基于脱敏后的
// tool_input 构造，绝不回退到原始 e.ToolInput。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("Codex Hook 输入超过 1 MiB 上限")
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID)
		return err
	}
	e, err := parseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能作为事件上报；只记录覆盖缺口。
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}
	normalized := normalize(e)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	// Always-on self-protection runs on every sync hook; the AI judgment path
	// is applied by the per-user helper after this deterministic output.
	decision, _ := runtime.SynchronousDecision(normalized, false)
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, agentInstanceID)
	}
	return writeDecision(stdout, e, decision)
}

// normalize 把 Codex Hook 事件映射为共享 RuntimeEvent。字段集与契约 §4.3
// 的 KnownFieldNamesFor("codex") 逐项一致；session_id/hook_event_name 映射为
// 原生 ID/事件名，transcript_path 不读取内容也不进入 Fields。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "prompt", e.Prompt)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "tool_use_id", e.ToolUseID)
	addRawField(fields, "tool_input", e.ToolInput)
	addRawField(fields, "tool_response", e.ToolResponse)
	addStringField(fields, "cwd", e.Cwd)
	addStringField(fields, "model", e.Model)
	addStringField(fields, "permission_mode", e.PermissionMode)
	addStringField(fields, "turn_id", e.TurnID)
	addStringField(fields, "source", e.Source)
	addStringField(fields, "reason", e.Reason)
	addStringField(fields, "trigger", e.Trigger)
	addStringField(fields, "agent_id", e.AgentID)
	addStringField(fields, "agent_type", e.AgentType)
	if e.StopHookActive != nil {
		fields["stop_hook_active"] = *e.StopHookActive
	}
	addStringField(fields, "last_assistant_message", e.LastAssistantMessage)
	if e.HookEventName == "PostModelRequest" {
		addStringField(fields, "status", e.RequestStatus)
		addStringField(fields, "error", e.RequestError)
		addRawField(fields, "token_usage", e.TokenUsage)
	}
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(productID)),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    e.ToolUseID,
		Fields:          fields,
	}
}

// addStringField 记录存在的非空标量字段；缺失与空串都不产生字段，
// 避免在覆盖声明里留下永远 not_observed 的伪字段。
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addRawField 仅在客户端实际发送了非空、非 null 值时记录。值按通用结构解析
// 以便 DLP 递归检查嵌套字符串；原始形状保留在事件 Raw 中。
func addRawField(fields map[string]any, key string, raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	fields[key] = decodeJSONValue(raw)
}

// decodeJSONValue 把 JSON 载荷解析为通用值，数字保留为 json.Number 以免精度丢失。
func decodeJSONValue(raw []byte) any {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	return v
}

// writeDecision 把本地决策写回 stdout。放行时输出为空（Codex 视为无意见）。
// JudgeDeny encodes a contextual-judgment deny using Codex's native output
// contract. It is exported for the helper's synchronous judge merger.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{
		Action: runtime.ActionDeny,
		Reason: reason,
	})
	return out.Bytes()
}

func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	switch e.HookEventName {
	case eventPreToolUse:
		return writePreToolUseDecision(w, e, d)
	case eventPermissionRequest:
		return writePermissionRequestDecision(w, e, d)
	case eventUserPromptSubmit:
		return writePromptSubmitDecision(w, e, d)
	default:
		// 其余事件只观察：PostToolUse/Stop/SubagentStop 的 block 也不输出。
		return nil
	}
}

// writePreToolUseDecision 实现 PreToolUse 的 deny 输出。其余决策输出为空，
// 交回 Codex 正常审批流程；所有 deny 文案带 Axivow Security 品牌。
func writePreToolUseDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	return json.NewEncoder(w).Encode(preToolUseDeny(e.HookEventName, runtime.BrandReason(orFallback(d.Reason, reasonDenyFallback))))
}

// preToolUseDeny 构造 PreToolUse 的 deny 输出。
func preToolUseDeny(eventName, reason string) preToolUseOutput {
	out := preToolUseOutput{}
	out.HookSpecificOutput.HookEventName = eventName
	out.HookSpecificOutput.PermissionDecision = "deny"
	out.HookSpecificOutput.PermissionDecisionReason = reason
	return out
}

// orFallback 在策略没有给出原因时返回兜底文案，避免 omitempty 丢掉 golden
// 要求存在的 reason 字段。
func orFallback(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

// writePermissionRequestDecision 只输出 deny；其他决策输出为空，交回 Codex
// 正常审批流程。Agent 不输出 decision.behavior:"allow"。
func writePermissionRequestDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	out := permissionRequestOutput{}
	out.HookSpecificOutput.HookEventName = e.HookEventName
	out.HookSpecificOutput.Decision.Behavior = "deny"
	out.HookSpecificOutput.Decision.Message = runtime.BrandReason(d.Reason)
	return json.NewEncoder(w).Encode(out)
}

// writePromptSubmitDecision 在策略 deny 时阻断用户输入；其他决策输出为空。
func writePromptSubmitDecision(w io.Writer, _ HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	return json.NewEncoder(w).Encode(promptSubmitOutput{
		Decision: "block",
		Reason:   runtime.BrandReason(orFallback(d.Reason, reasonPromptFallback)),
	})
}
