# Kilo Code Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 通过 Kilo Code 的进程内 JS/TS 插件机制采集运行时事件、执行本地 DLP，并在已验证的 `tool.execute.before` 控制点上阻断或改写工具调用，把 Kilo 事件纳入平台会话、Trace 与审计。

**Architecture:** 新增随 Agent 分发的薄插件 `agent/mods/kilocode/plugin.js`，安装到 Kilo 全局插件目录；插件不保存策略、不直连 Backend，只把 hook 事件转发到本机 per-user helper（`/v1/hook/kilocode`），helper 不可用时同步控制点回退到 `axivow-agent hook --agent kilocode`。Go 侧新增 `adapter/kilocode`、`integration/kilocode.go`，并扩展 `runtime/catalog.go`、`runtime/dlp.go`、`runtime/decision.go`。Kilo 当前没有 shell-command hooks，`permission.ask` 在 7.3.0 起未接线，因此能力声明必须按“高可观测、最佳努力阻断”的 preview 定位，不能宣称 PermissionRequest deny、fail-closed 或完整 Gateway DLP。

**Tech Stack:** Go 1.26.10、标准库 `encoding/json`、现有 `installfile`/`hookcmd`/`helper`/spool/transport、Kilo Code 7.8.x 的 V1 插件 API、纯 ESM JavaScript（无 npm 运行时依赖）、Node.js 26 LTS 仅用于语法检查与开发测试。

