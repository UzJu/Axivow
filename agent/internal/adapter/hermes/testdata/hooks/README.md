# Hermes Shell Hook 测试夹具

本目录每个文件是一个 Hermes shell hook 的 stdin 完整样例，对应首期 11 个事件之一。字段名保持 Hermes 原文；值为可读的虚构数据，不含真实命令、真实用户名/家目录、真实凭证或真实会话。

契约来源：[`docs/architecture/hermes-adapter-hooks.md`](../../../../../../docs/architecture/hermes-adapter-hooks.md)。

## 1. 夹具清单与期望输出

期望输出类别只有四种：**空输出**（stdout 0 字节）、**block**、**modify**、**fail-closed exit 2**。reason/message 文本来自策略，测试应断言结构与取值字段，不绑定固定文案。

| 夹具 | 事件 | 期望类别 | golden stdout | 说明 |
| --- | --- | --- | --- | --- |
| `pre_tool_call.json` | `pre_tool_call` | 见 1.1 | 见 1.1 | 唯一同步控制点；默认 golden 为 deny |
| `post_tool_call.json` | `post_tool_call` | 空输出 | （0 字节） | 仅 Observe；`extra.result` 映射 `tool_result` |
| `pre_llm_call.json` | `pre_llm_call` | 空输出 | （0 字节） | 仅 Observe；不输出 `{"context":...}` |
| `post_llm_call.json` | `post_llm_call` | 空输出 | （0 字节） | 仅 Observe |
| `on_session_start.json` | `on_session_start` | 空输出 | （0 字节） | 仅 Observe |
| `on_session_end.json` | `on_session_end` | 空输出 | （0 字节） | 仅 Observe |
| `on_session_finalize.json` | `on_session_finalize` | 空输出 | （0 字节） | 仅 Observe；reason/old/new 键名待实机复核 |
| `on_session_reset.json` | `on_session_reset` | 空输出 | （0 字节） | 仅 Observe；reason/old/new 键名待实机复核 |
| `subagent_start.json` | `subagent_start` | 空输出 | （0 字节） | 仅 Observe |
| `subagent_stop.json` | `subagent_stop` | 空输出 | （0 字节） | 仅 Observe |
| `pre_verify.json` | `pre_verify` | 空输出 | （0 字节） | 仅 Observe；Axivow 不要求继续/重试 |

### 1.1 `pre_tool_call.json` 的 golden 变体

同一份 stdin 可产生不同输出；redact 是否输出 `modify` 取决于 `tool_input` 是否为 JSON 对象且脱敏后仍是对象。测试按需在内存中改写 `tool_name`/`tool_input`，不新增夹具文件。

| 条件 | 期望类别 | 输出 |
| --- | --- | --- |
| 无规则 / 策略 allow | 空输出 | （0 字节） |
| 策略 deny | block | `{"action":"block","message":"<policy reason>"}` |
| 策略 redact，`tool_input` 是 JSON 对象，脱敏后仍是对象 | modify | `{"action":"modify","args":{<完整脱敏对象>}}` |
| 策略 redact，`tool_input` 非对象、脱敏失败或序列化失败 | block | `{"action":"block","message":"Axivow: 无法安全改写工具参数"}` |
| `fail_closed=true` 且发生内部错误 | fail-closed exit 2 | stdout 可含 block JSON；stderr 写 reason |

`modify` 必须返回完整对象（Hermes 做浅合并，不是增量补丁）；`message` 不得为空。Axivow 只输出 Hermes 规范形态 `{"action":"block","message":...}`，不输出 `{"decision":"block","reason":...}`。

