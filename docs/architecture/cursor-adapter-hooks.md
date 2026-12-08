# Cursor Hook Adapter 契约

- 状态：契约基线，Task 1 冻结
- 日期：2026-10-31
- 范围：Axivow Endpoint Agent 的 `cursor` adapter 接入 Cursor Agent Hooks 的事件目录、matcher 语义、stdin 字段、输出契约、失败语义、安装来源与信任模型、版本门槛。
- 上游事实来源：[Cursor Agent Hooks 官方文档](https://cursor.com/docs/agent/hooks)、[Cursor Third-Party Hooks 官方文档](https://cursor.com/docs/reference/third-party-hooks)（两者均于 2026-10-31 抓取核对）。
- 测试夹具：`agent/internal/adapter/cursor/testdata/hooks/`（逐夹具 golden 输出见同目录 [`README.md`](../../agent/internal/adapter/cursor/testdata/hooks/README.md)）。

本文档是后续 Cursor hook 实现（解析、normalize、决策输出、安装、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

Cursor Hooks 当前为 **beta**。本文只把官方文档明确写出的行为写成契约；社区报告与本机静态分析结论一律放入第 8 节，不得作为实现依据。实现时（而非本文撰写时）必须重新对照官方页面核实。

## 1. 版本门槛与运行表面

| 项 | 结论 | 依据 |
| --- | --- | --- |
| Hooks 引入 | Cursor 1.7（2025-09-29），状态为 beta | 官方 [changelog 1-7](https://cursor.com/changelog/1-7) |
| `hooks.json` schema 版本 | 顶层 `version` 必填，正整数字段，取值使用 `1` | 官方文档 |
| Axivow 最低版本 | `3.0.0`；低于门槛或无法探测时不写 `hooks.json` | Axivow 产品决策（见下方说明） |
| 配置文件 | 文件名 `hooks.json`，顶层 `version` + `hooks` 对象 | 官方文档 |
| 条目选项 | `command` 必填；`type` 取 `command`/`prompt`；`timeout` 单位为秒；`loop_limit` 默认 `5`；`failClosed` 默认 `false`；`matcher` 为正则，空串或 `*` 匹配全部 | 官方文档 |
| 平台证据 | 官方只给出配置路径（macOS `/Library/Application Support/Cursor/hooks.json`、Linux/WSL `/etc/cursor/hooks.json`、Windows `C:\ProgramData\Cursor\hooks.json`）；逐表面支持度未给出完整矩阵，统一标 `unknown` | 官方文档（路径） |
| 云代理 | 加载项目 hooks，不加载用户级 `~/.cursor/hooks.json` | 官方文档 |

`3.0.0` 是 Axivow 自身的可用性门槛，不是官方声明的最低版本；官方只要求 `hooks.json` 带合法的 `version`。门槛含义：

- 版本 `< 3.0.0` 或无法探测：`hook:runtime`、`hook:install:project`、`hook:install:user` 均为 `unsupported` / `unknown`，不写 `hooks.json`，不注册事件。
- 版本 `>= 3.0.0`：按本文事件目录与逐事件能力表上报；表面无法区分 Desktop/CLI 时统一返回 `unknown`，不得以某一表面代表其他表面。
- 收到首个 hook 事件前，`hook:runtime` 保持 `pending_review`；项目级安装额外上报 `hook:workspace_trust`。

## 2. 事件目录

只注册官方文档列出的 21 个事件。事件名使用官方 camelCase，作为 `hooks.json` 的事件键与 stdin `hook_event_name` 的取值。不同产品的事件名不互译：策略必须同时限定 `scope.products: ["cursor"]` 与 Cursor 原生事件名。

| 事件 | matcher 匹配值（官方） | Axivow 控制点 | 可阻断 | 可改写输入 | 说明 |
| --- | --- | --- | --- | --- | --- |
| `sessionStart` | 官方未列出 | Observe | 否 | 否 | fire-and-forget；允许 `env`/`additional_context`，Axivow 不输出 |
| `sessionEnd` | 官方未列出 | Observe | 否 | 否 | fire-and-forget；无输出字段 |
| `preToolUse` | 工具类型：`Shell`/`Read`/`Write`/`Grep`/`Delete`/`Task`/`MCP:<tool_name>` | 同步 deny + 改写 | 是 | 是（`updated_input`） | 唯一支持输入改写的事件 |
| `postToolUse` | 同上 | Observe | 否 | 否 | 仅观察；不输出 `updated_mcp_tool_output` |
| `postToolUseFailure` | 同上 | Observe | 否 | 否 | 仅观察 |
| `subagentStart` | 子 Agent 类型：`generalPurpose`/`explore`/`shell` 等 | 同步 deny | 是 | 否 | 权限类 hook；`ask` 按 `deny` 处理 |
| `subagentStop` | 同 `subagentStart` | Observe | 否 | 否 | 不输出 `followup_message` |
| `beforeShellExecution` | 完整 shell 命令字符串 | 同步 deny | 是 | 否 | 无 `updated_input` |
| `afterShellExecution` | 同 `beforeShellExecution` | Observe | 否 | 否 | 无输出字段 |
| `beforeMCPExecution` | 官方未列出 | 同步 deny | 是 | 否 | 无 `updated_input` |
| `afterMCPExecution` | 官方未列出 | Observe | 否 | 否 | 无输出字段 |
| `beforeReadFile` | `Read` | 同步 deny | 是 | 否 | 官方列出 `content`；Axivow 不把未检查内容当作安全 |
| `afterFileEdit` | `Write` | Observe | 否 | 否 | 无输出字段 |
| `beforeSubmitPrompt` | `UserPromptSubmit` | 同步 continue | 是 | 否 | 用 `continue:false` 整条阻止，不能改写 |
| `preCompact` | 官方未列出 | Observe | 否 | 否 | 观察性事件，不能改变压缩结果 |
| `stop` | `Stop` | Observe | 否 | 否 | 不输出 `followup_message` |
| `afterAgentResponse` | `AgentResponse` | Observe | 否 | 否 | 无输出字段 |
| `afterAgentThought` | `AgentThought` | Observe | 否 | 否 | 无输出字段 |
| `beforeTabFileRead` | `TabRead` | 同步 deny | 是 | 否 | Tab 补全读取 |
| `afterTabFileEdit` | `TabWrite` | Observe | 否 | 否 | 无输出字段 |
| `workspaceOpen` | 官方未列出 | Observe | 否 | 否 | 应用生命周期事件，不属于 Agent 会话；不输出 `pluginPaths` |

同步控制点共 7 个：`preToolUse`、`subagentStart`、`beforeShellExecution`、`beforeMCPExecution`、`beforeReadFile`、`beforeTabFileRead`、`beforeSubmitPrompt`。其中只有 `preToolUse` 支持改写输入。其余 14 个事件只 Observe。

### 2.1 Trace 与会话回放的折叠规则

`preToolUse` 对每个工具触发；`beforeShellExecution`、`beforeMCPExecution`、`beforeReadFile` 会在同一次调用上额外触发（官方文档未逐条声明叠加关系，社区实现一致按“叠加”处理）。Backend Trace Profile 把这些专用事件声明为通用事件的别名（`alias_of`），投影时折叠为一次调用：

- `beforeShellExecution`/`afterShellExecution`、`beforeMCPExecution`/`afterMCPExecution` 是 `preToolUse`/`postToolUse` 的附加来源。两族事件同时到达（任意先后顺序）只生成一个工具项与一个工具区间；重复的结束事件作为附加证据挂在同一项上，不产生“结果未观测”幽灵项。
- `beforeReadFile` 只补充 `preToolUse`（Read）。Cursor 没有 `afterReadFile`，`afterFileEdit` 是编辑完成的观察点，**不得**与 `beforeReadFile` 配对，否则每次读文件都会留下未配对工具项。`afterFileEdit` 在 Trace 中保持 point，不单独成为工具项。
- 只交付专用事件的表面（例如只触发 `beforeShellExecution` 的 CLI）仍由专用开始/结束事件独立成项，工具名显示为 `Shell`/`Read`。
- 别名折叠依赖 Profile 的 `alias_of`/`pair_with` 声明，不改写原生事件、不合并事件记录；原始事件仍逐条可查。

事件目录、策略事件名校验与安装条目都只接受上表 21 个事件。策略引用其他名称必须得到明确的“未支持事件”解析错误，不得静默忽略。

## 3. matcher 语义

- matcher 是正则字符串；省略、空串 `""` 或 `"*"` 都匹配该事件的全部发生。
- 官方给出的匹配字段：
  - `preToolUse`、`postToolUse`、`postToolUseFailure`：工具类型（`Shell`、`Read`、`Write`、`Grep`、`Delete`、`Task`、`MCP:<tool_name>`）。
  - `subagentStart`、`subagentStop`：子 Agent 类型（`generalPurpose`、`explore`、`shell` 等）。
  - `beforeShellExecution`、`afterShellExecution`：完整命令字符串。
  - `beforeReadFile`：`Read`；`afterFileEdit`：`Write`；`beforeTabFileRead`：`TabRead`；`afterTabFileEdit`：`TabWrite`。
  - `beforeSubmitPrompt`：`UserPromptSubmit`；`stop`：`Stop`；`afterAgentResponse`：`AgentResponse`；`afterAgentThought`：`AgentThought`。
- 官方未列出匹配字段的事件：`sessionStart`、`sessionEnd`、`beforeMCPExecution`、`afterMCPExecution`、`preCompact`、`workspaceOpen`。Axivow 按“matcher 不参与匹配、事件照常触发”处理；能力表对此标 `unknown`，实机确认后回填。
- matcher 匹配值不等于事件体内字段：`preToolUse` 的 matcher 看工具类型，Axivow 的 Bash/文件判定必须看事件体 `tool_name` 与 `tool_input`，不能从 matcher 反推。
- 官方说明同事件的所有匹配 hook 都会执行并合并响应；执行顺序与并发性官方未说明（`unknown`），Axivow 只承诺自身输出的决策生效，不假设执行顺序。

## 4. stdin 字段

### 4.1 公共字段

Cursor 向每个 command hook 的 stdin 写一个 JSON 对象。公共字段如下；`workspaceOpen` 为例外（见 4.2）。

| 字段 | 类型 | 必填 | 进入 `RuntimeEvent.Fields` | 进入 `KnownFieldNamesFor("cursor")` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `conversation_id` | string | 必填（`workspaceOpen` 无） | 否 | 否 | 映射 `NativeSessionID`；跨轮稳定 |
| `generation_id` | string | 必填（`workspaceOpen` 无） | 是 | 是 | 每条用户消息变化；只上报，不用于跨事件配对 |
| `model` | string | 必填（`workspaceOpen` 无） | 是 | 是 | 当前模型 |
| `model_id` | string | 可选 | 是 | 是 | 模型标识；官方标注可选 |
| `model_params` | array<{id,value}> | 可选 | 是 | 是 | 模型参数；按数组原样上报 |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName` |
| `cursor_version` | string | 必填 | 否 | 否 | 映射 `RuntimeEvent.ProductVersion` |
| `workspace_roots` | string[] | 必填 | 是 | 是 | 工作区根列表；用于工作区身份 |
| `user_email` | string \| null | 官方列出 | 否 | 否 | **不采集、不记录、不打日志**；写入 Raw 前从原始载荷显式剔除该字段，其余内容由 DLP 统一处理 |
| `transcript_path` | string \| null | 官方列出 | 否 | 否 | **不读取文件内容**；只保留 Raw 中的路径证据，不承诺检查 |
| `session_id` | string | 3.2.16+ 出现；可缺失 | 否 | 否 | 缺失时 `NativeSessionID` 退回 `conversation_id`，字段覆盖标 `unknown`；两者都存在时以 `conversation_id` 为准 |

`model`、`model_id`、`model_params` 在部分事件的官方字段表里被重复列出，统一按公共字段处理，不重复计入事件附加字段。

### 4.2 事件附加字段

除 `workspaceOpen` 外，每个事件都带 4.1 的公共字段。`workspaceOpen` 只接收 `hook_event_name`、`cursor_version`、`workspace_roots`、`user_email`，不接收 `conversation_id`、`generation_id`、`model`、`session_id`、`transcript_path`。

必填性只按官方文档标注：官方标注可选（optional）的记为“可选”，其余记为“必填”；官方没有标注必填性的内容型字段按“必填（官方未标注可选）”处理。

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- | --- |
| `sessionStart` | `session_id` | string | 3.2.16+ 出现，可缺失 | 否 | 否 | 缺失时 `NativeSessionID` 退回 `conversation_id`，字段覆盖标 `unknown` |
| `sessionStart` | `is_background_agent` | bool | 必填 | 是 | 是 | 后台 Agent 标记 |
| `sessionStart` | `composer_mode` | string | 可选 | 是 | 是 | 输入模式 |
| `sessionEnd` | `session_id` | string | 3.2.16+ 出现，可缺失 | 否 | 否 | 缺失时 `NativeSessionID` 退回 `conversation_id`，字段覆盖标 `unknown` |
| `sessionEnd` | `reason` | string | 必填 | 是 | 是 | `completed`/`aborted`/`error`/`window_close`/`user_close` |
| `sessionEnd` | `duration_ms` | number | 必填 | 是 | 是 | 会话时长 |
| `sessionEnd` | `is_background_agent` | bool | 必填 | 是 | 是 | 后台 Agent 标记 |
| `sessionEnd` | `final_status` | string | 必填 | 是 | 是 | 结束状态 |
| `sessionEnd` | `error_message` | string \| null | 可选 | 是 | 是 | 仅出错时存在；null 不产生字段 |
| `preToolUse` | `tool_name` | string | 必填 | 是 | 是 | 工具类型 |
| `preToolUse` | `tool_input` | object | 必填 | 是 | 是 | 原始参数；改写时必须完整回写 |
| `preToolUse` | `tool_use_id` | string | 必填 | 否 | 否 | 映射 `NativeToolID` |
| `preToolUse` | `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `preToolUse` | `agent_message` | string | 必填（官方未标注可选） | 是 | 是 | Agent 侧消息 |
| `postToolUse` | `tool_name` | string | 必填 | 是 | 是 | 工具类型 |
| `postToolUse` | `tool_input` | object | 必填 | 是 | 是 | 原始参数 |
| `postToolUse` | `tool_output` | 官方未标注 | 必填 | 是 | 是 | 工具输出；夹具按 string |
| `postToolUse` | `tool_use_id` | string | 必填 | 否 | 否 | 与 `preToolUse` 配对 |
| `postToolUse` | `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `postToolUse` | `duration` | number | 必填 | 是 | 是 | 官方未标注单位 |
| `postToolUseFailure` | `tool_name` | string | 必填 | 是 | 是 | 工具类型 |
| `postToolUseFailure` | `tool_input` | object | 必填 | 是 | 是 | 原始参数 |
| `postToolUseFailure` | `tool_use_id` | string | 必填 | 否 | 否 | 映射 `NativeToolID` |
| `postToolUseFailure` | `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `postToolUseFailure` | `error_message` | string | 必填 | 是 | 是 | 失败原因 |
| `postToolUseFailure` | `failure_type` | string | 必填 | 是 | 是 | `error`/`timeout`/`permission_denied` |
| `postToolUseFailure` | `duration` | number | 必填 | 是 | 是 | 官方未标注单位 |
| `postToolUseFailure` | `is_interrupt` | bool | 必填 | 是 | 是 | 是否被中断 |
| `subagentStart` | `subagent_id` | string | 必填 | 否 | 否 | 映射 `NativeAgentID` |
| `subagentStart` | `subagent_type` | string | 必填 | 是 | 是 | 子 Agent 类型 |
| `subagentStart` | `task` | string | 必填 | 是 | 是 | 任务描述 |
| `subagentStart` | `parent_conversation_id` | string | 必填 | 是 | 是 | 父会话 |
| `subagentStart` | `tool_call_id` | string | 必填 | 否 | 否 | `NativeToolID`（无 `tool_use_id` 时） |
| `subagentStart` | `subagent_model` | string | 必填 | 是 | 是 | 子 Agent 模型 |
| `subagentStart` | `is_parallel_worker` | bool | 必填 | 是 | 是 | 并行 worker 标记 |
| `subagentStart` | `git_branch` | string | 可选 | 是 | 是 | 当前分支 |
| `subagentStop` | `subagent_type` | string | 必填 | 是 | 是 | 子 Agent 类型 |
| `subagentStop` | `status` | string | 必填 | 是 | 是 | `completed`/`error`/`aborted` |
| `subagentStop` | `task` | string | 必填 | 是 | 是 | 任务描述 |
| `subagentStop` | `description` | string | 必填 | 是 | 是 | 任务描述 |
| `subagentStop` | `summary` | string | 必填 | 是 | 是 | 结果摘要 |
| `subagentStop` | `duration_ms` | number | 必填 | 是 | 是 | 时长 |
| `subagentStop` | `message_count` | number | 必填 | 是 | 是 | 消息数 |
| `subagentStop` | `tool_call_count` | number | 必填 | 是 | 是 | 工具调用数 |
| `subagentStop` | `loop_count` | number | 必填 | 是 | 是 | 循环次数 |
| `subagentStop` | `modified_files` | string[] | 必填 | 是 | 是 | 修改文件列表 |
| `subagentStop` | `agent_transcript_path` | string | 必填 | 否 | 否 | **不读取文件内容**；只保留 Raw 路径证据 |
| `beforeShellExecution` | `command` | string | 必填 | 是 | 是 | 完整 shell 命令 |
| `beforeShellExecution` | `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `beforeShellExecution` | `sandbox` | bool | 必填 | 是 | 是 | 是否沙箱执行 |
| `afterShellExecution` | `command` | string | 必填 | 是 | 是 | 完整 shell 命令 |
| `afterShellExecution` | `output` | string | 必填 | 是 | 是 | 完整终端输出 |
| `afterShellExecution` | `duration` | number | 必填 | 是 | 是 | 官方未标注单位 |
| `afterShellExecution` | `sandbox` | bool | 必填 | 是 | 是 | 是否沙箱执行 |
| `beforeMCPExecution` | `tool_name` | string | 必填 | 是 | 是 | MCP 工具名 |
| `beforeMCPExecution` | `tool_input` | object | 必填 | 是 | 是 | 原始参数 |
| `beforeMCPExecution` | `mcp_server_name` | string | 必填 | 是 | 是 | MCP server 名 |
| `beforeMCPExecution` | `url` | string | HTTP/SSE 时必填 | 是 | 是 | HTTP/SSE server URL |
| `beforeMCPExecution` | `mcp_server_url` | string | HTTP/SSE 时必填 | 是 | 是 | HTTP/SSE server URL |
| `beforeMCPExecution` | `command` | string | stdio 时必填 | 是 | 是 | stdio server 启动命令 |
| `afterMCPExecution` | `tool_name` | string | 必填 | 是 | 是 | MCP 工具名 |
| `afterMCPExecution` | `tool_input` | object | 必填 | 是 | 是 | 原始参数 |
| `afterMCPExecution` | `mcp_server_name` | string | 必填 | 是 | 是 | MCP server 名 |
| `afterMCPExecution` | `mcp_server_url` | string | HTTP/SSE 时必填 | 是 | 是 | HTTP/SSE server URL |
| `afterMCPExecution` | `result_json` | 官方未标注 | 必填 | 是 | 是 | 工具结果；夹具按 string |
| `afterMCPExecution` | `duration` | number | 必填 | 是 | 是 | 官方未标注单位 |
| `beforeReadFile` | `file_path` | string | 必填 | 是 | 是 | 待读取文件 |
| `beforeReadFile` | `content` | string | 必填 | 是 | 是 | 文件内容；敏感原文按最小数据原则处理 |
| `beforeReadFile` | `attachments` | array<{type,file_path}> | 必填 | 是 | 是 | `type` 为 `file`/`rule` |
| `afterFileEdit` | `file_path` | string | 必填 | 是 | 是 | 被修改文件 |
| `afterFileEdit` | `edits` | array<{old_string,new_string}> | 必填 | 是 | 是 | 编辑前后文本 |
| `beforeSubmitPrompt` | `prompt` | string | 必填 | 是 | 是 | 用户输入 |
| `beforeSubmitPrompt` | `attachments` | array<{type,file_path}> | 必填 | 是 | 是 | `type` 为 `file`/`rule` |
| `preCompact` | `trigger` | string | 必填 | 是 | 是 | `auto`/`manual` |
| `preCompact` | `context_usage_percent` | number | 必填 | 是 | 是 | 上下文占用百分比 |
| `preCompact` | `context_tokens` | number | 必填 | 是 | 是 | 已用 token |
| `preCompact` | `context_window_size` | number | 必填 | 是 | 是 | 上下文窗口大小 |
| `preCompact` | `message_count` | number | 必填 | 是 | 是 | 消息数 |
| `preCompact` | `messages_to_compact` | number | 必填 | 是 | 是 | 待压缩消息数 |
| `preCompact` | `is_first_compaction` | bool | 必填 | 是 | 是 | 是否首次压缩 |
| `stop` | `status` | string | 必填 | 是 | 是 | `completed`/`aborted`/`error` |
| `stop` | `loop_count` | number | 必填 | 是 | 是 | 循环次数 |
| `afterAgentResponse` | `text` | string | 必填 | 是 | 是 | 助手回复正文 |
| `afterAgentThought` | `text` | string | 必填 | 是 | 是 | 思考正文 |
| `afterAgentThought` | `duration_ms` | number | 可选 | 是 | 是 | 思考时长 |
| `beforeTabFileRead` | `file_path` | string | 必填 | 是 | 是 | Tab 补全读取文件 |
| `beforeTabFileRead` | `content` | string | 必填 | 是 | 是 | 文件内容 |
| `afterTabFileEdit` | `file_path` | string | 必填 | 是 | 是 | 被修改文件 |
| `afterTabFileEdit` | `edits` | array<{old_string,new_string,range,old_line,new_line}> | 必填 | 是 | 是 | `range` 含 `start_line_number`/`start_column`/`end_line_number`/`end_column` |
| `workspaceOpen` | `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName` |
| `workspaceOpen` | `cursor_version` | string | 必填 | 否 | 否 | 映射 `ProductVersion` |
| `workspaceOpen` | `workspace_roots` | string[] | 必填 | 是 | 是 | 工作区根列表 |
| `workspaceOpen` | `user_email` | string \| null | 必填 | 否 | 否 | 不采集 |

### 4.3 `NativeSessionID` / `NativeAgentID` / `NativeToolID`

| 原生 ID | 取值优先级 | 缺失时 |
| --- | --- | --- |
| `NativeSessionID` | `conversation_id` → `session_id`；`session_id` 仅 3.2.16+ 出现 | 缺失时使用 `conversation_id` 并标 `unknown`（`workspaceOpen` 恒为空） |
| `NativeAgentID` | `subagent_id` | 留空；`subagentStop` 官方不提供 `subagent_id`，只能标 `unknown` |
| `NativeToolID` | `tool_use_id` → `tool_call_id` | 留空并标 `unknown` |

`generation_id` 只作为普通字段上报，不参与 `NativeSessionID` 或跨事件配对。

### 4.4 `KnownFieldNamesFor("cursor")`

实现必须返回且仅返回 normalize 实际会产生的字段，避免出现永远 `not_observed` 的伪覆盖项：

```text
agent_message, attachments, command, composer_mode, content, context_tokens,
context_usage_percent, context_window_size, cwd, description, duration,
duration_ms, edits, error_message, failure_type, file_path, final_status,
generation_id, git_branch, is_background_agent, is_first_compaction,
is_interrupt, is_parallel_worker, loop_count, mcp_server_name,
mcp_server_url, message_count, messages_to_compact, model, model_id,
model_params, modified_files, output, parent_conversation_id, prompt,
reason, result_json, sandbox, status, subagent_model, subagent_type,
summary, task, text, tool_call_count, tool_input, tool_name, tool_output,
trigger, url, workspace_roots
```

`schema_version` 不进入字段表：`cursor_version` 映射 `RuntimeEvent.ProductVersion`；`conversation_id`/`session_id`/`hook_event_name`/`tool_use_id`/`tool_call_id`/`subagent_id` 映射原生 ID/事件名；`transcript_path`、`agent_transcript_path`、`user_email` 不进入字段表、不读取内容、不承诺检查，覆盖状态不得标为 `observed`。

未知顶层字段不静默丢弃：原始 JSON 仍进入 `RuntimeEvent.Raw`（凭证脱敏后），解析端保留未知字段原值，但未声明字段不得计入覆盖度。

## 5. 输出契约

Hook 进程向 stdout 写一个 JSON 对象；stdout 为空表示“无意见/放行”。Axivow adapter 在正常决策路径统一使用**退出码 0 + 至多一个完整 JSON 对象**，永不使用退出码 2；adapter 内部错误使用退出码 1（见 §6，Cursor 默认按 fail-open 处理）。

### 5.1 逐事件 golden

| 事件 | 策略结果 | stdout |
| --- | --- | --- |
| `preToolUse` | allow / 无规则 / Observe | 空输出（0 字节） |
| `preToolUse` | deny | `permission:"deny"` + `user_message` |
| `preToolUse` | redact，能生成合法 `updated_input` | `permission:"allow"` + `updated_input` |
| `preToolUse` | redact，但无法安全生成完整 `updated_input` | `permission:"deny"` + `user_message`（说明无法改写） |
| `subagentStart` | deny | `permission:"deny"` + `user_message` |
| `subagentStart` | 其他 | 空输出 |
| `beforeShellExecution` | deny | `permission:"deny"` + `user_message` |
| `beforeShellExecution` | 其他 | 空输出 |
| `beforeMCPExecution` | deny | `permission:"deny"` + `user_message` |
| `beforeMCPExecution` | 其他 | 空输出 |
| `beforeReadFile` | deny | `permission:"deny"` + `user_message` |
| `beforeReadFile` | 其他 | 空输出 |
| `beforeTabFileRead` | deny | `permission:"deny"`（仅此字段；官方无 `user_message`） |
| `beforeTabFileRead` | 其他 | 空输出 |
| `beforeSubmitPrompt` | deny | `continue:false` + `user_message` |
| `beforeSubmitPrompt` | 其他 | 空输出 |
| 其余 14 个事件 | 任意 | 空输出（Observe） |

### 5.2 精确结构

拒绝（`preToolUse`、`subagentStart`、`beforeShellExecution`、`beforeMCPExecution`、`beforeReadFile`）：

```json
{
  "permission": "deny",
  "user_message": "<policy reason>"
}
```

`beforeTabFileRead` 拒绝（官方输出只有 `permission`，不接受 `user_message`）：

```json
{
  "permission": "deny"
}
```

`beforeTabFileRead` 的策略原因只写入 spool，不写入 stdout；不得为统一格式而添加官方未提供的字段。

`preToolUse` 改写（仅 Block 模式且 redact 能生成完整合法输入；示例基于 `pre_tool_use.json` 夹具的完整 `tool_input`）：

```json
{
  "permission": "allow",
  "updated_input": {
    "command": "grep -rn '[已脱敏:api_key]' src/",
    "description": "Search tracked sources for API keys",
    "timeout_ms": 120000
  }
}
```

阻止用户输入（`beforeSubmitPrompt`）：

```json
{
  "continue": false,
  "user_message": "<policy reason>"
}
```

`updated_input` 规则：

- 只有 `preToolUse` 输出 `updated_input`；其他事件没有改写能力。
- `tool_name` 为 `Shell` 时，`tool_input.command` 必须是 string；缺失或非 string 一律 deny，不输出部分改写。
- `MCP:<tool_name>` 与其他工具（`Read`、`Write`、`Grep`、`Delete`、`Task`）的 `updated_input` 是替换后的完整参数对象；`tool_input` 非对象时 deny。
- redact 只有能生成**完整**且合法的 `updated_input` 时才输出 allow；序列化失败必须显式 deny，绝不静默放行。
- `updated_input` 必须保留原 `tool_input` 中未被改写的字段；不得只回写被脱敏的子键。上例保留了夹具中的 `description` 与 `timeout_ms`。
- 策略文本放在 `user_message`（`beforeTabFileRead` 除外，该事件不输出 `user_message`，原因只写 spool）；Axivow 不输出 `agent_message`，避免与 Cursor 自身的 Agent 消息拼接产生歧义。

### 5.3 不使用的输出能力

以下结论来自官方文档（2026-10-31 查阅）：

- `ask` 被 schema 接受但官方明确“不强制”；Axivow 永不输出 `ask`。
- `allow` 除 `preToolUse` 的 redact 外不输出；Observe 模式只输出空。
- `agent_message` 不输出（多来源会拼接，文本归属不可控）。
- `postToolUse` 的 `updated_mcp_tool_output`、`additional_context` 不输出。
- `postToolUseFailure` 的 `additional_context` 不输出。
- `subagentStop`、`stop` 的 `followup_message` 不输出（不实现续跑）。
- `sessionStart` 的 `env`、`additional_context` 不输出；schema 虽接受 `continue`/`user_message`，但官方说明调用方不强制，Axivow 不依赖。
- `preCompact` 的 `user_message`、`workspaceOpen` 的 `pluginPaths` 不输出。

### 5.4 合并与执行状态

- 官方合并规则：权限结果 `deny > ask > allow`（任一来源 deny 胜出）；`user_message`/`agent_message` 拼接；其他字段一般取最后一个响应，`followup_message` 等可被低优先级来源覆盖。Axivow 只输出 deny（或 `preToolUse` redact 的 allow），因此不会把其他来源的 deny 降级为 allow。
- Cursor 不返回“策略已生效”确认。`action` 与 `execution_status` 必须分开记录：
  - `action` 允许 `denied`、`redacted`、`detected`、`would_block`、`would_redact`；`would_block`/`would_redact` 是 action 标签，不是 `execution_status`。
  - `execution_status` 允许 `enforced`、`emitted_deny`、`emitted_redact`、`not_applied`。Cursor 只使用 `emitted_deny`、`emitted_redact`、`not_applied`，不得使用 `enforced`。
- Task 5 必须在 `agent/internal/runtime/decision.go` 的 `emissionStatus` 增加 `cursor` 分支，返回 `emitted_deny`/`emitted_redact`；当前未知产品会落到 `not_applied`，会把已写出的决策误报为未生效。
- `failClosed:true` 下由 Cursor 完成超时/崩溃阻断，Axivow 无法观测，记为 `not_applied` 并注明“由 Cursor failClosed 生效”。

## 6. 失败语义

官方行为：

| 情况 | Cursor 行为 |
| --- | --- |
| 退出码 0 | 读取 stdout JSON；空输出视为无意见 |
| 退出码 2 | 阻断，等价于 `permission:"deny"` |
| 其他非零退出码 | 默认 fail-open，操作继续 |
| 权限类 hook 退出 0 但 JSON 非法或 schema 不匹配 | **阻断**（`failClosed:false` 时也阻断） |
| 崩溃、超时、非 2 非零退出 | 默认 fail-open |
| `failClosed:true` | 崩溃、超时、非零退出、无输出都阻断 |
| prompt 型 hook | 返回 `{ "ok": boolean, "reason"?: string }` |
| `sessionStart` / `sessionEnd` | fire-and-forget |
| `preCompact` | 观察性，不能改变压缩结果 |

权限类 hook 官方列出：`beforeShellExecution`、`beforeMCPExecution`、`beforeReadFile`、`beforeTabFileRead`、`subagentStart`、`preToolUse`。

Axivow 处理规则：

- 总在内存中构造完整 JSON 后一次写出；序列化失败时不写任何字节，绝不让 Cursor 读到半截 JSON。
- adapter 内部错误：stdout 为空、退出码 1。Cursor 对 0/2 之外的退出码默认 fail-open；Block 模式下若 `failClosed:true`，由 Cursor 阻断并记 `not_applied`。不得因此伪造 deny 文本。
- stdin 超过 1 MiB：丢弃原载荷、stdout 为空、退出码 1，不把未检查内容上报（CLI 在读取阶段拒绝，覆盖缺口只在可写 spool 时记录）。
- stdin JSON 无法解析：丢弃原载荷、记录 coverage gap、stdout 为空、退出码 1，不把未检查内容上报。
- 超时：Axivow 显式写入每条 hook 的 `timeout`（秒），不依赖 “platform default”；`hook_timeout_seconds`（1–120，默认 10）是写入该字段的取值来源。每条 hook 的 `failClosed` 描述 Cursor 在崩溃、超时、非零退出或无输出时的阻断行为。Axivow 侧的 `fail_closed` 属于 Agent YAML 配置，由后续安装 Task 定义；本文只描述 `hooks.json` 条目字段。
- 多来源（用户级 + 项目级 + 企业/Team/Plugin）会各执行一次；Axivow 按原生事件身份去重后再写 spool，但每个进程仍各自输出决策。
- Cursor 不保证事件交付、重试或去重；“没有收到事件”不得解释为“没有发生”。队列消息、后台子 Agent、启动竞态导致的缺失记 coverage gap。
- 未安装、版本不足、工作区未受信、被托管策略禁用：记录 `not_applied`/coverage gap，不产生“已阻断”结论。

## 7. 安装来源与信任模型

1. **安装载体**：Axivow 写入用户级 `~/.cursor/hooks.json` 与项目级 `<workspace>/.cursor/hooks.json`（`integrations.cursor.scope` 默认 `both`，可选 `project`/`user`）。企业级路径（macOS `/Library/Application Support/Cursor/hooks.json`、Linux/WSL `/etc/cursor/hooks.json`、Windows `C:\ProgramData\Cursor\hooks.json`）、Team dashboard 与插件来源只检测并报告，不写入。
2. **保留式合并**：`hooks.<event>` 是数组，可能混有用户与插件条目；只增量管理命令参数带 `--managed-by axivow` 的条目。保留用户条目、未知字段与顺序；`version` 恒保持 `1`；写入加锁、备份、原子替换；卸载不删除整个文件。Axivow 新建的空 `hooks.json`/空 `.cursor` 目录在卸载后清理。
3. **严格 schema 边界**：Axivow 写入的条目只包含 `command`、`timeout`、`failClosed`（省略 `type` 即官方默认 `command`）；不写 `matcher`、不写自定义元数据、不写 prompt 型 hook。所有权只通过 `--managed-by axivow` 识别。
4. **项目工作区信任**：官方说明项目 hooks 只在受信任工作区加载。Axivow 不修改 Workspace Trust 设置，能力表上报 `hook:workspace_trust`；未受信工作区不得宣称项目级 hooks 生效。信任状态的默认值与持久化位置见第 8 节待确认项。
5. **三方导入冲突**：Cursor 的 “Include Third-Party Plugins, Skills, and Other Configs”（Settings → Agents → Third-Party Imports）默认开启，会读取 `.claude/settings.local.json`、`.claude/settings.json`、`~/.claude/settings.json`，把 Claude Code 事件映射为 Cursor 事件（`PreToolUse`→`preToolUse`、`PostToolUse`→`postToolUse`、`UserPromptSubmit`→`beforeSubmitPrompt`、`Stop`→`stop`、`SubagentStop`→`subagentStop`、`SessionStart`→`sessionStart`、`SessionEnd`→`sessionEnd`、`PreCompact`→`preCompact`；`Notification`、`PermissionRequest` 不支持）。优先级从高到低为 Enterprise → Team → Project → User；三个 `.claude` 来源低于所有 Cursor 来源（Claude project local 与 Claude project 低于 Cursor user，Claude user 最低）。Axivow 不修改该开关；Claude Code hook handler 增加形状保护：stdin 存在 Cursor 独有的 `cursor_version`（包括 `sessionStart`/`sessionEnd` 同时带 `session_id` 的情况），或存在 `conversation_id` 且不存在 `session_id` 时，静默退出 0、不记录、不决策。能力表上报 `hook:conflict:third_party_import`。
6. **命令执行目录**：项目级 hooks 命令从项目根执行，用户级从 `~/.cursor/` 执行。Axivow 写入绝对 `ExePath`，不依赖相对路径；团队共享要求各端点安装路径一致，路径缺失时在安装结果中显式报错，不静默写入无效命令。
7. **仓库影响可见可撤销**：项目级安装可能让 `hooks.json` 随仓库提交。安装状态记录 `git_tracked`（`git ls-files` 可判定时）并暴露给能力与安装结果；不修改 `.gitignore`/`.git/info/exclude`。
8. **端点级 Kill Switch 语义**：控制命令未携带 `product` 参数时，端点级 Kill Switch 覆盖 `claude-code`、`codex`、`cursor` 三个内置产品（当前 Backend 不下发 `product`，因此实际会终止三者的可见进程）；会话级 Kill Switch 始终使用会话记录中的产品。`product` 参数只能在内置产品之间收窄或转移终止目标，不是独立授权依据。

## 8. 官方明确与社区/本机结论

### 8.1 官方明确（2026-10-31 抓取核对）

1. 21 个事件名与第 2 节一致，全部为 camelCase。
2. 公共 stdin 字段为 `conversation_id`、`generation_id`、`model`、`model_id`（可选）、`model_params`（可选）、`hook_event_name`、`cursor_version`、`workspace_roots`、`user_email`、`transcript_path`；`workspaceOpen` 省略 `conversation_id`、`generation_id`、`model`、`session_id`、`transcript_path`。
3. 每事件字段与输出字段与 4.2、5.1 一致；`subagentStart` 的 `ask` 按 `deny` 处理。
4. matcher 为：工具类型、子 Agent 类型、完整命令字符串，以及 `Read`/`Write`/`TabRead`/`TabWrite`/`UserPromptSubmit`/`Stop`/`AgentResponse`/`AgentThought`；空串或 `*` 匹配全部。
5. 退出码 0/2/其他、权限类 hook 非法 JSON 阻断、`failClosed` 默认 `false`、崩溃与超时默认 fail-open。
6. 安装路径、合并优先级（Enterprise → Team → Project → User → Plugin）与云代理不加载用户级 hooks。
7. `hooks.json` 顶层 `version` 必填（使用 `1`）；条目支持 `command`、`type`、`timeout`、`loop_limit`（默认 5）、`failClosed`、`matcher`。
8. 三方导入读取的三个 `.claude` 文件、事件映射表、`Notification`/`PermissionRequest` 不支持；三个 `.claude` 来源优先级低于所有 Cursor 来源。

### 8.2 社区/本机结论与待实机确认

以下内容**不是契约**，不得写入实现断言；每一项都必须在实现阶段用实机或最新官方页面复核：

1. `ask`/`allow` 的实际执行效果：官方称接受但不强制；社区报告与 3.22.12 资源包显示只有 `deny` 生效。Axivow 只输出 `deny`，该差异不影响本契约。
2. Workspace Trust 默认值：官方只说项目 hooks 在受信任工作区加载；社区/本机认为信任功能默认关闭，仓库 hooks 默认执行。需分别在受信/未受信工作区实测。
3. `hooks.json` 缺失 `version` 时整个文件静默不加载：来自 3.22.12 本机分析与 changelog 推断，需按版本实测。
4. `session_id` 自 3.2.16 才出现：本机/release notes，需确认更早版本的行为。
5. CLI `cursor-agent` 的事件矩阵：官方未给完整矩阵；社区报告 `-p` 模式缺 `stop`/`beforeSubmitPrompt`。CLI 逐事件标 `unknown`。
6. Windows 通过 PowerShell 管道执行、BOM/编码导致的解析失败方向：计划调研记录，官方抓取未覆盖，需实测。
7. 云代理仅支持 command hooks 与 project/team/enterprise 来源，且无 MCP/Tab/`workspaceOpen`/session 事件：计划调研记录，需复核。
8. `duration`/`duration_ms` 的单位、`tool_output`/`result_json`/`text` 的精确 JSON 类型：官方未标注；夹具按 number/string 提供，解析端使用通用 JSON。
9. 默认超时的秒数：官方只写 “platform default”；社区观察约 60s。Axivow 显式写 `timeout`。
10. 多来源 `updated_input` 冲突时的合并结果：官方只说“其他字段一般取最后响应”，未明确改写字段。Axivow 只在 `preToolUse` 输出改写，并接受其他来源 deny 优先。
11. `beforeMCPExecution` 是否携带 `cwd`：官方字段表未列出。
12. 事件交付保证：社区报告队列消息跳过 `beforeSubmitPrompt`/`afterAgentResponse`/`stop`、后台子 Agent 的 `subagentStop` 不触发、启动竞态不重放。平台不得把缺失事件当作安全结论。
13. Lumia 报告的 BugBot 评审 fork PR 时执行攻击者 `hooks.json` 的 RCE：社区安全报告，需独立验证；不得据此宣称官方已确认。
14. `request.duration` 在用户级/项目级重复执行时的去重效果：本机观察，需实测。
15. 同事件多个匹配 hook 的执行顺序与并发性：官方只说明都会执行并合并响应，未说明顺序或并发；实现不得依赖顺序。

## 9. 验收状态

截至 2026-11-01，以下部分已有自动化测试覆盖：21 个夹具的解析与 normalize、决策输出、用户级/项目级安装与卸载、跨来源去重、DLP 脱敏、Backend 策略校验（含 `scope.products` 下的 `preToolUse` redact）与 Span 映射。

已在实机（macOS 测试 VM，Cursor 3.27.22）验证：安装生成用户级与项目级 `hooks.json`（保留用户条目、`version:1`、`integrity=ok`、记录版本 3.27.22）；用安装后的命令处理 `preToolUse` 夹具（exit 0，spool 含 `agent_product=cursor`、原生 ID 与 DLP 脱敏）。

以下项目**尚未在实机验证**，不得作为已验证结论：

| 未验证项 | 现状 | 原因 |
| --- | --- | --- |
| Cursor IDE 内真实事件到 Backend Trace 的完整链路 | 只验证了安装产物与 stdin 夹具链路、spool 落盘 | 测试 VM 的 Cursor 未登录，无法在 IDE 中启动 Agent 会话；测试端点 daemon 恢复曾被平台权限策略阻塞 |
| Windows PowerShell 命令与 BOM/编码输入 | 仅单元测试覆盖 `PowerShellQuote` 与 UTF-8 BOM 容忍 | 无 Windows 测试端点；官方未给出 Windows 执行细节 |
| `cursor-agent` CLI 事件矩阵 | 逐事件标 `unknown` | 官方未给出完整矩阵，测试 VM 无 `cursor-agent` |
| Workspace Trust 默认值与未受信工作区行为 | 能力表标 `unknown` | 需要受信/未受信工作区实机对照 |
| `ask`/`allow` 的实际执行效果 | Axivow 只输出 deny，影响面小 | 官方称接受但不强制，社区结论未独立验证 |

## 10. 夹具约定

`agent/internal/adapter/cursor/testdata/hooks/` 下每个事件一个 JSON 文件，文件名使用 snake_case（如 `pre_tool_use.json`）。夹具是合成数据，用于后续解析、决策与端到端测试：

- 字段名保持官方原文；每个夹具包含该事件的**全部文档字段**（可选字段也写入，便于覆盖解析路径）。
- 值为可读的虚构内容：虚构用户 `dev@example.test`、虚构路径 `/home/dev/acme-api`、虚构会话与工具 ID。
- 不含真实凭据、真实用户信息、真实主机名或真实会话内容。`transcript_path`/`agent_transcript_path` 只是虚构路径，测试不得读取其内容。
- `pre_tool_use.json`、`post_tool_use.json`、`post_tool_use_failure.json` 共用同一个 `tool_use_id` 与 `generation_id`，供配对测试使用。
- 每个夹具对应的默认 golden 输出与无规则输出见同目录 `README.md`。
- 需要验证可选字段缺失、`null`、未知字段保留或 `failClosed` 行为时，在测试内复制并改写夹具，不新增夹具文件。

## 11. 参考

- [Cursor Agent Hooks 官方文档](https://cursor.com/docs/agent/hooks)
- [Cursor Third-Party Hooks 官方文档](https://cursor.com/docs/reference/third-party-hooks)
- [Cursor 1.7 changelog（Hooks beta 引入）](https://cursor.com/changelog/1-7)
- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §6
- [Cursor hook adapter 实施计划](../superpowers/plans/2026-10-31-cursor-hook-adapter-implementation-plan.md)
- [测试夹具 README](../../agent/internal/adapter/cursor/testdata/hooks/README.md)
