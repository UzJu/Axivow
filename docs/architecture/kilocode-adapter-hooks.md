# Kilo Code Hook Adapter 契约

- 状态：契约基线，Task 1 冻结；实机验证门 **unverified（待虚拟机验证）**
- 日期：2026-10-31
- 范围：Axivow Endpoint Agent 的 `kilocode` adapter 接入 Kilo Code 7.8.x 进程内 JS/TS 插件 API 的事件目录、信封、决策、字段白名单、失败语义、信任模型、覆盖盲区、能力影响与验证记录。
- 上游事实来源：[Kilo 插件官方文档](https://kilo.ai/docs/automate/extending/plugins)、[Claude Code → Kilo 迁移指南](https://kilo.ai/articles/claude-code-to-kilo-code-migration-guide)、[Kilo 源码仓库](https://github.com/Kilo-Org/kilocode)、`@kilocode/plugin`（npm registry 查询，2026-10-31）。
- 测试夹具：`agent/internal/adapter/kilocode/testdata/events/`（期望 normalize 字段、DLP 与决策见同目录 `README.md`）。

本文档是后续 Kilo 实现（配置、adapter、信封解析、normalize、DLP、决策、安装、能力上报、端到端验收）的共同契约。实现与本文档不一致时，先修改本文档并说明理由，不在代码中静默偏离。

## 0. 事实分级

全文使用三种标记，不得混读：

| 标记 | 含义 | 允许的结论 |
| --- | --- | --- |
| **【源码/文档确认】** | 已在 2026-10-31 由 Kilo 官方文档、`Kilo-Org/kilocode` 源码或 npm registry 核对 | 可作为契约依据 |
| **【推断】** | 由源码/文档语义推导，但未在真实 Kilo 上观察 | 只能作为设计假设，验证前不得上报为 supported |
| **【未实机验证（待虚拟机验证）】** | 需要在真实 Kilo 7.8.x CLI/VS Code 上执行验证门 | 能力状态保持 `unknown`，不得声称已阻断 |

R1 裁定：用户要求全部实机验证必须在虚拟机 `10.211.55.9` 上执行；SSH 与虚拟机操作由控制器负责，本 Task 不在本机或通过 SSH 执行验证。实机验证门第 1–10 项全部记为 `unverified（待虚拟机验证）`，不声称通过。第 2/3 项“未验证”不等于“验证失败”，因此继续产出契约与夹具，但阻断/改写能力只在虚拟机验证通过后才可升为 `supported`。

## 1. 版本矩阵与许可

| 项 | 结论 | 置信度 / 依据 |
| --- | --- | --- |
| Kilo CLI / VS Code | 7.8.x；本文以 7.8.18 为契约基线 | 【源码/文档确认】npm `@kilocode/cli` latest 7.8.18 |
| `@kilocode/plugin` | latest `7.8.18`；rc `7.8.25` | 【源码/文档确认】npm registry |
| Kilo 仓库 main | `7.8.25` | 【源码/文档确认】Kilo 仓库 |
| 最低支持版本 | `7.8.0`；低于此版本报 `unknown`/`unsupported`，不猜测兼容 | 【推断】基于 V1 插件 API 在该版本线稳定 |
| 插件 API 首次发布 | `1.0.1`（2026-01-29）；随后版本号与产品线对齐为 7.8.x | 【源码/文档确认】npm registry |
| 上游关系 | Kilo V1 插件 API 与 OpenCode 1.19.x 类型几乎一致；上游 `sst/opencode` 已重定向到 `anomalyco/opencode`，上游 dev 已迁移 V2，Kilo 仍用 V1 | 【源码/文档确认】源码 diff |
| 许可 | MIT；归属 Kilo-Org / Kilo Code 项目 | 【源码/文档确认】仓库 LICENSE、npm license 字段 |
| 运行表面 | CLI 与 VS Code 共用同一插件 API；VS Code 扩展 spawn `kilo serve`，插件在该 server 进程内执行 | 【源码/文档确认】`packages/kilo-vscode/src/services/cli-backend/server-manager.ts`（仓库路径）；【未实机验证】实际加载与归属 |

版本门槛规则：

- 版本 `< 7.8.0` 或无法探测：`hook:runtime`、`hook:install` 为 `unsupported` / `unknown`，不写插件文件。
- 版本 `≥ 7.8.0` 且插件已安装：允许观察；`hook:runtime` 在收到新鲜心跳前保持 `unknown`。
- 版本字段缺失、输出无法解析、探测超时：返回空版本和原因，不猜测，不降级为“已可用”。

## 2. Hook 目录与语义

Kilo 没有 shell-command / HTTP / MCP-tool / prompt / agent hook；扩展点是进程内 JS/TS 插件。插件默认导出 `{ id, server }`，`server: (input, options?) => Promise<Hooks>`；本地文件插件必须导出 `id`。【源码/文档确认】

| Hook | 触发时机 | 输入字段 | 输出/可改写字段 | 可阻断 | 可改写 | 失败语义 | 置信度 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `tool.execute.before` | 工具执行前，`ctx.ask` 权限询问之前；内置/MCP/自定义/子任务/Code Mode 都经过 | `tool`、`sessionID`、`callID` | `output.args` | 是：throw 阻断单次工具，session 继续，模型收到 `tool-error` | 是：仅原地改 `output.args`；重新赋值对象不生效 | throw 只影响该次工具；不终止 session | 【源码/文档确认】；【未实机验证】throw/原地语义 |
| `tool.execute.after` | 工具执行后 | `tool`、`sessionID`、`callID`、`args` | `output.title`、`output.output`、`output.metadata` | 否：工具已执行，不能撤销副作用 | 是：原地改上述字段 | 改写失败不影响已发生的副作用 | 【源码/文档确认】；【未实机验证】实际改写；MCP 分支传原始 `{content,...}`，与声明类型不一致 |
| `chat.message` | 用户新消息到达时 | `sessionID`、`agent`、`model`、`messageID` | `output.message`、`output.parts` | 否：throw 是整轮失败，不是标准 deny 语义 | 是：修改会持久化 | throw 使整轮失败；不是可用的阻断契约 | 【源码/文档确认】；【未实机验证】UX 与持久化 |
| `command.execute.before` | slash 命令执行前 | `command`、`sessionID`、`arguments` | `output.parts` | 是：throw 可中止命令 | 是：可改 parts | 模板里的 `` !`cmd` `` 已在此之前执行 | 【源码/文档确认】；首期只观察 |
| `permission.ask` | **不支持**：7.3.0 起运行时没有 `plugin.trigger("permission.ask")` | `Permission`（仅类型/文档存在） | `status`（仅类型/文档存在） | 否 | 否 | 永不触发；实际权限走总线事件 `permission.asked` / `permission.replied` | 【源码/文档确认】；**文档/类型滞后**：官方文档仍宣传该 hook |
| `event` | 任意总线事件 | `{ event: { id, type, properties } }` | 无 | 否 | 否 | fire-and-forget：不 await、不 catch；只投递同 directory 事件；不保证完整/有序/必达 | 【源码/文档确认】；【未实机验证】投递范围 |
| `chat.params` / `chat.headers` | 模型请求前 | 含 provider 对象/请求头 | 参数/headers | 抛错使请求失败 | 是 | provider 可能含明文 `key` | 【源码/文档确认】；**Axivow 首期不注册** |
| `config` | 启动时一次 | 完整配置 | 原地修改 | 否 | 是 | 可能含凭据 | 【源码/文档确认】；**Axivow 首期不注册** |
| `shell.env` / `tool` / `tool.definition` / `auth` / `provider` / `experimental.*` | 其他扩展点 | 各自定义 | 各自定义 | 依实现 | 依实现 | 不在首期注册范围 | 【源码/文档确认】；不纳入本契约 |

### 2.1 `permission.ask` 明确不支持

- 状态：`unsupported`。
- 原因：**7.3.0 起运行时无触发点，文档/类型滞后**。官方文档仍描述“可 auto-allow/auto-deny 权限提示”，但 7.8.x 运行时没有对应 `plugin.trigger` 调用。
- 影响：Axivow 不能在权限弹窗层同步 allow/deny；不得按迁移指南实现 `permission.ask`。权限观察只能使用 `permission.asked` / `permission.replied`。
- 注意：auto-approve 不会发出 `permission.asked`，因此观察也不完整。

### 2.2 `event` 语义

- fire-and-forget：Kilo 以 `void` 调用，不 await、不 catch；插件抛错不会回传给模型，也不会阻止操作。
- 只投递与当前 directory 相同的事件；多窗口/多 server 进程之间不保证可见。
- 不保证完整、有序、必达；不能作为审计的完整来源。
- `session.idle` 已 deprecated；使用 `session.status` 替代。
- 高频事件（`message.part.delta`、`message.part.updated`）首期不订阅；`session.diff`、`session.next.*` 首期不使用。

## 3. 信封 schema `axivow.kilocode.plugin/v1`

插件把每次 hook 调用转换为一个 JSON 信封，POST 到本机 helper（`/v1/hook/kilocode`）或经 CLI 回退写入 stdin。信封是 Task 4 `ParseHookEvent` 的唯一输入契约。

### 3.1 基准示例

```json
{
  "schema": "axivow.kilocode.plugin/v1",
  "event": "tool.execute.before",
  "session_id": "ses_...",
  "call_id": "call_...",
  "tool": "bash",
  "args": {"command": "..."},
  "cwd": "/workspace",
  "surface": "cli",
  "plugin_version": "7.8.18",
  "observed_at": "2026-10-31T00:00:00Z",
  "diagnostics": {"observe_dropped": 0, "fallback_failures": 0}
}
```

### 3.2 字段表

| 字段 | 类型 | 必填 | 适用事件 | 说明 |
| --- | --- | --- | --- | --- |
| `schema` | string | 是 | 全部 | 固定 `axivow.kilocode.plugin/v1`；不匹配则拒绝解析 |
| `event` | string | 是 | 全部 | 必须是第 5 节事件目录中的名字；未知事件丢弃并计入 `dropped_events` |
| `session_id` | string | 会话级事件必填 | 除 `plugin.loaded` 外 | 原生 session ID；映射 `NativeSessionID` |
| `call_id` | string | 工具事件必填 | `tool.execute.before/after` | 原生 call ID；映射 `NativeToolID`，用于前后配对 |
| `tool` | string | 工具事件必填 | `tool.execute.before/after` | Kilo 工具名（如 `bash`、MCP 工具名） |
| `args` | object | 工具前/命令事件必填 | `tool.execute.before`、`command.execute.before` | 工具参数；命令事件为 `{command, arguments}` |
| `output` | object | 工具后必填 | `tool.execute.after` | 工具输出；仅允许改写 `title/output/metadata` |
| `cwd` | string | 是 | 全部 | 绝对工作目录；`plugin.loaded` 用 `process.cwd()` |
| `surface` | string | 是 | 全部 | `cli` / `vs-code` / `unknown`；插件只能做启发式判断 |
| `plugin_version` | string | 是 | 全部 | 插件 API 版本（7.8.x），不是 Axivow 版本 |
| `observed_at` | string | 是 | 全部 | RFC3339 UTC；插件本地时钟 |
| `diagnostics` | object | 是 | 全部 | `observe_dropped`、`fallback_failures` 为必填整数；可含 `dropped_events`、`after_shape_skipped`、`throttled`、`queue_full`；不得含内容 |
| `message` | object | 否 | `chat.message` | 至少含 `id`、`role`；不得含附件正文 |
| `parts` | array | 否 | `chat.message` | 消息 parts；文本用于 `prompt`，文件/图片只保留类型/数量/大小 |
| `attachments` | array | 否 | `chat.message` | 摘要数组：`{type, count, size}`；禁止 data URL、正文、路径、内容哈希 |
| `agent` | string | 否 | `chat.message` | Kilo agent 名称 |
| `model` | string | 否 | `chat.message` | 模型标识；不得含 provider 凭据 |
| `message_id` | string | 否 | `chat.message` | 消息 ID；可由 `message.id` 提升 |
| `permission` | object | 否 | `permission.asked/replied` | `{id, type, patterns, reply}`；`patterns` 去重/截断；禁止 `metadata.mcpInput`、`metadata.commands` |
| `error` | object | 否 | `session.error` | 只允许 `{name, statusCode, retryable}`；禁止 response headers/body |
| `properties` | object | 否 | `event.*` | 总线事件属性的白名单子集；用于派生 `bus_event`、`file_path`、`command`、`arguments` |
| 未知顶层字段 | any | 否 | 全部 | 解析器记录“字段名 → JSON 类型”，**不保留值**；未知字段不得影响决策 |

### 3.3 总线事件封装

`event.*` 信封的 `event` 是 Axivow 名字（如 `event.session.status`）；原生总线类型由去掉 `event.` 前缀得到（如 `session.status`），写入 normalize 的 `bus_event`。原始 `properties` 只允许白名单子集：

| 原生事件 | 信封 `properties` 允许字段 | normalize 结果 |
| --- | --- | --- |
| `session.created` | `type`、`info.id`、`info.directory`、`info.title` | `bus_event` |
| `session.status` | `type`、`status.type` | `bus_event`；只保留状态 `type` |
| `session.error` | `type` | `bus_event`；错误详情走 `error` 字段 |
| `session.compacted` | `type` | `bus_event` |
| `permission.asked` | `type` | `bus_event`；权限详情走 `permission` 字段 |
| `permission.replied` | `type` | `bus_event`；回复走 `permission.reply` |
| `file.edited` | `type`、`file` | `file_path` |
| `file.watcher.updated` | `type`、`file`、`event` | `file_path` |
| `command.executed` | `type`、`name`、`arguments` | `command`、`arguments` |

不允许在 `properties` 中出现：完整命令展开、`mcpInput`、`commands`、附件正文、diff 全文、错误响应体、provider 配置。

## 4. 决策 schema `axivow.kilocode.decision/v1`

helper 或 CLI 回退对**决策型 hook**返回一个 JSON 决策。只有 `tool.execute.before` 可以 deny；`tool.execute.before` 与 `tool.execute.after` 可以 redact。其余事件只观察，不消费决策。

### 4.1 基准示例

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

### 4.2 字段与语义

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `schema` | string | 是 | 固定 `axivow.kilocode.decision/v1` |
| `decision` | string | 是 | `allow` / `deny` / `redact` |
| `reason` | string | 是（可为空） | 面向模型/用户的简要原因；**不得包含命中的 secret 原文** |
| `rule_id` | string | 是（可为空） | 平台规则 ID；无规则时为空 |
| `args` | object/null | redact 且事件为 `tool.execute.before` 时必填 | 完整替换后的工具参数对象；插件必须原地清空并 `Object.assign(output.args, decision.args)` |
| `output` | object/null | redact 且事件为 `tool.execute.after` 时必填 | 只允许含 `title`、`output`、`metadata` 的完整替换对象 |

决策规则：

1. `allow`：`args`/`output` 为 `null`；插件不修改任何对象。
2. `deny`：仅 `tool.execute.before` 合法。插件 `throw new Error(reason)`；该次工具不执行，session 继续，模型收到 `tool-error`。【未实机验证】
3. `redact`：
   - `tool.execute.before`：插件只能原地修改字段，不能替换 `output.args` 引用。改写失败时放行并记录覆盖缺口，不得伪报已脱敏。
   - `tool.execute.after`：只有当前 `output` 含 `title`/`output`/`metadata` 时才应用；MCP 原始 `{content,...}` 只观察，计数 `after_shape_skipped`，绝不盲写。
4. 未知 `schema`、未知 `decision`、`args`/`output` 形状不合法：插件忽略决策、fail-open，并增加诊断计数；不得把未执行的改写上报为成功。
5. 非决策型 hook（`chat.message`、`command.execute.before`、`experimental.session.compacting`、`event.*`）不消费决策；helper 返回内容只作为观察确认。
6. Kilo 不返回“决策已生效”回执。spool `execution_status` 只使用 `emitted_deny` / `emitted_redact` / `would_block` / `not_applied`，**不得使用 `enforced`**。

## 5. 事件目录（Axivow 注册名）

以下名字是契约冻结值；Task 2 注册表、Task 6 manifest、Task 4 normalize、策略事件名校验必须逐字一致。

| Axivow 事件名 | 类型 | 决策型 | 观察说明 |
| --- | --- | --- | --- |
| `plugin.loaded` | Axivow 合成 | 否 | 插件加载时发送；用于心跳与能力 |
| `chat.message` | Kilo hook | 否 | 只观察；不改写、不阻断 |
| `tool.execute.before` | Kilo hook | 是（allow/deny/redact） | 唯一同步阻断点 |
| `tool.execute.after` | Kilo hook | 是（allow/redact） | 不能阻断副作用 |
| `command.execute.before` | Kilo hook | 否 | 只观察；模板 shell 已执行 |
| `experimental.session.compacting` | Kilo hook | 否 | 只观察；experimental |
| `event.session.created` | 总线 | 否 | `bus_event` |
| `event.session.status` | 总线 | 否 | `bus_event`；替代 deprecated 的 `session.idle` |
| `event.session.error` | 总线 | 否 | 只保留 name/statusCode/retryable |
| `event.session.compacted` | 总线 | 否 | `bus_event` |
| `event.permission.asked` | 总线 | 否 | 保留 type/patterns；丢弃 metadata |
| `event.permission.replied` | 总线 | 否 | 保留 reply |
| `event.file.edited` | 总线 | 否 | `file_path` |
| `event.file.watcher.updated` | 总线 | 否 | `file_path` |
| `event.command.executed` | 总线 | 否 | `command`、`arguments` |

不注册：`permission.ask`（unsupported）、`chat.params`、`chat.headers`、`config`、`message.part.delta`、`message.part.updated`、`session.diff`、`session.next.*`、`pty.*`、`lsp.*`、`todo.*`。

## 6. 字段白名单

### 6.1 允许进入 normalize / spool 的字段

| normalize 字段 | 来源 | 处理 |
| --- | --- | --- |
| `prompt` | `chat.message` 的 text parts 拼接 | 最多 32 KiB；DLP |
| `tool_name` | `tool` | 原样；策略据此匹配 |
| `tool_input` | `args`（`tool.execute.before/after`） | DLP；保持对象结构；只改写可安全序列化的字段 |
| `tool_response` | `output`（`tool.execute.after`） | 最多 32 KiB；截断标 `truncated`；MCP 只保留 content 类型/数量/大小；DLP |
| `tool_use_id` | `call_id` | 映射 `NativeToolID`，用于前后配对 |
| `cwd` | `cwd` | 绝对路径 |
| `error` | `error` | 只保留 `name`、`statusCode`、`retryable` |
| `permission_type` | `permission.type` | DLP |
| `permission_patterns` | `permission.patterns` | 去重、截断、DLP |
| `permission_reply` | `permission.reply` | 原样 |
| `bus_event` | `event` 去前缀 / `properties.type` | 只保留已知总线类型 |
| `file_path` | `properties.file` | 路径；不读取文件内容 |
| `command` | `args.command` / `properties.name` | 命令名；不保留模板展开全文 |
| `arguments` | `args.arguments` / `properties.arguments` | DLP |
| `attachments` | `chat.message` 附件 part | 只保留 `type`、`count`、`size`；禁止正文/data URL/路径/哈希 |
| `agent` | `chat.message` | 原样 |
| `model` | `chat.message` | 原样；不含 provider 凭据 |
| `message_id` | `chat.message` | 原样 |
| `plugin_version` | `plugin.loaded` | 原样 |
| `surface` | 信封 | `cli` / `vs-code` / `unknown` |

`session_id`、`event`、`call_id`、`tool` 映射到原生 ID/事件名，不作为普通字段重复上报。

### 6.2 禁止采集/上报

- provider key、API key、认证 token、cookie、auth store 内容。
- 环境变量值；插件只允许读取 `VSCODE_PID` / `VSCODE_IPC_HOOK_CLI` 的**存在性**用于 surface 启发式，不得读取或上报其值。
- 附件正文、data URL、附件路径、内容哈希（首期只保留类型/数量/大小）。
- `session.diff` 的文件 before/after 全文。
- `session.error` 的 response headers/body。
- `permission.asked.metadata.mcpInput`、`metadata.commands` 的完整内容。
- `message.part.delta` / `message.part.updated` 的流式 token。
- Kilo `config`、`chat.params`、`chat.headers`、provider 对象。
- 未知字段的值；只记录字段名和 JSON 类型。

## 7. 失败语义

| 场景 | 行为 | 上报 |
| --- | --- | --- |
| 插件未安装 / 未加载 | Kilo 正常运行；无 Axivow 事件 | 能力 `hook:runtime unknown`；不得称已保护 |
| 插件加载失败 | Kilo **fail-open**，继续启动 | 心跳缺失；能力 `unknown` |
| `KILO_PURE=1` / `--pure` | 外部插件被禁用；Axivow 无事件 | 能力 `unknown`；原因写明可能被 pure 模式禁用 |
| 项目插件覆盖全局插件 | 加载顺序：内置 → 全局 config → 全局 plugin 目录 → 项目 config → 项目 plugin 目录；后声明来源去重获胜；项目插件可撤销 Axivow 改写 | 能力不得声称 `enforced`；发现项目插件文件时标风险资产 |
| hook 永不 resolve | Kilo **没有 hook 超时**，会卡住工具调用/模型请求；Axivow 插件必须自带超时 | 超时后返回 allow/跳过，`fallback_failures` 递增；不得留下未决 Promise |
| helper 不可用 | 同步 hook 回退 CLI；仍失败则 fail-open | `diagnostics.fallback_failures`；下一次观察事件携带 |
| 信封非法 JSON | 不产生决策；stdout/响应为空；写覆盖缺口；不保留原载荷 | `AxivowCoverageGap`；能力不标 supported |
| 信封超过 1 MiB | 同上；拒绝解析 | 覆盖缺口；不截断后当完整内容上报 |
| 未知事件 / 未注册事件 | 丢弃，不写 spool | `dropped_events` |
| 决策 schema/形状非法 | 忽略决策，fail-open | 诊断计数 |
| `tool.execute.after` MCP 形状不符 | 不改写，只观察 | `after_shape_skipped` |
| 改写序列化失败 | 放行并记录，不输出部分改写 | 覆盖缺口；不得伪报已脱敏 |
| 多 server / 多 directory | 事件按 directory 过滤，可能丢事件或串线 | 上报 surface + server 归属 + sessionID；能力说明不完整 |

配置默认值（Task 3 落 YAML，不得在 adapter 内硬编码）：同步 helper 超时 `1500 ms`（200–5000）、CLI 回退超时 `3000 ms`（500–10000）、观察节流 `1000 ms`（0–60000）、观察队列上限 64。以上为【推断】设计值，需在虚拟机验证时确认是否足以覆盖热路径。

## 8. 信任模型

1. **插件是进程内任意代码，不是安全边界。** 插件与 `kilo serve` / CLI 同进程，无沙箱、无 hook 超时、无资源配额；可读 `process.env`、provider key、认证存储、任意文件与网络。Axivow 只能保证**自有插件**的行为，不能约束其他插件或恶意仓库。
2. **安装位置。** 只安装全局插件 `~/.config/kilo/plugin/axivow.js`（macOS/Linux）；Windows 先用 `os.UserConfigDir()/kilo/plugin/axivow.js`，实际路径【未实机验证】，可用 YAML `plugin_dir` 覆盖。不安装到项目 `.kilo/plugin/`，避免把 Axivow 代码带进仓库。
3. **文件所有权。** 插件文件带稳定 marker；拒绝覆盖非 Axivow 文件；写入加锁、备份、原子替换；卸载只删除带 marker 的 `axivow.js` 与 Axivow 状态文件，不删除整个目录、不触碰用户插件。
4. **加载顺序与覆盖。** 全局插件先加载，项目插件后加载；项目插件可以覆盖全局插件的改写。因此在不可信 workspace 上，Axivow 的 redact/deny 不是不可绕过的强制控制。能力上报不得声称 `enforced`。
5. **失败开放。** 插件加载失败、`KILO_PURE`、插件被删除、helper/CLI 不可用时，Kilo 继续运行且没有 Axivow 事件。必须通过心跳（`kilocode-runtime.json`）与能力状态暴露“未保护”，不得默认显示“已保护”。
6. **无生效回执。** Kilo 不返回决策执行确认。决策标签使用 `emitted_deny` / `emitted_redact`；只有虚拟机验证才能把对应能力从 `unknown` 升为 `supported`。
7. **最小数据。** 插件不读取 provider/config，不写日志内容，不直连 Backend；所有网络目标必须是 loopback helper。事件离开端点前完成 DLP 与凭证过滤。
8. **完整性。** 安装后记录插件 SHA-256；心跳携带 `plugin_hash`；端点 Agent 可检测文件漂移。Kilo 不校验插件签名，因此 `hook:integrity` 为 `unsupported`，哈希只能作为漂移证据，不是强制完整性。

## 9. 覆盖盲区

| 盲区 | 原因 | 影响 | 能力状态 |
| --- | --- | --- | --- |
| 用户 `!` shell 命令 | 不经过 `tool.execute.before` | 命令可能不触发 Axivow 工具门禁 | `hook:coverage:user_shell unsupported` |
| skill / command 模板 `` !`cmd` `` | 在 `command.execute.before` 之前执行 | 模板 shell 已运行，hook 只能观察 | `hook:coverage:skill_shell unsupported` |
| PTY | PTY 输入不走工具流水线 | 交互式命令不可阻断 | `hook:coverage:pty unsupported` |
| prompt 附件读取 | 附件/@资源在 `chat.message` 触发前已读取 | 敏感文件已被本地读取；只能事后观察/丢弃正文 | `hook:coverage:attachments partial` |
| Kilo 外部 MCP 客户端 | 不经过 Kilo 工具流水线 | 外部客户端调用不经 `tool.execute.before` | `hook:coverage:external_mcp unsupported` |
| `permission.ask` | 7.3.0+ 无触发点 | 不能在权限层 allow/deny | `hook:permission.ask unsupported` |
| auto-approve | 不发 `permission.asked` | 权限观察不完整 | 在 `hook:event` 原因中说明 |
| 模型请求/响应完整 DLP | 首期不注册 `chat.params`/`chat.headers`/`config` | 完整 wire payload 不可见 | 交给 Gateway 或后续评审 |
| 流式 token | 不订阅 `message.part.delta` | 实时 token 不可观察 | 首期不支持 |
| 文件 diff 全文 | 不订阅 `session.diff` | 不能做 diff 级 DLP | 首期不支持 |
| 专用生命周期 hook | Kilo 无 SessionStart/End、SubagentStart/Stop、Pre/PostCompact、PermissionDenied、模型切换 hook | 能力表不得伪造对应事件 | 逐项 `unsupported`/`unknown` |
| 多窗口/多 server | 事件按 directory 过滤 | session 可能串线或漏事件 | 待虚拟机确认归属 |
| Windows 路径 / VS Code surface | 未在虚拟机验证 | 安装路径与 surface 判断不确定 | `unknown` |

## 10. 能力影响

| 能力 | Actions | 状态 | 说明 |
| --- | --- | --- | --- |
| `hook:install` | — | `supported`（插件文件存在且 marker 正确时） | 只写全局自有文件 |
| `hook:runtime` | observe | `unknown`（待虚拟机验证） | 需版本 ≥ 7.8.0 且心跳新鲜 |
| `hook:tool.execute.before` | observe, block, redact | `unknown`（待虚拟机验证）；源码支持 | 仅覆盖经过工具流水线的调用；deny=throw 单次工具 |
| `hook:tool.execute.after` | observe, redact | `unknown`（待虚拟机验证）；源码支持 | 不能阻止已执行副作用；MCP 不盲写 |
| `hook:chat.message` | observe | `unknown`（待虚拟机验证）；源码支持 | 首期不改写、不阻断 |
| `hook:command.execute.before` | observe | `unknown`（待虚拟机验证）；源码支持 | 模板 shell 已在 hook 前执行 |
| `hook:experimental.session.compacting` | observe | `unknown`（待虚拟机验证）；experimental | 只记录 session |
| `hook:event` | observe | `unknown`（待虚拟机验证）；best-effort | fire-and-forget、同 directory、不保证完整 |
| `hook:permission.ask` | — | `unsupported` | 7.3.0+ 运行时无触发点 |
| `hook:fail_closed` | — | `unsupported` | 插件加载失败/pure/删除均 fail-open |
| `hook:integrity` | — | `unsupported` | 无签名校验；仅哈希漂移证据 |
| `hook:coverage:user_shell` | — | `unsupported` | 用户 `!` 绕过 |
| `hook:coverage:skill_shell` | — | `unsupported` | 模板 shell 在 hook 前执行 |
| `hook:coverage:pty` | — | `unsupported` | PTY 绕过 |
| `hook:coverage:external_mcp` | — | `unsupported` | 外部 MCP 客户端绕过 |
| `hook:coverage:attachments` | observe | `partial` | 附件已读取；只丢弃正文，不能回滚读取 |

Surface 不伪装：CLI 与 VS Code 共用插件 API；未在虚拟机验证的 surface 报 `unknown`，不以 CLI 能力代表 VS Code/Windows。

## 11. 实机验证记录（门禁，待虚拟机验证）

- 目标：Kilo 7.8.x（npm latest 7.8.18），CLI 与 VS Code。
- 执行位置：用户要求全部实机验证在虚拟机 `10.211.55.9` 上进行；SSH、安装与探针执行由控制器负责，本 Task 不执行本机或 SSH 验证。
- 结论：**全部 10 项 `unverified（待虚拟机验证）`**。未执行真实 Kilo 工具调用，不声称验证门通过。
- R1：第 2/3 项不是“验证失败”，而是尚未在指定虚拟机执行；契约与夹具继续产出，阻断/改写能力保持 `unknown`。

| # | 验证项 | 状态 | 证据/原因 |
| --- | --- | --- | --- |
| 1 | 插件从全局目录自动加载；`plugin.loaded` 探针执行 | `unverified（待虚拟机验证）` | 待控制器在 10.211.55.9 执行；本 Task 未验证 |
| 2 | `tool.execute.before` throw 后工具不执行、session 继续、模型收到 `tool-error` | `unverified（待虚拟机验证）` | 源码语义支持；待虚拟机验证实际行为 |
| 3 | 原地修改 `output.args` 生效；重新赋值对象不生效 | `unverified（待虚拟机验证）` | 源码语义支持；待虚拟机验证实际行为 |
| 4 | `tool.execute.after` 原地改 `output` 生效；MCP 输出形状与声明不符 | `unverified（待虚拟机验证）` | 待虚拟机验证实际改写与 MCP 形状 |
| 5 | `chat.message` 改 parts 生效并持久化；throw 的实际 UX | `unverified（待虚拟机验证）` | 待虚拟机验证持久化与 UX |
| 6 | `permission.ask` 不触发；`permission.asked/replied` 正常出现 | `unverified（待虚拟机验证）` | 源码显示 7.3.0+ 无触发点；待虚拟机确认 |
| 7 | 用户 `!`、skill 模板 `` !`cmd` ``、PTY 不触发 `tool.execute.before` | `unverified（待虚拟机验证）` | 源码路径支持；待虚拟机确认 |
| 8 | `event` 只收同 directory 事件；`session.status` 与 `session.idle` 都出现 | `unverified（待虚拟机验证）` | 待虚拟机确认投递范围与事件类型 |
| 9 | `KILO_PURE=1`/删除插件后 agent 正常运行且无 Axivow 事件 | `unverified（待虚拟机验证）` | 源码语义支持；待虚拟机确认 |
| 10 | `~/.config/kilo/plugin` 的 macOS/Windows 实际路径；VS Code 插件运行在 `kilo serve` 进程 | `unverified（待虚拟机验证）` | macOS/Linux 路径来自文档/源码；Windows 路径与 VS Code 归属待虚拟机确认 |

门禁升格条件（后续 Task 9 执行）：

- 第 2/3 项任一失败：停止阻断/改写支持，回到设计评审。
- 仅路径/Windows 项失败：CLI 可标已支持，VS Code/Windows 标 `unknown`。
- 所有成功项必须记录 Kilo 版本、surface、server PID/serverUrl、OS 与复现步骤；不得用“源码确认”代替实机结果。

### 11.1 本机 mock-provider harness（已停止，结果不计入验证）

在收到“所有验证必须在虚拟机 `10.211.55.9` 执行”的指示前，曾在 `/tmp/kilocode-verify` 启动本机 harness 做可行性探测；收到指示后立即停止，未运行 `kilo run`/`kilo serve`，未加载探针插件，未产生任何 hook 验证结果。可复核的命令与结果：

- `npm install @kilocode/cli@7.8.18 --no-audit --no-fund`（`/tmp/kilocode-verify`）→ exit 0。
- `kilo --version` → `7.8.18`。
- `kilo debug paths`（临时 HOME/XDG）→ 指向 `/tmp/kilocode-verify/home`，确认可隔离。
- `kilo debug config`（临时项目 `kilo.json`）→ 解析出 mock provider/model。
- mock provider 进程已停止；probe 插件未执行。harness 文件已从 `/tmp` 删除，不提交。

按用户要求，后续所有实机验证改在 `10.211.55.9` 由控制器执行；本 harness 不作为证据，也不改变任何 `unverified（待虚拟机验证）` 结论。

## 12. 夹具约定

`agent/internal/adapter/kilocode/testdata/events/` 下每个 JSON 文件是一个插件信封完整样例。字段名保持本契约原文；值为可读的虚构数据，不含真实凭据、真实路径或真实会话。

| 夹具 | 事件 | 期望决策 |
| --- | --- | --- |
| `plugin_loaded.json` | `plugin.loaded` | 无（观察） |
| `tool_before.json` | `tool.execute.before` | allow；另有 deny/redact 变体 |
| `tool_after.json` | `tool.execute.after` | allow；另有 redact 变体 |
| `chat_message.json` | `chat.message` | 无（观察） |
| `command_before.json` | `command.execute.before` | 无（观察） |
| `experimental_compacting.json` | `experimental.session.compacting` | 无（观察） |
| `event_session_created.json` | `event.session.created` | 无（观察） |
| `event_session_status.json` | `event.session.status` | 无（观察） |
| `event_session_error.json` | `event.session.error` | 无（观察） |
| `event_session_compacted.json` | `event.session.compacted` | 无（观察） |
| `event_permission_asked.json` | `event.permission.asked` | 无（观察） |
| `event_permission_replied.json` | `event.permission.replied` | 无（观察） |
| `event_file_edited.json` | `event.file.edited` | 无（观察） |
| `event_file_watcher.json` | `event.file.watcher.updated` | 无（观察） |
| `event_command_executed.json` | `event.command.executed` | 无（观察） |
| `oversize.json` | `tool.execute.before`（>1 MiB） | 无；覆盖缺口 |
| `malformed.json` | 非法 JSON | 无；覆盖缺口 |
| `unknown_fields.json` | `tool.execute.before` + 未知字段/疑似 secret | allow；未知值不保留 |

逐夹具的期望 normalize 字段、DLP 期望与决策输出见 `agent/internal/adapter/kilocode/testdata/README.md`。

## 13. 矛盾与待确认

1. **`permission.ask` 文档 vs 源码**：官方文档仍描述该 hook 可 auto-allow/auto-deny；源码显示 7.3.0 起运行时没有 `plugin.trigger("permission.ask")`。本契约按源码与调研事实将其定为 `unsupported`，并在能力原因中写明“文档/类型滞后”。该矛盾不通过代码猜测解决；若后续 Kilo 版本重新接线，需重新评审。
2. **`@kilocode/plugin` 版本号**：npm 同时存在 `1.0.8`（`next` tag）、`7.8.18`（latest）、`7.8.25`（rc）；插件 API 首次发布为 `1.0.1`。本契约以 7.8.x 产品线为准，不以 `1.0.x` 作为产品版本。
3. **Task 4 的 `HookEvent` 字段清单**：Task 4 brief 列出的显式字段是最小集；为承载本契约的 `properties`、`attachments`、`agent`、`model`、`message_id`，Task 4 必须扩展 `HookEvent` 或把这些放入 `json.RawMessage`/类型化子结构。该扩展不改变本文档 schema。
4. **Windows 插件路径**：`os.UserConfigDir()/kilo/plugin/` 是【推断】；虚拟机验证前不得写成“已验证”。
5. **mock harness**：本机 harness 已在收到“所有验证必须在虚拟机 10.211.55.9 执行”的指示后停止，其结果不作为证据。后续如使用 mock provider，也必须在指定虚拟机上执行，并在报告中区分“真实 Kilo + mock provider”与“真实端点 + 真实 provider”。
6. **附件摘要是否包含哈希**：Task 4 brief 的测试写“只保留类型/数量/大小/哈希”，而实施计划写“只保留类型/数量/大小，不读取内容做哈希”。本文档按实施计划采用“不含哈希”；Task 4 实现前需确认，避免夹具与测试断言不一致。

## 14. 参考

- [Kilo 插件官方文档](https://kilo.ai/docs/automate/extending/plugins)（2026-10-31 可达）
- [Claude Code → Kilo 迁移指南](https://kilo.ai/articles/claude-code-to-kilo-code-migration-guide)（2026-10-31 可达）
- [Kilo 源码仓库](https://github.com/Kilo-Org/kilocode)（2026-10-31 可达）
- `@kilocode/plugin` npm 页面：`https://www.npmjs.com/package/@kilocode/plugin`（页面抓取返回 403；版本/许可经 `npm view` 与 `https://registry.npmjs.org/@kilocode/plugin/latest` 确认）
- Kilo 源码路径（仓库内，不逐行链接）：
  - `packages/plugin/src/index.ts`
  - `packages/opencode/src/plugin/index.ts`
  - `packages/opencode/src/plugin/shared.ts`
  - `packages/opencode/src/config/plugin.ts`
  - `packages/opencode/src/session/tools.ts`
  - `packages/opencode/src/session/prompt.ts`
  - `packages/opencode/src/permission/index.ts`
  - `packages/kilo-vscode/src/services/cli-backend/server-manager.ts`
- [Agent 分发与 hooks 设计](agent-distribution-and-hooks.md) §7
- [Kilo hook adapter 实施计划](../superpowers/plans/2026-10-31-kilocode-hook-adapter-implementation-plan.md)
