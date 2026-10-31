# WorkBuddy Hook 测试夹具

本目录每个文件是一个 WorkBuddy（CodeBuddy 引擎）command hook 的 stdin 完整样例，对应契约中注册的 12 个事件之一。字段名保持官方原文；值为可读的虚构数据，不含真实凭据、真实路径或真实会话。

契约来源：[`docs/architecture/workbuddy-adapter-hooks.md`](../../../../../../docs/architecture/workbuddy-adapter-hooks.md)。

事实等级：**[官方]** 腾讯云/CodeBuddy 官方文档；**[社区实测]** 第三方运行时观察；**[未验证]** 来源单一、来源冲突或需真机确认。本目录的字段集合按契约冻结；标 **未验证** 的字段用于覆盖解析路径，不代表宿主一定提供。

## 1. 夹具清单与期望输出

期望输出只有四类：**无意见**（输出 `{}`，不是空 stdout）、**deny**、**allow+updatedInput**、**block**（`continue:false`）。reason/message 文本来自策略，测试应断言结构与取值字段，不绑定固定文案。

| 夹具 | 事件 | 必填附加字段 | 可选附加字段 | 期望类别 | golden stdout | 说明 |
| --- | --- | --- | --- | --- | --- | --- |
| `session_start.json` | `SessionStart` | `source` | 无 | 无意见 | `{}` | 仅 Observe |
| `session_end.json` | `SessionEnd` | `reason` | 无 | 无意见 | `{}` | 仅 Observe；社区未观察到触发 |
| `subagent_start.json` | `SubagentStart` | 无（`agent_id`/`agent_type` 未验证） | `agent_id`、`agent_type` | 无意见 | `{}` | 仅 Observe |
| `subagent_stop.json` | `SubagentStop` | `stop_hook_active` | `agent_id`、`agent_type`、`last_assistant_message` | 无意见 | `{}` | 仅 Observe；社区未观察 |
| `user_prompt_submit.json` | `UserPromptSubmit` | `prompt` | `generation_id`（公共） | block | `{"continue":false,"reason":"<policy reason>"}` | 策略 deny 时阻断提示词 |
| `pre_tool_use.json` | `PreToolUse` | `tool_name`、`tool_input` | `tool_use_id`、`call_id` | deny | 见 1.1 | 默认 golden；另有 allow+updatedInput 与无意见变体 |
| `post_tool_use.json` | `PostToolUse` | `tool_name` | `tool_input`、`tool_response`、`tool_use_id`、`call_id` | 无意见 | `{}` | 仅 Observe；不输出 `updatedToolOutput` |
| `permission_request.json` | `PermissionRequest` | 无（字段均未验证） | `tool_name`、`tool_input` | 无意见 | `{}` | 无输出 schema；任意策略结果都只观察 |
| `notification.json` | `Notification` | `notification_type`、`message` | 无 | 无意见 | `{}` | 仅 Observe |
| `stop.json` | `Stop` | `stop_hook_active` | `last_assistant_message`（实测出现；缺失未验证） | 无意见 | `{}` | 仅 Observe；宿主可能不消费 stdout |
| `pre_compact.json` | `PreCompact` | `trigger` | `custom_instructions` | 无意见 | `{}` | 仅 Observe |
| `post_compact.json` | `PostCompact` | `trigger` | `compact_summary` | 无意见 | `{}` | 仅 Observe；社区未观察 |

所有夹具都包含第 2 节的公共字段；上表的“附加字段”不含公共字段。标 **未验证** 的字段只用于覆盖解析路径。

### 1.1 `pre_tool_use.json` 的 golden 变体

同一份 stdin 可产生不同输出；redact 是否输出 allow 取决于 `permission_mode`（夹具取值为 `default`，验证 allow 时在测试内改写该字段）：

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 无规则 / 策略 allow | 无意见 | `{}` |
| 策略 deny | deny | `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"<policy reason>"}}` |
| 策略 redact，`permission_mode` 为 `acceptEdits`/`bypassPermissions`，`tool_input` 为对象且命令工具的 `command` 为 string | allow+updatedInput | `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"..."}}}` |
| 策略 redact，但 `permission_mode` 为 `default`、`plan` 或缺失 | deny | reason 说明“需要审批，无法自动改写” |
| 策略 redact，但 `tool_input` 非对象、命令工具缺 string `command`，或序列化失败 | deny | reason 说明无法安全改写 |

`updatedInput` 是 Task 1 冻结的字段；官方 settings 文档写 `modifiedInput`，与 SDK 文档及 5.7.6 实测冲突，最终字段由 Task 13 实机定案。测试当前只断言 `updatedInput`，且禁止同时输出两个字段。

### 1.2 `user_prompt_submit.json` 的 golden 变体

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 策略 deny | block | `{"continue":false,"reason":"<policy reason>"}` |
| 其他 | 无意见 | `{}` |

不使用已废弃的 `decision:"block"`，也不使用 `hookSpecificOutput.additionalContext`。

### 1.3 其他事件

`SessionStart`、`SessionEnd`、`SubagentStart`、`SubagentStop`、`PostToolUse`、`PermissionRequest`、`Notification`、`Stop`、`PreCompact`、`PostCompact` 在任意策略结果下都输出 `{}`。不得输出空 stdout：社区实测称 WorkBuddy 会把空 stdout 当作非法 JSON。

## 2. 公共字段

