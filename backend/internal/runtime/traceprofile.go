package runtime

import "strings"

// 角色常量描述 Profile 事件在 Trace 中的语义。Span 构建按角色分派，
// 不依赖具体产品的原生事件名。
const (
	RoleSessionStart  = "session_start"
	RoleSessionEnd    = "session_end"
	RoleTurnStart     = "turn_start"
	RoleTurnEnd       = "turn_end"
	RoleToolStart     = "tool_start"
	RoleToolEnd       = "tool_end"
	RoleSubagentStart = "subagent_start"
	RoleSubagentEnd   = "subagent_end"
	RolePoint         = "point"
	RoleDecision      = "decision"
)

// node kind 取值与 Span.Kind 对齐；point 事件只作为时间线上的锚点。
const (
	nodeKindSession  = "session"
	nodeKindTurn     = "turn"
	nodeKindTool     = "tool"
	nodeKindSubagent = "subagent"
	nodeKindPolicy   = "policy"
	nodeKindEvent    = "event"
)

// PairingStrategy 描述某产品如何把开始/结束事件配对为区间。
type PairingStrategy struct {
	TurnBoundary    string `json:"turn_boundary"`
	ToolPairing     string `json:"tool_pairing"`
	SubagentPairing string `json:"subagent_pairing"`
}

// MessageRole 把产品事件映射为与产品无关的对话角色。空值表示该事件不参与
// 对话投影；未声明 MessageRole 的产品仍可查看 Trace，但不产生对话正文。
const (
	MessageRoleUser           = "message.user"
	MessageRoleAssistantDelta = "message.assistant.delta"
	MessageRoleAssistantFinal = "message.assistant.final"
)

// ProfileEvent 是 Profile 中一条已注册事件及其 Trace 语义。
// PairWith 指向同一 Profile 内预期的配对结束事件；空表示无固定配对。
// AliasOf 标记该事件与另一事件描述同一次原生调用（例如 Cursor 的
// beforeShellExecution 与 preToolUse 同时触发）。Trace 与会话回放把两者
// 折叠为一个工具项；被引用事件缺席时（只触发专用事件的表面）别名仍可
// 独立呈现。ToolName 用于载荷本身不带 tool_name 的调用型事件，只作展示名，
// 不覆盖事件里实际观察到的工具名。
type ProfileEvent struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	PairWith    string `json:"pair_with,omitempty"`
	AliasOf     string `json:"alias_of,omitempty"`
	ToolName    string `json:"tool_name,omitempty"`
	NodeKind    string `json:"node_kind"`
	EndStatus   string `json:"end_status,omitempty"`
	MessageRole string `json:"message_role,omitempty"`
}

// TraceProfile 是某 Agent 产品的 Trace 事件语义集合。Verified 表示该
// Profile 经过实际事件验证；Fidelity 描述可见事件的完整程度。
type TraceProfile struct {
	ID             string `json:"profile_id"`
	AgentProduct   string `json:"agent_product"`
	Family         string `json:"family"`
	Verified       bool   `json:"verified"`
	Fidelity       string `json:"fidelity"`
	HookSurface    string `json:"hook_surface,omitempty"`
	ProfileVersion string `json:"profile_version,omitempty"`
	// PointFallback declares that unknown events of this family (for example
	// Claude Mods dot-separated events) are still point events, not unknown.
	PointFallback bool            `json:"point_fallback,omitempty"`
	Pairing       PairingStrategy `json:"pairing"`
	Events        []ProfileEvent  `json:"events"`
}

// ProfilesFor 返回某 Agent 产品的 Trace Profile。未知产品返回空切片，
// 不推断其事件语义。
func ProfilesFor(product string) []TraceProfile {
	switch product {
	case "claude-code":
		return []TraceProfile{claudeCodeHookProfile(), claudeModsProfile()}
	case "codex":
		return []TraceProfile{codexHookProfile()}
	case "qoder":
		return []TraceProfile{qoderHookProfile("qoder")}
	case "qoder-cn":
		return []TraceProfile{qoderHookProfile("qoder-cn")}
	case "openclaw":
		return []TraceProfile{openclawHookProfile()}
	case "workbuddy":
		return []TraceProfile{workbuddyHookProfile()}
	case "hermes":
		return []TraceProfile{hermesHookProfile()}
	case "cursor":
		return []TraceProfile{cursorHookProfile()}
	case "cline":
		return []TraceProfile{clineHookProfile()}
	case "kilocode":
		return []TraceProfile{kilocodeHookProfile()}
	case "antigravity":
		return []TraceProfile{antigravityHookProfile()}
	case "deepseek-harness":
		return []TraceProfile{deepseekHarnessProfileV2(), deepseekHarnessProfileV1()}
	case "pi":
		return []TraceProfile{piHookProfile()}
	}
	return []TraceProfile{}
}

