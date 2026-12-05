# Hermes Agent Shell Hook Adapter 契约

- 状态：契约基线，Task 1 冻结
- 日期：2026-10-31
- 范围：Axivow Endpoint Agent 的 `hermes` adapter 接入 Hermes Agent shell hooks 的事件目录、stdin 字段、输出契约、失败语义、consent 模型、版本门槛与运行表面。
- 上游事实来源：Hermes Agent v0.20.5（`2026.8.19`，commit `fcbd1076`）源码 `agent/shell_hooks.py`、`hermes_cli/plugins.py`、`hermes_cli/config.py`、`agent/turn_context.py`、`agent/turn_finalizer.py`、`tools/delegate_tool.py`，以及随包 `website/docs/user-guide/features/hooks.md`。
- 测试夹具：`agent/internal/adapter/hermes/testdata/hooks/`（字段表与逐夹具 golden 输出见同目录 `README.md`）。

本文档是后续 Hermes hook 实现（解析、normalize、决策输出、安装、consent、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

## 1. 版本门槛与运行表面

| 项 | 结论 | 依据 |
| --- | --- | --- |
| 已验证版本 | `Hermes Agent v0.20.5 (2026.8.19)`，commit `fcbd1076` | 前置核对：本机安装与源码 |
| 版本解析 | `hermes --version` 输出形如 `Hermes Agent v0.20.5 (2026.8.19) · ...`，取第一个语义版本；不把日期当版本 | `hermes --version` 实测 |
| 最低支持版本 | `0.20.5` | 本计划已验证的基线 |
| `< 0.20.5` | `hook:install` / `hook:runtime` 标 `unsupported`，reason「低于最低支持版本 0.20.5」 | 契约 |
| 版本读取失败 | `unsupported`，reason「无法读取 hermes --version」；不引入版本维度的 `unknown` | 契约 |
| `> 0.20.5` | 按增量兼容处理为 `supported`；不因未逐版本验证而标 `unknown` | 上游行为式增量兼容策略 |
| 运行表面 | v0.20.5 仅在 CLI 与 gateway 启动时注册 shell hooks | `hermes_cli/main.py:11890`、`gateway/run.py:12701` |
| Desktop / TUI / ACP | v0.20.5 未注册 shell hooks，标 `unsupported`；不得以 CLI 能力代表这些表面 | `cli.py:1052`、`hermes_cli/main.py:11890`、`gateway/run.py:12701` |
| 表面判定 | `extra.platform` 为 messaging 平台（例如 `gateway`、`telegram`、`discord`、`slack`、`signal`）时判为 `gateway`；终端环境判为 `cli`；`TERM_PROGRAM=vscode` 或无证据时返回 `unknown`。实际取值集合待实机确认（§9） | 契约：不猜测 Desktop/ACP |

增量兼容策略：

- 上游没有 hook schema 版本号，采用行为式增量兼容：字段只增、事件只加、弃用至少保留两个 minor 版本。
- 本契约冻结的 11 个事件在更高版本中持续有效；新增事件不订阅、不改变已有事件语义，也不得把已有事件降级为 `unknown`。
- 若上游新增事件与安全目标直接相关，先修改本文档与事件目录，再在后续版本接入；不得在代码中隐式接受目录外事件。
- 能力上报不设版本上限。版本维度上只有「低于 0.20.5」或「无法读取版本」是 `unsupported`，且 reason 必须写明具体原因；表面维度另按上表的 Desktop/TUI/ACP 结论标注。

## 2. 事件目录

首期只注册以下 11 个事件，事件名使用 Hermes 原文 snake_case，作为 `config.yaml` 的 `hooks` 事件键和 `hook_event_name` 的取值。

| 事件 | 触发时机 | matcher | Axivow 控制点 | 可阻断 | 可改写输入 |
| --- | --- | --- | --- | --- | --- |
| `pre_tool_call` | 每次工具调用执行前 | 是（`tool_name`） | 同步 | 是 | 是（`modify`） |
| `post_tool_call` | 工具调用返回后 | 是（`tool_name`） | Observe | 否 | 否 |
| `pre_llm_call` | 每次模型请求发出前 | 否 | Observe | 否 | 否 |
| `post_llm_call` | 模型响应返回后 | 否 | Observe | 否 | 否 |
| `on_session_start` | 会话开始时 | 否 | Observe | 否 | 否 |
| `on_session_end` | Hermes 会话结束时（payload 带 task/turn 与结束状态） | 否 | Observe | 否 | 否 |
| `on_session_finalize` | 会话最终化时 | 否 | Observe | 否 | 否 |
| `on_session_reset` | 会话重置时 | 否 | Observe | 否 | 否 |
| `subagent_start` | 子 agent 启动时 | 否 | Observe | 否 | 否 |
| `subagent_stop` | 子 agent 结束时 | 否 | Observe | 否 | 否 |
| `pre_verify` | 验证阶段开始前 | 否 | Observe | 否 | 否 |

只有 `pre_tool_call` 是同步控制点。能力表只在该事件声明 `block`/`redact`；其余事件只声明 `observe`，不得宣称可阻断。

### 2.1 明确不支持项

以下能力不属于首期事件目录，不注册、不提供夹具、不在能力表中声明为 supported：

