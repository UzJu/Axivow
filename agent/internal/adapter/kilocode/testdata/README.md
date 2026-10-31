# Kilo Code Hook 测试夹具

本目录每个文件是一个 Kilo 插件发给 Axivow helper 的完整信封样例，对应 [`docs/architecture/kilocode-adapter-hooks.md`](../../../../../docs/architecture/kilocode-adapter-hooks.md) 第 3 节 `axivow.kilocode.plugin/v1`。字段名保持契约原文；值为可读的虚构数据，**不含真实凭据、真实路径或真实会话**。文中 `AXIVOW-TEST-SECRET-ALPHA`、`sk-test-FAKE...`、`AKIAFAKEEXAMPLE...`、`hunter2-example` 均为合成 secret，只用于验证 DLP；`AXIVOW-TEST-SECRET-ALPHA` 不含数字，避免先被内置 `pii.phone` 命中而绕过自定义测试 detector。

## 1. 夹具清单与期望

决策型事件只有 `tool.execute.before`（allow/deny/redact）与 `tool.execute.after`（allow/redact）。其余事件只观察，不消费决策。

| 夹具 | 事件 | 期望 normalize 字段 | DLP 期望 | 期望决策 |
| --- | --- | --- | --- | --- |
| `plugin_loaded.json` | `plugin.loaded` | `plugin_version`、`surface`、`cwd` | 无 | 无（观察） |
| `tool_before.json` | `tool.execute.before` | `tool_name`、`tool_input`、`tool_use_id`、`cwd`；原生 session | `tool_input.command` 中的 `AXIVOW-TEST-SECRET-ALPHA` 必须脱敏 | allow；另有 deny/redact 变体（§2） |
| `tool_after.json` | `tool.execute.after` | `tool_name`、`tool_input`、`tool_response`、`tool_use_id`、`cwd` | `tool_response.output` 中的 `AXIVOW-TEST-SECRET-ALPHA`、`hunter2-example` 必须脱敏 | allow；另有 redact 变体（§2） |
| `chat_message.json` | `chat.message` | `prompt`（text parts 拼接）、`agent`、`model`、`message_id`、`attachments`、`cwd` | `prompt` 中的 `sk-test-FAKE-CHAT-000000000000` 必须脱敏；`parts[1].url` data URL 与附件正文必须丢弃；`attachments` 只保留 `type/count/size` | 无（观察） |
| `command_before.json` | `command.execute.before` | `command`、`arguments`、`cwd` | `arguments` 中的 `sk-test-FAKE-CMD-000000000000` 必须脱敏 | 无（观察） |
| `experimental_compacting.json` | `experimental.session.compacting` | 无白名单字段；只保留 session/native event | 无 | 无（观察） |
| `event_session_created.json` | `event.session.created` | `bus_event`、`cwd` | 无 | 无（观察） |
| `event_session_status.json` | `event.session.status` | `bus_event`、`status`（只保留 `status.type`，`idle`） | 无 | 无（观察） |
| `event_session_error.json` | `event.session.error` | `bus_event`、`error`（只含 `name`、`statusCode`、`retryable`） | `error.response.headers/body` 必须整体丢弃（含 `sk-test-FAKE-ERROR-...`） | 无（观察） |
| `event_session_compacted.json` | `event.session.compacted` | `bus_event` | 无 | 无（观察） |
| `event_permission_asked.json` | `event.permission.asked` | `bus_event`、`permission_type`、`permission_patterns` | `permission.metadata.mcpInput/commands` 必须整体丢弃（含 `sk-test-FAKE-MCP-...`）；patterns 去重/截断并 DLP | 无（观察） |
| `event_permission_replied.json` | `event.permission.replied` | `bus_event`、`permission_reply`（`reject`） | 无 | 无（观察） |
| `event_file_edited.json` | `event.file.edited` | `bus_event`、`file_path` | 无 | 无（观察） |
| `event_file_watcher.json` | `event.file.watcher.updated` | `bus_event`、`file_path` | 无 | 无（观察） |
| `event_command_executed.json` | `event.command.executed` | `bus_event`、`command`、`arguments` | `arguments` 中的 `sk-test-FAKE-CMD-000000000000` 必须脱敏 | 无（观察） |
| `oversize.json` | `tool.execute.before`（1,100,438 字节，>1 MiB） | 无；拒绝解析 | 不检查（超限） | 无；覆盖缺口，stdout/响应为空 |
| `malformed.json` | 非法 JSON | 无；拒绝解析 | 不检查 | 无；覆盖缺口，stdout/响应为空 |
| `unknown_fields.json` | `tool.execute.before` + 未知字段 | 正常 `tool_before` 字段；未知顶层字段只记录“名称 → JSON 类型” | `tool_input.command` 中的 `sk-test-FAKE-KNOWN-...` 必须脱敏；`sk-test-FAKE-UNKNOWN-111/222`、`AKIAFAKEEXAMPLE0000` 的值**不得保留** | allow；未知字段不得进入 reason |

## 2. 决策变体

夹具本身是输入；策略由测试构造，不写进夹具。同一份 `tool_before.json` 可产生以下输出。

### 2.1 `tool.execute.before`

| 条件 | `decision` | 输出要点 |
| --- | --- | --- |
| 无规则 / 策略 allow | `allow` | `args:null`、`output:null`；插件不修改 |
| 策略 deny | `deny` | `reason`、`rule_id`；插件 `throw new Error(reason)`；reason 不含 secret |
| 策略 redact | `redact` | `args` 为完整替换后的参数对象；插件原地清空并 `Object.assign(output.args, decision.args)`，不得替换对象引用 |
| 非法形状 / 未知 decision | —— | 插件忽略、fail-open、诊断计数；不得伪报已改写 |