// LookupEvent 按 profile 顺序查找事件名，返回首个命中。
func LookupEvent(profiles []TraceProfile, name string) (TraceProfile, ProfileEvent, bool) {
	for _, profile := range profiles {
		for _, event := range profile.Events {
			if event.Name == name {
				return profile, event, true
			}
		}
	}
	// Mods and other plugin families use dot-separated event names that may be
	// newer than the catalog. They stay point events so they are rendered as
	// observed anchors instead of polluting the unknown-event lane.
	if strings.Contains(name, ".") {
		for _, profile := range profiles {
			if profile.PointFallback {
				return profile, ProfileEvent{
					Name:     name,
					Role:     RolePoint,
					NodeKind: nodeKindEvent,
				}, true
			}
		}
	}
	return TraceProfile{}, ProfileEvent{}, false
}

// IntervalProfileID returns the profile whose start events actually open
// session/turn/tool spans in this session. A session can contain several
// families (Claude Hooks + Mods); only the dominant family may create
// intervals, otherwise the same session would get two parallel span trees.
func IntervalProfileID(profiles []TraceProfile, events []StoredEvent) string {
	bestID := ""
	bestScore := 0
	for _, profile := range profiles {
		score := 0
		for _, event := range events {
			for _, declared := range profile.Events {
				if declared.Name != event.NativeEventName {
					continue
				}
				switch declared.Role {
				case RoleSessionStart, RoleTurnStart, RoleToolStart, RoleSubagentStart:
					score++
				}
				break
			}
		}
		if score > bestScore {
			bestID, bestScore = profile.ID, score
		}
	}
	return bestID
}

// HasEvent 报告 Profile 是否注册了该事件名。
func HasEvent(profile TraceProfile, name string) bool {
	for _, event := range profile.Events {
		if event.Name == name {
			return true
		}
	}
	return false
}

// claudeCodePointEvents 是 Claude Code 已注册但不构成区间的 Hook 事件。
// 它们只作为时间线锚点，不生成 Span。
var claudeCodePointEvents = []string{
	"Setup",
	"InstructionsLoaded",
	"UserPromptExpansion",
	"PreSkillShellCommand",
	"PermissionRequest",
	"PostToolBatch",
	"PermissionDenied",
	"Notification",
	"TaskCreated",
	"TaskCompleted",
	"TeammateIdle",
	"ConfigChange",
	"CwdChanged",
	"DirectoryAdded",
	"FileChanged",
	"WorktreeCreate",
	"WorktreeRemove",
	"PreCompact",
	"PostCompact",
	"PreModelSwitch",
	"PostModelSwitch",
	"Elicitation",
	"ElicitationResult",
}

