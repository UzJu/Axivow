# OpenClaw Hook 夹具

每个文件是一份完整的桥接信封（`axivow.openclaw.bridge/v1`），用于 `agent/internal/adapter/openclaw` 的解析、标准化、DLP 与决策测试。

| 夹具 | 来源 | 期望输出 |
| --- | --- | --- |
| `session_start.json` | 实机 2026.10.9 | 观察事件，无输出 |
| `session_end.json` | 实机 2026.10.9 | 观察事件，无输出；`sessionFile` 只记录路径 |
| `before_agent_run.json` | 实机 2026.10.9 | allow 时无输出；含策略 deny 时 `{"outcome":"block","reason":"..."}` |
| `llm_input.json` | 实机 2026.10.9 | 观察事件，无输出 |
| `llm_output.json` | 实机 2026.10.9 | 观察事件，无输出 |
| `before_tool_call.json` | 实机 2026.10.9 | allow 无输出；deny 时 `{"block":true,"blockReason":"..."}`；redact 时 `{"params":{...}}` |
| `after_tool_call.json` | 实机 2026.10.9（阻断结果） | 观察事件，无输出；`details.status="blocked"` 作为实际拦截证据 |
| `agent_end.json` | 实机 2026.10.9 | 观察事件，无输出 |
| `message_received.json` | 官方字段，未实机 | 观察事件，无输出 |
| `message_sent.json` | 官方字段，未实机 | 观察事件，无输出；必须检查 `success` |
| `before_compaction.json` | 官方字段，未实机 | 观察事件，无输出 |
| `after_compaction.json` | 官方字段，未实机 | 观察事件，无输出 |
| `subagent_spawned.json` | 官方字段，未实机 | 观察事件，无输出 |
| `subagent_ended.json` | 官方字段；会话删除场景实机观察到同族事件 | 观察事件，无输出 |

夹具中的 session、run、tool ID 与路径均为合成值。真实载荷中的 system prompt、会话正文和凭证不得进入夹具。