**Spec:** [Kilo 插件官方文档](https://kilo.ai/docs/automate/extending/plugins)、[Claude Code → Kilo 迁移指南](https://kilo.ai/articles/claude-code-to-kilo-code-migration-guide)、[Kilo 源码](https://github.com/Kilo-Org/kilocode)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)。

## 评审修正摘要

本计划基于四路并行调研（官方文档、源码、安全评估、本地集成面）交叉核对，修正了以下容易按 Claude Code 经验误判的问题：

| 初始假设 | 调研修正 |
| --- | --- |
| Kilo 有类似 Claude Code 的 JSON shell hooks | Kilo 明确没有 shell-command/HTTP/MCP-tool/prompt/agent hook；扩展点是 OpenCode 派生的进程内 JS/TS 插件 API |
| `permission.ask` 可作为权限拦截点 | 类型和文档仍存在，但 7.3.0 起运行时没有 `plugin.trigger("permission.ask")`；当前 7.8.x 完全不触发 |
| `tool.execute.before` throw 会终止会话 | 只阻断单次工具调用并产生 `tool-error`，session 继续；错误文本会回传给模型 |
| `tool.execute.after` 可以阻止副作用 | 工具已经执行，只能改写结果；不能撤销副作用 |
| `chat.message` 是干净的 UserPromptSubmit deny | 可以原地改写 parts 并持久化；throw 是“整轮失败”，不是标准 deny 语义 |
| `event` hook 可作为可靠审计通道 | fire-and-forget、不 await、不捕获异常、只投递同 directory 事件；`session.idle` 已 deprecated |
| 插件是受控子进程 | 插件与 `kilo serve`/CLI 同进程，无沙箱、无超时，可读文件、执行命令、访问网络和凭据 |
| 插件加载失败会阻止 agent | 加载失败 fail-open；`KILO_PURE=1`/`--pure` 可关闭外部插件 |
| 工具 hook 覆盖所有命令入口 | 用户 `!` 命令、skill/command 模板里的 `` !`cmd` ``、PTY、prompt 附件读取绕过工具流水线 |
| Kilo 插件可安全读取模型层字段 | `chat.params` 的 provider 对象可能含明文 `key`，`config` 含完整配置；Axivow 首期不得注册这两个 hook |
| 安装需要修改 Kilo 配置 | 全局目录 `~/.config/kilo/plugin/` 会被自动扫描，无需改 `kilo.jsonc` |

## 调研结论（计划的前提）

以下事实已由官方文档、`Kilo-Org/kilocode` 源码与 npm registry 交叉核对；标注“待实机”的项在 Task 1 固化。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| 交互模型 | 无 shell hooks；插件是 `(input, output) => Promise<void>` 形式的进程内可变对象回调 | 官方文档；`packages/plugin/src/index.ts` |
| 插件模块 | 默认导出 `{ id, server }`；`server: (input, options?) => Promise<Hooks>`；本地文件插件必须导出 `id` | 官方文档；`packages/opencode/src/plugin/shared.ts` |
| 自动发现 | `~/.config/kilo/plugin/`、`.kilo/plugin/`、legacy `.kilocode/plugin/`；实际扫描 `{plugin,plugins}/*.{ts,js}`，仅顶层、跟随符号链接 | `packages/opencode/src/config/plugin.ts` |
| 配置数组 | `plugin` 支持 npm 包、固定版本、`["pkg", options]`、相对路径、`file://`；npm 包启动时由 Bun 安装，lifecycle scripts 禁用 | 官方文档 |
| 加载顺序 | 内置 → 全局 config → 全局 plugin 目录 → 项目 config → 项目 plugin 目录；hook 串行；后声明来源去重获胜 | 官方文档；`plugin/index.ts`、`config/plugin.ts` |
| 运行时 | CLI 是 Bun 编译产物；VS Code 扩展 spawn `kilo serve --port 0`，插件在被 spawn 的 Bun server 进程内执行 | `packages/kilo-vscode/src/services/cli-backend/server-manager.ts` |
| 沙箱/超时 | 插件无沙箱、无 hook 超时、无资源配额；插件可读 `process.env`、provider `key`、认证存储、任意文件与网络 | 源码全量检索；官方 Marketplace “full permissions” |
| 工具流水线 | 内置、MCP、MCP resource、插件自定义工具、Code Mode、`task` 子代理都经过 `tool.execute.before/after` | `session/tools.ts`、`session/prompt.ts` |
| 工具阻断 | `tool.execute.before` 抛错 → 单次工具 `tool-error`，不执行该工具，session 继续；发生在 `ctx.ask` 权限询问之前 | `session/tools.ts`、`session/processor.ts` |
| 参数改写 | 只有原地修改 `output.args` 生效；把 `output.args` 重新赋值为新对象不会影响实际执行 | `session/tools.ts` |
| 结果改写 | `tool.execute.after` 可原地改 `title/output/metadata`；MCP 分支传入的是原始 `{content,...}`，与声明类型不一致 | `session/tools.ts` MCP 分支 |
| 用户消息 | `chat.message` 可原地改 `message`/`parts`，修改后会持久化；附件和 @资源在触发前已被读取 | `session/prompt.ts` |
| 权限 | `permission.ask` 当前无触发点；实际是总线事件 `permission.asked/replied` + REST reply；auto-approve 时不发事件 | `permission/index.ts`、schema |
| 事件总线 | `event` 只投递同 directory 事件，`void` 调用不 await、不 catch；`session.idle` deprecated，`session.status` 是替代；`message.part.delta` 高频且含流式 token | `plugin/index.ts`、`packages/schema/src/*` |
| 事件类型缺口 | 无 SessionStart/End、SubagentStart/Stop、Pre/PostCompact、PermissionDenied、模型切换、worktree 生命周期专用 hook | 官方文档与 schema 对照 |
| 绕过入口 | 用户 `!` shell、skill/command 模板 `` !`cmd` ``（在 `command.execute.before` 之前执行）、PTY、prompt 附件读取不走工具 hook | `session/prompt.ts`、`tool/shell.ts` |
| 版本 | 仓库 main `7.8.25`；npm `@kilocode/plugin` latest `7.8.18`、rc `7.8.25`；插件 API 首次发布 1.0.1（2026-01-29） | npm registry、`packages/plugin/package.json` |
| 许可证 | 仓库与 `@kilocode/plugin` 均为 MIT | GitHub LICENSE、npm |
| 上游关系 | Kilo V1 插件 API 与 OpenCode 1.19.x 类型几乎完全一致；上游 `dev` 已迁移到 V2 插件架构，Kilo 尚未跟进 | 源码 diff |

**对方案的直接影响：**

1. 唯一可声称的干净阻断点是 `tool.execute.before`；`permission.ask` 必须标 `unsupported`。
2. `chat.message` 首期只观察，不作为阻塞控制点；改写 prompt 需要单独的策略评审。
3. `tool.execute.after` 可以脱敏结果，但不能阻止工具副作用；MCP 输出必须做形状防御。
4. `event` 只能作为补充观察，不能宣称审计完整；高频事件必须过滤/节流。
5. 插件必须自己加超时，避免 Kilo 没有 hook timeout 导致 agent 卡死。
6. 安装只需写全局插件文件，不改 Kilo 配置；但插件加载失败是 fail-open，必须用心跳和能力状态暴露“未保护”。

## 设计决策

1. **只装全局插件，不写项目目录。** 安装目标为 `~/.config/kilo/plugin/axivow.js`（Windows 路径待 Task 1 实机确认，可用 YAML `plugin_dir` 覆盖）。不安装到 `.kilo/plugin/`，避免把 Axivow 代码带进仓库，也避免与项目级不可信插件混在一起。
2. **插件是薄转发层，不实现策略。** 所有 normalize、DLP、策略判定、事件记录都在 Go adapter；JS 只做协议转换、超时、队列和原地改写。插件不保存策略缓存、设备令牌或 Backend 地址。
3. **同步决策优先 helper，失败回退 CLI。** 插件读取 `helper.json`（与 Claude Mods 相同的 loopback + capability 模型），POST 到 `/v1/hook/kilocode`。helper 不可用或超时时，同步控制点通过 `child_process.spawn` 调用 `axivow-agent hook --agent kilocode --event <event>`，把同一信封写到 stdin；仍失败则 fail-open，并在下一次观察事件中带 `diagnostics.fallback_failures`。
4. **只有 `tool.execute.before` 注册为同步阻断点。** `chat.message` 首期只观察；`command.execute.before` 只观察；`tool.execute.after` 注册为可改写但不阻断。`permission.ask` 不注册，能力表标 `unsupported`。
5. **`tool.execute.before` 同时注册可改写。** DLP 命中时由 Go 返回完整 `args`，插件原地清空并重新赋值字段，不能替换对象引用。改写失败或返回不合法时放行并记录覆盖缺口。
6. **`tool.execute.after` 改写必须做 MCP 形状防御。** 只有输出对象含 `title`/`output`/`metadata` 时才改写；MCP 原始 `{content,...}` 只观察，不盲写。
7. **观察事件使用白名单和节流。** 只订阅 `session.created`、`session.status`、`session.error`、`session.compacted`、`permission.asked`、`permission.replied`、`file.edited`、`file.watcher.updated`、`command.executed`；不订阅 `message.part.delta`、`message.part.updated`、`session.diff`、`session.next.*`。`session.error` 只保留错误名/状态码，丢弃 response headers/body。`permission.asked` 丢弃 `metadata.mcpInput`/`commands` 原文。
8. **不注册 `chat.params`、`chat.headers`、`config`。** 这些 hook 能拿到 provider 明文 key、完整配置和认证上下文，首期没有足够的安全收益抵消泄露风险。模型层观察留给后续 Gateway 或独立评审。
9. **插件代码最小化、无依赖、可校验。** 单文件纯 ESM，不 import `@kilocode/plugin`，不访问网络除 loopback，不写日志内容，只记录事件名和错误类别。安装后记录 SHA-256，能力上报可带 hash；端点 Agent 可检测文件漂移。
10. **诚实能力与心跳。** 插件加载时发送 `plugin.loaded`；Go adapter 写 `kilocode-runtime.json` 心跳（版本、surface、最后事件时间、插件 hash）。能力表只有在心跳新鲜且版本达标时才报 `hook:runtime supported`，否则 `unknown` 并说明可能被 `KILO_PURE` 禁用或插件未加载。
11. **决策标签用 `emitted_deny`/`emitted_redact`。** 插件抛错确实会阻止工具执行，但 Kilo 不返回“已生效”回执；在实机验证前不声称 `enforced`。
12. **版本门槛 7.8.0。** 当前 stable 7.8.18；低于 7.8.0 报 `unknown`/`unsupported`，不猜测兼容。`permission.ask` 的历史差异不作为门槛，因为本方案不使用它。

## 范围与非目标

- **范围内：** Kilo 全局插件安装/卸载与完整性状态；`tool.execute.before` 观察/阻断/参数改写；`tool.execute.after` 观察/结果改写；`chat.message` 观察；`command.execute.before` 观察；白名单事件观察；本地 DLP、spool、helper/CLI 路由；逐 hook 能力上报；受控资产发现（安装、配置路径、项目插件文件）；文档、测试和打包。
- **范围外：** `permission.ask` 权限拦截、`chat.message` 阻断、PTY/用户 `!`/skill 模板 shell 的阻断、模型请求/响应完整 DLP、Gateway 级流量检查、项目级自动安装、TUI 插件、npm 插件分发、Kilo 配置写入、Windows/macOS 全平台验收承诺。
- **不做：** 不修改 Kilo 的 `kilo.json(c)`/`opencode.json(c)`、认证存储、sessions、history；不读取或上报 provider key、环境变量、附件正文、文件 diff 原文、错误响应体；不要求端点另装 Node.js。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 业务配置。读取 Kilo 自身配置目录或运行表面标记只用于第三方产品观察，不得覆盖 Axivow 配置。
- 所有默认时间、限额和重试参数必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter 内硬编码可部署配置。
- 安装器只管理 Axivow 自有文件：`axivow.js` 必须带稳定 marker；拒绝覆盖非 Axivow 文件；写入加锁、备份、原子替换；卸载不得删除整个插件目录。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。Kilo 无回执，统一使用 `emitted_deny`/`emitted_redact`。
- 事件离开端点前完成凭证脱敏；未知字段只记录字段名/类型，不记录值；无法解析的原载荷丢弃而不是原样上报；附件、文件 diff、错误响应体、provider key 默认不采集。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建。
- 涉及 `api/`、`backend/`、数据库迁移的改动遵循 `docs/architecture/development-workflow.md` 的契约先行与单写者规则；本计划默认不修改 Backend 协议。
- 不使用 `sed` 修改文件。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `docs/architecture/kilocode-adapter-hooks.md` | 冻结 Kilo 版本门槛、hook 表、信封/决策协议、字段白名单、失败语义、信任模型、覆盖盲区 |
| `agent/internal/adapter/kilocode/adapter.go` | `Descriptor`、`InstanceID`、`Paths`、能力入口 |
| `agent/internal/adapter/kilocode/version.go` | `kilo`/`kilocode` 版本探测与最低版本判定 |
| `agent/internal/adapter/kilocode/capabilities.go` | 逐 hook/表面/安装/心跳能力表 |
| `agent/internal/adapter/kilocode/hook.go` | 信封解析、normalize、DLP、`runtime.Decide`、`HandleHook`、决策输出 |
| `agent/internal/adapter/kilocode/event.go` | spool `EventRecord` 写入、session 身份、覆盖缺口、策略决定事件 |
| `agent/internal/adapter/kilocode/state.go` | `kilocode-runtime.json` 心跳与安装状态读写 |
| `agent/internal/adapter/kilocode/install.go` | 全局插件文件渲染、安装、卸载、所有权与完整性 |
| `agent/internal/adapter/kilocode/testdata/` | 信封夹具、golden 决策、异常输入 |
| `agent/mods/kilocode/plugin.js` | 随 Agent 分发的薄插件（纯 ESM，无依赖） |
| `agent/mods/kilocode/manifest.yaml` | 插件打包元数据与订阅事件清单（Axivow 自用，不由 Kilo 读取） |
| `agent/mods/kilocode/embed.go` | `go:embed` 嵌入 `plugin.js` 与 `manifest.yaml` |
| `agent/internal/integration/kilocode.go` | `integration.Adapter` 装配、`HookHandler` 接缝、安装路径 |
| `agent/internal/integration/integration.go` | `DefaultAdapters()` 注册 `NewKiloCode()` |
| `agent/internal/runtime/catalog.go` | 注册 `kilocode` 事件、同步点、可改写点 |
| `agent/internal/runtime/dlp.go` | `kilocodeKnownFieldNames` 与 `KnownFieldNamesFor` |
| `agent/internal/runtime/decision.go` | `emissionStatus` 增加 `kilocode` 标签 |
| `agent/internal/config/config.go`、`configs/agent.yaml` | `integrations.kilocode` 配置与校验 |
| `agent/cmd/axivow-agent/main.go` | `purge` 清理 Kilo 插件/状态；hook 命令无需改默认行为 |
| `agent/internal/discovery/kilocode/` | 安装、配置路径、项目插件文件、MCP 配置存在性只读发现 |
| `scripts/package-agent.sh` | 把 `agent/mods/kilocode` 纳入分发包摘要 |
| `agent/test/integration/kilocode_hook_test.go` | 合成信封 → helper → adapter → spool 端到端验证（Go internal 规则要求放在 `agent/` 下） |
| `agent/CLAUDE.md`、`docs/architecture/phase-1-implementation-status.md` | 更新 adapter 状态与能力边界 |

---

## Task 1: 冻结 Kilo 契约与实机验证门

**Files:**
- Create: `docs/architecture/kilocode-adapter-hooks.md`
- Create: `agent/internal/adapter/kilocode/testdata/events/*.json`
- Create: `agent/internal/adapter/kilocode/testdata/README.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md`（增加 Kilo 小节并链接新文档）

**Interfaces:**
- Produces: 信封 schema `axivow.kilocode.plugin/v1`、决策 schema `axivow.kilocode.decision/v1`、事件/字段/能力表；后续 Task 直接引用。

- [ ] **Step 1: 写契约文档**，至少包含：
  - 版本矩阵：Kilo CLI/VS Code 7.8.x、`@kilocode/plugin` latest 7.8.18、最低支持 7.8.0；MIT 许可证与归属。
  - Hook 表：hook 名、触发时机、input/output 字段、是否可阻断、是否可改写、失败语义、置信度。
  - 明确 `permission.ask` 为 `unsupported`，原因写“7.3.0 起运行时无触发点，文档/类型滞后”。
  - 明确 `event` 是 fire-and-forget、同 directory、不保证完整/有序/必达；`session.idle` deprecated，用 `session.status`。
  - 明确覆盖盲区：用户 `!`、skill/command 模板 shell、PTY、prompt 附件读取、Kilo 外部 MCP 客户端。
  - 明确 fail-open：插件加载失败、`KILO_PURE`、hook 无 timeout、项目插件可覆盖全局插件。
  - 字段白名单：prompt 文本、tool args/result、permission 类型/pattern、session/file/command 元数据；禁止 provider key、env、附件正文、diff 全文、error response body、完整 MCP input/commands。
- [ ] **Step 2: 定义信封与决策 JSON**，写入文档：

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

- [ ] **Step 3: 生成夹具**：
  - `plugin_loaded.json`、`tool_before.json`、`tool_after.json`、`chat_message.json`、`command_before.json`、`experimental_compacting.json`
  - `event_session_created.json`、`event_session_status.json`、`event_session_error.json`、`event_session_compacted.json`、`event_permission_asked.json`、`event_permission_replied.json`、`event_file_edited.json`、`event_file_watcher.json`、`event_command_executed.json`
  - `oversize.json`（超过 1 MiB）、`malformed.json`（非法 JSON）、`unknown_fields.json`（含未知字段和疑似 secret）
  - `README.md` 给出每个夹具的期望 normalize 字段、DLP 期望、决策输出。
- [ ] **Step 4: 实机验证门（必须执行并记录结果）**。在测试端点安装 Kilo 7.8.x，写一个临时探针插件到 `~/.config/kilo/plugin/axivow-probe.js`，只记录 hook 名、input/output 键名、sessionID/callID，不记录内容。逐项确认：
  1. 插件从全局目录自动加载；`plugin.loaded` 探针执行。
  2. `tool.execute.before` throw 后，该工具不执行、session 继续、模型收到 `tool-error`。
  3. 原地修改 `output.args` 生效；重新赋值对象不生效。
  4. `tool.execute.after` 原地改 `output` 生效；MCP 工具输出形状与声明不符。
  5. `chat.message` 改 parts 生效并持久化；throw 的实际 UX。
  6. `permission.ask` 不触发；`permission.asked/replied` 正常出现。
  7. 用户 `!`、skill 模板 `` !`cmd` ``、PTY 不触发 `tool.execute.before`。
  8. `event` 只收到同 directory 事件；`session.status` 与 `session.idle` 都出现。
  9. `KILO_PURE=1`/删除插件后 agent 正常运行且无 Axivow 事件。
  10. `~/.config/kilo/plugin` 在 macOS/Windows 的实际路径；VS Code 场景插件运行在 `kilo serve` 进程。
- [ ] **Step 5: 固化门禁结论**：把 1–10 的结果写进文档“实机验证记录”，记录 Kilo 版本、surface、操作系统；`kilo run` 为进程内运行，server PID/serverUrl 不适用时如实标注。若第 2/3 项不成立，停止本计划并回到设计评审；若仅路径/Windows 项不成立，降级为 CLI 已支持、VS Code/Windows 标 `unknown`。

**验证：** `python3 -m json.tool` 逐个校验夹具；文档内所有链接可达；实机记录非空。

---

## Task 2: 扩展通用运行时注册表、DLP 与决策标签

**Files:**
- Modify: `agent/internal/runtime/catalog.go`
- Modify: `agent/internal/runtime/dlp.go`
- Modify: `agent/internal/runtime/decision.go`
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`decision_test.go`

**Interfaces:**
- Consumes: Task 1 的事件名与字段白名单。
- Produces: `kilocodeEvents`、`kilocodeSynchronousEvents`、`RegisterProductEvents("kilocode", ...)`、`RegisterProductRedactable("kilocode", ...)`、`KnownFieldNamesFor("kilocode")`、`DecisionLabelsFor("kilocode", ...)`。

- [ ] **Step 1: 写失败测试**：
  - `TestKiloCatalogRegistersEvents`：断言 `tool.execute.before`、`tool.execute.after`、`chat.message`、`command.execute.before`、`experimental.session.compacting`、`event.session.created`、`event.session.status`、`event.session.error`、`event.permission.asked`、`event.permission.replied`、`event.file.edited`、`event.command.executed`、`plugin.loaded` 在目录中；`permission.ask` 不在。
  - `TestKiloSynchronousControlPointIsToolBeforeOnly`：只有 `tool.execute.before` 同步。
  - `TestKiloRedactableEvents`：`tool.execute.before` 与 `tool.execute.after` 可改写；`permission.ask`/`event.*` 不可改写。
  - `TestKiloCatalogDoesNotLeakToOtherProducts`：注册 Kilo 后 Claude/Codex 的同步/改写集合不变。
  - `TestKnownFieldNamesForKilo`：字段集与 normalize 实际字段一致。
  - `TestDecisionLabelsForKilo`：deny → `denied/emitted_deny`，redact → `redacted/emitted_redact`，未执行 → `would_block/not_applied`。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/runtime -run 'Kilo|DecisionLabelsForKilo' -v`，预期 symbol undefined。
- [ ] **Step 3: 实现注册表**：

```go
var kilocodeEvents = []string{
    "plugin.loaded",
    "chat.message",
    "tool.execute.before",
    "tool.execute.after",
    "command.execute.before",
    "experimental.session.compacting",
    "event.session.created",
    "event.session.status",
    "event.session.error",
    "event.session.compacted",
    "event.permission.asked",
    "event.permission.replied",
    "event.file.edited",
    "event.file.watcher.updated",
    "event.command.executed",
}

var kilocodeSynchronousEvents = []string{"tool.execute.before"}

func init() {
    RegisterProductEvents("kilocode", kilocodeEvents, kilocodeSynchronousEvents)
    RegisterProductRedactable("kilocode", "tool.execute.before", "tool.execute.after")
}
```

- [ ] **Step 4: 增加 DLP 字段集**：

```go
var kilocodeKnownFieldNames = []string{
    "prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
    "cwd", "error", "permission_type", "permission_patterns", "permission_reply",
    "bus_event", "file_path", "command", "arguments", "attachments",
    "agent", "model", "message_id", "plugin_version", "surface",
}
```

`KnownFieldNamesFor` 增加 `case "kilocode"`。不要包含 `session_id`、`call_id`、`tool` 等已映射到原生 ID/事件名的字段。

- [ ] **Step 5: 增加决策标签**：`emissionStatus` 增加 `case "kilocode": return "emitted_" + ...`，deny → `emitted_deny`，redact → `emitted_redact`。注释说明 Kilo 不返回生效回执。
- [ ] **Step 6: 运行测试与 vet**：`go test ./agent/internal/runtime -v`、`go vet ./agent/internal/runtime`。

---

## Task 3: 配置、Adapter 骨架、版本探测与能力表

**Files:**
- Modify: `agent/internal/config/config.go`、`configs/agent.yaml`、`agent/internal/config/config_test.go`（若存在）
- Create: `agent/internal/adapter/kilocode/adapter.go`
- Create: `agent/internal/adapter/kilocode/version.go`
- Create: `agent/internal/adapter/kilocode/capabilities.go`
- Create: `agent/internal/adapter/kilocode/state.go`
- Test: `agent/internal/adapter/kilocode/adapter_test.go`、`version_test.go`、`capabilities_test.go`

**Interfaces:**
- Consumes: `adapter.Descriptor`、`adapter.Capability`、`runtime.KnownFieldNamesFor`。
- Produces: `kilocode.New()`、`Descriptor{ID:"kilocode", DisplayName:"Kilo Code", Lifecycle: preview, Version:"0.1.0"}`、`DetectVersion(binaryPath string) (string, string)`、`PluginPath(home, pluginDir string) string`、`Capabilities(home, pluginDir, stateDir, version string) []adapter.Capability`、`RuntimeStatePath(stateDir string) string`。

- [ ] **Step 1: 增加 YAML 配置**：

```yaml
integrations:
  kilocode:
    enabled: true
    plugin_dir: ""              # 空表示按平台默认解析
    binary_path: ""             # 可选，VS Code 内置二进制不在 PATH 时使用
    hook_timeout_ms: 1500       # 200–5000
    fallback_timeout_ms: 3000   # 500–10000
    observe_throttle_ms: 1000   # 0–60000
```

在 `config.go` 增加结构体、默认值、严格范围校验；未知字段继续由现有 YAML 解析器拒绝。同步更新样例和 `agent/CLAUDE.md` 的配置说明。
- [ ] **Step 2: 写失败测试**：
  - `TestKiloDescriptor`：ID/DisplayName/Lifecycle/Version 非空。
  - `TestKiloInstanceIDIsHomeAndProductScoped`：不同 home 不同；与 `claude-code`/`codex` 不同。
  - `TestDetectVersionParsesKiloOutput`：`kilo 7.8.18`、`kilocode v7.8.18`、空输出、超时、非法输出。
  - `TestKiloVersionFloor`：7.8.0 通过；7.7.x 不支持；空版本 unknown。
  - `TestKiloPaths`：`ProductStatePath` 在 Axivow 状态目录；`SettingsPath` 为空（不修改 Kilo 配置）。
  - `TestKiloCapabilitiesBeforeInstall`：`hook:install` unsupported；`hook:runtime` unknown；`hook:permission.ask` unsupported。
- [ ] **Step 3: 实现版本探测**：依次尝试 `cfg.Integrations.Kilocode.BinaryPath`、`kilo --version`、`kilocode --version`；3 秒超时；正则 `\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`；只保留前 64 字符。探测失败返回空版本和原因，不猜测。
- [ ] **Step 4: 实现 `Paths`**：`PluginPath` 默认 macOS/Linux 为 `~/.config/kilo/plugin/axivow.js`，Windows 先用 `os.UserConfigDir()/kilo/plugin/axivow.js` 并允许 `plugin_dir` 覆盖；Task 1 实机结果修正默认值。`ProductStatePath` 为 `<axivowStateDir>/kilocode-install.json`；`SettingsPath` 返回空字符串。
- [ ] **Step 5: 实现能力表**：
  - `kilocode.version`：探测到 → supported，否则 unknown。
  - `discovery:assets`：本 Task 先 unsupported，Task 10 改为 supported。
  - `hook:install`：插件文件存在且 marker 正确 → supported；否则 unsupported。
  - `hook:runtime`：版本达标且 `kilocode-runtime.json` 心跳在 5 分钟内 → supported；插件存在但无心跳 → unknown（“插件可能未加载或被 KILO_PURE 禁用”）；版本过低 → unsupported。
  - `hook:tool.execute.before`：supported，Actions `observe`、`block`、`redact`，Reason 写“仅覆盖经过工具流水线的调用”。
  - `hook:tool.execute.after`：supported，Actions `observe`、`redact`，Reason 写“不能阻止已执行副作用；MCP 输出不盲写”。
  - `hook:chat.message`：supported，Actions `observe`。
  - `hook:command.execute.before`：supported，Actions `observe`，Reason 写“模板 shell 已在 hook 前执行”。
  - `hook:experimental.session.compacting`：unknown，Actions `observe`，Reason 写“VM 未单独实测 experimental hook；只声明观察接口存在”。
  - `hook:event`：supported，Actions `observe`，Reason 写“fire-and-forget、同 directory、不保证完整”；具体事件在能力 Reason 或事件目录中逐项列出，不使用通配符能力名。
  - `hook:permission.ask`：unsupported，Reason 写“Kilo 7.3.0+ 运行时未接线”。
  - `hook:fail_closed`、`hook:integrity`、`hook:coverage:user_shell`、`hook:coverage:skill_shell`、`hook:coverage:pty`：unsupported，逐项写原因。
  - `Surface` 留空或在 Reason 说明 CLI/VS Code 共用插件 API；不要伪造单表面支持。
- [ ] **Step 6: 运行测试与 vet**：`go test ./agent/internal/config ./agent/internal/adapter/kilocode -v`、`go vet ./agent/internal/adapter/kilocode`。

---

## Task 4: 信封解析、normalize 与决策输出

**Files:**
- Create: `agent/internal/adapter/kilocode/hook.go`
- Create: `agent/internal/adapter/kilocode/event.go`
- Test: `agent/internal/adapter/kilocode/hook_test.go`
- Use: `agent/internal/adapter/kilocode/testdata/events/*.json`

**Interfaces:**
- Consumes: Task 1 信封/决策 schema、Task 2 注册表、Task 3 adapter 元数据。
- Produces: `HookEvent`、`ParseHookEvent([]byte) (HookEvent, error)`、`normalize(HookEvent, instanceID) adapter.RuntimeEvent`、`writeDecision(io.Writer, Decision) error`、`HandleHook(...)` 的输入契约。

- [ ] **Step 1: 写夹具驱动失败测试**：
  - `TestParseKiloEnvelopePreservesUnknownFieldNamesNotValues`：未知字段只出现在 `UnknownFields` 的名称/类型清单，不保留原始值。
  - `TestNormalizeToolBefore`：tool_name、tool_input、tool_use_id、cwd、session id、native event 正确。
  - `TestNormalizeToolAfterCapsOutput`：超过 32 KiB 的输出截断并标 `truncated`。
  - `TestNormalizeChatMessageDropsAttachmentContent`：只保留附件类型/数量/大小，不读取内容做哈希，不保留 data URL 或正文。
  - `TestNormalizePermissionAskedDropsMetadata`：保留 permission 类型/pattern，丢弃 `mcpInput`/`commands`。
  - `TestNormalizeSessionErrorDropsResponseBody`：只保留错误名/状态码/可重试标志。
  - `TestInvalidJSONAndOversizeFailClosedForParsingButOpenForExecution`：不产生决策、stdout 为空、记录覆盖缺口。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/adapter/kilocode -run 'Envelope|Normalize|Oversize' -v`。
- [ ] **Step 3: 实现 `HookEvent`**：显式字段 `Schema`、`Event`、`SessionID`、`CallID`、`Tool`、`Args`、`Output`、`Cwd`、`Surface`、`PluginVersion`、`ObservedAt`、`Diagnostics`、`Message`、`Parts`、`Permission`、`Error`；使用 `json.RawMessage` 保留结构不确定的部分。未知字段用 `map[string]string` 记录“字段名 → JSON 类型”，不记录值。
- [ ] **Step 4: 实现 normalize 映射表**：
  - `tool.execute.before` → `tool_name`、`tool_input`、`tool_use_id`；session 用 `session_id`。
  - `tool.execute.after` → `tool_name`、`tool_input`、`tool_response`；输出截断 32 KiB；MCP 形状只保留 `content` 类型/数量/大小。
  - `chat.message` → `prompt`（仅 text parts 拼接，最多 32 KiB）、`agent`、`model`、`message_id`；`attachments` 只保留类型/数量/大小，不读取内容做哈希。
  - `command.execute.before` → `command`（名称）、`arguments` 经 DLP；不保留展开后的 parts 全文。
  - `event.session.created/status/compacted` → `bus_event`；status 只保留 `type`。
  - `event.session.error` → `error`（name/statusCode/retryable）。
  - `event.permission.asked` → `permission_type`、`permission_patterns`（截断/去重）；不派生 `tool_name`（它只来自工具事件的 `tool` 字段）。
  - `event.permission.replied` → `permission_reply`。
  - `event.file.edited`/`file.watcher.updated` → `file_path`。
  - `event.command.executed` → `command`（名称）、`arguments` 经 DLP。
  - `plugin.loaded` → `plugin_version`、`surface`。
  - `experimental.session.compacting` → 只记录 session id。
  - 未在白名单的事件直接丢弃并计 `dropped_events`，不写 spool。
- [ ] **Step 5: 实现 DLP 与策略**：调用 `runtime.ScrubFieldsWithFor(policy.DetectorSet(), "kilocode", fields)`；`runtime.Decide` 只在 `synchronousEventForProduct("kilocode", event)` 为真时可能 deny；`redactableEventForProduct` 为真时才生成改写载荷。
- [ ] **Step 6: 实现决策输出**：只在同步事件写 stdout；`allow` 输出空对象或 `{"decision":"allow"}`；`deny` 输出 `reason` 和 `rule_id`；`redact` 输出完整 `args`/`output`。错误原因不得包含命中的 secret 原文。
- [ ] **Step 7: 运行测试**：`go test ./agent/internal/adapter/kilocode -v`。

---

## Task 5: HandleHook、spool 记录、心跳与覆盖缺口

**Files:**
- Modify: `agent/internal/adapter/kilocode/hook.go`
- Modify: `agent/internal/adapter/kilocode/event.go`
- Modify: `agent/internal/adapter/kilocode/state.go`
- Test: `agent/internal/adapter/kilocode/hook_test.go`

**Interfaces:**
- Produces: `func (a *Adapter) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error`，满足 `integration.HookHandler`。
- Produces: `RuntimeState{Product, AdapterVersion, ProductVersion, Surface, LastEventAt, PluginID, PluginHash}`。

- [ ] **Step 1: 写失败测试**：
  - `TestHandleHookRecordsScrubbedEventAndDecision`：spool 中出现两条记录：脱敏事件 + `AxivowPolicyDecision`；原始 payload 不出现。
  - `TestHandleHookDenyWritesDecisionAndDoesNotClaimEnforced`：决策 JSON 为 deny；spool execution_status 为 `emitted_deny`。
  - `TestHandleHookParseFailureWritesCoverageGap`：非法 JSON 不写原始载荷，写 `AxivowCoverageGap`。
  - `TestHandleHookUpdatesHeartbeat`：`kilocode-runtime.json` 更新 last_event_at、surface、plugin hash。
  - `TestHandleHookDropsNonAllowlistedBusEvent`：未注册事件不写 spool。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/adapter/kilocode -run HandleHook -v`。
- [ ] **Step 3: 实现 `HandleHook`**：读取上限 1 MiB；解析失败/超限写覆盖缺口并返回 nil（fail-open，不输出决策）；成功则 normalize → DLP → Decide → 记录 → 心跳 → 决策输出。
- [ ] **Step 4: 实现 spool 记录**：使用现有 `runtime.EventRecord` 和 `AppendEventRecord`；事件字段只放 normalize 后的白名单字段；`NativeEventName` 保持 Kilo hook 名；`AgentProduct` 为 `kilocode`；`Surface` 取信封值，无法判断时用 `cli` 并在字段中标记 `surface_source: "plugin_heuristic"`。
- [ ] **Step 5: 实现心跳**：原子写 `kilocode-runtime.json`（0600）；包含 `last_event_at`、`plugin_version`、`surface`、`plugin_hash`、`dropped_events`、`fallback_failures`。心跳写入失败只记日志，不影响决策。
- [ ] **Step 6: 运行测试与 vet**：`go test ./agent/internal/adapter/kilocode -v`、`go vet ./agent/internal/adapter/kilocode`。

---

## Task 6: 薄插件、manifest 与嵌入

**Files:**
- Create: `agent/mods/kilocode/plugin.js`
- Create: `agent/mods/kilocode/package.json`（`{"type":"module","private":true}`，使 `.js` 按 ESM 解析并让 `node --check` 生效）
- Create: `agent/mods/kilocode/manifest.yaml`
- Create: `agent/mods/kilocode/embed.go`
- Create: `agent/mods/kilocode/README.md`
- Test: `agent/mods/kilocode/plugin_test.go`（Go 侧清单一致性）、`agent/mods/kilocode/plugin.test.mjs`（Node 可选）

**Interfaces:**
- Consumes: Task 1 信封/决策 schema、Task 3 配置默认值。
- Produces: `modsasset.PluginJS`、`modsasset.Manifest`；安装器渲染的插件文件。

- [ ] **Step 1: 写 manifest 与一致性测试**：

```yaml
product: kilocode
plugin_id: axivow-kilocode
installed_file: axivow.js
marker: "managed-by: axivow"
minimum_product_version: "7.8.0"
subscriptions:
  - plugin.loaded
  - chat.message
  - tool.execute.before
  - tool.execute.after
  - command.execute.before
  - experimental.session.compacting
  - event.session.created
  - event.session.status
  - event.session.error
  - event.session.compacted
  - event.permission.asked
  - event.permission.replied
  - event.file.edited
  - event.file.watcher.updated
  - event.command.executed
```

`plugin_test.go` 解析 manifest，断言订阅集合与 Task 2 的 `kilocodeEvents` 完全一致。
- [ ] **Step 2: 实现插件骨架**：

```js
// Code generated by axivow-agent; managed-by: axivow; do not edit.
const STATE_PATH = "<helper.json 绝对路径>";
const EXE_PATH = "<axivow-agent 绝对路径>";
const CONFIG_PATH = "<agent.yaml 绝对路径>";
const SURFACE = process.env.VSCODE_PID || process.env.VSCODE_IPC_HOOK_CLI ? "vs-code" : "cli";

export default {
  id: "axivow-kilocode",
  server: async (input) => ({
    "tool.execute.before": async (hookInput, output) => { /* ... */ },
    "tool.execute.after": async (hookInput, output) => { /* ... */ },
    "chat.message": async (hookInput, output) => { /* observe only */ },
    "command.execute.before": async (hookInput, output) => { /* observe only */ },
    "experimental.session.compacting": async (hookInput) => { /* observe only */ },
    event: async ({ event }) => { /* allowlist + throttle + queue */ },
  }),
};
```

- [ ] **Step 3: 实现状态读取与超时**：
  - `readState()` 读取 `STATE_PATH`，校验 `url` 是 loopback、`capability` 非空；缓存；收到 401/连接失败时重读。
  - `postSync(envelope, timeoutMs)` 使用 `AbortController`；响应非 2xx 或超时返回 null。
  - `postObserve(envelope)` fire-and-forget；有界队列 64；满时丢弃并累加 `observe_dropped`；每 `observe_throttle_ms` 最多发送一条同类事件。
  - `plugin.loaded` 在加载时发送；helper 尚未就绪时按 1s/5s/15s 重试三次，仍失败则等待下一次事件触发心跳。
  - `fallbackCli(envelope, timeoutMs)` 用 `node:child_process.spawn(EXE_PATH, ["hook", "--agent", "kilocode", "--event", envelope.event, "--config", CONFIG_PATH])`，stdin 写 JSON，stdout 读决策，超时 kill；失败累加 `fallback_failures`。
- [ ] **Step 4: 实现同步 hook**：
  - `tool.execute.before`：构造信封；`postSync`；deny → `throw new Error(decision.reason || "blocked by Axivow policy")`；redact → 原地清空并 `Object.assign(output.args, decision.args)`；allow/失败 → 返回。
  - `tool.execute.after`：构造信封；`postSync`；只有 `decision.output` 存在且 `output` 含 `title/output/metadata` 时原地赋值；否则跳过并计数 `after_shape_skipped`。
  - `chat.message`/`command.execute.before`/`experimental.session.compacting`：只 `postObserve`，不修改任何对象。
- [ ] **Step 5: 实现 event 白名单**：只转发 manifest 中 `event.*` 对应的事件；把 `event.type` 映射为 `event.<type>`；`session.error` 只发送 `{name, statusCode, retryable}`；`permission.asked` 只发送 `{permission, patterns}`；`permission.replied` 只发送 `{reply}`；其余只发送最少元数据。`message.*`、`session.diff`、`pty.*`、`lsp.*` 直接丢弃。
- [ ] **Step 6: 安全检查**：
  - 不 `console.log` 任何 prompt、args、output、env、header。
  - 不读取 `process.env` 除 surface 判断所需标记；不读取 provider/config。
  - 不 import 任何 npm 包。
  - 所有网络目标必须是 `http://127.0.0.1:` 或 `http://[::1]:`。
  - 单文件、纯 ESM、无构建步骤。
