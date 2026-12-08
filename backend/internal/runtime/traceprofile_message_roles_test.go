package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTraceProfileMessageRoles(t *testing.T) {
	cases := []struct {
		product string
		event   string
		role    string
	}{
		{"claude-code", "UserPromptSubmit", MessageRoleUser},
		{"claude-code", "MessageDisplay", MessageRoleAssistantDelta},
		{"claude-code", "Stop", MessageRoleAssistantFinal},
		{"codex", "UserPromptSubmit", MessageRoleUser},
		{"codex", "Stop", MessageRoleAssistantFinal},
		{"cursor", "beforeSubmitPrompt", MessageRoleUser},
		{"cursor", "afterAgentResponse", MessageRoleAssistantFinal},
		{"cline", "UserPromptSubmit", MessageRoleUser},
		{"cline", "TaskComplete", MessageRoleAssistantFinal},
		{"qoder", "UserPromptSubmit", MessageRoleUser},
		{"qoder", "Stop", MessageRoleAssistantFinal},
		{"qoder-cn", "UserPromptSubmit", MessageRoleUser},
		{"qoder-cn", "Stop", MessageRoleAssistantFinal},
		{"hermes", "pre_llm_call", MessageRoleUser},
		{"hermes", "post_llm_call", MessageRoleAssistantFinal},
		{"openclaw", "before_agent_run", MessageRoleUser},
		{"openclaw", "llm_output", MessageRoleAssistantFinal},
		{"workbuddy", "UserPromptSubmit", MessageRoleUser},
		{"workbuddy", "Stop", MessageRoleAssistantFinal},
		{"kilocode", "chat.message", MessageRoleUser},
		{"deepseek-harness", "user/message", MessageRoleUser},
		{"deepseek-harness", "assistant/message", MessageRoleAssistantFinal},
		{"pi", "input", MessageRoleUser},
	}
	for _, tc := range cases {
		_, event, ok := LookupEvent(ProfilesFor(tc.product), tc.event)
		if !ok {
			t.Fatalf("%s/%s: event not registered", tc.product, tc.event)
		}
		if event.MessageRole != tc.role {
			t.Fatalf("%s/%s: message_role = %q, want %q", tc.product, tc.event, event.MessageRole, tc.role)
		}
	}
}

// TestTraceProfileMessageRolesExactSet 固定每个 Profile 的对话角色集合：
// 除显式列出的 user/assistant 事件外，其余观察事件不得被标注角色，避免把
// 普通观测事件误投影成对话消息。
func TestTraceProfileMessageRolesExactSet(t *testing.T) {
	want := map[string]string{
		"claude-code-hook/UserPromptSubmit":     MessageRoleUser,
		"claude-code-hook/Stop":                 MessageRoleAssistantFinal,
		"claude-code-hook/MessageDisplay":       MessageRoleAssistantDelta,
		"claude-code-mods/prompt.submit":        MessageRoleUser,
		"claude-code-mods/ModsPromptSubmit":     MessageRoleUser,
		"codex-hook/UserPromptSubmit":           MessageRoleUser,
		"codex-hook/Stop":                       MessageRoleAssistantFinal,
		"qoder-hook/UserPromptSubmit":           MessageRoleUser,
		"qoder-hook/Stop":                       MessageRoleAssistantFinal,
		"qoder-cn-hook/UserPromptSubmit":        MessageRoleUser,
		"qoder-cn-hook/Stop":                    MessageRoleAssistantFinal,
		"openclaw-hook/before_agent_run":        MessageRoleUser,
		"openclaw-hook/llm_output":              MessageRoleAssistantFinal,
		"workbuddy-hook/UserPromptSubmit":       MessageRoleUser,
		"workbuddy-hook/Stop":                   MessageRoleAssistantFinal,
		"hermes-hook/pre_llm_call":              MessageRoleUser,
		"hermes-hook/post_llm_call":             MessageRoleAssistantFinal,
		"cursor-hook/beforeSubmitPrompt":        MessageRoleUser,
		"cursor-hook/afterAgentResponse":        MessageRoleAssistantFinal,
		"cline-hook/UserPromptSubmit":           MessageRoleUser,
		"cline-hook/TaskComplete":               MessageRoleAssistantFinal,
		"kilocode-hook/chat.message":            MessageRoleUser,
		"deepseek-harness-v2/user/message":      MessageRoleUser,
		"deepseek-harness-v2/assistant/message": MessageRoleAssistantFinal,
		"deepseek-harness/user/message":         MessageRoleUser,
		"deepseek-harness/assistant/message":    MessageRoleAssistantFinal,
		"pi-hook/input":                         MessageRoleUser,
	}
	got := map[string]string{}
	for _, product := range traceProfileProducts {
		for _, profile := range ProfilesFor(product) {
			for _, event := range profile.Events {
				if event.MessageRole != "" {
					key := profile.ID + "/" + event.Name
					if _, exists := got[key]; exists {
						t.Fatalf("duplicate profile event %s", key)
					}
					got[key] = event.MessageRole
				}
			}
		}
	}
	for key, role := range want {
		if got[key] != role {
			t.Fatalf("%s: message_role = %q, want %q", key, got[key], role)
		}
	}
	for key, role := range got {
		if _, ok := want[key]; !ok {
			t.Fatalf("unexpected message_role %q on %s", role, key)
		}
	}
}

