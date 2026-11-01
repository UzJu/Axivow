# Kilo Code Hook Adapter 契约

- 状态：契约基线，Task 1 冻结；VM 实测（mock provider）已完成（5 项通过、4 项部分、1 项未测）；真实模型/provider、VS Code、Windows 与用户绕过路径仍未验证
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
| **【VM 实测（mock provider）】** | 控制器在 VM `10.211.55.9` 上用 Kilo 7.8.18、Node 22.23.2 和 mock OpenAI-compatible provider 执行 | 可作为 hook 机制依据；不代表真实模型/provider 行为 |
| **【未验证】** | 未在 VM 执行，或未覆盖对应表面 | 能力状态保持 `unknown`/`unsupported`，不得声称已阻断 |

R1 裁定：用户要求全部实机验证在虚拟机 `10.211.55.9` 上执行，SSH 与虚拟机操作由控制器负责，本 Task 不在本机或通过 SSH 执行验证。控制器已完成 VM 实测（mock provider）：第 1、2、3、5、6 项通过；第 4、8、9、10 项部分通过；第 7 项未测。真实模型/provider 行为、VS Code 表面、Windows 路径与用户 `!`/skill 模板/PTY 绕过仍未验证；不得用 mock provider 结果替代真实模型行为结论。

## 1. 版本矩阵与许可

| 项 | 结论 | 置信度 / 依据 |
| --- | --- | --- |
| Kilo CLI / VS Code | 7.8.x；本文以 7.8.18 为契约基线 | 【源码/文档确认】npm `@kilocode/cli` latest 7.8.18 |
| `@kilocode/plugin` | latest `7.8.18`；rc `7.8.25` | 【源码/文档确认】npm registry |
| Kilo 仓库 main | `7.8.25` | 【源码/文档确认】Kilo 仓库 |
| 最低支持版本 | `7.8.0`；低于此版本报 `unknown`/`unsupported`，不猜测兼容 | 【推断】基于 V1 插件 API 在该版本线稳定 |
| 插件 API 首次发布 | `1.0.1`（2026-01-29）；随后版本号与产品线对齐为 7.8.x | 【源码/文档确认】`1.0.1` 首次发布；【推断】随后对齐为 7.8.x（npm 版本序列） |
| 上游关系 | Kilo V1 插件 API 与 OpenCode 1.19.x 类型几乎一致；上游 `sst/opencode` 已重定向到 `anomalyco/opencode`，上游 dev 已迁移 V2，Kilo 仍用 V1 | 【源码/文档确认】源码 diff |
| 许可 | MIT；归属 Kilo-Org / Kilo Code 项目 | 【源码/文档确认】仓库 LICENSE、npm license 字段 |
| 运行表面 | CLI 与 VS Code 共用同一插件 API；VS Code 扩展 spawn `kilo serve`，插件在该 server 进程内执行 | 【源码/文档确认】`packages/kilo-vscode/src/services/cli-backend/server-manager.ts`（仓库路径）；【VM 实测（mock provider）】CLI/macOS 全局路径加载；【未验证】VS Code 表面与 Windows 路径 |
| VM 实测环境 | Kilo 7.8.18、Node 22.23.2、mock OpenAI-compatible provider、VM `10.211.55.9` | 【VM 实测（mock provider）】 |

版本门槛规则：

- 版本 `< 7.8.0`：`hook:install`、`hook:runtime` 为 `unsupported`，不写插件文件。
- 无法探测版本：`hook:install` 按插件文件 marker 判定（已安装且 marker 存在 → `supported`，否则 `unsupported`）；默认不写插件文件，仅当显式配置 `plugin_dir` 或 `~/.config/kilo` 已存在时安装；`hook:runtime` 保持 `unknown`，不猜测可用。
- 版本 `≥ 7.8.0` 且插件已安装：允许观察；`hook:runtime` 在收到新鲜心跳前保持 `unknown`。
- 版本字段缺失、输出无法解析、探测超时：返回空版本和原因，不猜测，不降级为“已可用”。

## 2. Hook 目录与语义

Kilo 没有 shell-command / HTTP / MCP-tool / prompt / agent hook；扩展点是进程内 JS/TS 插件。插件默认导出 `{ id, server }`，`server: (input, options?) => Promise<Hooks>`；本地文件插件必须导出 `id`。【源码/文档确认】

