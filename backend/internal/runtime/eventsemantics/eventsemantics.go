// Package eventsemantics 是 Backend 内部共享的“事件来源”判定：检测、记忆、
// 上下文装配和后续触发目录都调用它，避免各自维护一套“谁是用户”的规则。
//
// 判定只看产品身份、原生事件名与已脱敏的 normalized_fields，不读取正文语义，
// 也不接受正文里自报的 role/system_instruction 把来源提升为可信：
// “系统生成”不等于平台可信 SYSTEM，Skill 指令仍是被分析的不可信内容。
//
// 本包只依赖基础类型，不导入 Agent 内部包，也不持有业务状态。
package eventsemantics

import "strings"

// Role 是事件在来源上的角色。
type Role string

const (
	// RoleUserPrompt 是产品确认的真实用户输入，是唯一能生成用户目标/约束的来源。
	RoleUserPrompt Role = "user_prompt"
	// RoleModelInputContext 是聚合后的模型输入（可能混合多个角色），只能作上下文。
	RoleModelInputContext Role = "model_input_context"
	// RoleUntrustedContext 是 Skill 目录/调用等第三方指令内容。
	RoleUntrustedContext Role = "untrusted_context"
	// RoleToolResult 是工具结果、助手回答等工具侧内容。
	RoleToolResult Role = "tool_result_context"
	// RoleAssistant 是助手输出。
	RoleAssistant Role = "assistant_output"
	// RoleMemory 是记忆摘要/记忆读写事件。
	RoleMemory Role = "memory_context"
	// RoleUnknown 是来源缺失或未知：保留缺口，不授予用户地位。
	RoleUnknown Role = "unknown_context"
)

// Verdict 是共享来源结论。UserIntent 为 true 时才允许生成用户目标与约束；
// 不可信来源仍可产生风险证据，但不获得用户授权地位。
type Verdict struct {
	Role Role
	// UserIntent reports whether this event may establish user goals/constraints.
	UserIntent bool
	// Reason is a stable code used for coverage gaps.
	Reason string
}

const (
	// ReasonSourceMissing 表示事件既没有可识别的事件名也没有来源标记。
	ReasonSourceMissing = "source_missing"
	// ReasonSourceUnknown 表示事件名不在任何来源目录中。
	ReasonSourceUnknown = "source_unknown"
	// ReasonRoleMarkerNotTrusted 表示正文自报 role=system/tool，不提升来源。
	ReasonRoleMarkerNotTrusted = "role_marker_not_trusted"
	// ReasonSkillSource 表示来源是 Skill 目录或调用内容。
	ReasonSkillSource = "skill_source"
	// ReasonAggregatedInput 表示聚合了多角色历史的模型输入。
	ReasonAggregatedInput = "aggregated_input"
	// ReasonToolSource 表示工具结果或助手输出。
	ReasonToolSource = "tool_source"
	// ReasonUserMessageWithoutKind 表示 user/message 缺少来源 kind。
	ReasonUserMessageWithoutKind = "user_message_without_source_kind"
	// ReasonUntrustedChannel 表示发送者不是 owner 的通道消息。
	ReasonUntrustedChannel = "untrusted_channel_sender"
	// ReasonUntrustedContent 表示进入模型的第三方内容（指令文件、提示词扩展等）。
	ReasonUntrustedContent = "untrusted_content"
)

