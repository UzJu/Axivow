# Qoder Hook 测试夹具

每个文件对应契约事件目录中的一个官方事件（`docs/architecture/qoder-adapter-hooks.md` §2），
字段名保持官方原文，值为合成的虚构内容，不含真实凭据。

| 夹具 | 事件 | 期望输出（策略命中时） |
| --- | --- | --- |
| `session_start.json` | SessionStart | 空（观察） |
| `session_end.json` | SessionEnd | 空（观察） |
| `user_prompt_submit.json` | UserPromptSubmit | `{"decision":"deny","reason":...}` |
| `pre_tool_use.json` | PreToolUse | `hookSpecificOutput.permissionDecision:"deny"`，或 redact 时 `allow`+`updatedInput` |
| `post_tool_use.json` | PostToolUse | 空（观察） |
| `post_tool_use_failure.json` | PostToolUseFailure | 空（观察） |
| `permission_request.json` | PermissionRequest | `hookSpecificOutput.decision.behavior:"deny"` |
| `permission_denied.json` | PermissionDenied | 空（观察） |
| `stop.json` | Stop | 空（观察） |
| `stop_failure.json` | StopFailure | 空（观察） |
| `subagent_start.json` | SubagentStart | 空（观察） |
| `subagent_stop.json` | SubagentStop | 空（观察） |
| `pre_compact.json` | PreCompact | 空（观察） |
| `post_compact.json` | PostCompact | 空（观察） |
| `notification.json` | Notification | 空（观察） |
| `config_change.json` | ConfigChange | 空（观察） |
| `elicitation.json` | Elicitation | 空（观察） |
| `elicitation_result.json` | ElicitationResult | 空（观察） |

所有 `hookSpecificOutput` 输出都必须包含 `hookEventName`；`UserPromptSubmit` 只使用
顶层 `decision:"deny"`（`"block"` 在 Qoder 中不会阻断）。