| Hook | 触发时机 | 输入字段 | 输出/可改写字段 | 可阻断 | 可改写 | 失败语义 | 置信度 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `tool.execute.before` | 工具执行前，`ctx.ask` 权限询问之前；内置/MCP/自定义/子任务/Code Mode 都经过 | `tool`、`sessionID`、`callID` | `output.args` | 是：throw 阻断单次工具，session 继续，模型收到 `tool-error` | 是：仅原地改 `output.args`；重新赋值对象不生效 | throw 只影响该次工具；不终止 session | 【源码/文档确认】；【VM 实测（mock provider）】throw、原地改写、重赋值无效 |
| `tool.execute.after` | 工具执行后 | `tool`、`sessionID`、`callID`、`args` | `output.title`、`output.output`、`output.metadata` | 否：工具已执行，不能撤销副作用 | 是：原地改上述字段 | 改写失败不影响已发生的副作用 | 【源码/文档确认】；【VM 实测（mock provider）】原地改写 `output.output`；【未验证】MCP 原始 `{content,...}` 形状 |
| `chat.message` | 用户新消息到达时 | `sessionID`、`agent`、`model`、`messageID` | `output.message`、`output.parts` | 否：throw 是整轮失败，不是标准 deny 语义 | 是：修改会持久化 | throw 使整轮失败；不是可用的阻断契约 | 【源码/文档确认】；【VM 实测（mock provider）】parts 改写持久化、throw 整轮失败 |
| `command.execute.before` | slash 命令执行前 | `command`、`sessionID`、`arguments` | `output.parts` | 是：throw 可中止命令 | 是：可改 parts | 模板里的 `` !`cmd` `` 已在此之前执行 | 【源码/文档确认】；【未验证】VM 未单独实测；首期只观察 |
| `permission.ask` | **不支持**：7.3.0 起运行时没有 `plugin.trigger("permission.ask")` | `Permission`（仅类型/文档存在） | `status`（仅类型/文档存在） | 否 | 否 | 永不触发；实际权限走总线事件 `permission.asked` / `permission.replied` | 【源码/文档确认】；【VM 实测（mock provider）】未触发；`permission.asked`/`permission.replied` 触发；**文档/类型滞后** |
| `event` | 任意总线事件 | `{ event: { id, type, properties } }` | 无 | 否 | 否 | fire-and-forget：不 await、不 catch；只投递同 directory 事件；不保证完整/有序/必达 | 【源码/文档确认】；【VM 实测（mock provider）】观察到 `session.status`/`session.idle`；【未验证】同 directory 多目录过滤 |
| `chat.params` / `chat.headers` | 模型请求前 | 含 provider 对象/请求头 | 参数/headers | 抛错使请求失败 | 是 | provider 可能含明文 `key` | 【源码/文档确认】；**Axivow 首期不注册** |
| `config` | 启动时一次 | 完整配置 | 原地修改 | 否 | 是 | 可能含凭据 | 【源码/文档确认】；**Axivow 首期不注册** |
| `experimental.session.compacting` | session compaction 前（experimental） | `sessionID`（compaction 上下文；官方文档未完整定义） | `output.context` / `output.prompt`（官方文档描述；Axivow 不改写） | 否（Axivow 不阻断） | 否（Axivow 不注册改写） | experimental，接口可能变化；Axivow 只观察，无阻断语义 | 【源码/文档确认】存在；【未验证】VM 未单独实测 |
| `shell.env` / `tool` / `tool.definition` / `auth` / `provider` / 其他未列出的 `experimental.*` | 其他扩展点 | 各自定义 | 各自定义 | 依实现 | 依实现 | 不在首期注册范围 | 【源码/文档确认】；不纳入本契约 |

`experimental.session.compacting` 是首期注册的观察型 Axivow 事件（同名），不属于“其他未列出的 `experimental.*`”排除项；§5 事件目录与 §12 夹具均包含它。

### 2.1 `permission.ask` 明确不支持

- 状态：`unsupported`。
- 原因：**7.3.0 起运行时无触发点，文档/类型滞后**。官方文档仍描述“可 auto-allow/auto-deny 权限提示”，但 7.8.x 运行时没有对应 `plugin.trigger` 调用。
- 影响：Axivow 不能在权限弹窗层同步 allow/deny；不得按迁移指南实现 `permission.ask`。权限观察只能使用 `permission.asked` / `permission.replied`。
- VM 实测（mock provider）：`permission.ask` 未被调用；bash 权限询问触发 `permission.asked` / `permission.replied`（auto-reject）。
- 注意：auto-approve 不会发出 `permission.asked`，因此观察也不完整。

