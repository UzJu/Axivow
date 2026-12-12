package runtime

import "testing"

// 真实客户端验证中观察到：Agent 的事件目录（agent/internal/runtime/catalog.go）
// 注册的事件如果没在 Backend Profile 声明，会全部落入“尚未识别”。本测试按
// 产品抽查 Agent 实际注册、但曾经缺失于 Profile 的事件名。
func TestProfilesDeclareRegisteredAgentEvents(t *testing.T) {
	cases := map[string][]string{
		"claude-code": {"PreSkillShellCommand"},
		"codex":       {"PreModelRequest", "PostModelRequest"},
		"kilocode": {
			"event.session.status",
			"event.file.watcher.updated",
			"event.command.executed",
			"experimental.session.compacting",
		},
		"hermes": {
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
			"post_compaction",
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
		},
		"deepseek-harness": {"AxivowControlResult"},
	}
	for product, names := range cases {
		profiles := ProfilesFor(product)
		for _, name := range names {
			if _, _, ok := LookupEvent(profiles, name); !ok {
				t.Errorf("%s Profile 缺少 Agent 已注册事件 %q", product, name)
			}
		}
	}
}
