# Cursor Hook 测试夹具

本目录每个文件是一个 Cursor command hook 的 stdin 完整样例，对应官方 21 个事件之一。字段名保持官方原文；值为可读的虚构数据，不含真实凭据、真实用户信息、真实主机名或真实会话内容。

契约来源：[`docs/architecture/cursor-adapter-hooks.md`](../../../../../../docs/architecture/cursor-adapter-hooks.md)。

## 1. 夹具清单与期望输出

期望输出类别只有四种：**空输出**（stdout 0 字节）、**deny**、**continue:false**、**allow+updated_input**。reason/message 文本来自策略，测试应断言结构与取值字段，不绑定固定文案。

| 夹具 | 事件 | 控制点 | 默认 golden（策略命中） | 无规则 / Observe |
| --- | --- | --- | --- | --- |
| `session_start.json` | `sessionStart` | Observe | 空输出 | 空输出 |
| `session_end.json` | `sessionEnd` | Observe | 空输出 | 空输出 |
| `pre_tool_use.json` | `preToolUse` | 同步 deny + 改写 | deny，见 1.1 | 空输出 |
| `post_tool_use.json` | `postToolUse` | Observe | 空输出 | 空输出 |
| `post_tool_use_failure.json` | `postToolUseFailure` | Observe | 空输出 | 空输出 |
| `subagent_start.json` | `subagentStart` | 同步 deny | deny，见 1.2 | 空输出 |
| `subagent_stop.json` | `subagentStop` | Observe | 空输出 | 空输出 |
| `before_shell_execution.json` | `beforeShellExecution` | 同步 deny | deny，见 1.2 | 空输出 |
| `after_shell_execution.json` | `afterShellExecution` | Observe | 空输出 | 空输出 |
| `before_mcp_execution.json` | `beforeMCPExecution` | 同步 deny | deny，见 1.2 | 空输出 |
| `after_mcp_execution.json` | `afterMCPExecution` | Observe | 空输出 | 空输出 |
| `before_read_file.json` | `beforeReadFile` | 同步 deny | deny，见 1.2 | 空输出 |
| `after_file_edit.json` | `afterFileEdit` | Observe | 空输出 | 空输出 |
| `before_submit_prompt.json` | `beforeSubmitPrompt` | 同步 continue | `continue:false`，见 1.4 | 空输出 |
| `pre_compact.json` | `preCompact` | Observe | 空输出 | 空输出 |
| `stop.json` | `stop` | Observe | 空输出 | 空输出 |
| `after_agent_response.json` | `afterAgentResponse` | Observe | 空输出 | 空输出 |
| `after_agent_thought.json` | `afterAgentThought` | Observe | 空输出 | 空输出 |
| `before_tab_file_read.json` | `beforeTabFileRead` | 同步 deny | deny，见 1.3 | 空输出 |
| `after_tab_file_edit.json` | `afterTabFileEdit` | Observe | 空输出 | 空输出 |
| `workspace_open.json` | `workspaceOpen` | Observe | 空输出 | 空输出 |

所有输出在退出码 0 下写出；Axivow 永不使用退出码 2。stdout 为空表示“无意见/放行”。

### 1.1 `pre_tool_use.json` 的 golden 变体

同一份 stdin 可产生不同输出：

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 无规则 / 策略 allow / Observe | 空输出 | （0 字节） |
| 策略 deny | deny | `{"permission":"deny","user_message":"<policy reason>"}` |
| 策略 redact，`tool_name` 为 `Shell` 且 `tool_input.command` 为 string | allow+updated_input | `{"permission":"allow","updated_input":{"command":"grep -rn '[已脱敏:api_key]' src/","description":"Search tracked sources for API keys","timeout_ms":120000}}` |
| 策略 redact，但缺 string `command`，或其他工具 `tool_input` 非对象 | deny | reason 说明无法安全改写 |
| 策略 redact，但 `updated_input` 序列化失败 | deny | 显式 deny，不得输出空或半截 JSON |