### 2.2 `event` 语义

- fire-and-forget：Kilo 以 `void` 调用，不 await、不 catch；插件抛错不会回传给模型，也不会阻止操作。
- 只投递与当前 directory 相同的事件；多窗口/多 server 进程之间不保证可见。
- 不保证完整、有序、必达；不能作为审计的完整来源。
- `session.idle` 已 deprecated；使用 `session.status` 替代。
- 高频事件（`message.part.delta`、`message.part.updated`）首期不订阅；`session.diff`、`session.next.*` 首期不使用。
- VM 实测（mock provider）：观察到 `session.status` 与 `session.idle`；同 directory 过滤未做多目录对照，仍标部分验证。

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
| `diagnostics` | object | 是 | 全部 | `observe_dropped`、`fallback_failures` 为必填整数；可含 `dropped_events`、`after_shape_skipped`、`redact_skipped`、`truncated_oversize`、`throttled`、`queue_full`；不得含内容 |
| `truncated` | boolean | 否 | 超限时 | envelope 超过插件 240 KiB 上限时置 `true`；只保留标识字段，payload 字段被移除 |
| `payloadChars` | number | 否 | 超限时 | 被裁剪前的 JSON 字符数；仅用于诊断，不含内容 |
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
| `session.status` | `type`、`status.type` | `bus_event`、`status`（只保留状态 `type`） |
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
2. `deny`：仅 `tool.execute.before` 合法。插件 `throw new Error(reason)`；该次工具不执行，session 继续，模型收到 `tool-error`。【VM 实测（mock provider）】错误文本 `AXIVOW_PROBE_BLOCK` 进入下一轮请求，session 继续到 `MOCK_FINAL`；真实模型/provider 行为未验证。
3. `redact`：
   - `tool.execute.before`：插件只能原地修改字段，不能替换 `output.args` 引用。改写失败时放行并记录覆盖缺口，不得伪报已脱敏。
   - `tool.execute.after`：只有当前 `output` 含 `title`/`output`/`metadata` 时才应用；MCP 原始 `{content,...}` 只观察，计数 `after_shape_skipped`，绝不盲写。
   - 【VM 实测（mock provider）】`tool.execute.before` 原地改 `output.args.command` 在权限检查、实际执行和下一轮请求中都生效；把 `output.args` 重新赋值为新对象不生效。`tool.execute.after` 原地改 `output.output` 在下一轮请求中生效。
4. 未知 `schema`、未知 `decision`、`args`/`output` 形状不合法：插件忽略决策、fail-open，并增加诊断计数；不得把未执行的改写上报为成功。
5. 非决策型 hook（`chat.message`、`command.execute.before`、`experimental.session.compacting`、`event.*`）不消费决策；helper 返回内容只作为观察确认。【VM 实测（mock provider）】`chat.message` 改 text part 会持久化并进入模型请求；throw 使整轮失败（无工具调用），不是干净 deny。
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
| `event.session.status` | 总线 | 否 | `bus_event`、`status`；替代 deprecated 的 `session.idle` |
| `event.session.error` | 总线 | 否 | 只保留 name/statusCode/retryable |
| `event.session.compacted` | 总线 | 否 | `bus_event` |
| `event.permission.asked` | 总线 | 否 | 保留 type/patterns；丢弃 metadata |
| `event.permission.replied` | 总线 | 否 | 保留 reply |
| `event.file.edited` | 总线 | 否 | `file_path` |
| `event.file.watcher.updated` | 总线 | 否 | `file_path` |
| `event.command.executed` | 总线 | 否 | `command`、`arguments` |

不注册：`permission.ask`（unsupported）、`chat.params`、`chat.headers`、`config`、`message.part.delta`、`message.part.updated`、`session.diff`、`session.next.*`、`pty.*`、`lsp.*`、`todo.*`。