// TestTraceProfileObservationEventsHaveNoMessageRole 明确记录哪些事件因为
// 语义或字段证据不足而保持无对话角色，防止后续误标。
func TestTraceProfileObservationEventsHaveNoMessageRole(t *testing.T) {
	cases := []struct {
		product string
		event   string
		reason  string
	}{
		// Cursor stop 只有 status/loop_count，没有助手正文。
		{"cursor", "stop", "无正文"},
		{"cursor", "preToolUse", "工具事件"},
		// OpenClaw message_received/message_sent 实机载荷未验证，message_sent
		// 不保证是助手最终回复。
		{"openclaw", "message_received", "未验证载荷"},
		{"openclaw", "message_sent", "未验证载荷"},
		{"openclaw", "llm_input", "模型请求而非消息"},
		{"openclaw", "agent_end", "轮次结束"},
		// 2026.4.x 兼容观察点：载荷与触发次数未实机验证，不声明用户消息角色。
		{"openclaw", "before_agent_start", "旧版观察点，未验证载荷"},
		{"openclaw", "before_prompt_build", "旧版观察点，未验证载荷"},
		// Hermes pre_verify.final_response 是校验门，避免与 post_llm_call 重复。
		{"hermes", "pre_verify", "校验门"},
		{"hermes", "pre_tool_call", "工具事件"},
		// Cline TaskStart/TaskCancel 不携带可直接展示的助手正文。
		{"cline", "TaskStart", "任务开始"},
		{"cline", "TaskCancel", "中断结束"},
		// Kilo 没有注册助手消息事件；工具事件与命令事件不是对话消息。
		{"kilocode", "tool.execute.before", "工具事件"},
		{"kilocode", "tool.execute.after", "工具事件"},
		{"kilocode", "command.execute.before", "命令事件"},
		// Pi turn_start/turn_end 只有轮次序号，没有正文或角色证据。
		{"pi", "turn_start", "无正文"},
		{"pi", "turn_end", "无正文"},
		{"pi", "user_bash", "用户 shell 命令"},
		// DeepSeek Harness 的 turn/工具/步骤事件不是消息；assistant/message
		// 在 v2/v1 两个 Profile 中都已声明。
		{"deepseek-harness", "turn/start", "轮次开始"},
		{"deepseek-harness", "tool/call", "工具事件"},
		{"deepseek-harness", "agent/pre-step", "模型请求"},
		// Qoder StopFailure 的中断文案不作为助手最终回复。
		{"qoder", "StopFailure", "错误结束"},
	}
	for _, tc := range cases {
		_, event, ok := LookupEvent(ProfilesFor(tc.product), tc.event)
		if !ok {
			t.Fatalf("%s/%s: event not registered", tc.product, tc.event)
		}
		if event.MessageRole != "" {
			t.Fatalf("%s/%s: must stay without message_role (%s), got %q", tc.product, tc.event, tc.reason, event.MessageRole)
		}
	}
}

func TestModsPromptSubmitRegisteredForStoredEvents(t *testing.T) {
	profiles := ProfilesFor("claude-code")
	profile, event, ok := LookupEvent(profiles, "ModsPromptSubmit")
	if !ok {
		t.Fatal("ModsPromptSubmit must be registered so stored Mods sessions stay in the graph")
	}
	if profile.Family != "mods" || event.Role != RolePoint {
		t.Fatalf("unexpected ModsPromptSubmit declaration: profile=%+v event=%+v", profile, event)
	}
	if event.MessageRole != MessageRoleUser {
		t.Fatalf("ModsPromptSubmit message_role = %q, want %q", event.MessageRole, MessageRoleUser)
	}
	if !HasEvent(profile, "prompt.submit") {
		t.Fatal("legacy prompt.submit declaration must remain")
	}
}

func TestProjectEventsNonSensitiveStripsTextDelta(t *testing.T) {
	in := []StoredEvent{{
		EventID:    "e1",
		Normalized: json.RawMessage(`{"text_delta":"assistant text","prompt_id":"p1"}`),
	}}
	out := ProjectEvents(in, false)
	var fields map[string]any
	if err := json.Unmarshal(out[0].Normalized, &fields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := fields["text_delta"]; ok {
		t.Fatalf("text_delta must be stripped without runtime:read_sensitive: %+v", fields)
	}
	if fields["prompt_id"] != "p1" {
		t.Fatalf("non-sensitive metadata must be kept: %+v", fields)
	}
}

func TestSummarizePromptCollapsesAndBounds(t *testing.T) {
	if got := SummarizePrompt("  hello\n\t world  "); got != "hello world" {
		t.Fatalf("whitespace collapse = %q", got)
	}
	long := strings.Repeat("安", 120)
	got := SummarizePrompt(long)
	runes := []rune(got)
	if len(runes) != sessionTitleMaxRunes {
		t.Fatalf("title runes = %d, want %d", len(runes), sessionTitleMaxRunes)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated title must end with ellipsis: %q", got)
	}
	if got := SummarizePrompt("   "); got != "" {
		t.Fatalf("blank prompt = %q, want empty", got)
	}
}