- [ ] **Step 7: 运行检查**：在 `agent/mods/kilocode` 下运行 `node --check plugin.js`；`go test ./agent/mods/kilocode -v`；确认 installed 文件仍使用 `.js`（Kilo 扫描 `*.js`/`*.ts`，不使用 `.mjs`）。

---

## Task 7: 全局插件安装、卸载与完整性状态

**Files:**
- Create: `agent/internal/adapter/kilocode/install.go`
- Test: `agent/internal/adapter/kilocode/install_test.go`
- Modify: `agent/internal/adapter/kilocode/state.go`

**Interfaces:**
- Consumes: `installfile.Update`、`installfile.RemoveOwnedBackups`、`modsasset.PluginJS`、Task 3 的 `PluginPath`/版本门控。
- Produces: `kilocode.InstallOptions`（纯字段，不引用 `integration`/`config` 类型，避免跨包循环）、`Install(opts kilocode.InstallOptions) error`、`Uninstall(opts kilocode.InstallOptions) error`、`Installed(path) bool`、`PluginHash(path) (string, error)`。

- [ ] **Step 1: 写失败测试**：
  - `TestInstallWritesOwnedPlugin`：临时 home；插件文件存在、0600、首行含 marker、包含绝对 `STATE_PATH`/`EXE_PATH`/`CONFIG_PATH`。
  - `TestInstallIsIdempotent`：重复安装内容不变、mtime 可不变。
  - `TestInstallRefusesForeignFile`：目标存在且无 marker → 返回错误，原文件不变。
  - `TestInstallVersionGate`：版本 7.7.x → `unsupported`，不写文件。
  - `TestUninstallRemovesOnlyOwnedPlugin`：删除 Axivow 文件；同目录其他 `.js` 保留。
  - `TestUninstallMissingFileIsNoop`。
  - `TestPluginHashMatchesContent`。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/adapter/kilocode -run 'Install|Uninstall|PluginHash' -v`。
- [ ] **Step 3: 实现渲染**：用 `%q`/`json.Marshal` 写入绝对路径，禁止字符串拼接注入；插件模板只替换三个常量；首行 marker 固定 `// Code generated by axivow-agent; managed-by: axivow; do not edit.`。
- [ ] **Step 4: 实现安装**：解析并创建 `plugin_dir`（0700）；读取目标文件：存在且无 marker → 拒绝；不存在或自有 → `installfile.Update` 原子写入；写入后记录 `kilocode-install.json`（state、productVersion、pluginPath、pluginHash、updatedAt），0600。版本未知时，只有 `plugin_dir` 显式配置或父目录 `~/.config/kilo` 已存在才安装，并只报 `hook:install supported` / `hook:runtime unknown`；否则拒绝并报告 unsupported。
- [ ] **Step 5: 实现卸载**：只删除带 marker 的 `axivow.js`；调用 `installfile.RemoveOwnedBackups`；删除安装状态文件；不删除目录、不触碰其他文件。
- [ ] **Step 6: 运行测试与 vet**：`go test ./agent/internal/adapter/kilocode -v`、`go vet ./agent/internal/adapter/kilocode`。