VM 实测（mock provider）覆盖：`plugin.loaded`、`tool.execute.before`、`tool.execute.after`、`chat.message`、`permission.asked`、`permission.replied`、`session.status`、`session.idle`。`command.execute.before`、`experimental.session.compacting` 与其余总线事件未单独实测。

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
| `status` | `properties.status.type` | 只保留状态 `type`；用于 `event.session.status` |
| `file_path` | `properties.file` | 路径；不读取文件内容 |
| `command` | `args.command` / `properties.name` | 命令名；不保留模板展开全文 |
| `arguments` | `args.arguments` / `properties.arguments` | DLP；字符串/对象/数组均容错接受 |
| `attachments` | `chat.message` 附件 part | 只保留 `type`、`count`、`size`；禁止正文/data URL/路径/哈希 |
| `agent` | `chat.message` | 原样 |
| `model` | `chat.message` | 原样；不含 provider 凭据 |
| `message_id` | `chat.message` | 原样 |
| `plugin_version` | `plugin.loaded` | 原样 |
| `surface` | 信封 | 每个事件都写入；`cli` / `vs-code` / `unknown`；空则 `cli` 并标 `_axivow_surface_source: plugin_heuristic` |

`session_id`、`event`、`call_id`、`tool` 映射到原生 ID/事件名，不作为普通字段重复上报。

Axivow 自有元数据以 `_axivow_` 前缀写入事件字段，不属于原生字段集：`_axivow_dlp`（DLP 命中摘要）、`_axivow_truncated` / `_axivow_prompt_truncated`（截断标记）、`_axivow_surface_source`（surface 启发式回退）、`_axivow_type_issues`（子结构类型不符而被丢弃的路径与 JSON 类型）。

子结构（`parts`、`attachments`、`permission`、`error`、`properties`、`message`）采用容错解析：单个子字段类型不符只丢弃该子字段并记录 `_axivow_type_issues`，不丢弃整条事件；`schema`、`event`、`session_id` 等顶层必需字段仍严格校验。

`event.permission.asked` 不把 `permission.type` 复制为 `tool_name`；`tool_name` 只来自工具事件的 `tool` 字段。权限信息只记录为 `permission_type` / `permission_patterns`。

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
| `KILO_PURE=1` / `--pure` | 外部插件被禁用；Axivow 无事件 | 【VM 实测（mock provider）】探针插件未加载、Kilo 正常运行；能力 `unknown` |
| 项目插件覆盖全局插件 | 加载顺序：内置 → 全局 config → 全局 plugin 目录 → 项目 config → 项目 plugin 目录；后声明来源去重获胜；项目插件可撤销 Axivow 改写 | 能力不得声称 `enforced`；发现项目插件文件时标风险资产；未 VM 实测 |
| hook 永不 resolve | Kilo **没有 hook 超时**，会卡住工具调用/模型请求；Axivow 插件必须自带超时 | 超时后返回 allow/跳过，`fallback_failures` 递增；不得留下未决 Promise；未 VM 实测 |
| helper 不可用 | 同步 hook 回退 CLI；仍失败则 fail-open | `diagnostics.fallback_failures`；下一次观察事件携带 |
| 信封非法 JSON | 不产生决策；stdout/响应为空；写覆盖缺口；不保留原载荷 | `AxivowCoverageGap`；能力不标 supported |
| 信封超过 1 MiB | 同上；拒绝解析 | 覆盖缺口；不截断后当完整内容上报 |
| 未知事件 / 未注册事件 | 丢弃，不写 spool | `dropped_events` |
| 决策 schema/形状非法 | 忽略决策，fail-open | 诊断计数 |
| `tool.execute.after` MCP 形状不符 | 不改写，只观察 | `after_shape_skipped` |
| 改写序列化失败 | 放行并记录，不输出部分改写 | 覆盖缺口；不得伪报已脱敏 |
| 多 server / 多 directory | 事件按 directory 过滤，可能丢事件或串线 | 首期不采集 server 身份；归属依赖 sessionID + surface，无法判断时标 `unknown`；VM 仅观察到 `session.status`/`session.idle`，多目录对照未测 |

配置默认值（Task 3 落 YAML，不得在 adapter 内硬编码）：同步 helper 超时 `1500 ms`（200–5000）、CLI 回退超时 `3000 ms`（500–10000）、观察节流 `1000 ms`（0–60000）、观察队列上限 64。以上为【推断】设计值；VM 实测使用 mock provider，未验证真实模型/provider 热路径。