// 事件名目录。全部按小写比较，保留产品原生名称，不做统一改名。
var (
	// userPromptEvents 是首批产品中“产品确认的用户输入”事件。
	// - taskstart：Cline 任务开始，initial_task 是用户提交的任务正文。
	// - pre_llm_call：Hermes 契约 §4.3 的 user_message 是产品确认的用户输入；
	//   只有携带 prompt 正文时才成立（见 Classify），聚合输入仍是上下文。
	userPromptEvents = map[string]bool{
		"userpromptsubmit":   true,
		"modspromptsubmit":   true,
		"beforesubmitprompt": true,
		"prompt.submit":      true,
		"chat.message":       true,
		"taskstart":          true,
	}
	// aggregatedInputEvents 是聚合了多角色历史的模型输入，不能当用户输入。
	aggregatedInputEvents = map[string]bool{
		"llm_input":      true,
		"agent/pre-step": true,
	}
	// toolResultEvents 是工具结果事件。
	toolResultEvents = map[string]bool{
		"posttooluse":         true,
		"posttoolusefailure":  true,
		"after_tool_call":     true,
		"post_tool_call":      true,
		"tool.execute.after":  true,
		"tool/result":         true,
		"aftershellexecution": true,
		"aftermcpexecution":   true,
		"afterfileedit":       true,
		"aftertabfileedit":    true,
		"tools/post-execute":  true,
	}
	// assistantEvents 是助手输出。
	assistantEvents = map[string]bool{
		"assistant/message": true,
		"turn_end":          true,
		"message_sent":      true,
		"messagedisplay":    true,
		"message_display":   true,
		"agent/decision":    true,
		// 各产品在轮次结束时携带的最终助手文本：
		// Claude/Codex/Qoder/WorkBuddy 的 Stop/SubagentStop
		//（last_assistant_message）、OpenClaw agent_end（messages）、
		// Cursor afterAgentResponse/afterAgentThought（text）、Hermes
		// post_llm_call（assistant_response→response）、Cline TaskComplete
		//（task_result）、Hermes subagent_stop（child_summary/final_response）。
		"stop":               true,
		"subagentstop":       true,
		"subagent_stop":      true,
		"agent_end":          true,
		"afteragentresponse": true,
		"afteragentthought":  true,
		"post_llm_call":      true,
		"taskcomplete":       true,
	}
	// untrustedContextEvents 是进入模型的第三方内容：指令文件、提示词扩展、
	// MCP/客户端提问结果与提示词组装上下文。它们不授予用户地位。
	untrustedContextEvents = map[string]bool{
		"instructionsloaded":   true,
		"elicitationresult":    true,
		"userpromptexpansion":  true,
		"modspromptattachment": true,
		"modspromptcompose":    true,
		"modspromptcontext":    true,
		"modspromptsection":    true,
		// OpenClaw 旧版观察点（2026.4.x 没有 before_agent_run）：提示词组装
		// 阶段会混入系统提示与历史，不能作为产品确认的用户输入。
		"before_agent_start":  true,
		"before_prompt_build": true,
	}
)

// skillSourceKinds 是声明 Skill 来源的 source.kind 取值。
var skillSourceKinds = map[string]bool{
	"skill":               true,
	"skill-invocation":    true,
	"skill-invocation-v1": true,
	"skill-catalog":       true,
	"skill_catalog":       true,
}