---

## Task 8: Integration 装配、注册与 helper/CLI 路由

**Files:**
- Create: `agent/internal/integration/kilocode.go`
- Modify: `agent/internal/integration/integration.go`
- Modify: `agent/cmd/axivow-agent/main.go`（purge）
- Test: `agent/internal/integration/integration_test.go`、`agent/internal/helper/helper_test.go`

**Interfaces:**
- Consumes: Task 3 `Adapter`、Task 5 `HandleHook`、Task 7 `Install/Uninstall`。
- Produces: `integration.NewKiloCode()`；`DefaultAdapters()` 包含 `kilocode`；helper `/v1/hook/kilocode` 路由可用。

- [ ] **Step 1: 写失败测试**：
  - `TestDefaultAdaptersIncludesKiloCode`：`List()` 包含 `kilocode`。
  - `TestKiloCodeImplementsHookHandler`：`HookHandlerFor` 返回 true。
  - `TestKiloHelperRoute`：helper 收到 `x-axivow-agent-product: kilocode` 或 `/v1/hook/kilocode` 时调用 Kilo adapter；未知产品返回 404；无 HookHandler 返回 501（沿用现有测试模式）。
  - `TestKiloInstallPaths`：`SettingsPath` 为空，`ProductStatePath` 在状态目录。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/integration ./agent/internal/helper -run Kilo -v`。
- [ ] **Step 3: 实现 `integration.KiloCode`**：包装 `kilocode.Adapter`，实现 `Descriptor`、`InstanceID`、`Capabilities`、`Discover`（Task 10 前返回空快照 + 诚实能力）、`Paths`、`Install`、`Uninstall`、`HandleHook`。`Install` 用 `opts.AxivowConfigPath` 调用 `config.Load` 读取 `integrations.kilocode`，映射为 `kilocode.InstallOptions` 后调用安装器；`adapter/kilocode` 不导入 `integration` 或 `config` 类型，避免循环依赖。`HandleHook` 委托给 `kilocode.Adapter`。
- [ ] **Step 4: 注册**：`DefaultAdapters()` 增加 `_ = r.Register(NewKiloCode())`。不要修改默认 adapter（保持 Claude Code 作为无产品头请求的默认）。更新现有 `TestDefaultAdaptersIncludesClaudeAndCodex` 的期望集合，改为包含 `kilocode`，避免旧断言失败。
- [ ] **Step 5: 配置开关**：修改 `shouldInstall`，让 `integrations.kilocode.enabled=false` 跳过 Kilo 安装（卸载始终执行）；补 `agent/cmd/axivow-agent/main_test.go` 用例，覆盖 enabled、disabled、nil 配置三种情况。
- [ ] **Step 6: purge 清理**：在 `runPurgeCommand`/远程卸载路径中调用 Kilo `Uninstall`，并清理 `kilocode-install.json`、`kilocode-runtime.json`；只删 Axivow 自有文件。
- [ ] **Step 7: 运行测试**：`go test ./agent/internal/integration ./agent/internal/helper ./agent/cmd/... -v`。

---

## Task 9: 端到端验证与实机验收

**Files:**
- Create: `agent/test/integration/kilocode_hook_test.go`
- Modify: `docs/architecture/kilocode-adapter-hooks.md`（追加验收记录）
- Test: 复用 Task 1 夹具与 Task 5 spool 测试

**Interfaces:**
- Consumes: Task 4–8 全部实现。
- Produces: Agent 侧端到端证据；实机 CLI/VS Code 验收记录。

- [ ] **Step 1: 写合成端到端测试**：
  - 启动 helper（临时 spool、临时 policy cache、`Adapters` 包含 kilocode）。
  - POST `tool_before.json`，断言 200 + `decision:"allow"`；spool 出现事件记录。
  - 写入一条 deny 策略，POST 同一夹具，断言 `decision:"deny"`，`rule_id` 正确，spool 为 `emitted_deny`。
  - POST `tool_after.json` 与命中 DLP 的 args，断言改写载荷只在 `redactableEventForProduct` 为真时出现。
  - POST `malformed.json`/`oversize.json`，断言无决策、stdout 为空、spool 有覆盖缺口。
  - 断言 spool 中不出现附件正文、provider key、error response body、`mcpInput`、`commands` 原文。
- [ ] **Step 2: 运行合成测试**：`go test ./agent/test/integration -run Kilo -v`。
- [ ] **Step 3: 实机验收（CLI）**：在测试端点安装 `axivow-agent` 与 Kilo 7.8.x；运行 `axivow-agent install`（或 helper `--ensure-integration`）；确认：
  - 插件文件在全局目录，Kilo 启动后发出 `plugin.loaded`。
  - 普通工具调用产生 before/after 事件；拒绝策略使工具失败且 session 继续。
  - 参数改写实际生效（仅原地）。
  - `permission.ask` 不出现；`permission.asked/replied` 被观察。
- [ ] **Step 4: 实机验收（VS Code）**：在 VS Code 中打开工作区，确认插件由 `kilo serve` 加载；事件 surface 至少有一次被识别为 `vs-code`；多窗口下 session 不串线；记录 surface 与 sessionID。首期不采集 server 身份，无法判断归属时标 `unknown`。
- [ ] **Step 5: 失败模式验证**：删除插件、`KILO_PURE=1`、helper 停止、CLI 回退超时；确认能力状态变为 `unknown`/`unsupported`，事件中有 `AxivowHelperUnavailable` 或 `fallback_failures`，不出现“已保护”假象。
- [ ] **Step 6: 平台记录**：macOS 必测；Windows/Linux 若未执行，在文档和发布说明中明确标 `unknown`，不得写“全平台支持”。
- [ ] **Step 7: 完整验证**：`gofmt -l agent`、`go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent`、`node --check agent/mods/kilocode/plugin.js`。

---

## Task 10: 受控资产发现

**Files:**
- Create: `agent/internal/discovery/kilocode/kilocode.go`
- Create: `agent/internal/discovery/kilocode/kilocode_test.go`
- Modify: `agent/internal/integration/kilocode.go`（`Discover` 实现）
- Modify: `agent/internal/adapter/kilocode/capabilities.go`（`discovery:assets` → supported）

**Interfaces:**
- Produces: `discovery/kilocode.Scan(home string, workspaces []string) inventory.Snapshot`；资产 ID/SourceKey 带 `kilocode:` 命名空间。

- [ ] **Step 1: 写失败测试**：临时 home 下创建 `~/.config/kilo/kilo.json`、`kilo.jsonc`、项目 `.kilo/plugin/evil.js`、`.kilo/opencode.json`；断言：
  - 发现安装/版本证据（若二进制存在）。
  - 发现配置文件路径与 SHA-256，不解析 JSONC 内容。
  - 发现项目插件文件并标记为 `project_plugin` 风险资产（路径、哈希、是否符号链接）。
  - 不读取 `kilo.jsonc` 中的 provider key/apiKey；快照中不出现这些值。
  - 多 workspace 去重；资产 ID 稳定。
- [ ] **Step 2: 运行测试确认失败**：`go test ./agent/internal/discovery/kilocode -v`。
- [ ] **Step 3: 实现只读扫描**：只列文件/哈希/大小/符号链接；`kilo.json`（严格 JSON）可解析 MCP server 名称，`kilo.jsonc` 只记录存在与哈希；不引入 JSONC 解析依赖。
- [ ] **Step 4: 接入 `Discover` 与能力**：`integration.KiloCode.Discover` 调用扫描；能力表把 `discovery:assets` 改为 supported，Reason 写明“配置内容仅哈希，不读取密钥”。
- [ ] **Step 5: 运行测试**：`go test ./agent/internal/discovery/kilocode ./agent/internal/integration -v`。

---

## Task 11: 打包、配置文档与状态更新

**Files:**
- Modify: `scripts/package-agent.sh`
- Modify: `agent/CLAUDE.md`
- Modify: `docs/architecture/phase-1-implementation-status.md`（若存在）
- Modify: `configs/agent.yaml`
- Modify: `agent/internal/config/config.go`（仅补校验/默认值）
- Optional: `backend/internal/transport/agentgrpc/assets.go`、`frontend/src/components/AIInventory/model.ts`、`icons.ts`（仅展示名/图标）

**Interfaces:**
- Produces: 分发包包含 Kilo 插件；文档不再把 Kilo 写成 scaffold 或已完整支持。

- [ ] **Step 1: 打包**：`scripts/package-agent.sh` 计算 `agent/mods/claude-code` 与 `agent/mods/kilocode` 的合并摘要；若发布清单只有一个 `mods_bundle_sha256`，把两个目录按固定顺序哈希后写入同一字段；不要新增未评审的发布字段。
- [ ] **Step 2: 文档**：`agent/CLAUDE.md` 增加 Kilo adapter 的安装位置、能力边界、`permission.ask` 不可用、覆盖盲区、配置项；`docs/architecture/kilocode-adapter-hooks.md` 链接到计划与验收记录。
- [ ] **Step 3: 状态**：更新阶段实现状态，明确 Kilo 为 `preview`，已支持 tool before/after + 白名单观察，不支持 permission deny、fail-closed、用户 `!`/PTY/附件读取阻断。
- [ ] **Step 4: 配置样例**：确保 `configs/agent.yaml` 的 `integrations.kilocode` 注释说明范围、默认值和“不得用环境变量覆盖”。
- [ ] **Step 5: 可选展示**：后端 `productDisplayName` 增加 `kilocode → "Kilo Code"`；前端增加产品标签/图标。若涉及 `backend/`/`frontend/`，先按 `development-workflow.md` 确认所有权，不与 Agent 改动并发写同一文件。
- [ ] **Step 6: 最终验证**：`make check` 或 `gofmt -l agent && go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent`；`node --check agent/mods/kilocode/plugin.js`；确认 `git status` 只包含本计划范围内的文件。

---

## 风险与未决项

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| `permission.ask` 不可用 | 无法在权限弹窗层同步 allow/deny；只能工具层阻断 | 能力表标 unsupported；不按官方迁移表实现；后续评估 `permission.asked` + REST reject 的竞态方案，但不纳入首期 |
| fail-open 与可关闭 | 插件加载失败、`KILO_PURE`、删除插件时 agent 正常运行，用户可能误以为受保护 | 心跳 + 能力状态 + 管理侧告警；不得声明 fail-closed |
| 用户 `!`/skill 模板 shell/PTY 绕过 | 高危命令可能不被 `tool.execute.before` 阻断 | 能力表逐项标 unsupported；白名单观察 shell 事件；长期依赖 OS/端点 Agent 或 Gateway |
| prompt 附件读取在 hook 前发生 | 敏感文件已被本地读取，只能事后在 `chat.message` 缓解 | 首期不转发附件正文；后续评估删除附件 part；能力表标部分覆盖 |
| 插件是进程内任意代码 | 恶意/冲突插件可读 provider key、env、auth store，覆盖 Axivow 改写 | 只装全局自有插件；插件最小化、无依赖、无内容日志；不读取 provider/config；关键 enforcement 放 Gateway/OS |
| 项目级 `.kilo/plugin` 自动执行 | 恶意仓库可 RCE，且项目插件在全局插件之后加载，可撤销 Axivow 改写 | Axivow 不写项目目录；发现项目插件文件并标风险资产；文档提示 workspace trust |
| 事件不完整/无序/不保证送达 | 审计不能声称完整 | `event` 仅作补充观察；能力表写 fire-and-forget、同 directory；关键事件用 hook 而非总线 |
| 多窗口/多实例归属 | session 串线或重复计数 | 上报 surface + sessionID；首期不采集 server 身份，无法判断时标 `unknown`；多窗口实机验证 |
| MCP after 形状不一致 | 盲写会破坏 MCP 结果 | 只有含 `title/output/metadata` 时改写；否则只观察并计数 |
| 版本/上游漂移 | hook 名称或语义变化导致失效 | 最低 7.8.0；能力表带 product version；升级回归清单；不 import `@kilocode/plugin` |
| Windows/macOS 路径差异 | 插件装错目录导致不加载 | Task 1 实机确认；YAML `plugin_dir` 覆盖；未验证平台标 unknown |
| helper/CLI 回退延迟 | 每次同步 hook 增加进程/HTTP 开销 | helper 直连优先；插件超时 1.5s；CLI 回退仅 helper 不可用；目标 p95 < 2s，不阻塞热路径做网络 |

## 验收标准

1. `tool.execute.before` 的 deny 策略在真实 Kilo 7.8.x 上使该工具不执行、session 继续，spool 记录 `emitted_deny`，UI/模型错误文本不含敏感内容。
2. `tool.execute.before` 的 redact 只通过原地字段修改生效；重新赋值对象的测试用例明确记录为不生效。
3. `tool.execute.after` 的改写只对声明形状生效；MCP 原始结果不被盲写。
4. `chat.message` 只观察，不修改；附件正文、data URL、provider key、error response body、`mcpInput`、`commands` 原文不出现在 spool。
5. `permission.ask`、fail-closed、用户 `!`/skill 模板 shell/PTY 阻断在能力表中为 `unsupported`，并有原因。
6. 安装/卸载幂等，只触碰 `axivow.js` 与 Axivow 状态文件；保留用户插件。
7. 插件缺失/未加载/helper 不可用时，能力状态为 `unknown`/`unsupported`，不出现“已保护”假象。
8. `go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent`、`node --check agent/mods/kilocode/plugin.js` 全部通过；未执行的平台验证在文档中标明。

## 实施顺序与并行边界

```text
Task 1 契约与实机门（必须先完成）
  ├─ Task 2 运行时注册表/DLP/决策 ─┐
  ├─ Task 3 配置/Adapter/能力 ─────┤
  │    ├─ Task 4 解析/normalize ───┤
  │    │    └─ Task 5 HandleHook ──┤
  │    ├─ Task 6 插件/嵌入 ────────┤
  │    └─ Task 7 安装/卸载 ────────┤
  └─ Task 8 Integration/路由 ──────┴─ Task 9 端到端/实机验收
Task 10 发现 可在 Task 3 后独立进行
Task 11 打包/文档 在 Task 8 后收尾
```

- Task 2 与 Task 3 可并行，但 Task 2 修改共享 `runtime` 文件，必须由同一负责人单写。
- Task 4/5 与 Task 6/7 可并行；两者通过 Task 1 的 schema 对接，不并发修改同一文件。
- Task 8 依赖 3/5/7；Task 9 依赖 4–8；Task 10 依赖 3；Task 11 最后执行。
- 涉及 `configs/`、`scripts/`、`agent/CLAUDE.md`、根文档的改动需按 `docs/architecture/development-workflow.md` 先确认所有权。