VM 实测（mock provider）只验证 hook 机制；真实模型对 `tool-error` 的处理、真实 provider 的延迟/差异、真实 VS Code 表面与 Windows 路径仍未验证。

## 8. 信任模型

1. **插件是进程内任意代码，不是安全边界。** 插件与 `kilo serve` / CLI 同进程，无沙箱、无 hook 超时、无资源配额；可读 `process.env`、provider key、认证存储、任意文件与网络。Axivow 只能保证**自有插件**的行为，不能约束其他插件或恶意仓库。
2. **安装位置。** 只安装全局插件 `~/.config/kilo/plugin/axivow.js`（macOS/Linux）；macOS 路径已由 VM 实测（mock provider）确认。Windows 先用 `os.UserConfigDir()/kilo/plugin/axivow.js`，实际路径【未验证】，可用 YAML `plugin_dir` 覆盖。不安装到项目 `.kilo/plugin/`，避免把 Axivow 代码带进仓库。Kilo 自动扫描 `~/.config/kilo/plugin/`、`.kilo/plugin/`、legacy `.kilocode/plugin/`；实际 glob 为 `{plugin,plugins}/*.{ts,js}`，仅顶层，跟随符号链接。
3. **文件所有权。** 插件文件带稳定 marker；拒绝覆盖非 Axivow 文件；写入加锁、备份、原子替换；卸载只删除带 marker 的 `axivow.js` 与 Axivow 状态文件，不删除整个目录、不触碰用户插件。
4. **加载顺序与覆盖。** 全局插件先加载，项目插件后加载；项目插件可以覆盖全局插件的改写。因此在不可信 workspace 上，Axivow 的 redact/deny 不是不可绕过的强制控制。能力上报不得声称 `enforced`。
5. **失败开放。** 插件加载失败、`KILO_PURE`、插件被删除、helper/CLI 不可用时，Kilo 继续运行且没有 Axivow 事件。VM 实测（mock provider）确认 `KILO_PURE=1` 下探针未加载且 Kilo 正常运行；插件加载失败/删除未单独实测。必须通过心跳（`kilocode-runtime.json`）与能力状态暴露“未保护”，不得默认显示“已保护”。
6. **无生效回执。** Kilo 不返回决策执行确认。决策标签使用 `emitted_deny` / `emitted_redact`；VM 实测（mock provider）已验证 hook 机制，但真实模型/provider 行为仍未验证，不得把 mock 结果当作真实模型行为。
7. **最小数据。** 插件不读取 provider/config，不写日志内容，不直连 Backend；所有网络目标必须是 loopback helper。事件离开端点前完成 DLP 与凭证过滤。
8. **完整性。** 安装后记录插件 SHA-256；心跳携带 `plugin_hash`；端点 Agent 可检测文件漂移。Kilo 不校验插件签名，因此 `hook:integrity` 为 `unsupported`，哈希只能作为漂移证据，不是强制完整性。

## 9. 覆盖盲区

| 盲区 | 原因 | 影响 | 能力状态 |
| --- | --- | --- | --- |
| 用户 `!` shell 命令 | 不经过 `tool.execute.before`；源码确认，VM 未实测 | 命令可能不触发 Axivow 工具门禁 | `hook:coverage:user_shell unsupported` |
| skill / command 模板 `` !`cmd` `` | 在 `command.execute.before` 之前执行；源码确认，VM 未实测 | 模板 shell 已运行，hook 只能观察 | `hook:coverage:skill_shell unsupported` |
| PTY | PTY 输入不走工具流水线；源码确认，VM 未实测 | 交互式命令不可阻断 | `hook:coverage:pty unsupported` |
| prompt 附件读取 | 附件/@资源在 `chat.message` 触发前已读取；VM 未单独实测 | 敏感文件已被本地读取；只能事后观察/丢弃正文 | `hook:coverage:attachments partial` |
| Kilo 外部 MCP 客户端 | 不经过 Kilo 工具流水线；源码确认，VM 未实测 | 外部客户端调用不经 `tool.execute.before` | `hook:coverage:external_mcp unsupported` |
| `permission.ask` | 7.3.0+ 无触发点；VM 实测未触发，`permission.asked`/`permission.replied` 触发 | 不能在权限层 allow/deny | `hook:permission.ask unsupported` |
| auto-approve | 不发 `permission.asked`；源码确认 | 权限观察不完整 | 在 `hook:event` 原因中说明 |
| 模型请求/响应完整 DLP | 首期不注册 `chat.params`/`chat.headers`/`config`；VM 未测 | 完整 wire payload 不可见 | 交给 Gateway 或后续评审 |
| 流式 token | 不订阅 `message.part.delta` | 实时 token 不可观察 | 首期不支持 |
| 文件 diff 全文 | 不订阅 `session.diff` | 不能做 diff 级 DLP | 首期不支持 |
| 专用生命周期 hook | Kilo 无 SessionStart/End、SubagentStart/Stop、Pre/PostCompact、PermissionDenied、模型切换 hook | 能力表不得伪造对应事件 | 逐项 `unsupported`/`unknown` |
| 多窗口/多 server | 事件按 directory 过滤；VM 仅观察到 `session.status`/`session.idle` | session 可能串线或漏事件；多目录对照未测 | 待补验证 |
| 真实模型/provider 行为 | VM 使用 mock OpenAI-compatible provider | `tool-error` 处理、延迟、provider 差异未知 | `未验证` |
| Windows 路径 / VS Code surface | macOS 路径 VM 已验证；VS Code/Windows 未验证 | Windows 安装路径与 VS Code surface 判断不确定 | `unknown` |