`updated_input` 必须是完整参数对象，保留未被改写的字段（上例保留了夹具中的 `description` 与 `timeout_ms`）；只有 `preToolUse` 输出 `updated_input`。Axivow 不输出 `ask`。

### 1.2 权限类 deny golden

适用于 `subagent_start.json`、`before_shell_execution.json`、`before_mcp_execution.json`、`before_read_file.json`：

```json
{"permission":"deny","user_message":"<policy reason>"}
```

不输出 `agent_message`；除 `preToolUse` 的 redact 外不输出 `allow`。

### 1.3 `before_tab_file_read.json` 的 golden

官方输出只有 `permission`，没有 `user_message`：

```json
{"permission":"deny"}
```

策略原因只写入 spool，不写入 stdout；不得添加官方未提供的字段。

### 1.4 `before_submit_prompt.json` 的 golden

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 策略 deny | continue:false | `{"continue":false,"user_message":"<policy reason>"}` |
| 其他 | 空输出 | （0 字节） |

`beforeSubmitPrompt` 只能整条阻止，不能改写 `prompt`。

### 1.5 不使用的事件输出

以下事件官方提供输出字段，但 Axivow 一律输出空：

- `postToolUse`：不输出 `updated_mcp_tool_output`、`additional_context`。
- `postToolUseFailure`：不输出 `additional_context`。
- `subagentStop`、`stop`：不输出 `followup_message`。
- `sessionStart`：不输出 `env`、`additional_context`、`continue`、`user_message`。
- `preCompact`：不输出 `user_message`。
- `workspaceOpen`：不输出 `pluginPaths`。

## 2. 公共字段与事件字段

完整字段表（类型、必填性、是否进入 `RuntimeEvent.Fields`、是否进入 `KnownFieldNamesFor("cursor")`）见契约文档 [§4](../../../../../../docs/architecture/cursor-adapter-hooks.md#4-stdin-字段)。夹具层面的约定：

- 除 `workspace_open.json` 外，每个夹具都带公共字段：`conversation_id`、`generation_id`、`model`、`model_id`、`model_params`、`hook_event_name`、`cursor_version`、`workspace_roots`、`user_email`、`transcript_path`。
- `workspace_open.json` 只有 `hook_event_name`、`cursor_version`、`workspace_roots`、`user_email`，验证官方省略规则。
- 可选字段也写入，以覆盖解析路径：`model_id`、`model_params`、`composer_mode`、`git_branch`、`error_message`、`duration_ms`（`afterAgentThought`）。
- `transcript_path` 与 `agent_transcript_path` 只是虚构路径，**不读取文件内容**；`user_email` 是虚构地址，adapter **不采集、不上报**。
- `pre_tool_use.json`、`post_tool_use.json`、`post_tool_use_failure.json` 共用 `tool_use_id` 与 `generation_id`，供配对测试使用。
- `subagent_start.json` 的 `parent_conversation_id` 与公共 `conversation_id` 相同，`tool_call_id` 映射 `NativeToolID`。
- `before_mcp_execution.json` 采用 HTTP/SSE server 形态（`url` + `mcp_server_url`）；官方 stdio 形态的 `command` 字段不写入同一夹具，需要时在测试内复制并替换。

## 3. 使用约定

- Task 后续用这些夹具覆盖解析、normalize、决策写出；策略由测试构造，不写进夹具。
- 需要验证可选字段缺失、`null`、未知字段保留、`failClosed` 或 `updated_input` 失败路径时，在测试内复制并改写夹具，不新增夹具文件。
- 需要验证 `null` 处理时，复用 `session_end.json` 的 `error_message: null`；不得把 `null` 当作已观察字段。
- 端到端测试从本目录读取 `pre_tool_use.json`，断言 deny JSON 与 spool 记录；`before_submit_prompt.json` 断言 `continue:false`。
- 夹具不与 `agent/internal/adapter/codex/testdata/hooks/` 共享：两个产品的事件名、字段名与输出契约不同。