所有夹具写入契约定义的公共字段全集，用于覆盖解析路径；解析端必须容忍可选字段缺失。夹具写入某字段不代表宿主在每个事件都发送它（实测 `SessionStart` 省略 `cwd`）。`transcript_path` 只作路径证据，**不读取文件内容**，不进入 `RuntimeEvent.Fields`。

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNames` | 证据 | 处理 |
| --- | --- | --- | --- | --- | --- | --- |
| `session_id` | string | 必填 | 否 | 否 | [官方] | 映射 `NativeSessionID` |
| `transcript_path` | string | 必填 | 否 | 否 | [官方] | 只作路径证据，不读取内容 |
| `cwd` | string | 按事件可选；实测 `SessionStart` 省略 | 是 | 是 | [官方]；实机观察 | 当前工作目录；缺失时不产生字段 |
| `permission_mode` | string | 必填 | 是 | 是 | [官方] | `default`/`plan`/`acceptEdits`/`bypassPermissions`；缺失按“需要审批”处理 |
| `generation_id` | string | 可选 | 是 | 是 | [官方] | 不可用时省略；缺失时记录 `_axivow_generation_missing` |
| `hook_event_name` | string | 必填 | 否 | 否 | [官方] | 映射 `NativeEventName` |

宿主附加字段 `client`、`version`、`model` 为社区实测，按可选处理；夹具不写入，后续用 `all_fields.json` 单独覆盖。

不存在 `turn_id`；轮次关联使用 `generation_id`。

## 3. 事件附加字段

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNames` | 证据 |
| --- | --- | --- | --- | --- | --- | --- |
| `SessionStart` | `source` | string | 必填 | 是 | 是 | [官方] |
| `SessionEnd` | `reason` | string | 必填 | 是 | 是 | [官方] |
| `SubagentStart` | `agent_id` | string | 未验证 | 是 | 是 | [未验证] |
| `SubagentStart` | `agent_type` | string | 未验证 | 是 | 是 | [未验证] |
| `SubagentStop` | `agent_id` | string | 未验证 | 是 | 是 | [未验证] |
| `SubagentStop` | `agent_type` | string | 未验证 | 是 | 是 | [未验证] |
| `SubagentStop` | `stop_hook_active` | bool | 必填 | 是 | 是 | [官方] |
| `SubagentStop` | `last_assistant_message` | string | 未验证 | 是 | 是 | [未验证] |
| `UserPromptSubmit` | `prompt` | string | 必填 | 是 | 是 | [官方] |
| `PreToolUse` | `tool_name` | string | 必填 | 是 | 是 | [官方] |
| `PreToolUse` | `tool_input` | object | 必填 | 是 | 是 | [官方] |
| `PreToolUse` | `tool_use_id` | string | 可选 | 是 | 是 | [未验证] |
| `PreToolUse` | `call_id` | string | 可选 | 是 | 是 | [社区实测] |
| `PostToolUse` | `tool_name` | string | 必填 | 是 | 是 | [官方] |
| `PostToolUse` | `tool_input` | object | 可选 | 是 | 是 | [官方]；可能缺失 |
| `PostToolUse` | `tool_response` | object | 可选 | 是 | 是 | [官方]；可能缺失 |
| `PostToolUse` | `tool_use_id` | string | 可选 | 是 | 是 | [未验证] |
| `PostToolUse` | `call_id` | string | 可选 | 是 | 是 | [社区实测] |
| `PermissionRequest` | `tool_name` | string | 未验证 | 是 | 是 | [未验证] |
| `PermissionRequest` | `tool_input` | object | 未验证 | 是 | 是 | [未验证] |
| `Notification` | `notification_type` | string | 必填 | 是 | 是 | [官方] |
| `Notification` | `message` | string | 必填 | 是 | 是 | [官方] |
| `Stop` | `stop_hook_active` | bool | 必填 | 是 | 是 | [官方] |
| `Stop` | `last_assistant_message` | string | 出现已实测；缺失未验证 | 是 | 是 | 实机观察（Stop，出现已实测；缺失未验证） |
| `PreCompact` | `trigger` | string | 必填 | 是 | 是 | [官方] |
| `PreCompact` | `custom_instructions` | string | 可选 | 是 | 是 | [官方] |
| `PostCompact` | `trigger` | string | 必填 | 是 | 是 | [官方] |
| `PostCompact` | `compact_summary` | string | 可选 | 是 | 是 | [官方] |

`KnownFieldNamesFor("workbuddy")` 的完整集合（与 adapter 包 `KnownFieldNames` 逐项一致）：

```text
prompt, tool_name, tool_use_id, call_id, tool_input, tool_response, cwd,
permission_mode, generation_id, model, client, version, source, reason,
trigger, custom_instructions, compact_summary, notification_type, message,
agent_id, agent_type, stop_hook_active, last_assistant_message
```

## 4. 使用约定

- 后续 Task 用这些夹具覆盖解析、normalize、`WriteDecision`；策略由测试构造，不写进夹具。
- 需要验证 `permission_mode` 降级、`updatedInput` 规则或 `PostToolUse` 字段缺失时，在测试内复制并改写/删除字段，不新增夹具文件。
- 需要验证未知字段保留时，在测试内向 JSON 追加未知键；夹具本身只含契约字段。
- `pre_tool_use.json` 与 `post_tool_use.json` 的 `tool_use_id` 一致（`toolu_fixture_0001`），供 Span 配对测试使用。
- 端到端测试（`agent/internal/adapter/workbuddy/e2e_test.go`）使用内联的 `UserPromptSubmit` 夹具，断言 spool 事件归因、脱敏与策略决定；本目录夹具供解析、normalize 与决策测试使用。
- `SubagentStart`、`PermissionRequest` 及标 **未验证** 的字段按候选字段覆盖；实机验证后如字段不同，先改契约文档再改夹具。
- 官方名单中未注册的 15 个事件不提供夹具。