## 10. 能力影响

| 能力 | Actions | 状态 | 说明 |
| --- | --- | --- | --- |
| `hook:install` | — | `supported`（已安装且 marker 校验通过） | 安装器按插件文件 marker 与版本判定；版本未知但 marker 存在时为 `supported`，未安装时为 `unsupported` |
| `hook:runtime` | observe | `supported`（仅 VM 实测 Kilo 7.8.18） | 仅 VM 实测 7.8.18；插件自动加载；其他版本与真实模型/provider 未验证 |
| `hook:tool.execute.before` | observe, block, redact | `supported`（VM 实测 7.8.18，mock provider） | throw、原地改写、重赋值无效均已实测；仅覆盖工具流水线；真实模型行为未验证 |
| `hook:tool.execute.after` | observe, redact | `supported`（VM 实测 7.8.18，mock provider） | 原地改 `output.output` 已实测；不能阻止副作用；MCP 形状未实测 |
| `hook:chat.message` | observe | `supported`（VM 实测 7.8.18，mock provider） | parts 改写持久化/throw 整轮失败已实测；Axivow 首期只观察 |
| `hook:command.execute.before` | observe | `unknown`（未验证） | 未 VM 单独实测；模板 shell 已在 hook 前执行 |
| `hook:experimental.session.compacting` | observe | `unknown`（未验证） | 未 VM 单独实测；experimental；首期注册为观察型事件 |
| `hook:event` | observe | `partial`（VM 实测 7.8.18，mock provider） | 观察到 `session.status`/`session.idle`；同 directory 多目录过滤未测 |
| `hook:permission.ask` | — | `unsupported` | VM 7.8.18 未触发；7.3.0+ 运行时无触发点 |
| `hook:fail_closed` | — | `unsupported` | 插件加载失败/pure/删除均 fail-open |
| `hook:integrity` | — | `unsupported` | 无签名校验；仅哈希漂移证据 |
| `hook:coverage:user_shell` | — | `unsupported` | 源码确认；VM 未实测 |
| `hook:coverage:skill_shell` | — | `unsupported` | 源码确认；VM 未实测 |
| `hook:coverage:pty` | — | `unsupported` | 源码确认；VM 未实测 |
| `hook:coverage:external_mcp` | — | `unsupported` | 源码确认；VM 未实测 |
| `hook:coverage:attachments` | observe | `partial` | 附件已读取；只丢弃正文，不能回滚读取；VM 未单独实测 |

`hook:install` 按插件文件与 marker 判定；`hook:runtime` 的 `supported` 仅限 VM 实测的 Kilo 7.8.18 心跳机制。其余 `supported`/`partial` 指 VM 实测的 hook 机制，不表示所有版本、真实模型/provider 或尚未覆盖的路径均已验证。

VM 实测使用 mock OpenAI-compatible provider；真实模型/provider 行为、VS Code 表面与 Windows 路径仍未验证。能力状态中的“VM 实测（mock provider）”只表示 hook 机制，不表示真实模型行为。

Surface 不伪装：CLI 与 VS Code 共用插件 API；未验证的 surface 报 `unknown`，不以 CLI 能力代表 VS Code/Windows。