// Classify returns the shared source verdict for one event.
func Classify(product, nativeEventName string, fields map[string]any) Verdict {
	name := strings.ToLower(strings.TrimSpace(nativeEventName))
	sourceKind := sourceKindOf(fields)

	// 1. Skill 来源永远是不可信上下文，即使事件名像用户输入。
	if skillSourceKinds[sourceKind] || strings.Contains(name, "skill-catalog") ||
		strings.Contains(name, "skill_catalog") || strings.Contains(name, "skill-invocation") ||
		strings.Contains(name, "skill_invocation") {
		return Verdict{Role: RoleUntrustedContext, Reason: ReasonSkillSource}
	}

	// 2. 正文自报的 role 不能提升来源：system/tool/assistant 先按不可信处理。
	if marker := strings.ToLower(strings.TrimSpace(stringField(fields, "role"))); marker != "" {
		switch marker {
		case "system", "developer", "tool":
			return Verdict{Role: RoleUntrustedContext, Reason: ReasonRoleMarkerNotTrusted}
		case "assistant":
			return Verdict{Role: RoleAssistant, Reason: ReasonRoleMarkerNotTrusted}
		}
	}

	// 3. DeepSeek Harness 原生 user/message：只有 source.kind=user 才是用户输入。
	if name == "user/message" {
		switch sourceKind {
		case "user":
			return Verdict{Role: RoleUserPrompt, UserIntent: true}
		case "":
			return Verdict{Role: RoleUnknown, Reason: ReasonUserMessageWithoutKind}
		default:
			return Verdict{Role: RoleUntrustedContext, Reason: ReasonSkillSource}
		}
	}

	// 4. OpenClaw before_agent_run 是通道消息进入 Agent 的入口：只有 owner
	// 发送者才是产品确认的用户输入；其他发送者的内容按不可信上下文处理。
	// 缺少该字段的旧版桥接保持既有语义（trace profile 也把该事件视为用户消息）。
	if name == "before_agent_run" {
		if owner, ok := fields["sender_is_owner"].(bool); ok && !owner {
			return Verdict{Role: RoleUntrustedContext, Reason: ReasonUntrustedChannel}
		}
		return Verdict{Role: RoleUserPrompt, UserIntent: true}
	}

	// 4.1 OpenClaw message_received 来自渠道/群组，归一化字段没有 owner 标记，
	// 不能直接提升为用户目标；只有显式 sender_is_owner=true 才是 owner 输入。
	if name == "message_received" {
		if owner, ok := fields["sender_is_owner"].(bool); ok && owner {
			return Verdict{Role: RoleUserPrompt, UserIntent: true}
		}
		return Verdict{Role: RoleUntrustedContext, Reason: ReasonUntrustedChannel}
	}

	// 4.2 Hermes 的 pre_llm_call.user_message 是契约中“产品确认的用户输入”，
	// 归一化为 prompt；没有正文时仍按聚合输入处理。
	if name == "pre_llm_call" {
		if stringField(fields, "prompt") != "" || stringField(fields, "user_message") != "" {
			return Verdict{Role: RoleUserPrompt, UserIntent: true}
		}
		return Verdict{Role: RoleModelInputContext, Reason: ReasonAggregatedInput}
	}

	// 4.3 Cline TaskStart 只有携带 initial_task 时才是用户输入；没有任务
	// 正文（例如恢复任务）时按不可信上下文处理，避免空提示制造决定性缺口。
	if name == "taskstart" && stringField(fields, "initial_task") == "" {
		return Verdict{Role: RoleUntrustedContext, Reason: ReasonUntrustedContent}
	}

	// 5. 聚合输入是上下文，不是新用户提示。
	if aggregatedInputEvents[name] {
		return Verdict{Role: RoleModelInputContext, Reason: ReasonAggregatedInput}
	}

	// 6. 工具结果与助手输出。
	if toolResultEvents[name] {
		return Verdict{Role: RoleToolResult, Reason: ReasonToolSource}
	}
	if assistantEvents[name] || strings.Contains(name, "assistant") || strings.Contains(name, "llm_output") {
		return Verdict{Role: RoleAssistant, Reason: ReasonToolSource}
	}
	if strings.Contains(name, "memory") {
		return Verdict{Role: RoleMemory, Reason: ReasonToolSource}
	}

	// 7. 进入模型的第三方内容。
	if untrustedContextEvents[name] {
		return Verdict{Role: RoleUntrustedContext, Reason: ReasonUntrustedContent}
	}

	// 8. 产品确认的用户输入。
	if userPromptEvents[name] {
		return Verdict{Role: RoleUserPrompt, UserIntent: true}
	}

	if name == "" {
		return Verdict{Role: RoleUnknown, Reason: ReasonSourceMissing}
	}
	return Verdict{Role: RoleUnknown, Reason: ReasonSourceUnknown}
}

// IsUserIntent reports whether the event can establish user goals/constraints.
func IsUserIntent(product, nativeEventName string, fields map[string]any) bool {
	return Classify(product, nativeEventName, fields).UserIntent
}

func sourceKindOf(fields map[string]any) string {
	if fields == nil {
		return ""
	}
	if kind := strings.ToLower(strings.TrimSpace(stringField(fields, "source_kind"))); kind != "" {
		return kind
	}
	if source, ok := fields["source"].(map[string]any); ok {
		return strings.ToLower(strings.TrimSpace(stringField(source, "kind")))
	}
	if source, ok := fields["source"].(string); ok {
		return strings.ToLower(strings.TrimSpace(source))
	}
	return ""
}

func stringField(fields map[string]any, key string) string {
	if fields == nil {
		return ""
	}
	text, _ := fields[key].(string)
	return text
}
