# Cline Hook 测试夹具

本目录每个文件是一个 Cline 文件式 hook 的 stdin 完整样例。字段名保持官方原文；值为可读的虚构数据，不含真实凭据、真实路径或真实会话。

契约来源：[`docs/architecture/cline-adapter-hooks.md`](../../../../../../docs/architecture/cline-adapter-hooks.md)。

## 1. 夹具清单与期望输出

期望输出类别只有两种：**空输出**（stdout 0 字节）与 **cancel**。reason 文本来自策略，测试应断言结构与取值字段，不绑定固定文案。

| 夹具 | 事件 | 契约 | 期望类别 | golden stdout | 说明 |
| --- | --- | --- | --- | --- | --- |
| `task_start.json` | `TaskStart` | 扩展，已接线 | 空输出 / cancel | 见 1.1 | `cancel:true` 阻止任务开始 |
| `user_prompt_submit.json` | `UserPromptSubmit` | 扩展，已接线 | 空输出 / cancel | 见 1.1 | `cancel:true` 阻止本次运行 |
| `pre_tool_use.json` | `PreToolUse` | 扩展，已接线 | 空输出 / cancel | 见 1.1 | `cancel:true` 拒绝该工具调用 |
| `post_tool_use.json` | `PostToolUse` | 扩展，已接线 | 空输出 | （0 字节） | 只观察；Cline 的 `cancel:true` 只能事后终止整轮，Axivow 不输出 |
| `task_complete.json` | `TaskComplete` | 扩展，已接线 | 空输出 | （0 字节） | stdout 被 Cline 忽略（fire-and-forget） |
| `task_cancel.json` | `TaskCancel` | 扩展，已接线 | 空输出 | （0 字节） | stdout 被 Cline 忽略（fire-and-forget） |
| `sdk_tool_call.json` | `tool_call` | SDK/CLI 契约，不安装 | 空输出 | （0 字节） | 仅解析兼容；事件名映射到 `PreToolUse` 只用于展示 |

> **互斥终态：** `task_complete.json`（`afterRun` completed）与 `task_cancel.json`（`afterRun` aborted）是同一条 run 的两个互斥结局。测试必须二选一，**不得把两者同时载入回放**，否则会得到“已中止的 run 又成功收尾”这种不可能的事件序列。两者各自都可与 `task_start.json` 等同一 run 的夹具配对；夹具时间戳为合成值，不代表同一 run 内的真实先后。

### 1.1 同步事件的 deny golden

`TaskStart`、`UserPromptSubmit`、`PreToolUse` 在策略 deny 时输出：

```json
{"cancel":true,"errorMessage":"<policy reason>"}
```

其余情况（allow / 无规则 / redact）输出 0 字节。redact 在 Cline 上无法执行，运行时降级为 `would_redact`，不输出任何改写。

### 1.2 `PostToolUse`、`TaskComplete`、`TaskCancel` 的 stdout

- `TaskComplete`、`TaskCancel`：Cline 完全忽略 stdout。
- `PostToolUse`：Cline **不忽略** stdout——`{"cancel":true}` 会终止整轮运行，但这是事后止损，工具副作用已经发生。Axivow 对 `PostToolUse` 一律输出空，不把“终止整轮”当作“阻止该工具调用”。
- 上述三个事件都不用于 DLP 改写。

## 2. 公共字段

Cline 未使用 protobuf `required`；解析端把所有字段按“可缺失”处理，缺失时写空值，并只在 `hookName` 缺失时记录覆盖缺口。

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `clineVersion` | string | 必填 | 是 | 是 | `cline_version`，同时写入 `EventRecord.ProductVersion` |
| `hookName` | string | 必填 | 否 | 否 | `NativeEventName`；缺失时写占位符并记录覆盖缺口 |
| `timestamp` | string | 必填 | 是 | 是 | `event_timestamp`，保留原始字符串；VS Code 为 epoch 毫秒字符串，SDK 为 ISO 8601 |
| `taskId` | string | 必填 | 否 | 否 | `NativeSessionID`（`conversationId ?? runId ?? agentId`） |
| `workspaceRoots` | string[] | 必填 | 是 | 是 | `workspace_roots`；可能为空数组 |
| `userId` | string | 必填 | 否 | 否 | Cline 安装级 ID，不是租户 / 用户身份 |
| `model` | object | 必填 | 是 | 是 | `{provider, slug}`；空值填 `"unknown"`，映射 `model_provider` / `model_slug` |

## 3. 事件附加字段