## 11. 实机验证记录（VM 实测：mock provider + 未测项）

- 环境：Kilo 7.8.18、Node 22.23.2、mock OpenAI-compatible provider、VM `10.211.55.9`；surface=`cli`；OS=macOS 27.2；`kilo run` 进程内运行，server PID/serverUrl = not applicable。
- 执行方式：控制器在 VM 内运行 Kilo 与探针插件；探针只记录 hook 名、input/output 键名、sessionID/callID，不记录内容。未使用真实模型/provider。
- 结论：5 项验证通过（mock provider），4 项部分验证，1 项未测。真实模型/provider 行为、VS Code 表面、Windows 路径与用户 `!`/skill 模板/PTY 绕过仍未验证；不得用 mock provider 结果替代真实模型行为结论。

| # | 验证项 | 状态 | VM 证据 |
| --- | --- | --- | --- |
| 1 | 插件从全局目录自动加载；`plugin.loaded` 探针执行 | `验证通过（VM，mock provider）` | 插件从 `~/.config/kilo/plugin/` 自动加载；事件/工具 hook 正常触发 |
| 2 | `tool.execute.before` throw 后工具不执行、session 继续、模型收到 `tool-error` | `验证通过（VM，mock provider）` | 工具未执行；`AXIVOW_PROBE_BLOCK` 进入下一轮模型请求；session 继续到 `MOCK_FINAL` |
| 3 | 原地修改 `output.args` 生效；重新赋值对象不生效 | `验证通过（VM，mock provider）` | 原地改 `output.args.command` 后，权限检查、实际执行和下一轮请求都使用 `AXIVOW_REWRITTEN`；重新赋值对象后实际仍执行原命令 |
| 4 | `tool.execute.after` 原地改 `output` 生效；MCP 输出形状与声明不符 | `部分验证（VM，mock provider）` | 下一轮请求包含 `AXIVOW_AFTER_REWRITE`；MCP 原始 `{content,...}` 形状未单独实测 |
| 5 | `chat.message` 改 parts 生效并持久化；throw 的实际 UX | `验证通过（VM，mock provider）` | 改 text part 后 `AXIVOW_PROMPT_REWRITE` 持久化并进入模型请求；throw 使整轮失败（`AXIVOW_PROMPT_BLOCK`，无工具调用），不是干净 deny |
| 6 | `permission.ask` 不触发；`permission.asked/replied` 正常出现 | `验证通过（VM，mock provider）` | `permission.ask` 未被调用；bash 权限询问触发 `permission.asked`/`permission.replied`（auto-reject） |
| 7 | 用户 `!`、skill 模板 `` !`cmd` ``、PTY 不触发 `tool.execute.before` | `未验证` | 源码确认绕过路径；VM 未实测 |
| 8 | `event` 只收同 directory 事件；`session.status` 与 `session.idle` 都出现 | `部分验证（VM，mock provider）` | 观察到 `session.status` 与 `session.idle`；同 directory 多目录过滤未做对照 |
| 9 | `KILO_PURE=1`/删除插件后 agent 正常运行且无 Axivow 事件 | `部分验证（VM，mock provider）` | `KILO_PURE=1` 下探针插件未加载（无 probe 日志），Kilo 正常运行；删除插件未单独实测 |
| 10 | `~/.config/kilo/plugin` 的 macOS/Windows 实际路径；VS Code 插件运行在 `kilo serve` 进程 | `部分验证（VM）` | macOS 全局插件路径已验证；VS Code 表面未测；Windows 路径未测 |

门禁结论：

- 第 2/3 项通过 → `tool.execute.before` 的 throw 与原地改写 hook 机制已由 VM mock provider 验证；真实模型遇到 `tool-error` 的行为仍需真实 provider 验证。
- 第 7 项未测 → `hook:coverage:user_shell`、`hook:coverage:skill_shell`、`hook:coverage:pty` 保持 `unsupported`，不得声称可阻断。
- 第 8 项部分验证 → `event` 保持 best-effort；同 directory 多目录过滤未验证。
- 第 10 项部分验证 → macOS 路径可用；VS Code/Windows 标 `unknown`，不得以 CLI 能力代表。
- 所有 mock provider 结果必须标注“VM 实测（mock provider）”；不得写成“真实模型行为已验证”。

