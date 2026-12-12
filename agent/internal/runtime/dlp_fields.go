package runtime

// KnownFieldNames 是 Claude Code Hook/Mods 适配器实际会暴露的字段；未出现的字段
// 会显式标记 not_observed，而不是静默视为已检查。只列出 normalize 确实会产生的
// 字段，避免出现永远 not_observed 的伪覆盖项。其他产品使用 KnownFieldNamesFor。
var KnownFieldNames = []string{
	"prompt", "prompt_id", "tool_name", "tool_input", "tool_response",
	"tool_use_id", "cwd", "scratchpad_dir", "permission_mode", "effort",
	"effort_level", "agent_id", "agent_type", "teammate_name", "team_name",
	"duration_ms", "mcp_server",
	"error", "is_interrupt", "last_assistant_message", "reason",
	"from_model", "to_model", "task_id", "task_subject", "task_description",
	"permission_suggestions", "action", "content",
	"mcp_server_name", "notification_type", "message", "mode", "requested_schema",
	"text_delta", "text_delta_truncated", "message_id", "message_index", "final",
}

// codexKnownFieldNames 是 Codex adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/codex-adapter-hooks.md §4.3。session_id、
// hook_event_name、transcript_path、agent_transcript_path 映射为原生 ID/事件名
// 或只作路径证据，不进入字段表。
var codexKnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "tool_input", "tool_response",
	"cwd", "model", "permission_mode", "turn_id", "source", "reason",
	"trigger", "agent_id", "agent_type", "stop_hook_active",
	"last_assistant_message", "status", "error", "token_usage",
}

// cursorKnownFieldNames 是 Cursor adapter normalize 实际会产生的字段，契约见
// docs/architecture/cursor-adapter-hooks.md §4.4（唯一来源，51 项）。conversation_id/
// session_id/hook_event_name/tool_use_id/tool_call_id/subagent_id 映射为原生 ID 或
// 事件名；cursor_version 映射 ProductVersion；transcript_path/agent_transcript_path/
// user_email 只作路径证据或不采集，均不进入字段表。
var cursorKnownFieldNames = []string{
	"agent_message", "attachments", "command", "composer_mode", "content",
	"context_tokens", "context_usage_percent", "context_window_size", "cwd",
	"description", "duration", "duration_ms", "edits", "error_message",
	"failure_type", "file_path", "final_status", "generation_id", "git_branch",
	"is_background_agent", "is_first_compaction", "is_interrupt",
	"is_parallel_worker", "loop_count", "mcp_server_name", "mcp_server_url",
	"message_count", "messages_to_compact", "model", "model_id", "model_params",
	"modified_files", "output", "parent_conversation_id", "prompt", "reason",
	"result_json", "sandbox", "status", "subagent_model", "subagent_type",
	"summary", "task", "text", "tool_call_count", "tool_input", "tool_name",
	"tool_output", "trigger", "url", "workspace_roots",
}

// kilocodeKnownFieldNames 是 Kilo Code adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/kilocode-adapter-hooks.md §6.1。session_id、event、
// call_id、tool 映射为原生 ID/事件名，不作为普通字段重复上报。
var kilocodeKnownFieldNames = []string{
	"prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
	"cwd", "error", "permission_type", "permission_patterns", "permission_reply",
	"bus_event", "status", "file_path", "command", "arguments", "attachments",
	"agent", "model", "message_id", "plugin_version", "surface",
}

// openclawKnownFieldNames 是 OpenClaw adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/openclaw-adapter-hooks.md §4。sessionId、runId、
// toolCallId 等映射为原生 ID 或进入字段表；sessionFile/transcript 路径只作
// 证据，不读取，也不进入字段表。
var openclawKnownFieldNames = []string{
	"session_key", "agent_id", "run_id", "tool_name", "tool_call_id",
	"tool_input", "tool_result", "tool_status", "tool_denied_reason",
	"prompt", "system_prompt", "history", "messages", "content",
	"from", "to", "channel_id", "account_id", "sender_id", "sender_is_owner",
	"success", "error", "duration_ms", "reason", "message_count", "message_id",
	"model", "provider", "usage", "workspace_dir", "trigger", "sandboxed",
	"output", "child_session_key", "target_session_key", "target_kind", "outcome",
	"tokens_before", "tokens_after", "compacted_count", "transcript_archived",
}

// qoderKnownFieldNames 是 Qoder adapter normalize 实际会产生的字段，契约见
// docs/architecture/qoder-adapter-hooks.md §4.3。两个产品 ID 共用字段集。
var qoderKnownFieldNames = []string{
	"prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
	"mcp_context", "mcp_server_name", "original_request_name", "permission_suggestions",
	"error", "error_type", "error_details", "is_interrupt", "reason",
	"stop_hook_active", "last_assistant_message",
	"source", "file_path", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "title", "details",
	"action", "content", "mode", "url", "elicitation_id", "requested_schema",
	"agent_id", "agent_type", "cwd", "model", "permission_mode",
}

