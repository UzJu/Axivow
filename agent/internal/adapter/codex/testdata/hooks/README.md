# Codex Hook 测试夹具

本目录每个文件是一个 Codex command hook 的 stdin 完整样例，对应官方 12 个事件之一。字段名保持官方原文；值为可读的虚构数据，不含真实凭据、真实路径或真实会话。

契约来源：[`docs/architecture/codex-adapter-hooks.md`](../../../../../../docs/architecture/codex-adapter-hooks.md)。

## 1. 夹具清单与期望输出

期望输出类别只有四种：**空输出**（stdout 0 字节）、**deny**、**block**、**allow+updatedInput**。reason/message 文本来自策略，测试应断言结构与取值字段，不绑定固定文案。

| 夹具 | 事件 | 期望类别 | golden stdout | 说明 |
| --- | --- | --- | --- | --- |
| `session_start.json` | `SessionStart` | 空输出 | （0 字节） | 仅 Observe |
| `session_end.json` | `SessionEnd` | 空输出 | （0 字节） | 仅 Observe；Codex 短超时事件 |
| `user_prompt_submit.json` | `UserPromptSubmit` | block | `{"decision":"block","reason":"<policy reason>"}` | 策略 deny 时阻断用户输入 |
| `pre_tool_use.json` | `PreToolUse` | deny | 见 1.1 | 默认 golden；另有 allow+updatedInput 与空输出变体 |
| `permission_request.json` | `PermissionRequest` | deny | 见 1.2 | 策略 deny 时输出 `decision.behavior:"deny"`；其他情况空输出 |
| `post_tool_use.json` | `PostToolUse` | 空输出 | （0 字节） | 仅 Observe；不输出 `decision:"block"` |
| `pre_compact.json` | `PreCompact` | 空输出 | （0 字节） | 仅 Observe |
| `post_compact.json` | `PostCompact` | 空输出 | （0 字节） | 仅 Observe |
| `subagent_start.json` | `SubagentStart` | 空输出 | （0 字节） | 仅 Observe |
| `subagent_stop.json` | `SubagentStop` | 空输出 | （0 字节） | 仅 Observe；不输出 `decision:"block"` |
| `stop.json` | `Stop` | 空输出 | （0 字节） | 仅 Observe；不输出 `decision:"block"` |
| `interrupt.json` | `Interrupt` | 空输出 | （0 字节） | 仅 Observe；只有公共字段 |

### 1.1 `pre_tool_use.json` 的 golden 变体

同一份 stdin 可产生不同输出；redact 是否输出 allow 取决于 `permission_mode`（夹具取值为 `default`，验证 allow 时在测试内改写该字段）：

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 无规则 / 策略 allow | 空输出 | （0 字节） |
| 策略 deny | deny | `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"<policy reason>"}}` |
| 策略 redact，`permission_mode` 为 `acceptEdits`/`bypassPermissions`，`tool_name` 为 `Bash`/`apply_patch` 且 `tool_input.command` 为 string | allow+updatedInput | `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"..."}}}` |
| 策略 redact，但 `permission_mode` 为 `default` 或缺失 | deny | reason 说明“需要审批，无法自动改写” |
| 策略 redact，但 `Bash`/`apply_patch` 缺 string `command`，或其他工具 `tool_input` 非对象 | deny | reason 说明无法安全改写 |

官方 allow 示例只有 `permissionDecision` 与 `updatedInput`；`permissionDecisionReason` 对 allow 属非官方示例字段，可选，测试不得强制要求。`updatedInput` 中的 `command` 必须仍是 string；MCP 与其他函数工具的 `updatedInput` 是完整参数对象。

### 1.2 `permission_request.json` 的 golden 变体

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 策略 deny | deny | `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"<policy reason>"}}}` |
| 其他 | 空输出 | （0 字节） |

Agent P0 不输出 `decision.behavior:"allow"`，也不输出 `updatedInput`/`updatedPermissions`/`interrupt`。

## 2. 公共字段