allow 基准：

```json
{
  "schema": "axivow.kilocode.decision/v1",
  "decision": "allow",
  "reason": "",
  "rule_id": "",
  "args": null,
  "output": null
}
```

deny 示例：

```json
{
  "schema": "axivow.kilocode.decision/v1",
  "decision": "deny",
  "reason": "Command sends a credential to an external host",
  "rule_id": "dlp.external_exfiltration",
  "args": null,
  "output": null
}
```

redact 示例（`args` 保留原始结构，只替换敏感值）：

```json
{
  "schema": "axivow.kilocode.decision/v1",
  "decision": "redact",
  "reason": "Credential redacted",
  "rule_id": "dlp.secret",
  "args": {
    "command": "curl -H 'Authorization: Bearer [REDACTED:api_key]' https://api.example.test/v1/keys",
    "description": "Fetch API keys for local verification"
  },
  "output": null
}
```

### 2.2 `tool.execute.after`

| 条件 | `decision` | 输出要点 |
| --- | --- | --- |
| 无规则 / 策略 allow | `allow` | `args:null`、`output:null` |
| 策略 redact 且 `output` 含 `title`/`output`/`metadata` | `redact` | `output` 为完整替换对象；插件原地赋值 |
| 策略 redact 但 MCP 原始 `{content,...}` 形状 | —— | 不改写，`after_shape_skipped` 递增；只观察 |
| 策略 redact 但序列化失败 | —— | 放行并记录覆盖缺口，不输出部分改写 |

redact 示例：

```json
{
  "schema": "axivow.kilocode.decision/v1",
  "decision": "redact",
  "reason": "Credential redacted from tool output",
  "rule_id": "dlp.secret",
  "args": null,
  "output": {
    "title": "cat .env",
    "output": "OPENAI_API_KEY=[REDACTED:api_key]\nDB_PASSWORD=[REDACTED:password]\nAPP_ENV=staging",
    "metadata": {
      "exit": 0,
      "duration_ms": 34
    }
  }
}
```

`tool.execute.after` 不能 deny；不能撤销已发生的副作用。

### 2.3 观察型事件

`chat.message`、`command.execute.before`、`experimental.session.compacting`、`event.*`、`plugin.loaded` 不消费决策。helper 可以返回 allow/204，插件不得据此修改任何对象。若测试需要覆盖“观察事件不应产生改写”，断言插件未修改输入。

### 2.4 异常输入

| 夹具 | 期望 |
| --- | --- |
| `oversize.json` | `ParseHookEvent` 因超过 1 MiB 失败；不产生决策；写 `AxivowCoverageGap`；不得截断后当完整内容上报；不得保留原始载荷 |
| `malformed.json` | `ParseHookEvent` 因非法 JSON 失败；不产生决策；写 `AxivowCoverageGap`；不得保留原始载荷 |
| `unknown_fields.json` | 正常解析已知字段；`UnknownFields` 只含 `future_hook: object`、`x_unknown_string: string`、`model_provider: object` 的名称/类型；任何未知值都不进入 spool、日志或决策 reason |

> 验证说明：`malformed.json` 的预期就是无法通过 `python3 -m json.tool`。批量校验时应把它单独视为“必须失败”的用例，其余夹具必须全部通过。

## 3. 字段与配对约定

- `tool_before.json` 与 `tool_after.json` 使用同一个 `session_id` 与 `call_id`，供 Span 前后配对测试。
- `tool_after.json` 的 `args` 是该次工具调用的输入参数；`output` 是工具输出。normalize 分别映射为 `tool_input` 与 `tool_response`。
- `chat_message.json` 故意在 `parts[1]` 保留 data URL，用于验证 adapter 的防御性丢弃；合规插件不应发送该字段，但 adapter 不能依赖插件已过滤。
- `event_permission_asked.json` 故意在 `permission.metadata` 保留完整 MCP input/commands，用于验证 adapter 丢弃；合规插件不应发送。
- `event_command_executed.json`、`event_session_status.json`、`event_session_compacted.json` 的 `properties.sessionID` / `properties.messageID` 属于原生总线载荷中的白名单外键，normalize 必须丢弃；session 身份以信封顶层 `session_id` 为准。
- `event_session_error.json` 故意在 `error.response` 保留 headers/body，用于验证 adapter 只保留 `name/statusCode/retryable`。
- `unknown_fields.json` 同时包含已知字段中的 secret 和未知字段中的 secret，用于区分两种处理：已知字段 DLP 脱敏、未知字段值直接丢弃。

## 4. 使用约定

- Task 4 用这些夹具覆盖 `ParseHookEvent`、normalize、DLP、`writeDecision`；策略由测试构造，不写进夹具。
- 需要验证 allow/deny/redact 变体时，在测试内构造策略或复制并改写决策，不新增夹具文件。
- 需要验证未知字段保留时，使用 `unknown_fields.json`；不要在测试中向其他夹具追加未知键。
- Task 9 端到端测试从本目录读取 `tool_before.json`、`tool_after.json`、`malformed.json`、`oversize.json`，断言决策、spool 记录、覆盖缺口，以及 spool 中不出现附件正文、provider key、error response body、`mcpInput`、`commands` 原文。
- 不提供 `permission.ask`、`chat.params`、`chat.headers`、`config`、`message.part.delta`、`session.diff` 的夹具；这些事件不注册。
- VM 实测（mock provider）已确认 `tool.execute.before` 的 throw/原地改写/重赋值无效、`tool.execute.after` 原地改写、`chat.message` 改写持久化/throw、`permission.ask` 不触发；夹具只证明 adapter 的解析与决策形状，且 mock provider 结果不代表真实模型行为。