- Python plugin hooks（进程内、v0.20.5 回调异常 fail-open、无超时）。
- `pre_api_request`、`post_api_request`、`api_request_error`。
- `transform_*`、`on_stream_*`、`pre_gateway_dispatch`。
- gateway hooks、approvals、kanban、outbound webhooks。
- 模型请求/响应 DLP：由 Backend Gateway 对实际经过它的流量执行；Hermes shell hooks 不承担。
- `pre_llm_call` 的 context 注入（见 5.3）；`pre_verify` 的继续/重试控制。
- 上游新增但未写入本目录的事件。

策略引用目录外事件必须得到明确的「未支持事件」解析错误，不得被静默忽略或降级为 observe。

## 3. matcher、超时与调用语义

- **matcher**：只有 `pre_tool_call` 与 `post_tool_call` 支持 `matcher`；对 `tool_name` 做 `fullmatch` 正则匹配；其他事件写入 matcher 不生效（`agent/shell_hooks.py:230-241`）。matcher 是可选项，Axivow 不写入 matcher。
- **超时**：上游默认 60 秒，上限 300 秒（`agent/shell_hooks.py:533-621`）。Axivow 在 `config.yaml` 中为每个条目显式写 `timeout`（配置项 `integrations.hermes.hook_timeout_seconds`，1–120，默认 10），不依赖上游默认值。
- **注册顺序**：同一事件中 Python plugin hooks 先注册、shell hooks 后注册；按注册序执行，首个有效 block 生效。Axivow 只承诺自身输出的决策生效，不能控制用户其他 hook 的结果。
- **关联 ID**：上游没有全局事件序号。可用于关联的 ID 为 `session_id`、`task_id`、`turn_id`、`tool_call_id`、`api_request_id`；不得伪造事件序号或把时间戳当作序号。
- **重启语义**：hooks 只在 Hermes 启动时注册；安装后需重启 Hermes 会话或 gateway 才生效。安装成功不等于已生效，能力状态保持 `pending_restart`，收到首个事件后才转为 `supported`。

## 4. stdin 字段

Hermes 向每个 shell hook 的 stdin 写一个 JSON 对象。顶层字段对所有事件一致；事件专属字段全部位于 `extra`。