`turn_id` 与 `permission_mode` 在官方文档中只出现在部分事件；夹具按契约全集写入以覆盖解析路径，解析端必须容忍缺失。`transcript_path` 与 `agent_transcript_path` 只作路径证据，**不读取文件内容**，不进入 `RuntimeEvent.Fields`。

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `session_id` | string | 必填 | 否 | 否 | 映射 `NativeSessionID` |
| `transcript_path` | string | 必填 | 否 | 否 | 不读取内容 |
| `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName` |
| `model` | string | 必填 | 是 | 是 | 当前模型 |
| `turn_id` | string | 可选 | 是 | 是 | 缺失时按事件序配对并标 `unknown` |
| `permission_mode` | string | 可选 | 是 | 是 | 缺失按“需要审批”处理 |

## 3. 事件附加字段

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 说明 |
| --- | --- | --- | --- | --- | --- | --- |
| `SessionStart` | `source` | string | 必填 | 是 | 是 | `startup`/`resume`/`clear`/`compact`/`fork` |
| `SessionEnd` | `reason` | string | 必填 | 是 | 是 | 当前只有 `other` |
| `SubagentStart` | `agent_id` | string | 必填 | 是 | 是 | 映射 `NativeAgentID` |
| `SubagentStart` | `agent_type` | string | 必填 | 是 | 是 | 子 Agent 类型 |
| `SubagentStop` | `agent_id` | string | 必填 | 是 | 是 | 映射 `NativeAgentID` |
| `SubagentStop` | `agent_type` | string | 必填 | 是 | 是 | 子 Agent 类型 |
| `SubagentStop` | `agent_transcript_path` | string | 必填 | 否 | 否 | 不读取内容 |
| `SubagentStop` | `stop_hook_active` | bool | 必填 | 是 | 是 | 防止递归 |
| `SubagentStop` | `last_assistant_message` | string | 必填 | 是 | 是 | 最后一条助手消息 |
| `PreToolUse` | `tool_name` | string | 必填 | 是 | 是 | 工具名 |
| `PreToolUse` | `tool_use_id` | string | 必填 | 是 | 是 | 映射 `NativeToolID` |
| `PreToolUse` | `tool_input` | object | 必填 | 是 | 是 | 原始 JSON |
| `PermissionRequest` | `tool_name` | string | 必填 | 是 | 是 | 无 `tool_use_id` |
| `PermissionRequest` | `tool_input` | object | 必填 | 是 | 是 | 可含 `tool_input.description`，按可选处理 |
| `PostToolUse` | `tool_name` | string | 必填 | 是 | 是 | 工具名 |
| `PostToolUse` | `tool_use_id` | string | 必填 | 是 | 是 | 与 `PreToolUse` 配对 |
| `PostToolUse` | `tool_input` | object | 必填 | 是 | 是 | 原始输入 |
| `PostToolUse` | `tool_response` | object | 必填 | 是 | 是 | 仅观察，不改写 |
| `PreCompact` | `trigger` | string | 必填 | 是 | 是 | `manual`/`auto` |
| `PostCompact` | `trigger` | string | 必填 | 是 | 是 | `manual`/`auto` |
| `UserPromptSubmit` | `prompt` | string | 必填 | 是 | 是 | 用户输入 |
| `Stop` | `stop_hook_active` | bool | 必填 | 是 | 是 | 防止递归 |
| `Stop` | `last_assistant_message` | string | 必填 | 是 | 是 | 最后一条助手消息 |
| `Interrupt` | — | — | — | — | — | 只有公共字段 |

`KnownFieldNamesFor("codex")` 的完整集合：

```text
prompt, tool_name, tool_use_id, tool_input, tool_response, cwd, model,
permission_mode, turn_id, source, reason, trigger, agent_id, agent_type,
stop_hook_active, last_assistant_message
```

## 4. 使用约定

- Task 4 用这些夹具覆盖解析、normalize、`writeDecision`；策略由测试构造，不写进夹具。
- 需要验证 `permission_mode` 降级或 `updatedInput` 规则时，在测试内复制并改写该字段，不新增夹具文件。
- 需要验证未知字段保留时，在测试内向 JSON 追加未知键；夹具本身只含文档字段。
- 夹具的 `tool_use_id` 在 `pre_tool_use.json` 与 `post_tool_use.json` 中一致，供 Span 配对测试使用。
- Task 10 端到端测试从本目录读取 `pre_tool_use.json`，断言 deny JSON 与 spool 记录。
- 官方文档未列出的 `PreModelRequest`/`PostModelRequest` 不提供夹具，也不注册。