## 2. 顶层字段

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName` |
| `session_id` | string | 必填 | 否 | 否 | 映射 `NativeSessionID`；缺失时回退 `extra.parent_session_id`，再缺失生成 synthetic ID |
| `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `tool_name` | string \| null | 必填（非工具事件为 `null`） | 是 | 是 | 工具名 |
| `tool_input` | object \| null | 必填（非工具事件为 `null`） | 是 | 是 | 工具参数；非对象时按原始值保留、不得强行改写；Task 5 的 HandleHook 追加 `CoverageUnknown` 覆盖记录（无 `unsupported` 状态） |
| `extra` | object | 必填 | 否 | 否 | 事件专属字段容器 |

## 3. 工具事件关联字段（`extra`）

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `task_id` | string | 必填 | 是 | 是 | 任务 ID |
| `turn_id` | string | 必填 | 是 | 是 | `session:task:uuid8` |
| `tool_call_id` | string | 必填 | 是 | 是 | 映射 `NativeToolID`；pre/post 配对 |
| `api_request_id` | string | 必填 | 是 | 是 | 模型请求关联 ID |
| `middleware_trace` | array | 必填（可为空） | 否 | 否 | 只保留数量，不转发内容 |

## 4. 事件专属字段（`extra`）

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 截断 | 说明 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `post_tool_call` | `result` | 任意 JSON | 必填 | 是（`tool_result`） | 是 | 是 | 仅供 DLP 与 spool，不写日志 |
| `post_tool_call` | `duration_ms` | number | 必填 | 是 | 是 | 否 | 工具耗时 |
| `post_tool_call` | `status` | string | 必填 | 是 | 是 | 否 | 执行状态 |
| `post_tool_call` | `error_type` | string | 可选 | 是 | 是 | 否 | 成功时可为 `null` |
| `post_tool_call` | `error_message` | string | 可选 | 是 | 是 | 否 | 成功时可为 `null` |
| `pre_tool_call` / `post_tool_call` | （派生）`command` | string | 可选 | 是（`command`） | 是 | 否 | `tool_name=="terminal"` 且 `tool_input.command` 为 string 时写入 |
| `pre_llm_call` | `user_message` | string | 必填 | 是（`prompt`） | 是 | 否 | 用户输入 |
| `pre_llm_call` | `conversation_history` | 任意 JSON | 必填 | 是 | 否 | 是 | 仅供 DLP 与 spool，不写日志 |
| `pre_llm_call` | `is_first_turn` | bool | 必填 | 是 | 否 | 否 | 不进入覆盖字段集 |
| `pre_llm_call` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `pre_llm_call` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `pre_llm_call` | `parent_session_id` | string | 可选 | 是 | 是 | 否 | 父会话 |
| `pre_llm_call` | `sender_id` | string | 可选 | 是 | 是 | 否 | 发送者 |
| `post_llm_call` | `user_message` | string | 必填 | 是（`prompt`） | 是 | 否 | 用户输入 |
| `post_llm_call` | `conversation_history` | 任意 JSON | 必填 | 是 | 否 | 是 | 同 `pre_llm_call` |
| `post_llm_call` | `assistant_response` | string | 必填 | 是（`response`） | 是 | 否 | 模型输出 |
| `post_llm_call` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `post_llm_call` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `post_llm_call` | `parent_session_id` | string | 可选 | 是 | 是 | 否 | 父会话 |
| `on_session_start` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `on_session_start` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `on_session_end` | `task_id` / `turn_id` | string | 必填 | 是 | 是 | 否 | 任务/轮次 |
| `on_session_end` | `completed` / `failed` / `interrupted` | bool | 必填 | 是 | 是 | 否 | 结束状态 |
| `on_session_end` | `turn_exit_reason` | string | 必填 | 是 | 是 | 否 | 退出原因 |
| `on_session_end` | `model` / `platform` | string | 必填 | 是 | 是 | 否 | 模型/表面 |
| `on_session_finalize` / `on_session_reset` | `session_id` | string | 可选 | 否 | 否 | 否 | 与顶层一致 |
| `on_session_finalize` / `on_session_reset` | `reason` | string | 可选 | 否 | 否 | 否 | 键名待实机复核 |
| `on_session_finalize` / `on_session_reset` | `old_session_id` | string | 可选 | 否 | 否 | 否 | 键名待实机复核 |
| `on_session_finalize` / `on_session_reset` | `new_session_id` | string | 可选 | 否 | 否 | 否 | 键名待实机复核 |
| `subagent_start` | `parent_session_id` | string | 必填 | 是 | 是 | 否 | 父会话 |
| `subagent_start` | `parent_turn_id` | string | 必填 | 否 | 否 | 否 | 保留在 `Raw` |
| `subagent_start` | `parent_subagent_id` | string | 可选 | 否 | 否 | 否 | 保留在 `Raw` |
| `subagent_start` | `child_session_id` | string | 必填 | 是 | 是 | 否 | 映射 `NativeAgentID` |
| `subagent_start` | `child_subagent_id` | string | 可选 | 否 | 否 | 否 | 保留在 `Raw` |
| `subagent_start` | `child_role` | string | 必填 | 是 | 是 | 否 | 子 agent 角色 |
| `subagent_start` | `child_goal` | string | 必填 | 是 | 是 | 否 | 子 agent 目标 |
| `subagent_stop` | `parent_session_id` | string | 必填 | 是 | 是 | 否 | 父会话 |
| `subagent_stop` | `parent_turn_id` | string | 必填 | 否 | 否 | 否 | 保留在 `Raw` |
| `subagent_stop` | `child_session_id` | string | 必填 | 是 | 是 | 否 | 映射 `NativeAgentID` |
| `subagent_stop` | `child_role` | string | 必填 | 是 | 是 | 否 | 子 agent 角色 |
| `subagent_stop` | `child_summary` | string | 必填 | 是 | 是 | 否 | 子 agent 摘要 |
| `subagent_stop` | `child_status` | string | 必填 | 是 | 是 | 否 | 子 agent 状态 |
| `subagent_stop` | `tool_call_history` | array | 必填 | 否 | 否 | 否 | 只保留数量 |
| `subagent_stop` | `duration_ms` | number | 必填 | 是 | 是 | 否 | 子 agent 耗时 |
| `pre_verify` | `session_id` | string | 可选 | 否 | 否 | 否 | 与顶层一致 |
| `pre_verify` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `pre_verify` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `pre_verify` | `coding` | bool | 必填 | 是 | 是 | 否 | 是否编码任务 |
| `pre_verify` | `attempt` | number | 必填 | 是 | 是 | 否 | 验证尝试序号 |
| `pre_verify` | `final_response` | string | 必填 | 是 | 是 | 是 | 仅供 DLP 与 spool，不写日志 |
| `pre_verify` | `changed_paths` | array | 必填 | 是 | 是 | 否 | 变更路径 |

`KnownFieldNamesFor("hermes")` 的完整集合：

```text
prompt, response, tool_name, tool_input, tool_result, command, task_id, turn_id,
tool_call_id, api_request_id, model, platform, sender_id, parent_session_id,
child_session_id, child_role, child_goal, child_summary, child_status,
duration_ms, status, error_type, error_message, completed, failed, interrupted,
turn_exit_reason, coding, attempt, final_response, changed_paths, cwd
```

## 5. 使用约定

- Task 4 用这些夹具覆盖解析、normalize、`writeDecision`；策略由测试构造，不写进夹具。
- 需要验证 redact 的对象/非对象分支、fail-closed 或未知字段保留时，在测试内复制并改写 JSON，不新增夹具文件。
- `pre_tool_call.json` 与 `post_tool_call.json` 的 `tool_call_id` 一致（`call_fixture_001`），供 Span 配对测试使用。
- Task 10 端到端测试从本目录读取 `pre_tool_call.json`，断言 block JSON 与 spool 记录。
- 目录外事件（含 `pre_api_request`、`transform_*`、`on_stream_*`）不提供夹具，也不注册。
