package adapter

// HermesExtendedShellEvents lists the additional shell events in Hermes 0.22.5
// plus the 0.23.6 session/curator additions and the 1.0.0 on_tool_start
// observer. Its shell registry explicitly excludes
// transform_api_error_classification.
func HermesExtendedShellEvents() []string {
	return []string{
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
	}
}