// workbuddyKnownFieldNames 是 WorkBuddy adapter normalize 实际会产生的字段，
// 与 agent/internal/adapter/workbuddy/hook.go 的 KnownFieldNames 逐项、逐序一致
// （契约见 docs/architecture/workbuddy-adapter-hooks.md）。session_id、
// hook_event_name、transcript_path 映射为原生 ID/事件名或只作路径证据，
// 不进入字段表；runtime 不导入 adapter 包，此处为复制维护，一致性由测试固定。
var workbuddyKnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
	"cwd", "permission_mode", "generation_id", "model", "client", "version",
	"source", "reason", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "agent_id", "agent_type",
	"stop_hook_active", "last_assistant_message",
}

// hermesKnownFieldNames 是 Hermes shell hook 载荷实际会暴露的字段。
var hermesKnownFieldNames = []string{
	"prompt", "response", "tool_name", "tool_input", "tool_result",
	"command", "task_id", "turn_id", "tool_call_id", "api_request_id",
	"model", "platform", "sender_id", "parent_session_id",
	"child_session_id", "child_role", "child_goal", "child_summary",
	"child_status", "duration_ms", "status", "error_type",
	"error_message", "completed", "failed", "interrupted",
	"turn_exit_reason", "coding", "attempt", "final_response",
	"changed_paths", "cwd",
}

// clineKnownFieldNames 是 Cline adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/cline-adapter-hooks.md §4.3。hookName、taskId、
// userId 映射为原生事件名/会话 ID 或身份证据，attachments 当前恒为空，
// 都不进入字段表。
var clineKnownFieldNames = []string{
	"prompt", "tool_name", "tool_input", "tool_response", "success",
	"execution_time_ms", "workspace_roots", "cline_version",
	"model_provider", "model_slug", "task_ulid", "initial_task",
	"completion_status", "task_result", "event_timestamp",
}

// deepseekHarnessKnownFieldNames 是 DeepSeek Harness adapter normalize 实际会
// 产生的字段，契约见 docs/architecture/deepseek-harness-adapter-hooks.md §4。
// session_id、agent_id、callId 映射为原生 ID；event/seq/time 只作信封证据，
// 都不进入字段表。
var deepseekHarnessKnownFieldNames = []string{
	"profile", "harness_home", "cwd", "turn", "step", "reason",
	"runtime_id", "source_seq", "native_seq", "native_time",
	"source", "status", "lifecycle_incomplete", "start_observed",
	"ambiguous_live_agents",
	"message_id", "prompt", "source_kind", "output", "content_types",
	"model", "provider", "usage", "interrupted",
	"tool_name", "tool_call_id", "tool_input", "tool_result", "tool_status",
	"error", "message_count", "payload_truncated",
	"action", "would_action", "rule_id",
}

// KnownFieldNamesFor 返回产品 adapter 实际会暴露的字段清单（副本）。
// 未知产品返回 nil：无法确认该产品的字段集合时，不生成 observed/not_observed
// 覆盖声明，避免把未检查的字段伪装成已检查。
func KnownFieldNamesFor(product string) []string {
	switch product {
	case "claude-code":
		return append([]string(nil), KnownFieldNames...)
	case "codex":
		return append([]string(nil), codexKnownFieldNames...)
	case "cursor":
		return append([]string(nil), cursorKnownFieldNames...)
	case "kilocode":
		return append([]string(nil), kilocodeKnownFieldNames...)
	case "openclaw":
		return append([]string(nil), openclawKnownFieldNames...)
	case "qoder", "qoder-cn":
		return append([]string(nil), qoderKnownFieldNames...)
	case "workbuddy":
		return append([]string(nil), workbuddyKnownFieldNames...)
	case "hermes":
		return append([]string(nil), hermesKnownFieldNames...)
	case "cline":
		return append([]string(nil), clineKnownFieldNames...)
	case "deepseek-harness":
		return append([]string(nil), deepseekHarnessKnownFieldNames...)
	default:
		return nil
	}
}

// KnownDetectorCategories 返回内置检测分类清单（排序后的副本）。
// 平台策略可通过 spec.detectors 覆盖或新增分类，规则校验以编译后的
// DetectorSet.Categories() 为准。
func KnownDetectorCategories() []string {
	return DefaultDetectorSet().Categories()
}

// RedactionPlaceholder 生成不可逆脱敏占位符。
func RedactionPlaceholder(category string) string { return "[已脱敏:" + category + "]" }
