// WorkBuddy command hook 的 stdin 事件解析、normalize 与字段表。
// 契约见 docs/architecture/workbuddy-adapter-hooks.md。

package workbuddy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// maxHookInput 限制 Hook 输入大小（契约 §6：本仓库上限，WorkBuddy 未文档化）。
const maxHookInput = 1 << 20

// 超大输入与解析失败时写入 coverage gap 的原因。detail 只保留错误概述，
// 绝不携带原始载荷。
const (
	gapReasonOversize    = "oversize_hook_input"
	gapReasonUnparseable = "unparseable_hook_input"
)

// HookEvent 是 WorkBuddy command hook 的 stdin 信封。官方公共字段与
// CodeBuddy/Claude 同构；client/version/model/call_id 为社区实测的宿主附加字段。
type HookEvent struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	PermissionMode string `json:"permission_mode"`
	GenerationID   string `json:"generation_id"`
	Client         string `json:"client"`
	HostVersion    string `json:"version"`
	Model          string `json:"model"`

	Prompt               string          `json:"prompt"`
	ToolName             string          `json:"tool_name"`
	ToolUseID            string          `json:"tool_use_id"`
	CallID               string          `json:"call_id"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	Trigger              string          `json:"trigger"`
	CustomInstructions   string          `json:"custom_instructions"`
	CompactSummary       string          `json:"compact_summary"`
	NotificationType     string          `json:"notification_type"`
	Message              string          `json:"message"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	StopHookActive       *bool           `json:"stop_hook_active"`
	LastAssistantMessage string          `json:"last_assistant_message"`

	// Extra 保留未声明的顶层字段原值，未知字段不静默丢弃；normalize 不使用它。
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

// ParseHookEvent 解析 WorkBuddy 写给 command hook 的 stdin JSON。
func ParseHookEvent(data []byte) (HookEvent, error) {
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("WorkBuddy Hook 输入不是有效 JSON: %w", err)
	}
	return e, nil
}

// HandleHook 读取一个 WorkBuddy Hook 事件、本地评估策略、向 stdout 写决策，并把
// 脱敏事件与策略决定追加到 spoolPath（为空时不写）。
//
// 所有诊断错误路径都先向 stdout 写出合法的 {}：社区实测 WorkBuddy 会把空 stdout
// 当作非法 JSON，错误路径也不能留下空输出。DLP 使用平台策略的规则集，事件字段
// 经 ScrubFieldsWithFor 脱敏，原始 stdin 经 ScrubJSONWith 脱敏后写入 Raw，保留
// 未知字段以便回放；PreToolUse 的 updatedInput 只基于脱敏后的 tool_input 构造。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		_, _ = stdout.Write(noOpinion)
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("WorkBuddy Hook 输入超过 1 MiB 上限")
		_, _ = stdout.Write(noOpinion)
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID)
		return err
	}
	e, err := ParseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能上报；仍输出合法 JSON，避免宿主按 invalid JSON 处理。
		_, _ = stdout.Write(noOpinion)
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}
	if e.HookEventName == "" {
		// 缺少事件名时无法判断控制点语义，按不可解析处理，不猜测也不执行阻断。
		err := errors.New("WorkBuddy Hook 输入缺少 hook_event_name")
		_, _ = stdout.Write(noOpinion)
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}
	normalized := Normalize(e)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), string(ProductID), normalized.Fields)
	normalized.Fields = dlp.Fields
	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// WorkBuddy 只在 PreToolUse/UserPromptSubmit 已验证同步阻断；其他事件的
	// block 只记录 would_block。会话型规则需要 session 与 spool 目录。
	sessionID, _ := sessionIdentity(e)
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:         dlp.Matches,
		SessionID:       sessionID,
		StateDir:        stateDir,
		RulesUnverified: true,
		Now:             time.Now(),
	})
	decision := rules.Decision
	ruleCoverage := ruleexec.AppendCoverage(rules.Coverage, workbuddyRuleCoverage(normalized))
	var redacted json.RawMessage
	// 只有 PreToolUse 的 redact 能改写输入；其他事件的 redact 不得生成 updatedInput。
	if decision.Action == runtime.ActionRedact && e.HookEventName == "PreToolUse" {
		redacted = RedactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, redacted, rules.Findings, ruleCoverage, agentInstanceID)
	}
	return WriteDecision(stdout, e, decision, redacted)
}

// workbuddyRuleCoverage 声明内置规则无法提取的事实：命令事实提取器只识别
// Bash 形状，execute_command/PowerShell 的命令语义未映射，不能当作已检查。
func workbuddyRuleCoverage(e adapter.RuntimeEvent) []runtime.FieldCoverage {
	if e.NativeEventName != "PreToolUse" {
		return nil
	}
	tool, _ := e.Fields["tool_name"].(string)
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "execute_command", "powershell":
		return []runtime.FieldCoverage{{
			Path:   "tool_input.command",
			State:  runtime.CoverageNotCollected,
			Reason: "execute_command/PowerShell 命令尚未映射到内置命令规则",
		}}
	default:
		return nil
	}
}

// KnownFieldNames 是 normalize 允许产出的字段全集，顺序即契约字段表顺序。
var KnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
	"cwd", "permission_mode", "generation_id", "model", "client", "version",
	"source", "reason", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "agent_id", "agent_type",
	"stop_hook_active", "last_assistant_message",
}

// Normalize 把 WorkBuddy Hook 事件映射为共享 RuntimeEvent。字段集与
// KnownFieldNames 逐项一致；session_id/hook_event_name 映射为原生 ID/事件名，
// transcript_path 不读取内容也不进入 Fields。
func Normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addString(fields, "prompt", e.Prompt)
	addString(fields, "tool_name", e.ToolName)
	addString(fields, "tool_use_id", e.ToolUseID)
	addString(fields, "call_id", e.CallID)
	addRaw(fields, "tool_input", e.ToolInput)
	addRaw(fields, "tool_response", e.ToolResponse)
	addString(fields, "cwd", e.Cwd)
	addString(fields, "permission_mode", e.PermissionMode)
	addString(fields, "generation_id", e.GenerationID)
	addString(fields, "model", e.Model)
	addString(fields, "client", e.Client)
	addString(fields, "version", e.HostVersion)
	addString(fields, "source", e.Source)
	addString(fields, "reason", e.Reason)
	addString(fields, "trigger", e.Trigger)
	addString(fields, "custom_instructions", e.CustomInstructions)
	addString(fields, "compact_summary", e.CompactSummary)
	addString(fields, "notification_type", e.NotificationType)
	addString(fields, "message", e.Message)
	addString(fields, "agent_id", e.AgentID)
	addString(fields, "agent_type", e.AgentType)
	if e.StopHookActive != nil {
		fields["stop_hook_active"] = *e.StopHookActive
	}
	addString(fields, "last_assistant_message", e.LastAssistantMessage)

	toolID := e.ToolUseID
	if toolID == "" {
		toolID = e.CallID
	}
	return adapter.RuntimeEvent{
		Product:         ProductID,
		AdapterVersion:  AdapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(string(ProductID))),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    toolID,
		Fields:          fields,
	}
}

// addString 记录存在的非空标量字段；缺失与空串都不产生字段，
// 避免在覆盖声明里留下永远 not_observed 的伪字段。
func addString(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addRaw 仅在客户端实际发送了非空、非 null 值时记录。值按通用结构解析
// 以便 DLP 递归检查嵌套字符串；原始形状保留在事件 Raw 中。
func addRaw(fields map[string]any, key string, raw json.RawMessage) {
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