### 4.1 顶层字段

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor("hermes")` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `hook_event_name` | string | 必填 | 否 | 否 | 映射 `NativeEventName`，取值同事件目录 |
| `session_id` | string | 必填 | 否 | 否 | 映射 `NativeSessionID`；缺失时回退 `extra.parent_session_id` 并标 source；仍缺失时生成 `hermes-<instanceID>-<unixnano>` 并标 `synthetic` |
| `cwd` | string | 必填 | 是 | 是 | 当前工作目录 |
| `tool_name` | string \| null | 必填（非工具事件为 `null`） | 是 | 是 | 工具名；非工具事件为 `null` |
| `tool_input` | object \| null | 必填（非工具事件为 `null`） | 是 | 是 | 工具参数对象；`terminal` 为 `{"command":"..."}`。非对象时按原始值保留、不强行改写，`redact` 一律降级为 block；Task 5 的 HandleHook 为该字段追加 `CoverageUnknown` 覆盖记录（`runtime.FieldCoverage` 无独立 `unsupported` 状态） |
| `profile` | string | 可选（0.22.5+） | 是（键为 `profile`） | 否 | Hermes 0.22.5 新增的 profile 来源证据；进入 Fields/DLP，不进入覆盖字段集 |
| `extra` | object | 必填 | 否 | 否 | 事件专属字段容器 |

`tool_name` 与 `tool_input` 对非工具事件为 `null`，解析端必须容忍缺失或 `null`。未知顶层字段不得静默丢弃：原始 JSON 保留在 `RuntimeEvent.Raw`（脱敏后）。

0.22.5 已新增顶层 `profile`；更高 Hermes 版本可能继续新增顶层字段（字段只增、事件只加，见 §1 增量兼容）。解析端不得因结构体未声明字段而丢弃数据：原始载荷脱敏后进入 `RuntimeEvent.Raw`，未映射的顶层键不进入 `Fields`。`profile` 同样不进入 `KnownFieldNamesFor("hermes")`。

### 4.2 工具事件的关联字段

以下字段仅出现在工具事件（`pre_tool_call`、`post_tool_call`）的 `extra` 中。

| 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 处理 |
| --- | --- | --- | --- | --- | --- |
| `extra.task_id` | string | 必填 | 是 | 是 | 任务 ID |
| `extra.turn_id` | string | 必填 | 是 | 是 | 形如 `session:task:uuid8` |
| `extra.tool_call_id` | string | 必填 | 是 | 是 | 映射 `NativeToolID`，用于 pre/post 配对 |
| `extra.api_request_id` | string | 必填 | 是 | 是 | 模型请求关联 ID |
| `extra.middleware_trace` | array | 必填（可为空数组） | 否 | 否 | 只保留元素数量用于诊断，不转发内容；原始值保留在 `Raw` |

### 4.3 事件专属 `extra` 字段

本节所有字段均来自顶层 `extra` 对象；顶层字段见 4.1。工具事件的公共关联字段见 4.2，不在下表重复。

| 事件 | 字段 | 类型 | 必填 | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 截断 | 说明 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `post_tool_call` | `result` | 任意 JSON | 必填 | 是（键为 `tool_result`） | 是 | 是 | 工具结果；仅供 DLP 与 spool 受控字段，不写日志 |
| `post_tool_call` | `duration_ms` | number | 必填 | 是 | 是 | 否 | 工具耗时 |
| `post_tool_call` | `status` | string | 必填 | 是 | 是 | 否 | 工具执行状态 |
| `post_tool_call` | `error_type` | string | 可选 | 是 | 是 | 否 | 失败类型；成功时可为 `null` |
| `post_tool_call` | `error_message` | string | 可选 | 是 | 是 | 否 | 失败信息；成功时可为 `null` |
| `pre_tool_call` / `post_tool_call` | （派生）`command` | string | 可选 | 是（键为 `command`） | 是 | 否 | 当 `tool_name == "terminal"` 且 `tool_input.command` 为 string 时写入 |
| `pre_llm_call` | `user_message` | string | 必填 | 是（键为 `prompt`） | 是 | 否 | 用户输入 |
| `pre_llm_call` | `conversation_history` | 任意 JSON | 必填 | 是（键为 `conversation_history`） | 否 | 是 | 仅供 DLP 与 spool 受控字段，不写日志；不进入覆盖字段集 |
| `pre_llm_call` | `is_first_turn` | bool | 必填 | 是（键为 `is_first_turn`） | 否 | 否 | 不进入覆盖字段集 |
| `pre_llm_call` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `pre_llm_call` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `pre_llm_call` | `parent_session_id` | string | 可选 | 是 | 是 | 否 | 父会话 |
| `pre_llm_call` | `sender_id` | string | 可选 | 是 | 是 | 否 | 消息发送者 |
| `post_llm_call` | `user_message` | string | 必填 | 是（键为 `prompt`） | 是 | 否 | 用户输入 |
| `post_llm_call` | `conversation_history` | 任意 JSON | 必填 | 是（键为 `conversation_history`） | 否 | 是 | 同 `pre_llm_call` |
| `post_llm_call` | `assistant_response` | string | 必填 | 是（键为 `response`） | 是 | 否 | 模型输出 |
| `post_llm_call` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `post_llm_call` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `post_llm_call` | `parent_session_id` | string | 可选 | 是 | 是 | 否 | 父会话 |
| `on_session_start` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `on_session_start` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `on_session_end` | `task_id` | string | 必填 | 是 | 是 | 否 | 任务 ID |
| `on_session_end` | `turn_id` | string | 必填 | 是 | 是 | 否 | 轮次 ID |
| `on_session_end` | `completed` | bool | 必填 | 是 | 是 | 否 | 正常完成 |
| `on_session_end` | `failed` | bool | 必填 | 是 | 是 | 否 | 失败结束 |
| `on_session_end` | `interrupted` | bool | 必填 | 是 | 是 | 否 | 被中断 |
| `on_session_end` | `turn_exit_reason` | string | 必填 | 是 | 是 | 否 | 退出原因 |
| `on_session_end` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `on_session_end` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `on_session_finalize` / `on_session_reset` | `session_id` | string | 可选 | 否 | 否 | 否 | 与顶层一致；保留原始值 |
| `on_session_finalize` / `on_session_reset` | `reason` | string | 可选 | 否 | 否 | 否 | 键名待 Task 10 实机复核 |
| `on_session_finalize` / `on_session_reset` | `old_session_id` | string | 可选 | 否 | 否 | 否 | 键名待 Task 10 实机复核 |
| `on_session_finalize` / `on_session_reset` | `new_session_id` | string | 可选 | 否 | 否 | 否 | 键名待 Task 10 实机复核 |
| `subagent_start` | `parent_session_id` | string | 必填 | 是 | 是 | 否 | 父会话 |
| `subagent_start` | `parent_turn_id` | string | 必填 | 否 | 否 | 否 | 保留在 `Raw`；不进入覆盖字段集 |
| `subagent_start` | `parent_subagent_id` | string | 可选 | 否 | 否 | 否 | 保留在 `Raw`；嵌套子 agent 时再确认 |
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
| `subagent_stop` | `tool_call_history` | array | 必填 | 否 | 否 | 否 | 只保留数量用于诊断，不转发内容 |
| `subagent_stop` | `duration_ms` | number | 必填 | 是 | 是 | 否 | 子 agent 耗时 |
| `pre_verify` | `session_id` | string | 可选 | 否 | 否 | 否 | 与顶层一致 |
| `pre_verify` | `platform` | string | 必填 | 是 | 是 | 否 | 运行表面证据 |
| `pre_verify` | `model` | string | 必填 | 是 | 是 | 否 | 当前模型 |
| `pre_verify` | `coding` | bool | 必填 | 是 | 是 | 否 | 是否编码任务 |
| `pre_verify` | `attempt` | number | 必填 | 是 | 是 | 否 | 验证尝试序号 |
| `pre_verify` | `final_response` | string | 必填 | 是 | 是 | 是 | 仅供 DLP 与 spool 受控字段，不写日志 |
| `pre_verify` | `changed_paths` | array | 必填 | 是 | 是 | 否 | 变更路径列表 |

标记说明：

- 「进入 `Fields`」是 `adapter.RuntimeEvent.Fields` 的键名；标「否」的字段仍保留在 `RuntimeEvent.Raw`（脱敏、截断后），不静默丢弃。
- 「截断」表示该字段受整个 stdin 的 1 MiB 输入上限约束；超限时截断并标记 `truncated`，不得把未检查内容当作完整内容上报。
- `conversation_history`、`tool_result`（来自 `extra.result`）、`final_response` 只进入 DLP 与 spool 的受控字段，不写入日志、指标标签或诊断输出。

### 4.4 `KnownFieldNamesFor("hermes")`

实现必须返回且仅返回策略与覆盖报告使用的字段集：

```text
prompt, response, tool_name, tool_input, tool_result, command, task_id, turn_id,
tool_call_id, api_request_id, model, platform, sender_id, parent_session_id,
child_session_id, child_role, child_goal, child_summary, child_status,
duration_ms, status, error_type, error_message, completed, failed, interrupted,
turn_exit_reason, coding, attempt, final_response, changed_paths, cwd
```

`conversation_history`、`is_first_turn`、`middleware_trace`、`tool_call_history`、`profile` 以及 `on_session_finalize`/`on_session_reset` 的 reason/old/new 字段不进入覆盖字段集：它们要么是 DLP/spool 受控的大内容，要么只保留数量/原始值，不用于声明字段覆盖。`hook_event_name`、`session_id` 映射为原生事件名/会话 ID，不作为普通字段上报。

### 4.5 大字段与日志边界

- 整个 stdin 读取上限为 1 MiB；超限时继续 drain stdin（避免 Hermes 写入端 BrokenPipe），写 coverage gap，不原样上报。
- `conversation_history`、`tool_result`、`final_response` 是受控字段：只允许进入本地 DLP 检查与 spool 的已脱敏载荷。
- 任何原始 hook payload（含 `tool_input`、工具结果、会话内容）不得写入普通日志、指标标签或错误信息；错误信息只允许包含事件名、字段名、路径与结构错误。
- 无法解析的载荷写 coverage gap，不伪造「已检查」或「安全」结论。

## 5. 输出契约

Hook 进程向 stdout 写一个 JSON 对象；stdout 为空表示「无意见/放行」。只有显式 block 或退出码 2 才阻断，且仅对 `pre_tool_call` 生效。

### 5.1 block

Hermes 规范形态：

```json
{
  "action": "block",
  "message": "<policy reason>"
}
```

- `message` 必须非空；策略原因为空时使用固定文案，不得输出空 message。
- Hermes 同时接受 Claude/Cursor 兼容形态 `{"decision":"block","reason":"..."}`，但 Axivow 只输出上面的 Hermes 规范形态，避免双写歧义。
- 只对 `pre_tool_call` 输出 block；其余事件不输出阻断 JSON（仅记录 `would_block`/`detected`）。当前本地同步门禁只执行 always-on 自保护，平台策略规则不再在本地评估。
- 策略作用域：`pre_tool_call` 只由 Hermes 声明，属于产品专属同步点；deny/redact 策略必须显式写 `scope.products: ["hermes"]`。未限定 `scope.products` 的策略只适用于被至少两个产品共同声明且全部验证为同步/可改写的事件，因此 Hermes 专属事件不能用无 scope 策略；`post_tool_call` 等只 Observe 事件在任何 scope 下都不得 deny。

### 5.2 modify

```json
{
  "action": "modify",
  "args": {
    "command": "fixture-tool --dry-run [已脱敏:api_key]"
  }
}
```

- 只有 `pre_tool_call` 支持 `modify`。
- Hermes 将 `args` 浅合并进工具参数。因此 Axivow 必须返回**完整脱敏对象**，不得只返回增量字段；未改写的键也要原样带回。
- 只有 `tool_input` 是 JSON 对象且脱敏后仍是对象时才输出 `modify`。`tool_input` 非对象、脱敏失败或序列化失败时输出 block，message 为「Axivow: 无法安全改写工具参数」，不得输出部分改写，也不得把改写失败记录为已脱敏。
- 改写基于**脱敏后的**字段生成，不得把原始值写入 stdout。

### 5.3 context（有意不使用）

Hermes 的 `pre_llm_call` 支持返回 `{"context":"..."}` 向模型注入上下文，默认上限约 1 万字符，且不能阻断请求。Axivow 不输出 context：

- 注入会改变用户 Prompt 与模型行为，不属于观察职责。
- `pre_llm_call` 的能力只声明 `observe`；需要阻断 Prompt 时由支持的同步控制点或 Gateway 负责，不在 Hermes 端伪造阻断。
- 任何实现都不得把 context 注入当作已完成的 DLP。

### 5.4 退出码 2

- 退出码 2 会在没有 JSON 的情况下阻断 `pre_tool_call`。
- 阻断文案优先级：stdout block JSON → stderr 前 400 字符 → Hermes 默认文案。
- 退出码 2 对 `pre_tool_call` 以外的事件只是警告，不阻断。
- Axivow 正常路径使用退出码 0 + JSON；仅在 `fail_closed` 开启且发生内部错误时，对 `pre_tool_call` 返回退出码 2。未开启 `fail_closed` 时内部错误返回退出码 1，不阻断。

### 5.5 执行状态

Hermes 不返回「策略已生效」确认。spool 中的 `execution_status` 只能使用 `emitted_deny`、`emitted_redact`、`not_applied`；不得使用 `enforced`。平台层不得把这些记录显示为「已确认阻断」或「已确认脱敏」。

## 6. 失败语义、超时与 `fail_closed`

- **默认 fail-open**：spawn 失败、超时、stdout 非 JSON、非 0 退出（退出码 2 的阻断语义除外）都只告警并继续原操作。
- **`fail_closed` 仅对 `pre_tool_call` 生效**。配置字段为 `fail_closed: true`（兼容 `failClosed: true`），写在 `pre_tool_call` 条目上；其他事件写该字段无效果。
- Axivow 配置 `integrations.hermes.fail_closed` 默认 `false`，是唯一的 fail-closed 配置来源。安装器只把该值写入 `pre_tool_call` 条目的 `fail_closed: true`；hook 进程通过 `--config` 读取 Axivow YAML，不通过任何 CLI 参数接收业务配置。开启时内部错误返回退出码 2，关闭时返回退出码 1。
- 超时：上游默认 60 秒、上限 300 秒。Axivow 配置 `integrations.hermes.hook_timeout_seconds`（1–120，默认 10）写入每个条目的 `timeout`；hook 进程自身目标 < 2 秒，留出策略与 spool 写入余量。
- 同事件多 hook：Axivow 的 block 与用户其他 hook 的结果不可预期，只承诺自身输出生效。
- **事件目录外的事件**：`hook_event_name` 不在受管 11 个事件内（含空名）时不映射为任何正常事件，只记录固定原因的 coverage gap（不写事件名与载荷），不输出决策并以退出码 0 返回。
- 被跳过（未 consent、版本不足、配置冲突、Hermes 未重启）时记录 `not_applied` 与 coverage gap，不产生「已阻断」结论。

## 7. consent 模型

- Hermes 对每个 `(event, command)` 组合要求首次在 TTY 中确认，确认结果持久化到 `~/.hermes/shell-hooks-allowlist.json`：`{"approvals":[{"event":"...","command":"..."}]}`。
- 非 TTY 运行需要 `--accept-hooks`、`HERMES_ACCEPT_HOOKS=1` 或 `hooks_auto_accept: true`；否则 hook 被静默跳过。
- **Axivow 只读上述状态，绝不写入**：不创建/修改 `shell-hooks-allowlist.json`，不写 `hooks_auto_accept`，不自动执行 `--accept-hooks`。代替用户完成 consent 等于绕过用户审阅。
- 能力上报 `hook:consent` 取值为 `trusted`、`auto_accept`、`partial`、`untrusted`、`unknown`；未完成 consent 时 `hook:runtime` 保持 `pending_review`。
- 安装或升级后，Axivow 用自身命令指纹做完整性检测（`ok`/`missing`/`modified`/`foreign`），但该检测不改变 Hermes 的 consent 记录。

### 7.1 能力映射与集成状态文件

Agent gRPC 的 `CapabilityState` 只有 supported/unsupported/unknown，能力上报因此使用**无损粗粒度映射**：细粒度事实与 pending 状态写入 `reason`，不因协议枚举缺失而丢失证据（`reason` 始终非空）。

| 能力 | 细粒度事实 | 上报 state | reason |
| --- | --- | --- | --- |
| `hook:consent` | `trusted` / `auto_accept` | supported | 含对应取值 |
| `hook:consent` | `partial` / `untrusted` | unsupported | 含对应取值 |
| `hook:consent` | `unknown` | unknown | 无法读取 consent 状态 |
| `hook:integrity` | `ok` | supported | 「配置完整」 |
| `hook:integrity` | `missing` / `modified` / `foreign` | unsupported | 各自的具体原因 |
| `hook:integrity` | `unknown`（config.yaml 不可读） | unknown | 无法读取 config.yaml |
| `hook:runtime` | `pending_review` / `pending_restart` | unknown | 含 `pending_review` / `pending_restart` |
| `hook:runtime` | 版本不足、`integrations.hermes.enabled=false`、未安装 | unsupported | 具体原因 |
| `hook:runtime` | 已安装、已确认且已收到首个事件 | supported | 已生效说明 |

`hook:observe:<event>` 跟随 `hook:runtime`：未安装、未启用或未确认时报告 unknown/unsupported，只在运行时 supported 时声明 observe。`hook:sync:pre_tool_call` 仅在运行时 supported 且完整性为 `ok` 时声明 `block`/`redact`。

集成状态文件是每用户 `~/.axivow/hermes-integration.json`（目录 0700、文件 0600、临时文件 + rename 原子写）：安装、helper、hook 刷新与能力探测统一使用该路径，不跟随 daemon 的 `state` 目录。字段为 `installed_at`、`last_hook_event_at`、`hermes_version`、`commands_hash`、`integrity`、`consent`。

- `consent` 是**安装时快照**；能力探测始终读取 Hermes 的实时 consent（config.yaml 与 allowlist），不把快照当作当前事实。
- 状态文件缺失表示尚未收到首个事件；文件损坏/不可读只让 `hook:runtime` 报告 unknown，Hook 执行继续并在成功后重建状态。

## 8. 安装载体与配置保留

`~/.hermes/config.yaml`（路径解析依据 v0.20.5 `hermes_constants.py:53-119`：Windows 默认 `%LOCALAPPDATA%\hermes\config.yaml`，`HERMES_HOME` 可重定向）：

```yaml
hooks:
  pre_tool_call:
    - command: "\"/usr/local/bin/axivow-agent\" hook --config \"/etc/axivow/agent.yaml\" --agent hermes --event pre_tool_call --managed-by axivow"
      timeout: 10
      fail_closed: true                # 仅 fail_closed 开启时写入
  post_tool_call:
    - command: "\"/usr/local/bin/axivow-agent\" hook --config \"/etc/axivow/agent.yaml\" --agent hermes --event post_tool_call --managed-by axivow"
      timeout: 10