func claudeCodeHookProfile() TraceProfile {
	events := []ProfileEvent{
		{Name: "SessionStart", Role: RoleSessionStart, PairWith: "SessionEnd", NodeKind: nodeKindSession},
		{Name: "SessionEnd", Role: RoleSessionEnd, NodeKind: nodeKindSession},
		{Name: "UserPromptSubmit", Role: RoleTurnStart, PairWith: "Stop", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
		{Name: "Stop", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok", MessageRole: MessageRoleAssistantFinal},
		{Name: "StopFailure", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "error"},
		// MessageDisplay 是助手正文分片事件；正文只在 native_payload.delta 中，
		// 对话投影按 message_id/index 合并，因此在 Trace 中仍是 point。
		{Name: "MessageDisplay", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleAssistantDelta},
		{Name: "PreToolUse", Role: RoleToolStart, PairWith: "PostToolUse", NodeKind: nodeKindTool},
		{Name: "PostToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
		{Name: "PostToolUseFailure", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "error"},
		{Name: "SubagentStart", Role: RoleSubagentStart, NodeKind: nodeKindSubagent},
		{Name: "SubagentStop", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
		{Name: "AxivowPolicyDecision", Role: RoleDecision, NodeKind: nodeKindPolicy},
	}
	for _, name := range claudeCodePointEvents {
		events = append(events, ProfileEvent{Name: name, Role: RolePoint, NodeKind: nodeKindEvent})
	}
	return TraceProfile{
		ID:             "claude-code-hook",
		AgentProduct:   "claude-code",
		Family:         "hook",
		Verified:       true,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "name_lifo",
			SubagentPairing: "lifo",
		},
		Events: events,
	}
}

func codexHookProfile() TraceProfile {
	return TraceProfile{
		ID:             "codex-hook",
		AgentProduct:   "codex",
		Family:         "hook",
		Verified:       true,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "turn_id",
			ToolPairing:     "native_id",
			SubagentPairing: "agent_id",
		},
		Events: []ProfileEvent{
			{Name: "SessionStart", Role: RoleSessionStart, PairWith: "SessionEnd", NodeKind: nodeKindSession},
			{Name: "SessionEnd", Role: RoleSessionEnd, NodeKind: nodeKindSession},
			{Name: "UserPromptSubmit", Role: RoleTurnStart, PairWith: "Stop", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
			{Name: "Stop", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok", MessageRole: MessageRoleAssistantFinal},
			{Name: "Interrupt", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "interrupted"},
			{Name: "PreToolUse", Role: RoleToolStart, PairWith: "PostToolUse", NodeKind: nodeKindTool},
			{Name: "PostToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "SubagentStart", Role: RoleSubagentStart, NodeKind: nodeKindSubagent},
			{Name: "SubagentStop", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
			{Name: "PermissionRequest", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PreModelRequest", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PostModelRequest", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PreCompact", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PostCompact", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowPolicyDecision", Role: RoleDecision, NodeKind: nodeKindPolicy},
		},
	}
}

// qoderPointEvents 是 Qoder 已注册但不构成区间的 Hook 事件。
var qoderPointEvents = []string{
	"PermissionRequest",
	"PermissionDenied",
	"PreCompact",
	"PostCompact",
	"Notification",
	"ConfigChange",
	"InstructionsLoaded",
	"CwdChanged",
	"FileChanged",
	"WorktreeCreate",
	"WorktreeRemove",
	"Elicitation",
	"ElicitationResult",
	"TaskCreated",
	"TaskCompleted",
	"TeammateIdle",
	"Setup",
}

func qoderHookProfile(product string) TraceProfile {
	// UserPromptSubmit 的 prompt 与 Stop 的 last_assistant_message 是契约确认的
	// 对话正文；StopFailure 只作为错误边界，不把中断文案标成助手最终回复。
	events := []ProfileEvent{
		{Name: "SessionStart", Role: RoleSessionStart, PairWith: "SessionEnd", NodeKind: nodeKindSession},
		{Name: "SessionEnd", Role: RoleSessionEnd, NodeKind: nodeKindSession},
		{Name: "UserPromptSubmit", Role: RoleTurnStart, PairWith: "Stop", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
		{Name: "Stop", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok", MessageRole: MessageRoleAssistantFinal},
		{Name: "StopFailure", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "error"},
		{Name: "PreToolUse", Role: RoleToolStart, PairWith: "PostToolUse", NodeKind: nodeKindTool},
		{Name: "PostToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
		{Name: "PostToolUseFailure", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "error"},
		{Name: "SubagentStart", Role: RoleSubagentStart, NodeKind: nodeKindSubagent},
		{Name: "SubagentStop", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
	}
	for _, name := range qoderPointEvents {
		events = append(events, ProfileEvent{Name: name, Role: RolePoint, NodeKind: nodeKindEvent})
	}
	return TraceProfile{
		ID:             product + "-hook",
		AgentProduct:   product,
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "name_lifo",
			SubagentPairing: "lifo",
		},
		Events: events,
	}
}

func openclawHookProfile() TraceProfile {
	return TraceProfile{
		ID:             "openclaw-hook",
		AgentProduct:   "openclaw",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "run_id",
			ToolPairing:     "native_id",
			SubagentPairing: "agent_id",
		},
		Events: []ProfileEvent{
			{Name: "session_start", Role: RoleSessionStart, PairWith: "session_end", NodeKind: nodeKindSession},
			{Name: "session_end", Role: RoleSessionEnd, NodeKind: nodeKindSession},
			{Name: "before_agent_run", Role: RoleTurnStart, PairWith: "agent_end", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
			{Name: "agent_end", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok"},
			{Name: "before_tool_call", Role: RoleToolStart, PairWith: "after_tool_call", NodeKind: nodeKindTool},
			{Name: "after_tool_call", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "subagent_spawned", Role: RoleSubagentStart, PairWith: "subagent_ended", NodeKind: nodeKindSubagent},
			{Name: "subagent_ended", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
			{Name: "llm_input", Role: RolePoint, NodeKind: nodeKindEvent},
			// llm_output 的 output/messages 是模型本轮输出；message_received/
			// message_sent 的实机载荷尚未验证，且 message_sent 不保证是助手
			// 最终回复，因此不声明对话角色。
			{Name: "llm_output", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleAssistantFinal},
			{Name: "message_received", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "message_sent", Role: RolePoint, NodeKind: nodeKindEvent},
			// 旧版兼容观察点：2026.4.x（也可能由新版回退得到）没有
			// before_agent_run，Agent 会观察这两个事件。载荷与触发次数尚未
			// 实机验证，因此不声明用户消息角色；用户轮次由 llm_input 回退派生。
			{Name: "before_agent_start", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "before_prompt_build", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "before_compaction", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "after_compaction", Role: RolePoint, NodeKind: nodeKindEvent},
		},
	}
}

// workbuddyPointEvents 是 WorkBuddy 仅在能力表中出现、不构成区间的 Hook 事件。
var workbuddyPointEvents = []string{
	"PermissionRequest",
	"PermissionDenied",
	"Notification",
	"PreCompact",
	"PostCompact",
	"TaskCreated",
	"TaskCompleted",
	"TeammateIdle",
	"InstructionsLoaded",
	"ConfigChange",
	"FileChanged",
	"CwdChanged",
	"WorktreeCreate",
	"WorktreeRemove",
	"Elicitation",
	"ElicitationResult",
	"Setup",
}

func workbuddyHookProfile() TraceProfile {
	events := []ProfileEvent{
		{Name: "SessionStart", Role: RoleSessionStart, PairWith: "SessionEnd", NodeKind: nodeKindSession},
		{Name: "SessionEnd", Role: RoleSessionEnd, NodeKind: nodeKindSession},
		{Name: "UserPromptSubmit", Role: RoleTurnStart, PairWith: "Stop", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
		{Name: "Stop", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok", MessageRole: MessageRoleAssistantFinal},
		{Name: "StopFailure", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "error"},
		{Name: "PreToolUse", Role: RoleToolStart, PairWith: "PostToolUse", NodeKind: nodeKindTool},
		{Name: "PostToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
		{Name: "PostToolUseFailure", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "error"},
		{Name: "SubagentStart", Role: RoleSubagentStart, NodeKind: nodeKindSubagent},
		{Name: "SubagentStop", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
	}
	for _, name := range workbuddyPointEvents {
		events = append(events, ProfileEvent{Name: name, Role: RolePoint, NodeKind: nodeKindEvent})
	}
	return TraceProfile{
		ID:             "workbuddy-hook",
		AgentProduct:   "workbuddy",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "generation_id",
			ToolPairing:     "name_lifo",
			SubagentPairing: "lifo",
		},
		Events: events,
	}
}

// hermesExtendedPointEvents 是 Hermes 0.22.5/0.23.6/1.0.0 新增并注册的观察
// 事件（agent/internal/adapter/hermes_events.go）。它们不构成区间，但必须进入
// 事件目录，否则真实会话中的这些事件会被当成“尚未识别”。
var hermesExtendedPointEvents = []string{
	"agent_loop_stopped",
	"api_request_error",
	"gateway_platform_event",
	"kanban_task_blocked",
	"kanban_task_claimed",
	"kanban_task_completed",
	"on_human_input_request",
	"on_human_input_resolved",
	"on_interim_message",
	"on_kanban_dispatch_tick",
	"on_kanban_task_updated",
	"on_kanban_worker_exited",
	"on_kanban_worker_spawned",
	"on_kanban_worker_stale_claim",
	"on_room_member_activity",
	"on_session_delete",
	"on_session_open",
	"on_session_prompt",
	"on_session_prompt_settled",
	"on_skill_lifecycle",
	"on_stream_delta",
	"on_stream_end",
	"on_stream_start",
	"on_tool_start",
	"post_api_request",
	"post_approval_response",
	"post_auxiliary_call",
	"post_curator_run",
	"post_gateway_admission",
	"pre_api_request",
	"pre_approval_request",
	"pre_auxiliary_call",
	"pre_command",
	"pre_gateway_dispatch",
	"pre_transcription",
	"transform_llm_output",
	"transform_terminal_output",
	"transform_tool_result",
}

func hermesHookProfile() TraceProfile {
	events := []ProfileEvent{
		{Name: "on_session_start", Role: RoleSessionStart, PairWith: "on_session_finalize", NodeKind: nodeKindSession},
		{Name: "on_session_finalize", Role: RoleSessionEnd, NodeKind: nodeKindSession},
		// pre_llm_call 的 extra.user_message 映射为 prompt；post_llm_call 的
		// extra.assistant_response 映射为 response。pre_verify 的
		// final_response 属于校验门，避免与 post_llm_call 重复，不声明角色。
		{Name: "pre_llm_call", Role: RoleTurnStart, PairWith: "post_llm_call", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
		{Name: "post_llm_call", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok", MessageRole: MessageRoleAssistantFinal},
		{Name: "pre_tool_call", Role: RoleToolStart, PairWith: "post_tool_call", NodeKind: nodeKindTool},
		{Name: "post_tool_call", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
		{Name: "subagent_start", Role: RoleSubagentStart, NodeKind: nodeKindSubagent},
		{Name: "subagent_stop", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
		{Name: "pre_verify", Role: RolePoint, NodeKind: nodeKindEvent},
		{Name: "on_session_end", Role: RolePoint, NodeKind: nodeKindEvent},
		{Name: "on_session_reset", Role: RolePoint, NodeKind: nodeKindEvent},
		{Name: "post_compaction", Role: RolePoint, NodeKind: nodeKindEvent},
	}
	for _, name := range hermesExtendedPointEvents {
		events = append(events, ProfileEvent{Name: name, Role: RolePoint, NodeKind: nodeKindEvent})
	}
	return TraceProfile{
		ID:             "hermes-hook",
		AgentProduct:   "hermes",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "turn_id",
			ToolPairing:     "native_id",
			SubagentPairing: "agent_id",
		},
		Events: events,
	}
}

func cursorHookProfile() TraceProfile {
	return TraceProfile{
		ID:             "cursor-hook",
		AgentProduct:   "cursor",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "generation_id",
			ToolPairing:     "native_id",
			SubagentPairing: "agent_id",
		},
		Events: []ProfileEvent{
			{Name: "sessionStart", Role: RoleSessionStart, PairWith: "sessionEnd", NodeKind: nodeKindSession},
			{Name: "sessionEnd", Role: RoleSessionEnd, NodeKind: nodeKindSession},
			// beforeSubmitPrompt.prompt 是用户输入；afterAgentResponse.text 是
			// 助手回复正文。stop 只有 status/loop_count，没有正文，保持无角色。
			{Name: "beforeSubmitPrompt", Role: RoleTurnStart, PairWith: "stop", NodeKind: nodeKindTurn, MessageRole: MessageRoleUser},
			{Name: "stop", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok"},
			{Name: "preToolUse", Role: RoleToolStart, PairWith: "postToolUse", NodeKind: nodeKindTool},
			{Name: "postToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "postToolUseFailure", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "error"},
			{Name: "subagentStart", Role: RoleSubagentStart, NodeKind: nodeKindSubagent},
			{Name: "subagentStop", Role: RoleSubagentEnd, NodeKind: nodeKindSubagent},
			// preToolUse 对每个工具触发，专用事件（Shell/MCP/读文件）还会叠加
			// 触发一次；AliasOf 让 Trace 与会话回放把两者折叠为同一次调用，
			// 避免一次调用出现两条工具项。专用事件不带 tool_name/tool_use_id，
			// 用 ToolName 给出事实上的动作名（官方事件语义）。
			// afterFileEdit 是编辑完成的观察事件，不是读文件的结束事件，
			// 因此保持 point，不与 beforeReadFile 配对。
			{Name: "beforeShellExecution", Role: RoleToolStart, PairWith: "afterShellExecution", AliasOf: "preToolUse", ToolName: "Shell", NodeKind: nodeKindTool},
			{Name: "afterShellExecution", Role: RoleToolEnd, AliasOf: "postToolUse", NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "beforeMCPExecution", Role: RoleToolStart, PairWith: "afterMCPExecution", AliasOf: "preToolUse", NodeKind: nodeKindTool},
			{Name: "afterMCPExecution", Role: RoleToolEnd, AliasOf: "postToolUse", NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "beforeReadFile", Role: RoleToolStart, AliasOf: "preToolUse", ToolName: "Read", NodeKind: nodeKindTool},
			{Name: "afterFileEdit", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "preCompact", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "workspaceOpen", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "afterAgentResponse", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleAssistantFinal},
			{Name: "afterAgentThought", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "beforeTabFileRead", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "afterTabFileEdit", Role: RolePoint, NodeKind: nodeKindEvent},
		},
	}
}

func clineHookProfile() TraceProfile {
	return TraceProfile{
		ID:             "cline-hook",
		AgentProduct:   "cline",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L2",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "none",
			SubagentPairing: "none",
		},
		Events: []ProfileEvent{
			{Name: "TaskStart", Role: RoleTurnStart, PairWith: "TaskComplete", NodeKind: nodeKindTurn},
			// TaskComplete.task_result 是任务最终结果；UserPromptSubmit.prompt 是
			// 用户输入。task_result 目前不在通用投影的正文键中，正文展示由
			// conversation 层后续补齐。
			{Name: "TaskComplete", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok", MessageRole: MessageRoleAssistantFinal},
			{Name: "TaskCancel", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "interrupted"},
			{Name: "UserPromptSubmit", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleUser},
			{Name: "PreToolUse", Role: RoleToolStart, PairWith: "PostToolUse", NodeKind: nodeKindTool},
			{Name: "PostToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "TaskResume", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "Notification", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PreCompact", Role: RolePoint, NodeKind: nodeKindEvent},
		},
	}
}

func kilocodeHookProfile() TraceProfile {
	return TraceProfile{
		ID:             "kilocode-hook",
		AgentProduct:   "kilocode",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L2",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "native_id",
			SubagentPairing: "none",
		},
		Events: []ProfileEvent{
			{Name: "event.session.created", Role: RoleSessionStart, NodeKind: nodeKindSession},
			{Name: "tool.execute.before", Role: RoleToolStart, PairWith: "tool.execute.after", NodeKind: nodeKindTool},
			{Name: "tool.execute.after", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			// chat.message 是用户新消息到达事件，text parts 汇总为 prompt；
			// Kilo 当前未注册助手消息事件，因此没有 assistant 角色。
			{Name: "chat.message", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleUser},
			{Name: "command.execute.before", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "experimental.session.compacting", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.session.status", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.session.compacted", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.session.error", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.permission.asked", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.permission.replied", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "plugin.loaded", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.file.edited", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.file.watcher.updated", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "event.command.executed", Role: RolePoint, NodeKind: nodeKindEvent},
		},
	}
}

// deepseekHarnessProfileV2 maps the bridge/v2 lifecycle events to run-scoped
// spans. agent/created opens the run and agent/disposed closes it;
// session/created is only a point so a live Agent is never opened twice, and
// session/disposed is at most a fallback close inside the same run.
// Interception points stay timeline anchors: they describe a policy gate, not
// the start of a tool execution. Verified=false until a real Harness run is
// recorded.
func deepseekHarnessProfileV2() TraceProfile {
	return TraceProfile{
		ID:             "deepseek-harness-v2",
		AgentProduct:   "deepseek-harness",
		Family:         "plugin",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "plugin",
		ProfileVersion: "v2",
		Pairing: PairingStrategy{
			TurnBoundary:    "run_turn_number",
			ToolPairing:     "run_native_id",
			SubagentPairing: "none",
		},
		Events: []ProfileEvent{
			{Name: HarnessAgentCreated, Role: RoleSessionStart, PairWith: HarnessAgentDisposed, NodeKind: nodeKindSession},
			{Name: HarnessAgentDisposed, Role: RoleSessionEnd, NodeKind: nodeKindSession},
			{Name: HarnessSessionDisposed, Role: RoleSessionEnd, NodeKind: nodeKindSession},
			{Name: HarnessSessionCreated, Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: HarnessAgentStatus, Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "turn/start", Role: RoleTurnStart, PairWith: "turn/end", NodeKind: nodeKindTurn},
			{Name: "turn/end", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok"},
			{Name: "tool/call", Role: RoleToolStart, PairWith: "tool/result", NodeKind: nodeKindTool},
			{Name: "tool/result", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "step/start", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "step/end", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "user/message", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleUser},
			{Name: "assistant/message", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleAssistantFinal},
			{Name: "agent/pre-step", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tools/pre-execute", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tools/post-execute", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tools/result", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowToolOutcome", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowControlResult", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowPolicyDecision", Role: RoleDecision, NodeKind: nodeKindPolicy},
		},
	}
}

// deepseekHarnessProfileV1 keeps sessions recorded by the v1 bridge readable:
// session/created is their only start fact. It is selected only when no v2
// run identity exists, so a session never gets two competing start intervals.
func deepseekHarnessProfileV1() TraceProfile {
	return TraceProfile{
		ID:             "deepseek-harness",
		AgentProduct:   "deepseek-harness",
		Family:         "plugin",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "plugin",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "turn_number",
			ToolPairing:     "native_id",
			SubagentPairing: "none",
		},
		Events: []ProfileEvent{
			{Name: "session/created", Role: RoleSessionStart, NodeKind: nodeKindSession},
			{Name: "turn/start", Role: RoleTurnStart, PairWith: "turn/end", NodeKind: nodeKindTurn},
			{Name: "turn/end", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok"},
			{Name: "tool/call", Role: RoleToolStart, PairWith: "tool/result", NodeKind: nodeKindTool},
			{Name: "tool/result", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "step/start", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "step/end", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "user/message", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleUser},
			{Name: "assistant/message", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleAssistantFinal},
			{Name: "agent/pre-step", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tools/pre-execute", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tools/post-execute", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tools/result", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowToolOutcome", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowControlResult", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "AxivowPolicyDecision", Role: RoleDecision, NodeKind: nodeKindPolicy},
		},
	}
}

func piHookProfile() TraceProfile {
	return TraceProfile{
		ID:             "pi-hook",
		AgentProduct:   "pi",
		Family:         "hook",
		Verified:       false,
		Fidelity:       "L3",
		HookSurface:    "cli",
		ProfileVersion: "v1",
		Pairing: PairingStrategy{
			TurnBoundary:    "event_sequence",
			ToolPairing:     "native_id",
			SubagentPairing: "none",
		},
		Events: []ProfileEvent{
			{Name: "session_start", Role: RoleSessionStart, PairWith: "session_shutdown", NodeKind: nodeKindSession},
			{Name: "session_shutdown", Role: RoleSessionEnd, NodeKind: nodeKindSession},
			{Name: "turn_start", Role: RoleTurnStart, PairWith: "turn_end", NodeKind: nodeKindTurn},
			{Name: "turn_end", Role: RoleTurnEnd, NodeKind: nodeKindTurn, EndStatus: "ok"},
			{Name: "tool_call", Role: RoleToolStart, PairWith: "tool_result", NodeKind: nodeKindTool},
			{Name: "tool_result", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "tool_execution_start", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "tool_execution_end", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "user_bash", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "model_select", Role: RolePoint, NodeKind: nodeKindEvent},
			// input 是用户输入后、技能展开前的用户文本（prompt）；turn_start/
			// turn_end 只有轮次序号，没有正文或角色证据，不声明对话角色。
			{Name: "input", Role: RolePoint, NodeKind: nodeKindEvent, MessageRole: MessageRoleUser},
		},
	}
}

func antigravityHookProfile() TraceProfile {
	return TraceProfile{
		ID: "antigravity-hook", AgentProduct: "antigravity", Family: "hook", Fidelity: "L3", ProfileVersion: "v1",
		Pairing: PairingStrategy{ToolPairing: "native_id"},
		Events: []ProfileEvent{
			{Name: "SessionStart", Role: RoleSessionStart, NodeKind: nodeKindSession},
			{Name: "PreInvocation", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PostInvocation", Role: RolePoint, NodeKind: nodeKindEvent},
			{Name: "PreToolUse", Role: RoleToolStart, PairWith: "PostToolUse", NodeKind: nodeKindTool},
			{Name: "PostToolUse", Role: RoleToolEnd, NodeKind: nodeKindTool, EndStatus: "ok"},
			{Name: "Stop", Role: RoleTurnEnd, NodeKind: nodeKindTurn},
			{Name: "AxivowPolicyDecision", Role: RoleDecision, NodeKind: nodeKindPolicy},
		},
	}
}