### 11.1 VM 实测方法

- 在 VM `10.211.55.9` 运行 Kilo 7.8.18 与 Node 22.23.2。
- surface=`cli`；OS=macOS 27.2；`kilo run` 进程内运行，server PID/serverUrl = not applicable（不编造）。
- 使用本地 mock OpenAI-compatible provider 驱动工具调用；不使用真实凭据、不访问 Backend。
- 探针插件只记录 hook 名、input/output 键名、sessionID/callID，不记录 prompt/args/output 内容。
- 通过 `AXIVOW_PROBE_BLOCK`、`AXIVOW_REWRITTEN`、`AXIVOW_AFTER_REWRITE`、`AXIVOW_PROMPT_REWRITE`、`AXIVOW_PROMPT_BLOCK` 等合成标记判断 hook 是否生效；这些标记不是真实敏感数据。

### 11.2 本机 harness 处置

在收到“所有验证必须在虚拟机 10.211.55.9 执行”的指示前，曾在 `/tmp/kilocode-verify` 启动本机 harness 做可行性探测；收到指示后立即停止并删除，未运行 `kilo run`/`kilo serve`，未加载探针插件，未产生任何 hook 验证结果。本机 harness 不作为证据；最终结论全部来自 VM 实测。

### 11.3 实现与验收记录

- 实现计划：[Kilo hook adapter 实施计划](../superpowers/plans/2026-10-31-kilocode-hook-adapter-implementation-plan.md)。
- 受控资产发现（Task 10）与打包/文档（Task 11）的合成测试、本机未执行项和 VM 执行结果记录在计划目录的 `task-1011-report.md`（`.superpowers/sdd/2026-10-31-kilocode-hook-adapter-implementation-plan/`）；本机不运行 Go 测试，以 VM 结果为准。
- 真实 VS Code 表面与 Windows 路径仍未验收；§11 的 VM mock provider 结论不得写成真实模型或真实客户端验收。

## 12. 夹具约定

`agent/internal/adapter/kilocode/testdata/events/` 下每个 JSON 文件是一个插件信封完整样例。字段名保持本契约原文；值为可读的虚构数据，不含真实凭据、真实路径或真实会话。

VM 实测（mock provider）已确认 tool.before 的 throw/原地改写/重赋值无效、tool.after 原地改写、chat.message 改写持久化/throw、permission.ask 不触发；夹具本身仍是合成输入，不代表真实模型行为。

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

1. **`permission.ask` 文档 vs 源码**：官方文档仍描述该 hook 可 auto-allow/auto-deny；源码显示 7.3.0 起运行时没有 `plugin.trigger("permission.ask")`。VM 实测（mock provider）确认 `permission.ask` 未被调用，`permission.asked`/`permission.replied` 正常触发。本契约按源码与调研事实将其定为 `unsupported`，并在能力原因中写明“文档/类型滞后”。该矛盾不通过代码猜测解决；若后续 Kilo 版本重新接线，需重新评审。
2. **`@kilocode/plugin` 版本号**：npm 同时存在 `1.0.8`（`next` tag）、`7.8.18`（latest）、`7.8.25`（rc）；插件 API 首次发布为 `1.0.1`。本契约以 7.8.x 产品线为准，不以 `1.0.x` 作为产品版本。
3. **Task 4 的 `HookEvent` 字段清单**：Task 4 brief 列出的显式字段是最小集；Task 4 必须额外支持 `properties`、`attachments`、`agent`、`model`、`message_id`（`error`、`permission`、`message`、`parts` 已在最小集中），或把这些放入 `json.RawMessage`/类型化子结构。该扩展不改变本文档 schema。
4. **Windows 插件路径**：macOS 全局路径已由 VM 实测；`os.UserConfigDir()/kilo/plugin/` 仍是【推断】，Windows 未验证。
5. **mock harness**：最终验证在 VM `10.211.55.9` 上用 Kilo 7.8.18 + mock provider 完成；本机 harness 已停止并删除，不作为证据。所有结论区分“VM + mock provider”与“真实模型/provider”；不得把前者写成后者。
6. **附件摘要口径（已裁定）**：只保留 `type`、`count`、`size`，不读取附件内容做哈希。Task 4 brief 若写“大小/哈希”，以本契约为准，Task 4 同步修改测试断言；夹具 README 已按此口径编写。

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