事件字段位于 lowerCamelCase 子对象内。

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 说明 |
| --- | --- | --- | --- | --- | --- | --- |
| `PreToolUse` | `preToolUse.toolName` | string | 必填 | 是 | 是 | `tool_name` |
| `PreToolUse` | `preToolUse.parameters` | map\<string,string\> | 必填 | 是 | 是 | `tool_input`，原样保留为 map |
| `PostToolUse` | `postToolUse.toolName` | string | 必填 | 是 | 是 | `tool_name` |
| `PostToolUse` | `postToolUse.parameters` | map\<string,string\> | 必填 | 是 | 是 | `tool_input` |
| `PostToolUse` | `postToolUse.result` | string | 必填 | 是 | 是 | `tool_response`；仅观察 |
| `PostToolUse` | `postToolUse.success` | bool | 必填 | 是 | 是 | `success` |
| `PostToolUse` | `postToolUse.executionTimeMs` | int64 | 必填 | 是 | 是 | `execution_time_ms` |
| `UserPromptSubmit` | `userPromptSubmit.prompt` | string | 必填 | 是 | 是 | `prompt` |
| `UserPromptSubmit` | `userPromptSubmit.attachments` | string[] | 可选 | 否 | 否 | 当前恒为 `[]`，不作为证据 |
| `TaskStart` | `taskStart.taskMetadata` | map\<string,string\> | 必填 | 见下 | 见下 | 键 `taskId`、`ulid`、`initialTask` |
| `TaskStart` | `taskMetadata.taskId` | string | 必填 | 否 | 否 | 与顶层 `taskId` 冗余 |
| `TaskStart` | `taskMetadata.ulid` | string | 可选 | 是 | 是 | `task_ulid`；SDK 桥接后可能为空，不得当作稳定 ID |
| `TaskStart` | `taskMetadata.initialTask` | string | 可选 | 是 | 是 | `initial_task`；可能为空 |
| `TaskComplete` | `taskComplete.taskMetadata` | map\<string,string\> | 必填 | 见下 | 见下 | 键 `taskId`、`ulid`、`result` |
| `TaskComplete` | `taskMetadata.taskId` | string | 必填 | 否 | 否 | 与顶层冗余 |
| `TaskComplete` | `taskMetadata.ulid` | string | 可选 | 是 | 是 | `task_ulid`；可能为空 |
| `TaskComplete` | `taskMetadata.result` | string | 可选 | 是 | 是 | `task_result` |
| `TaskCancel` | `taskCancel.taskMetadata` | map\<string,string\> | 必填 | 见下 | 见下 | 键 `taskId`、`ulid`、`completionStatus` |
| `TaskCancel` | `taskMetadata.taskId` | string | 必填 | 否 | 否 | 与顶层冗余 |
| `TaskCancel` | `taskMetadata.ulid` | string | 可选 | 是 | 是 | `task_ulid`；可能为空 |
| `TaskCancel` | `taskMetadata.completionStatus` | string | 可选 | 是 | 是 | `completion_status`；取值待实机确认 |

`parameters` 为 `map<string,string>`：Cline 会先把非字符串值 `JSON.stringify` 压成字符串再写入，所以夹具里的值全部是字符串（例如 `"requires_approval": "false"`）。若测试要模拟原始非字符串，需要在测试内改写 payload，解析端需防御性处理。

## 4. `KnownFieldNamesFor("cline")`

```text
prompt, tool_name, tool_input, tool_response, success, execution_time_ms,
workspace_roots, cline_version, model_provider, model_slug, task_ulid,
initial_task, completion_status, task_result, event_timestamp
```

`hookName`、`taskId` 映射到原生事件名 / 会话 ID；`userId` 不进入字段表、不作为身份；`attachments` 当前恒空，不进入字段表。

## 5. 使用约定

- Task 4 用这些夹具覆盖解析、normalize、`writeDecision`；策略由测试构造，不写进夹具。
- 需要验证未知字段保留时，在测试内向 JSON 追加未知键；夹具本身只含文档字段。
- 需要验证 `parameters` 非字符串值的防御性处理时，在测试内改写该字段，不新增夹具文件。
- `task_start`、`user_prompt_submit`、`pre_tool_use`、`post_tool_use` 属于同一条 run，共享同一 `taskId` 与 `ulid`，供 Session / run 边界与事件配对测试使用。
- `task_complete` 与 `task_cancel` 是这条 run 的互斥终态。做 run 边界测试时，先载入 `task_start` 等前序夹具，再从两个终态中**只选一个**载入；不得把两个终态放进同一事件序列。
- `sdk_tool_call.json` 不安装、不参与决策；只验证 SDK 事件名映射与 `tool_call{id,name,input}` 解析。
- 夹具不包含 `TaskResume`、`Notification`、`PreCompact`：这 3 个事件在 4.1.26 未接线，不注册。