```

上例只描述上游配置形态；`matcher` 为可选项，Axivow 不写入。`hooks_auto_accept` 属于用户或管理员配置，Axivow 只读取、绝不写入，因此不在示例中提供可复制值。

- 安装命令只携带 `--config`、`--agent`、`--event`、`--managed-by` 等路由/身份参数；超时与 fail-closed 等业务配置只从 `--config` 指向的 Axivow YAML 读取，CLI 参数不承载业务配置。
- `hooks.outbound` 是 `hooks` 内的兄弟键，必须原样保留。
- Axivow 以命令中的 `--managed-by axivow` 识别自有条目，只增量管理这些条目；保留用户 hook、`hooks.outbound`、未知键、注释与顺序。
- 写入必须加锁、备份（0600）、临时文件 + rename 原子替换；失败不替换原文件。
- `config.yaml` 可能含明文凭证（provider/api key）。安装器不得记录、上报、复制或回显其值；错误信息只含路径、键名与结构错误。
- 卸载只删除自有条目；不得删除整个 `hooks` 块，也不得改写 `hooks` 之外的任何键。
- 安装后需重启 Hermes 会话或 gateway；能力状态先为 `pending_restart`。

## 9. 已核实事实与仍需实机确认

已核实（2026-10-31，基于 v0.20.5 源码与随包 `website/docs/user-guide/features/hooks.md` 的前置核对结果；本 Task 未重新运行上游）。shell hooks 契约以随包文档为准；公开文档站主要描述 plugin hooks，不作为本契约来源。

1. 首期 11 个事件名称与上游一致；只有 `pre_tool_call` 是同步控制点。
2. 顶层字段为 `hook_event_name`、`tool_name`、`tool_input`、`session_id`、`cwd`、`extra`；非工具事件的 `tool_name`/`tool_input` 为 `null`。
3. 工具事件 `extra` 含 `task_id`、`tool_call_id`、`turn_id`、`api_request_id`、`middleware_trace`；`post_tool_call` 另有 `result`、`duration_ms`、`status`、`error_type`、`error_message`。
4. `pre_llm_call`/`post_llm_call`、`on_session_*`、`subagent_*`、`pre_verify` 的 `extra` 字段与第 4.3 节一致（finalize/reset 的 reason/old/new 键名除外）。
5. block 输出为 `{"action":"block","message":...}`；Hermes 同时接受 `{"decision":"block","reason":...}`。
6. modify 输出为 `{"action":"modify","args":{...}}`，浅合并，必须返回完整对象。
7. 退出码 2 可阻断 `pre_tool_call`；文案优先级为 stdout JSON → stderr 前 400 字符 → 默认文案。
8. 默认 fail-open；`fail_closed`/`failClosed` 只在 `pre_tool_call` 生效。
9. 超时默认 60 秒、上限 300 秒；matcher 仅 `pre_tool_call`/`post_tool_call`，对 `tool_name` 做 `fullmatch`。
10. consent 存于 `~/.hermes/shell-hooks-allowlist.json`；非 TTY 需要接受参数或 `hooks_auto_accept`。
11. 版本字符串形如 `Hermes Agent v0.20.5 (2026.8.19)`；v0.20.5 仅在 CLI 与 gateway 启动时注册 shell hooks。
12. 没有全局事件序号；可用关联 ID 为 `session_id`、`task_id`、`turn_id`、`tool_call_id`、`api_request_id`。
13. 测试 VM 上的 Hermes v0.22.5（`2026.9.24`）在 shell-hook 顶层新增 `profile`；首期 11 个事件与 `pre_tool_call` 的 block/modify 语义不变。按增量兼容处理：`profile` 进入 Fields/DLP，未知顶层字段保留在脱敏后的 `RuntimeEvent.Raw`，不因结构体未声明而丢弃。

仍需实机确认：

1. `on_session_finalize` / `on_session_reset` 的 `extra` 键名是否为 `reason`、`old_session_id`、`new_session_id`，以及是否总能同时出现；Task 10 用真实 payload 复核。
2. `post_tool_call` 成功时 `error_type`/`error_message` 是缺失还是 `null`；解析端按可选处理。
3. `subagent_start` 的 `parent_subagent_id`、`child_subagent_id` 在非嵌套/嵌套 delegation 中的出现规律。
4. `pre_verify.changed_paths` 的元素格式（绝对路径/相对路径/对象）。
5. gateway 表面下 `extra.platform` 的实际取值集合（§1 的 messaging 平台列表仅为示例），以及 gateway 是否逐事件传递与 CLI 相同的字段。
6. `conversation_history` 的实际 JSON 结构（消息数组或其他）与 1 MiB 截断对时延的影响。
7. 更高 Hermes 版本是否改变上述表面注册；当前结论只对 v0.20.5 的 Desktop/TUI/ACP 标 `unsupported`。
8. 省略 matcher 时 Hermes 的默认匹配范围，以及空串/`"*"` 的语义；本契约不依赖这些细节，Axivow 不写入 matcher。

## 10. 夹具约定

`agent/internal/adapter/hermes/testdata/hooks/` 下每个首期事件一个 JSON 文件，文件名使用事件名 snake_case。夹具是合成数据：不出现真实命令、真实用户名或家目录、真实凭证、真实会话 ID。

- 夹具覆盖字段表全集，解析端必须容忍字段缺失与 `null`。
- 需要验证 redact 变体（对象参数 → modify、非对象参数 → block）时，在测试内复制并改写 `tool_name`/`tool_input`，不新增夹具文件。
- 需要验证未知字段保留时，在测试内向 JSON 追加未知键；夹具本身只含文档字段。
- `pre_tool_call` 与 `post_tool_call` 的 `tool_call_id` 一致，供 Span 配对测试使用。
- 目录外事件不提供夹具，也不注册。

## 11. Task 10 验收记录（2026-11-01）

> 2026-12-05 注：本地规则引擎删除后，`TestE2EFixtureHookChain` 的 deny/redact 分支在未完成实机验证时断言不输出决策；下表是删除前的验收记录，当前行为见 §13。

### 11.1 环境与隔离

| 项 | 值 |
| --- | --- |
| 测试机 | 测试虚拟机（macOS arm64） |
| Go | 1.26.10（根 `go.mod` 的 `toolchain go1.26.10`） |
| Hermes | v0.22.5（`2026.9.24`），`~/.local/bin/hermes` |
| 隔离 | 每个用例写入 `t.TempDir()` 的 HOME / HERMES_HOME；未读写真实 `~/.hermes/config.yaml`、`~/.hermes/shell-hooks-allowlist.json`、`~/.axivow`、`/etc/axivow/agent.yaml`，未安装或启动 LaunchDaemon |

所有 `go test` / `go vet` / `go build` 只在测试机执行，开发机未运行，也未安装任何依赖。

### 11.2 测试位置（R24）

计划原定 `test/integration/hermes_hook_test.go`。该目录的 import path 是
`github.com/UzJu/Axivow/test/integration`，不在 `.../agent` 树下，按 Go 的 internal
规则无法 import `agent/internal/adapter/hermes`；改为黑盒构建二进制驱动 CLI，又无法
断言 `CapabilitiesWithOptions` 的 supported/unknown/pending_review 枚举。因此按仓库
先例（commit c6633ba 把 WorkBuddy e2e 测试移入 internal 树）落在
`agent/internal/adapter/hermes/e2e_test.go`，使用 `package hermes_test` 只调用导出 API。

### 11.3 覆盖与结果

| 用例 | 覆盖内容 | 结果 |
| --- | --- | --- |
| `TestE2EFixtureHookChain` | 夹具 → `HandleHook`：deny→`block`、redact→`modify`（完整对象）、`post_tool_call`→空输出 + `would_block`/`not_applied`、无法解析→覆盖缺口 + `FailClosedError`；spool 记录 `agent_product=hermes`、`native_event_name`、`native_tool_id=call_fixture_001`、`session_id`；伪密钥不出现在 stdout / spool / 记录；成功落盘后 `last_hook_event_at` 被记录 | PASS |
| `TestE2EInstallUninstallRoundTrip` | 用户 hook、`hooks.outbound`、未知顶层/hooks 键、注释与伪密钥在安装与卸载后语义不变；hooks 事件键集合恰为首期 11 个加用户键（写死列表比较）；11 个事件各 1 个自有条目；`fail_closed` 只写 `pre_tool_call`；沿用 config.yaml 原权限（0644 用例保持 0644）、状态目录 0700、备份 0600；安装后不创建 allowlist；重复安装幂等；外部改写后 `VerifyHooks=modified`；卸载清理自有条目/备份/状态文件且保留凭据值 | PASS |
| `TestE2EInstallConflictDoesNotLeakSecret` | `hooks` 非 mapping、事件键非 sequence：返回 `ErrHooksConflict`、原文件不变、错误只含键名不含伪密钥 | PASS |
| `TestE2ECapabilityStates` | `enabled=false`→runtime unsupported；未安装→unsupported；安装未 consent→unknown(`pending_review`)；临时 home allowlist→unknown(`pending_restart`)；真实事件后→supported + sync `observe/block/redact`；状态缺失→`pending_restart`；状态损坏→unknown（状态文件不可读）；配置被改写→integrity `modified` 且 sync 仅 observe；0.20.4→unsupported；版本不可读→unsupported；0.21.0→install supported 且 observe 能力集合恰为写死的 11 个事件（不新增订阅）；Desktop/ACP unsupported；reason 全部非空且不含伪密钥 | PASS |
| `TestE2EHermesCLIHooksTest` | 真实 `hermes hooks test pre_tool_call --for-tool terminal --payload-file <夹具>` 执行安装后的 Axivow 命令，`parsed (Hermes wire shape)` 为 block；`post_tool_call` 输出 `parsed: <none`；spool 含产品/事件/session/canary，伪密钥不落盘；11 个自有条目仍在 | PASS（约 20s；首次在新 HERMES_HOME 会触发 Hermes 自身依赖准备） |
| `TestE2EHermesCLIHooksListConsentStatus` | 真实 `hermes hooks list`（临时 HOME/HERMES_HOME）：安装后未写 allowlist，11 个自有条目全部报告 `✗ not allowlisted`，没有 `✓ allowed`，每个事件键都出现；安装器不创建 `shell-hooks-allowlist.json`；能力 `hook:consent=untrusted` | PASS（25.24s） |
| `TestE2EHermesCLIFailClosedBlock` | 故障注入：`fail_closed: true` 安装后用超过 1 MiB 的载荷触发 Axivow 内部错误，`hermes hooks test pre_tool_call` 报告 `exit=2` 与 `{"action":"block"}`，message 来自 Axivow stderr（“Hook 输入超过 1 MiB 上限”）；覆盖缺口只写事件名与 `native_payload` 未收集声明，不含任何载荷；对照组（Axivow 配置与条目均 `fail_closed=false`）同样失败为 `exit=1` + `parsed: <none`（fail-open） | PASS（20.67s） |

### 11.4 执行命令与结果

在测试机仓库根执行（`vm.sh` 只读取凭据，不落盘）：

```bash
gofmt -l ./agent/                                  # 无输出
go test ./agent/internal/adapter/hermes/ -run TestE2E -count=1 -v
# PASS：7 个顶层用例全部通过（含 6 个子用例），66.619s
go test ./agent/... -count=1                       # 全部 ok（hermes 包 75.198s）
go vet ./agent/... && go build ./agent/cmd/axivow-agent   # 通过
```

`vm.sh verify`（同步 + `go test ./agent/... && go vet ./agent/... && go build
./agent/cmd/axivow-agent`）退出码 0，在提交前内容上执行。

### 11.5 实测发现（v0.22.5）

1. `hermes hooks test --payload-file` 把载荷文件合并进**合成载荷的 `extra`**：顶层
   `tool_input`、`tool_call_id` 仍是 Hermes 合成值（本次为 `echo hello` / `test-call`），
   `session_id` 取载荷文件值。因此 CLI 用例用 `session_id` + 非空 `tool_call_id` 断言
   关联，并用独立 canary 证明载荷确实进入 Hook 输入，不绑定 Hermes 合成常量。
2. `hermes hooks test` 在没有 allowlist 条目的临时 HERMES_HOME 下仍执行 hook，即该子
   命令**绕过首次 consent**；它不能用于验证真实 TTY consent 流程。
3. `hooks test` 对 `pre_tool_call` 输出 `parsed (Hermes wire shape)`，对
   `post_tool_call` 输出 `parsed: <none — hook contributed nothing to the dispatcher>`，
   与本契约 §5 的同步控制点假设一致。
4. `fail_closed` 已通过故障注入验证：Axivow 内部错误在 `integrations.hermes.fail_closed=true` 时以 exit 2 结束，Hermes 对 blocking 事件返回 `{"action":"block"}` 并使用 Axivow stderr 作为 message；关闭后同样失败变为 exit 1 + 无决策（fail-open）。注意：仅把 `--config` 指向不存在的文件**不会**产生阻断——hook 进程无法读取配置时按 fail-open 处理并以 exit 0 返回（无决策），故障注入必须让错误发生在配置可读之后（本次使用超过 1 MiB 的输入）。
5. `hermes hooks list` 在临时 HERMES_HOME 下逐条显示 `✗ not allowlisted`；安装器本身不写 allowlist，consent 只能由用户在 Hermes 中完成。
6. `hermes hooks list` / `hooks test` 首次在全新 HERMES_HOME 下会触发 Hermes 自身依赖准备（约 10–20s），e2e 超时设为 10 分钟；该操作不属于 Axivow 配置写入。

### 11.6 未覆盖与已知缺口

Task 9（Backend：DLP 事件目录、按产品的会话结束、显示名、proto 注释）未实现，因此以
下验收项**未执行，也不得声称已完成**：

1. Hermes 事件在 Backend Trace 中按产品、事件名、session、turn、tool call 正确呈现。
2. 控制台创建 deny/redact 策略、经 Backend 下发并在端点生效。
3. Backend 侧会话结束与 Trace 关联行为。
4. 真实 TTY 交互式 consent（用户在 Hermes 终端逐项确认）与安装后重启语义；无 allowlist 时 `hermes hooks list` 报告未确认已由 e2e 覆盖，但不能替代 TTY 确认流程。
5. 实机会话中 deny/redact 对**模型驱动的真实工具执行**的阻断/改写效果（含模型收到 message）；这需要 live provider，且 Backend Task 9 未实现，仍**未验证**。
6. 端点级 Kill Switch 终止真实 Hermes 会话（当前只有进程匹配与 PID 记录的单测）。
7. Desktop/ACP 表面（按设计 `unsupported`）。
8. §9「仍需实机确认」其余条目：`on_session_finalize`/`on_session_reset` 的 extra 键名、
   多 hook 同时 modify 的合并语义、gateway 平台映射、Windows 引号解析等。

## 12. 参考

- Hermes 源码：`agent/shell_hooks.py`、`hermes_cli/plugins.py`、`hermes_cli/config.py`、`agent/turn_context.py`、`agent/turn_finalizer.py`、`tools/delegate_tool.py`
- 随包文档：`website/docs/user-guide/features/hooks.md`（shell hooks 契约依据；公开文档站主要描述 plugin hooks，不作为本契约来源）
- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §6
- [Codex hook adapter 契约](codex-adapter-hooks.md)（同类文档结构参考）

## 13. 逐规则阻断验证状态（2026-11-03；2026-12-05 修订）

> **2026-12-05 更新：** 本地规则引擎与 `agent/internal/adapter/hermes/hook.go` 的 `VerifiedBlockRules` 已随提交 `bce2394` 删除。当前 `pre_tool_call` 同步门禁只执行 always-on 自保护（`runtime.SynchronousDecision`），不再按平台策略规则 deny。下表是已删除规则引擎的历史验证记录，不代表当前能力。

历史上 Hermes 的 `pre_tool_call` 曾按逐规则白名单决定是否允许实际 deny；未列入白名单的规则即使策略为 block，也只记录 `would_block`。

当时 macOS VM 已验证：

| 规则 | 控制点 | 结果 |
| --- | --- | --- |
| `rt.command.recursive_delete` | `pre_tool_call` | `denied` / `emitted_deny`，命令未执行，Hermes 返回 `Axivow Security blocked` |
