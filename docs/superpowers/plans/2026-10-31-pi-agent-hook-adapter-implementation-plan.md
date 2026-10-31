# Pi Agent Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 在 Pi coding agent（`@earendil-works/pi-coding-agent`，CLI `pi`）上具备运行时事件采集、本地 DLP，以及 `tool_call`、`tool_result`、`user_bash` 三个已验证控制点的阻断/改写能力。

**Architecture:** Pi 没有独立的外部 hook 协议，扩展是运行在 Pi 进程内的 TypeScript/JavaScript 模块。Axivow 在 `~/.pi/agent/extensions/axivow/` 安装一个无依赖 ESM 扩展；扩展把投影后的事件 POST 到现有 loopback helper（`/v1/hook/pi`），同步控制点等待 helper 决策并转换为 Pi 的 `{block}`、`event.input` 原地改写、`tool_result.content` 改写或抛错。Go 侧新增 `agent/internal/adapter/pi`，复用 `runtime.Policy/Decide`、DLP、spool、helper、`installfile` 与按产品泛化的运行时目录；产品注册、字段白名单、运行表面与 YAML 配置沿用现有模式。

**Tech Stack:** Go 1.26.10 标准库；Pi 扩展为纯 ESM JavaScript（Pi 自带 Node ≥22.19 运行时，不新增 Go/npm 依赖）；不新增数据库迁移或 OpenAPI 契约。

**Spec:** [Pi extensions 官方文档](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/extensions.md)、[Pi extension types.ts](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/src/core/extensions/types.ts)、[Pi security](https://github.com/earendil-works/pi/blob/v1.4.0/packages/coding-agent/docs/security.md)、[Pi sessions](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/sessions.md)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[Codex adapter 契约](../../architecture/codex-adapter-hooks.md)（结构范例）。

## 调研结论（计划的前提）

以下事实在 2026-10-31 由官方文档、`main` 分支源码与 npm/GitHub 元数据交叉核对。`file:line` 指 `earendil-works/pi` `main` 分支对应版本；执行本计划时先按 Task 1 复核。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| 产品身份 | 用户所说 “pi agent” 是 Mario Zechner 的 Pi coding agent，CLI `pi`，MIT | npm `@earendil-works/pi-coding-agent`；仓库 README |
| 仓库/包迁移 | `badlogic/pi-mono` 已迁移到 `earendil-works/pi`；旧包 `@mariozechner/pi-coding-agent` 停更在 0.73.1（2026-05-07）并标记 deprecated；新包 1.4.0（2026-10-21） | npm registry `time`/`deprecated`；GitHub 301 |
| 运行时 | 扩展由 jiti 就地转译，**运行在 Pi 进程内**，与用户同 OS 权限；npm 形态要求 Node ≥22.19，standalone 由 Bun 编译 | `src/core/extensions/jiti-loader.ts`；`docs/security.md`；`package.json` engines |
| 扩展发现 | `~/.pi/agent/extensions/`（全局）、`<cwd>/.pi/extensions/`（需项目信任）、`settings.json` 的 `extensions`、Pi package、`pi -e` | `docs/extensions.md`；`loader.ts:842-876` |
| 扩展形态 | `export default (pi: ExtensionAPI) => void \| Promise<void>`；`pi.on(event, handler)`，handler 为 `(event, ctx) => R \| void \| Promise<R \| void>` | `types.ts:1611,1620-1688,2069` |
| 会话 API | `ctx.sessionManager.getSessionId()`、`getSessionFile()`、`getCwd()`；`ctx.cwd`、`ctx.mode`（`tui`/`rpc`/`json`/`print`）、`ctx.hasUI` | `types.ts:345-385`；`session-manager.ts:245-262` |
| 事件总数 | 41 个；不存在 `subagent`/`sub_agent` 事件，嵌套工具调用用 `parentToolCallId` 表达 | `types.ts:720-1457`；`grep subagent types.ts` 为空 |
| `tool_call` | 参数已校验、执行前触发；`event.input` **可变**，改动立即生效且**不再复校验**；返回 `{block?,reason?,terminate?}` 阻断；首个 block 终止后续 handler | `types.ts:1213-1285,1474-1483` |
| `tool_result` | 工具返回后、入库前；可返回 `{content?,details?,structuredContent?,isError?,usage?}` 改写；只换 `content` 会丢弃 `structuredContent` | `types.ts:1287-1303,1498-1509` |
| `user_bash` | 用户 `!`/`!!` 命令；handler 可返回 `{operations}` 或 `{result}` 接管；**抛错/非法返回会阻断命令**（0.86.0 起 fail-closed） | `types.ts:1172-1181,1485-1496`；`runner.ts:1283-1293` |
| `input` | 用户输入后、技能展开前；返回 `{action:"continue"\|"transform"\|"handled"}`；`handled` 的拦截语义未在 RPC/print 下验证 | `types.ts:1187-1207` |
| 观察事件 | `session_start/shutdown`、`turn_start/end`、`tool_execution_start/update/end`、`model_select`、`project_trust` 等可供审计 | `types.ts:775-884,980-1166` |
| 执行顺序 | 按扩展加载顺序 × 注册顺序串行 `await`；工具默认并行执行，多个 `tool_call` 可并发触发；dispatch 开始时快照 handler 列表 | `runner.ts:276-278,1100-1121`；`packages/agent/src/agent.ts:261` |
| 超时 | 扩展 handler **没有通用超时**；只有 UI 对话框与 `pi.exec()` 可带 timeout | `runner.ts` 无 setTimeout；`docs/extensions.md` |
| 失败语义 | 一般事件异常记录后继续（fail-open）；`tool_call` 抛错转为 error tool result，**工具被阻断**（对工具 fail-closed）；`user_bash` 异常阻断命令 | `runner.ts:1111-1120,1249-1293` |
| 信任模型 | 全局扩展不弹逐扩展审批；项目扩展受 `project_trust`/`trust.json`/`defaultProjectTrust` 约束；无企业白名单/MDM/策略下发 | `docs/security.md`；`loader.ts:856-858` |
| 版本门槛 | 0.18.0 HookAPI；0.35.0 HookAPI→ExtensionAPI（破坏性）；0.x 期间事件名多次改名；本计划锁定 **≥1.4.0** | `CHANGELOG.md`；GitHub releases |
| 已知生态坑 | 官方 `permission-gate.ts` 只拦 `bash`；Windows 还有 `powershell` 工具；未知工具/非法参数会跳过 `tool_call` 但仍不执行；`exposure:"hidden"` 不是执行边界（issue #10426）；扩展串行加载昂贵（issue #7957） | 官方 examples；issue #10426/#7957 |
| Axivow 现状 | 仓库内无任何 Pi 代码；Codex adapter/hook 与 `integrations.codex` 已落地，通用 hook 运行时（catalog/dlp/surface/decision/spool）已按产品泛化；`ProductID` 为自由 string；`agent_product` 数据库列无 CHECK/ENUM；新 adapter 无数据库/Proto 契约变更 | `agent/internal/integration/codex.go`；`agent/internal/config/config.go:17-48`；`agent/internal/adapter/types.go:6`；`backend/migrations/00003_runtime_policy_audit.sql:10` |

**仍需实机确认（Task 1/9 固化）：**

1. `pi --version` 的实际输出格式与退出码；`~/.pi/agent/install/managed-install.json` 是否可作版本回退来源。
2. 纯 `.js` 子目录扩展（`extensions/axivow/index.js`）在 1.4.0 各模式下的加载行为。
3. `input` 的 `{action:"handled"}` 在 TUI/RPC/print 下的实际拦截效果（P0 不依赖）。
4. `tool_result` 改写 `content` 后 Pi 对 `structuredContent` 的丢弃行为是否与文档一致。
5. Pi 升级（`pi update`）是否保留 `~/.pi/agent/extensions/axivow/`。

### 调研冲突与处理

| 冲突点 | 处理 |
| --- | --- |
| 旧 npm 包与新仓库版本号不一致 | 以 `@earendil-works/pi-coding-agent` 与 GitHub `v1.4.0` 为准；能力探测同时校验包路径，避免把 0.73.1 当新版 |
| “hook” 与 “extension” 混用 | Pi 现行术语是 extension；文档与代码统一使用 `extension`，协议名保留 `axivow.pi.bridge/v1` |
| 一般事件 fail-open 与 `tool_call` fail-closed | 扩展必须显式 `try/catch`：普通观察事件吞掉异常；`tool_call`/`user_bash` 按 Axivow 配置的 `hook_fail_mode` 决定吞掉或抛出 |
| 工具并行与扩展串行 | 同一 `tool_call` 的 handler 串行；不同工具调用可并发；扩展不得持有跨调用可变状态 |

## 设计决策

1. **接入形态：进程内扩展 + 回环 helper IPC。** Pi 没有外部 hook 协议，唯一可拦截 `tool_call` 的是扩展。扩展只做投影、IPC 与返回值转换；策略、DLP、spool 都在 Go helper 中完成，避免把安全逻辑复制到 JS。
2. **安装载体：`~/.pi/agent/extensions/axivow/index.js`。** 利用 Pi 的全局目录自动发现，不修改 `settings.json`，不触碰项目 `.pi/extensions/`，不触发 project trust。卸载只删除自有目录中的自有文件。
3. **桥接协议版本化。** 扩展 POST `axivow.pi.bridge/v1` 信封到 `/v1/hook/pi`，复用 helper 的 capability 认证与 1 MiB 上限；helper 返回 `{action:"allow"\|"deny"\|"redact"}`。信封包含 `event`、`payload`、`session_id`、`pid`、`pi_version`、`mode`；`session_file` 只用于会话身份回退，不落库、不读取内容。
4. **P0 只声明两个同步阻断点。** `tool_call`（deny / redact 输入）与 `user_bash`（deny）。`tool_result` 只有 `redactable` 改写（隐藏/替换输出），不是阻断点；`input` 只观察。策略 deny 在 `tool_result` 上应在校验阶段被拒绝；实现仍保留防御性降级为“隐藏结果”，但不得把它宣传成阻断，也不声称撤销副作用。
5. **失败语义显式可配。** `hook_fail_mode: open`（默认）时扩展吞掉 IPC 异常，事件记 `not_applied`；`closed` 时 `tool_call` 抛出、工具被阻断，`user_bash` 抛出、命令被阻断；`tool_result` 在 closed 下也只能放行（Pi 不支持该事件阻断），明确标为能力缺口。扩展自建 1–10 秒（1000–10000 ms）IPC 超时，由 `integrations.pi.hook_timeout_seconds` 决定。
6. **不伪造能力。** 未达到 1.4.0、未安装扩展、helper 不可达、未知工具跳过 `tool_call`、`--no-extensions` 启动时，都只报告 `unknown`/`unsupported`/`not_applied`，不产生“已阻断”结论。
7. **数据最小化。** 不读取 `auth.json`、sessions JSONL、系统提示、模型请求/响应；`message_*`、`context*`、`provider_*` 事件 P0 不注册。扩展对观察事件做字段投影，原始消息正文不离开端点。
8. **`tool_call` 改写有边界。** 只对 `input` 中的字符串值做占位符替换并保持 JSON 结构；不新增/删除键，不处理图片。Pi 不会在 handler 改写后复校验，因此策略必须显式写 `products: ["pi"]` 且只对已验证工具启用 redact。
9. **版本与包迁移检测。** 能力探测优先执行 `pi --version`；解析失败时为 `unknown`。旧 `@mariozechner` 包（0.73.1）低于门槛，报告 `unsupported`，不回退到旧事件目录。
10. **Kill Switch 按产品匹配。** 端点级只杀 basename 为 `pi`（或 Windows `pi.exe`）的进程；npm/node 启动的 Pi 仅在可执行路径包含 `pi-coding-agent` 时匹配。会话级使用扩展上报的 `pid` 并做 10 分钟新鲜度校验。

## 范围与非目标

**范围内（P0）：**

- Pi 扩展资产、桥接协议、信封解析、事件 normalize、DLP、决策输出、spool。
- `tool_call` 阻断与输入脱敏、`tool_result` 输出脱敏、`user_bash` 阻断。
- 扩展安装/卸载/所有权校验、版本探测、能力上报、YAML 配置、adapter 注册、Kill Switch、端到端测试。

**范围外（另立计划或 P1）：**

- Pi 资产发现（安装/MCP/Skills/AGENTS.md/AI BOM）——P0 的 `Discover` 返回空快照并标 `discovery:assets` unsupported。
- `input` 阻断、`session_before_*` 取消、`context`/`before_provider_*` 的模型流量 DLP（属于 Gateway 边界）。
- SDK 嵌入模式（扩展需显式传入，未验证）、企业强制策略（Pi 无此机制）、旧 0.x 版本支持。
- Backend Span Profile 与前端产品图标（Task 8 为可选、需契约评审）。

**不做：**

- 不修改 Pi 的 `settings.json`、`auth.json`、sessions、mcp.json。
- 不自动批准 project trust，不绕过 `--no-extensions`。
- 不新增 Go 第三方依赖，不在端点安装 Node.js（使用 Pi 自带运行时）。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 配置。Pi 自身环境变量只可作为第三方产品观察，不采集凭证值。
- 所有默认时间、限额和失败模式必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter/扩展中硬编码可部署配置。
- 安装器只增量管理 Axivow 自有文件：写入 0600、目录 0700、临时文件 + rename；卸载不得删除整个用户目录或无关文件。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。Pi 不回执决策是否生效，`execution_status` 只使用 `emitted_deny`/`emitted_redact`/`not_applied`。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃并记 coverage gap；`session_file` 只作路径证据，不读取、不上报。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent`；扩展测试运行 `node --test`。
- 涉及 `cmd/`、`integration/`、`runtime/` 共享文件的改动遵循 `docs/architecture/development-workflow.md` 的单写者规则；`agent/internal/adapter/pi/` 由本任务负责人独占。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `agent/internal/adapter/pi/adapter.go` | 产品 ID、Descriptor、PiHome/ConfigPath/ExtensionsDir、实例 ID、版本探测、能力表 |
| `agent/internal/adapter/pi/extension/axivow.js` | 无依赖 ESM 扩展：事件投影、IPC、超时、fail mode、控制点返回 |
| `agent/internal/adapter/pi/extension/axivow.test.js` | `node:test` 单测：阻断/改写/超时/fail mode/并发 |
| `agent/internal/adapter/pi/extension_embed.go` | `go:embed` + 模板渲染 + 安装/卸载扩展目录 |
| `agent/internal/adapter/pi/hook.go` | BridgeEvent 解析、payload、normalize、决策输出、HandleHook |
| `agent/internal/adapter/pi/event.go` | spool 记录、会话身份、PID 记录 |
| `agent/internal/adapter/pi/install.go` | 安装状态文件、所有权 manifest、卸载 |
| `agent/internal/adapter/pi/testdata/hooks/` | 12 个事件夹具 + README/golden |
| `agent/internal/integration/pi.go` | 实现通用 Adapter + HookHandler，装配 Paths/Install/Uninstall |
| `agent/internal/integration/integration.go` | `DefaultAdapters` 注册 Pi；`InstallOptions` 增加 helper 路径/超时/fail mode |
| `agent/internal/runtime/catalog.go` | `piEvents`、`piSynchronousEvents`、可改写事件注册 |
| `agent/internal/runtime/dlp.go` | `KnownFieldNamesFor("pi")` |
| `agent/internal/runtime/surface.go` | `DetectSurfaceFor("pi")` |
| `agent/internal/runtime/policy_yaml.go` | scope 判定文案、`tool_content` redact 字段校验 |
| `agent/internal/runtime/decision.go` | Pi 的 `execution_status` 标签 |
| `agent/internal/config/config.go`、`configs/agent.yaml` | `integrations.pi` 配置与校验 |
| `agent/cmd/axivow-agent/main.go` | 安装入口传递 helper 路径/超时/fail mode |
| `agent/internal/app/commands.go` | Kill Switch 按产品匹配 `pi` 进程 |
| `test/integration/pi_hook_test.go` | 夹具驱动的端到端链路 |
| `docs/architecture/pi-adapter-hooks.md` | 冻结的 Pi hook 契约 |
| `docs/architecture/agent-distribution-and-hooks.md` §6 | Pi 接入边界与能力 |
| `agent/CLAUDE.md` | 当前状态与可部署配置更新 |

---

## Task 1: 冻结 Pi Hook 契约与测试夹具

**Files:**
- Create: `docs/architecture/pi-adapter-hooks.md`
- Create: `agent/internal/adapter/pi/testdata/hooks/*.json`（12 个）
- Create: `agent/internal/adapter/pi/testdata/hooks/README.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6

**Interfaces:**
- Produces: 扩展→helper 信封 `axivow.pi.bridge/v1`、helper→扩展决策 schema、逐事件字段表与 golden；后续 Task 的夹具与断言以此为准。

- [ ] **Step 1: 写契约文档。** 固定以下内容，任何实现偏离必须先改文档：
  - 版本门槛：Pi `>=1.4.0`；旧 `@mariozechner` 包与 0.x 一律 `unsupported`。
  - 安装载体：`PiHome(home)/extensions/axivow/index.js`；`PiHome` 在当前用户下可被 `PI_CODING_AGENT_DIR` 覆盖。
  - 事件目录（P0 12 个）：`session_start`、`session_shutdown`、`input`、`turn_start`、`turn_end`、`model_select`、`project_trust`、`tool_call`、`tool_result`、`tool_execution_start`、`tool_execution_end`、`user_bash`。
  - 同步阻断点：`tool_call`（deny/redact）、`user_bash`（deny）。
  - 仅改写点：`tool_result`（redact/hide，可改写输出但不是阻断点）。
  - 不注册事件：`message_*`、`agent_*`、`context*`、`provider_*`、`session_before_*`、`session_compact*`、`ui_prompt_*`、`resources_discover`、`mcp_servers_change`。
- [ ] **Step 2: 固定信封与决策 schema。**

```json
{
  "schema": "axivow.pi.bridge/v1",
  "adapter": "pi",
  "adapter_version": "0.1.0",
  "pi_version": "1.4.0",
  "event": "tool_call",
  "session_id": "0199e3a0-7f2a-7c31-9b5e-3f4d2a1b0c9d",
  "session_file": "/Users/test/.pi/agent/sessions/--Users-test-project--/2026-10-31T10-00-00_0199e3a0.jsonl",
  "pid": 4242,
  "cwd": "/Users/test/project",
  "mode": "tui",
  "observed_at": "2026-10-31T10:00:01Z",
  "payload": {
    "toolName": "bash",
    "toolCallId": "call_01",
    "input": {"command": "echo hello"}
  }
}
```

```json
{"action":"allow"}
{"action":"deny","reason":"策略拒绝：凭据外传"}
{"action":"redact","reason":"已脱敏","updated_input":{"command":"echo [已脱敏:api_key]"}}
{"action":"redact","reason":"已脱敏","updated_content":[{"type":"text","text":"[已脱敏:api_key]"}]}
```

- [ ] **Step 3: 写逐事件字段表。** 表头固定为：事件 | payload 字段（名称/类型/必填） | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 控制能力 | 说明。明确 `session_file` 不进入 `Fields`、不读取内容；`pid` 只用于会话 PID 记录；`tool_execution_end.result` 只上报长度，不上报正文。
- [ ] **Step 4: 生成 12 个夹具。** 每个文件包含完整信封与对应 payload，文件名 snake_case：

| 文件 | 关键 payload | 期望决策 |
| --- | --- | --- |
| `session_start.json` | `reason:"startup"` | `allow` |
| `session_shutdown.json` | `reason:"quit"` | `allow` |
| `input.json` | `text`, `source:"interactive"` | `allow`（P0 不阻断） |
| `turn_start.json` | `turnIndex:1` | `allow` |
| `turn_end.json` | `turnIndex:1`, `toolResultCount:1` | `allow` |
| `model_select.json` | `model`, `source:"set"` | `allow` |
| `project_trust.json` | `cwd` | `allow` |
| `tool_call.json` | `toolName:"bash"`, `input.command` | deny / redact 两套 golden |
| `tool_result.json` | `content` 含文本与图片块 | redact / hide 两套 golden |
| `tool_execution_start.json` | `toolName:"bash"`, `args` | `allow` |
| `tool_execution_end.json` | `isError:false`, `durationMs:12` | `allow` |
| `user_bash.json` | `command:"rm -rf /tmp/x"`, `cwd` | deny |

- [ ] **Step 5: 写夹具 README。** 列出每个夹具的字段全集、必填/可选、预期 `Fields` 键、预期决策字节；注明全部为合成数据、不含真实凭据。
- [ ] **Step 6: 更新总设计文档 §6。** 在 Codex 段后增加 Pi 段：产品 ID `pi`、扩展载体、三个控制点、能力边界（无企业策略、无 per-extension 审批、`--no-extensions` 可绕过）。
- [ ] **Step 7: 校验夹具。** 运行 `for f in agent/internal/adapter/pi/testdata/hooks/*.json; do python3 -m json.tool "$f" >/dev/null || exit 1; done`，预期全部通过。

**验证：** 文档链接可达；夹具 JSON 合法；每个事件都有 golden。

---

## Task 2: Pi 桥接扩展与模板

**Files:**
- Create: `agent/internal/adapter/pi/extension/axivow.js`
- Create: `agent/internal/adapter/pi/extension/axivow.test.js`
- Create: `agent/internal/adapter/pi/extension_embed.go`
- Test: `agent/internal/adapter/pi/extension_embed_test.go`

**Interfaces:**
- Produces:
  - `pi/createAxivow(config, deps?)`（JS 具名导出，供测试注入假 fetch/state）
  - `pi.RenderExtension(cfg ExtensionConfig) ([]byte, error)`
  - `pi.InstallExtension(home string, cfg ExtensionConfig) (InstallResult, error)`
  - `pi.UninstallExtension(home string) error`

- [ ] **Step 1: 写扩展骨架。** 扩展只做四件事：读取 helper state、投影事件、POST、把决策转成 Pi 返回值。禁止在 JS 中实现检测规则。

```js
// axivow.js — managed-by: axivow
import { readFileSync } from "node:fs";

const CONFIG = {
  helperStatePath: "__AXIVOW_HELPER_STATE__",
  timeoutMs: Number("__AXIVOW_TIMEOUT_MS__"),
  failMode: "__AXIVOW_FAIL_MODE__",
  piVersion: "__AXIVOW_PI_VERSION__",
  adapterVersion: "__AXIVOW_EXT_VERSION__",
};

function readHelperState(path) {
  const s = JSON.parse(readFileSync(path, "utf8"));
  if (typeof s.url !== "string" || !s.url.startsWith("http://127.0.0.1:")) {
    throw new Error("Axivow helper URL 不是 loopback");
  }
  if (typeof s.capability !== "string" || s.capability.length < 32) {
    throw new Error("Axivow helper capability 无效");
  }
  return s;
}

function project(name, e) {
  switch (name) {
    case "session_start": return { reason: e.reason };
    case "session_shutdown": return { reason: e.reason };
    case "input": return { text: e.text, source: e.source };
    case "turn_start": return { turnIndex: e.turnIndex, timestamp: e.timestamp };
    case "turn_end": return { turnIndex: e.turnIndex, toolResultCount: e.toolResults ? e.toolResults.length : 0 };
    case "model_select": return { model: { provider: e.model && e.model.provider, modelId: e.model && (e.model.id || e.model.modelId) }, source: e.source };
    case "project_trust": return { cwd: e.cwd };
    case "tool_call": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, input: e.input };
    case "tool_result": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, input: e.input, content: e.content, isError: e.isError };
    case "tool_execution_start": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, args: e.args };
    case "tool_execution_end": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, isError: e.isError, durationMs: e.durationMs, resultLength: typeof e.result === "string" ? e.result.length : 0 };
    default: return {};
  }
}

export function createAxivow(config, deps = {}) {
  const fetchImpl = deps.fetch || globalThis.fetch;
  const readState = deps.readHelperState || (() => readHelperState(config.helperStatePath));

  function failure(name, err) {
    // Pi 对 tool_call/user_bash 的抛错是 fail-closed；只有显式配置才允许阻断。
    if (config.failMode === "closed" && (name === "tool_call" || name === "user_bash")) {
      throw err;
    }
    return { action: "allow" };
  }

  async function ask(name, event, ctx) {
    let state;
    try { state = readState(); } catch (err) { return failure(name, err); }
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), config.timeoutMs);
    let body;
    try {
      body = JSON.stringify({
        schema: "axivow.pi.bridge/v1",
        adapter: "pi",
        adapter_version: config.adapterVersion,
        pi_version: config.piVersion,
        event: name,
        session_id: ctx.sessionManager.getSessionId(),
        session_file: ctx.sessionManager.getSessionFile(),
        pid: process.pid,
        cwd: ctx.cwd,
        mode: ctx.mode,
        observed_at: new Date().toISOString(),
        payload: project(name, event),
      });
    } catch (err) {
      clearTimeout(timer);
      return failure(name, err);
    }
    try {
      const res = await fetchImpl(state.url.replace(/\/$/, "") + "/v1/hook/pi", {
        method: "POST",
        headers: { "content-type": "application/json", "x-axivow-capability": state.capability },
        body,
        signal: controller.signal,
      });
      if (!res.ok) return failure(name, new Error("helper HTTP " + res.status));
      const text = await res.text();
      return text ? JSON.parse(text) : { action: "allow" };
    } catch (err) {
      return failure(name, err);
    } finally {
      clearTimeout(timer);
    }
  }

  function observe(name, event, ctx) {
    void ask(name, event, ctx).catch(() => {});
  }

  return function register(pi) {
    pi.on("session_start", (e, ctx) => observe("session_start", e, ctx));
    pi.on("session_shutdown", (e, ctx) => observe("session_shutdown", e, ctx));
    pi.on("input", (e, ctx) => observe("input", e, ctx));
    pi.on("turn_start", (e, ctx) => observe("turn_start", e, ctx));
    pi.on("turn_end", (e, ctx) => observe("turn_end", e, ctx));
    pi.on("model_select", (e, ctx) => observe("model_select", e, ctx));
    pi.on("project_trust", (e, ctx) => observe("project_trust", e, ctx));
    pi.on("tool_execution_start", (e, ctx) => observe("tool_execution_start", e, ctx));
    pi.on("tool_execution_end", (e, ctx) => observe("tool_execution_end", e, ctx));

    pi.on("tool_call", async (e, ctx) => {
      const d = await ask("tool_call", e, ctx);
      if (d.action === "deny") return { block: true, reason: d.reason || "Axivow 策略拒绝" };
      if (d.action === "redact" && d.updated_input && typeof d.updated_input === "object") {
        e.input = d.updated_input;
      }
      return undefined;
    });

    pi.on("tool_result", async (e, ctx) => {
      const d = await ask("tool_result", e, ctx);
      if ((d.action === "redact" || d.action === "deny") && Array.isArray(d.updated_content)) {
        return { content: d.updated_content };
      }
      return undefined;
    });

    pi.on("user_bash", async (e, ctx) => {
      const d = await ask("user_bash", e, ctx);
      if (d.action === "deny") throw new Error(d.reason || "Axivow 策略拒绝");
      return undefined;
    });
  };
}

export default function axivow(pi) {
  return createAxivow(CONFIG)(pi);
}
```

- [ ] **Step 2: 写扩展单测。** 用 `node:test` 注入假 `fetch`/`readHelperState`，覆盖：
```js
import test from "node:test";
import assert from "node:assert/strict";
import { createAxivow } from "./axivow.js";

function harness(decision, opts = {}) {
  const handlers = new Map();
  const pi = { on: (name, fn) => handlers.set(name, fn) };
  const fetch = async () => ({ ok: true, text: async () => JSON.stringify(decision) });
  const ctx = { cwd: "/tmp/project", mode: "tui", sessionManager: { getSessionId: () => "s1", getSessionFile: () => "/tmp/s1.jsonl" } };
  createAxivow({ helperStatePath: "/unused", timeoutMs: 100, failMode: opts.failMode || "open", piVersion: "1.4.0", adapterVersion: "0.1.0" }, { fetch, readHelperState: () => ({ url: "http://127.0.0.1:1234", capability: "x".repeat(64) }) })(pi);
  return { handlers, ctx };
}

test("tool_call deny blocks", async () => {
  const { handlers, ctx } = harness({ action: "deny", reason: "policy" });
  const out = await handlers.get("tool_call")({ toolName: "bash", toolCallId: "c1", input: { command: "rm -rf /" } }, ctx);
  assert.deepEqual(out, { block: true, reason: "policy" });
});

test("tool_call redact mutates input", async () => {
  const { handlers, ctx } = harness({ action: "redact", updated_input: { command: "echo [已脱敏:api_key]" } });
  const event = { toolName: "bash", toolCallId: "c1", input: { command: "echo sk-test" } };
  await handlers.get("tool_call")(event, ctx);
  assert.deepEqual(event.input, { command: "echo [已脱敏:api_key]" });
});

test("tool_result redact returns content", async () => {
  const { handlers, ctx } = harness({ action: "redact", updated_content: [{ type: "text", text: "[已脱敏]" }] });
  const out = await handlers.get("tool_result")({ toolName: "bash", toolCallId: "c1", input: {}, content: [{ type: "text", text: "secret" }], isError: false }, ctx);
  assert.deepEqual(out, { content: [{ type: "text", text: "[已脱敏]" }] });
});

test("user_bash deny throws", async () => {
  const { handlers, ctx } = harness({ action: "deny", reason: "no" });
  await assert.rejects(() => handlers.get("user_bash")({ command: "!rm -rf /", cwd: "/tmp", excludeFromContext: false }, ctx), /no/);
});

test("open mode allows on helper failure", async () => {
  const handlers = new Map();
  const pi = { on: (n, f) => handlers.set(n, f) };
  const ctx = { cwd: "/tmp", mode: "tui", sessionManager: { getSessionId: () => "s1", getSessionFile: () => "/tmp/s1.jsonl" } };
  createAxivow({ helperStatePath: "/unused", timeoutMs: 20, failMode: "open", piVersion: "1.4.0", adapterVersion: "0.1.0" }, { fetch: async () => { throw new Error("down"); }, readHelperState: () => ({ url: "http://127.0.0.1:1", capability: "x".repeat(64) }) })(pi);
  const out = await handlers.get("tool_call")({ toolName: "bash", toolCallId: "c1", input: {} }, ctx);
  assert.equal(out, undefined);
});

test("closed mode blocks on helper failure", async () => {
  const handlers = new Map();
  const pi = { on: (n, f) => handlers.set(n, f) };
  const ctx = { cwd: "/tmp", mode: "tui", sessionManager: { getSessionId: () => "s1", getSessionFile: () => "/tmp/s1.jsonl" } };
  createAxivow({ helperStatePath: "/unused", timeoutMs: 20, failMode: "closed", piVersion: "1.4.0", adapterVersion: "0.1.0" }, { fetch: async () => { throw new Error("down"); }, readHelperState: () => ({ url: "http://127.0.0.1:1", capability: "x".repeat(64) }) })(pi);
  await assert.rejects(() => handlers.get("tool_call")({ toolName: "bash", toolCallId: "c1", input: {} }, ctx), /down/);
});
```

  **载荷上限：** 构造 body 后检查 UTF-8 字节数；超过 900 KiB 时把 `payload` 替换为 `{toolName, toolCallId, parentToolCallId, isError, content_omitted:"size"}` 并加 `truncated:true`。`tool_call`/`user_bash` 无法安全检查时按 fail mode 处理（open 放行、closed 抛出）；`tool_result` 只上报元数据、不改写。测试用一个 1 MiB 文本结果断言 body 被裁剪、`content_omitted` 存在；禁止把超大正文静默发送或静默当成已检查。

- [ ] **Step 3: 运行扩展测试。** `node --test agent/internal/adapter/pi/extension/axivow.test.js`，预期 6 个测试通过。
- [ ] **Step 4: 写模板渲染与安装器。**

```go
package pi

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed extension/axivow.js
var extensionTemplate string

type ExtensionConfig struct {
	HelperStatePath string
	TimeoutMS       int
	FailMode        string
	PiVersion       string
	AdapterVersion  string
}

const (
	placeholderHelper  = "__AXIVOW_HELPER_STATE__"
	placeholderTimeout = "__AXIVOW_TIMEOUT_MS__"
	placeholderFail    = "__AXIVOW_FAIL_MODE__"
	placeholderVersion = "__AXIVOW_PI_VERSION__"
	placeholderAdapter = "__AXIVOW_EXT_VERSION__"
)

func RenderExtension(cfg ExtensionConfig) ([]byte, error) {
	if cfg.HelperStatePath == "" {
		return nil, errors.New("Pi 扩展缺少 helper state 路径")
	}
	if cfg.TimeoutMS < 1000 || cfg.TimeoutMS > 10000 {
		return nil, fmt.Errorf("Pi 扩展超时必须在 1000..10000 ms，实际 %d", cfg.TimeoutMS)
	}
	if cfg.FailMode != "open" && cfg.FailMode != "closed" {
		return nil, fmt.Errorf("Pi 扩展 fail mode 必须是 open/closed，实际 %q", cfg.FailMode)
	}
	quotedPath, err := json.Marshal(cfg.HelperStatePath)
	if err != nil {
		return nil, err
	}
	body := strings.NewReplacer(
		placeholderHelper, strings.Trim(string(quotedPath), `"`),
		placeholderTimeout, strconv.Itoa(cfg.TimeoutMS),
		placeholderFail, cfg.FailMode,
		placeholderVersion, cfg.PiVersion,
		placeholderAdapter, cfg.AdapterVersion,
	).Replace(extensionTemplate)
	if strings.Contains(body, "__AXIVOW_") {
		return nil, errors.New("Pi 扩展模板仍有未替换占位符")
	}
	return []byte(body), nil
}

type InstallResult struct {
	ExtensionDir string
	SHA256       string
}

func PiHome(home string) string {
	// 当前用户的 PI_CODING_AGENT_DIR 是第三方产品路径观察，不读取凭证值。
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
			return dir
		}
	}
	return filepath.Join(home, ".pi", "agent")
}

func ExtensionsDir(home string) string {
	return filepath.Join(PiHome(home), "extensions", "axivow")
}

func InstallExtension(home string, cfg ExtensionConfig) (InstallResult, error) {
	if _, err := os.Stat(PiHome(home)); errors.Is(err, os.ErrNotExist) {
		return InstallResult{}, nil // Pi 未安装：不创建产品目录
	}
	body, err := RenderExtension(cfg)
	if err != nil {
		return InstallResult{}, err
	}
	dir := ExtensionsDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return InstallResult{}, err
	}
	if err := writeFileAtomic(filepath.Join(dir, "index.js"), body, 0o600); err != nil {
		return InstallResult{}, err
	}
	sum := sha256.Sum256(body)
	return InstallResult{ExtensionDir: dir, SHA256: hex.EncodeToString(sum[:])}, nil
}
```

- [ ] **Step 5: 写安装器 Go 测试。** 临时 home 下创建 `.pi/agent`，断言 `index.js` 含真实路径、无占位符；`RenderExtension` 对非法超时/fail mode 返回错误；未安装 Pi 时返回空结果且不创建目录。
- [ ] **Step 6: 运行测试。**

```bash
go test ./agent/internal/adapter/pi/... -run 'Extension' -v
node --test agent/internal/adapter/pi/extension/axivow.test.js
```

**验证：** JS 单测与 Go 渲染测试均通过；渲染产物可被 `node --check` 解析。

---

## Task 3: Bridge 解析、normalize 与决策输出

**Files:**
- Create: `agent/internal/adapter/pi/hook.go`
- Create: `agent/internal/adapter/pi/hook_test.go`

**Interfaces:**
- Consumes: Task 1 的夹具与 schema。
- Produces:
  - `type BridgeEvent struct`（含 `Extra`）
  - `type eventPayload struct`（含 `Extra`）
  - `type bridgeDecision struct`（`action`/`reason`/`updated_input`/`updated_content`）
  - `func parseBridgeEvent(data []byte) (BridgeEvent, error)`
  - `func normalize(e BridgeEvent) (adapter.RuntimeEvent, error)`
  - `func writeDecision(w io.Writer, e BridgeEvent, d runtime.Decision, updatedInput, updatedContent json.RawMessage) error`

- [ ] **Step 1: 写失败测试。** 覆盖：合法 `tool_call` 解析出 `tool_name/tool_call_id/tool_input`；未知顶层字段进入 `Extra` 不丢失；缺失 `schema` 报错；`tool_result` 的 `content` 进入 `tool_content` 且图片块保留；`user_bash` 的 `command/cwd/exclude_from_context` 进入字段；观察事件在策略 deny 下仍输出 `{"action":"allow"}`。

```go
func TestNormalizeToolCall(t *testing.T) {
	data := readFixture(t, "tool_call.json")
	e, err := parseBridgeEvent(data)
	if err != nil { t.Fatal(err) }
	got, err := normalize(e)
	if err != nil { t.Fatal(err) }
	if got.Product != adapter.ProductID("pi") || got.NativeEventName != "tool_call" {
		t.Fatalf("product/event = %q/%q", got.Product, got.NativeEventName)
	}
	if got.Fields["tool_name"] != "bash" || got.Fields["tool_call_id"] != "call_01" {
		t.Fatalf("fields = %#v", got.Fields)
	}
	if got.NativeSessionID != "0199e3a0-7f2a-7c31-9b5e-3f4d2a1b0c9d" {
		t.Fatalf("session = %q", got.NativeSessionID)
	}
}
```

- [ ] **Step 2: 实现信封解析。** 仿照 `agent/internal/adapter/codex/hook.go:55-120`：显式声明 `schema/adapter/adapter_version/pi_version/event/session_id/session_file/pid/cwd/mode/observed_at/payload`，用 `UnmarshalJSON` 把未声明顶层字段保留到 `Extra`；校验 `schema == "axivow.pi.bridge/v1"`、`adapter == "pi"`、`event` 非空，错误信息包含具体字段。同时在包内实现 `addStringField`、`addRawField`、`decodeJSONValue`、`newEventID`、`orFallback`、`categoriesOf`（语义与 `claudecode/hook.go` 一致）；不要引用其他 adapter 包的未导出符号。
- [ ] **Step 3: 实现 payload 解析与 normalize。** 逐事件写入字段，字段集必须与 Task 1 的 `KnownFieldNamesFor("pi")` 完全一致：

```text
prompt, input_source, command, cwd, exclude_from_context, reason,
tool_name, tool_call_id, parent_tool_call_id, tool_input, tool_args,
tool_content, is_error, duration_ms, result_length,
turn_index, tool_result_count, model, model_select_source, mode
```

  - `tool_call`：`tool_input` 用 `decodeJSONValue` 保留数字精度；normalize 不新增或删除键。
  - `tool_result`：`tool_content` 进入字段供 DLP 递归检查；`details`/`structuredContent` 不进入字段（数据最小化，coverage 标未检查）。
  - `tool_execution_end`：只记录 `result_length`，不记录 `result` 正文。
  - `turn_start`/`turn_end`：记录 `turn_index` 与 `turn_timestamp`（原始数值）。
  - `model_select`：只记录 provider/modelId/source，不记录完整 model 对象。
  - `session_file` 不进入 `Fields`；`pid` 不进入 `Fields`。
- [ ] **Step 4: 实现决策输出。** 按设计决策 4/5：

```go
func writeDecision(w io.Writer, e BridgeEvent, d runtime.Decision, updatedInput, updatedContent json.RawMessage) error {
	out := bridgeDecision{Action: "allow"}
	switch e.Event {
	case "tool_call":
		switch d.Action {
		case runtime.ActionDeny:
			out = bridgeDecision{Action: "deny", Reason: orFallback(d.Reason, "Axivow 策略拒绝")}
		case runtime.ActionRedact:
			if len(updatedInput) == 0 {
				out = bridgeDecision{Action: "deny", Reason: "脱敏失败，拒绝执行"}
			} else {
				out = bridgeDecision{Action: "redact", Reason: d.Reason, UpdatedInput: updatedInput}
			}
		}
	case "tool_result":
		switch d.Action {
		case runtime.ActionDeny:
			out = bridgeDecision{Action: "redact", Reason: orFallback(d.Reason, "工具结果已被策略拒绝"), UpdatedContent: blockedContent}
		case runtime.ActionRedact:
			if len(updatedContent) > 0 {
				out = bridgeDecision{Action: "redact", Reason: d.Reason, UpdatedContent: updatedContent}
			}
		}
	case "user_bash":
		if d.Action == runtime.ActionDeny {
			out = bridgeDecision{Action: "deny", Reason: orFallback(d.Reason, "Axivow 策略拒绝")}
		}
	}
	return json.NewEncoder(w).Encode(out)
}

var blockedContent = json.RawMessage(`[{"type":"text","text":"[Axivow] 工具结果已被策略拒绝"}]`)
```

- [ ] **Step 5: 写 golden 测试。** 对每个夹具执行 `writeDecision`，与 README 中的期望字节比较；特别断言 observe 事件策略 deny 时输出 `allow`，`tool_result` deny 输出 `redact`。
- [ ] **Step 6: 运行测试。** `go test ./agent/internal/adapter/pi/... -run 'Normalize|Decision' -v`。

**验证：** 12 个夹具全部有解析与决策断言；未知字段保留；无占位符。

---

## Task 4: HandleHook、spool 与决策标签

**Files:**
- Create: `agent/internal/adapter/pi/event.go`
- Modify: `agent/internal/adapter/pi/hook.go`
- Modify: `agent/internal/runtime/decision.go:35-47`
- Test: `agent/internal/adapter/pi/hook_test.go`、`agent/internal/runtime/decision_test.go`

**Interfaces:**
- Produces:
  - `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, instanceID string) error`
  - `func recordBridgeEvents(spoolPath string, e BridgeEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, d runtime.Decision, instanceID string)`
  - `func sessionIdentity(e BridgeEvent) (id, source string)`
  - `func (e BridgeEvent) toolCallID() string`
  - `func effectiveDecision(event string, d runtime.Decision, updatedInput, updatedContent json.RawMessage) runtime.Decision`
  - `runtime.DecisionLabelsFor("pi", d)` 返回 `denied/emitted_deny`、`redacted/emitted_redact`；未执行仍为 `not_applied`

- [ ] **Step 1: 写失败测试。** 用 `runtime.Policy` 构造 deny/redact 规则，断言：
  - `HandleHook` 对 `tool_call` deny 写出 `{"action":"deny",...}`；
  - redact 写出 `updated_input`，且 spool 中出现 `execution_status:"emitted_redact"`；
  - spool 事件含 `agent_product:"pi"`、`native_event_name`、`native_tool_id`、`product_version`、`native_schema_version:"axivow.pi.bridge/v1"`；
  - `session_id` 缺失时用 `session_file` 派生 `transcript-<hash>`，不读取文件；
  - `pid` 写入 `RecordSessionPID`（可用临时 spool 验证记录文件）。
- [ ] **Step 2: 实现 HandleHook。**

```go
func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, instanceID string) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxBridgeInput+1))
	if err != nil { return err }
	if len(data) > maxBridgeInput { return errors.New("Pi bridge 输入超过 1 MiB 上限") }
	e, err := parseBridgeEvent(data)
	if err != nil { return err }
	normalized, err := normalize(e)
	if err != nil { return err }
	dlp := runtime.ScrubFieldsWithFor(p.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(p, normalized, dlp.Matches)
	updatedInput, updatedContent := redactedPayload(e, normalized.Fields, decision)
	effective := effectiveDecision(e.Event, decision, updatedInput, updatedContent)
	if spoolPath != "" {
		// 只把原生 payload 写入 Raw；信封里的 session_file/pid 不落库。
		recordBridgeEvents(spoolPath, e, e.Payload, p, dlp, effective, instanceID)
	}
	return writeDecision(stdout, e, decision, updatedInput, updatedContent)
}

// effectiveDecision keeps the spool label aligned with what the extension will
// actually do: tool_result deny is executed as redact; failed redaction is
// recorded as deny (tool_call) or would_redact/not_applied (tool_result).
func effectiveDecision(event string, d runtime.Decision, updatedInput, updatedContent json.RawMessage) runtime.Decision {
	switch event {
	case "tool_call":
		if d.Action == runtime.ActionRedact && len(updatedInput) == 0 {
			d.Action, d.WouldAction, d.Reason = runtime.ActionDeny, "", "脱敏失败，拒绝执行"
		}
	case "tool_result":
		if d.Action == runtime.ActionDeny {
			d.Action, d.WouldAction = runtime.ActionRedact, ""
		}
		if d.Action == runtime.ActionRedact && len(updatedContent) == 0 {
			d.Action, d.WouldAction = runtime.ActionAllow, runtime.ActionRedact
		}
	}
	return d
}
```

- [ ] **Step 3: 实现 redactedPayload。** `tool_call` 读取 `Fields["tool_input"]`，先用 `runtime.ReplaceRedactionPlaceholders(v, d.Replacement)`，再 `json.Marshal`；`tool_result` 读取 `Fields["tool_content"]` 同法。序列化失败返回 nil，由 `writeDecision` 转成显式 deny（`tool_call`）或放行（`tool_result`）。**spool 必须使用“实际发生”的有效决策**：若 redact 未能生成 `updatedInput`，tool_call 的有效决策改为 deny（`emitted_deny`）；若 redact 未能生成 `updatedContent`，tool_result 的有效决策改为 `WouldAction: redact`（`would_redact`/`not_applied`）；`tool_result` 上的策略 deny 实际执行方式是隐藏结果，标签必须是 `emitted_redact` 而不是 `emitted_deny`。不得把未执行的改写记成已改写。
- [ ] **Step 4: 实现 spool。** 仿照 `agent/internal/adapter/claudecode/hook.go:114-181`：

```go
func recordBridgeEvents(spoolPath string, e BridgeEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, d runtime.Decision, instanceID string) {
	sessionID, source := sessionIdentity(e)
	if e.PID > 0 { _ = runtime.RecordSessionPID(spoolPath, sessionID, e.PID) }
	fields := map[string]any{}
	for k, v := range dlp.Fields { fields[k] = v }
	if metadata := dlp.Metadata(d.Action == runtime.ActionRedact); metadata != nil {
		fields["_axivow_dlp"] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(p.DetectorSet(), raw)
	if !ok {
		scrubbedRaw = nil
		coverage = append(coverage, runtime.FieldCoverage{Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃"})
	}
	obs := runtime.EventRecord{
		EventID: newEventID(), NativeEventName: e.Event, AgentProduct: productID,
		ProductVersion: e.PiVersion, AdapterVersion: adapterVersion,
		Surface: runtime.DetectSurfaceFor(productID),
		NativeSessionID: sessionID, SessionSource: source,
		NativeToolID: e.toolCallID(), NativeSchemaVersion: bridgeSchema,
		OSUserID: runtime.OSUserID(), AgentInstanceID: instanceID,
		Fields: fields, Raw: scrubbedRaw, Coverage: coverage, ObservedAt: time.Now().UTC(),
	}
	_ = runtime.AppendEventRecord(spoolPath, obs)
	if d.RuleID == "" { return }
	action, execStatus := runtime.DecisionLabelsFor(productID, d)
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID: newEventID(), NativeEventName: "AxivowPolicyDecision",
		AgentProduct: productID, ProductVersion: e.PiVersion, AdapterVersion: adapterVersion,
		Surface: runtime.DetectSurfaceFor(productID), NativeSessionID: sessionID,
		SessionSource: source, NativeToolID: e.toolCallID(), NativeSchemaVersion: bridgeSchema,
		OSUserID: runtime.OSUserID(), AgentInstanceID: instanceID,
		Fields: map[string]any{
			"action": action, "rule_id": d.RuleID, "policy_version": p.Version,
			"control_point": e.Event, "reason": d.Reason, "execution_status": execStatus,
			"target_event_id": obs.EventID, "detected": categoriesOf(dlp),
		},
		ObservedAt: time.Now().UTC(),
	})
}
```

- [ ] **Step 5: 修改决策标签。** 在 `emissionStatus` 增加 `case "pi":`，deny 返回 `emitted_deny`，redact 返回 `emitted_redact`；注释说明 Pi 不回执，不得用 `enforced`。
- [ ] **Step 6: 运行测试。** `go test ./agent/internal/adapter/pi/... ./agent/internal/runtime/... -run 'Hook|Decision' -v`。

**验证：** spool 字段、执行状态、会话/工具 ID、PID 记录均有断言；observe 事件不产生 deny 记录。

---

## Task 5: Pi Adapter、安装/卸载与能力上报

**Files:**
- Create: `agent/internal/adapter/pi/adapter.go`
- Create: `agent/internal/adapter/pi/install.go`
- Create: `agent/internal/adapter/pi/adapter_test.go`
- Create: `agent/internal/adapter/pi/install_test.go`
- Modify: `agent/internal/adapter/pi/extension_embed.go`（卸载与 manifest）

**Interfaces:**
- Produces:
  - `pi.New() *pi.Adapter`
  - `pi.ProductID() string`、`pi.AdapterVersion() string`
  - `pi.PiHome(home) string`、`pi.ConfigPath(home) string`、`pi.ExtensionsDir(home) string`
  - `pi.PiInstanceID(home) string`
  - `pi.DetectVersion(home) (string, string)`
  - `pi.Supported(version) bool`
  - `pi.Capabilities(home) []adapter.Capability`
  - `pi.WriteInstallState(path string, st InstallState) error`、`pi.RemoveInstallState(path) error`
  - `pi.UninstallExtension(home) error`

- [ ] **Step 1: 写版本探测。** `PiHome`/`ExtensionsDir` 已在 `extension_embed.go` 实现；`adapter.go` 补齐 `ConfigPath` 与 `PiInstanceID`：

```go
func ConfigPath(home string) string {
	return filepath.Join(PiHome(home), "settings.json")
}

func PiInstanceID(home string) string {
	sum := sha256.Sum256([]byte("pi\x00" + filepath.Clean(home)))
	return "pi-" + hex.EncodeToString(sum[:8])
}
```

  版本探测依次尝试 `PiHome(home)/bin/pi`、`~/.local/bin/pi`、`~/bin/pi`、`exec.LookPath("pi")`；LaunchDaemon 的 PATH 通常不含用户 bin，不能只用 `LookPath`。`PiHome(home)` 在当前用户 home 下可观察 `PI_CODING_AGENT_DIR`（第三方产品环境观察，不读取凭证值），其他 home 固定为 `<home>/.pi/agent`。解析 `\d+\.\d+\.\d+` 首个匹配，3 秒超时；全部失败返回 `("", "未找到 pi 可执行文件")`。`Supported` 用本地三段比较，`>=1.4.0` 为 true。测试用 `t.Setenv("PATH", ...)` + 临时可执行脚本（Unix）或可注入的 `lookPath`/`runVersion`（跨平台）。
- [ ] **Step 2: 写能力表。**

```go
func Capabilities(home string) []adapter.Capability {
	version, reason := DetectVersion(home)
	state := adapter.CapabilityUnknown
	if version != "" {
		if Supported(version) {
			state = adapter.CapabilitySupported
		} else {
			state = adapter.CapabilityUnsupported
			reason = "Pi 版本 " + version + " 低于 1.4.0；0.x 事件名不稳定"
		}
	}
	return []adapter.Capability{
		{Name: "pi.version", State: state, Reason: reason, ProductVersion: version, Surface: "cli"},
		{Name: "hook:install", State: state, Reason: "安装 ~/.pi/agent/extensions/axivow/index.js", NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:runtime", State: state, Reason: "扩展加载后由本地 helper 决策；首个事件到达前不声称已生效", NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:control:tool_call", State: state, Actions: []string{"observe", "deny", "redact"}, NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:control:tool_result", State: state, Actions: []string{"observe", "redact"}, NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:control:user_bash", State: state, Actions: []string{"observe", "deny"}, NativeSince: "1.4.0", Surface: "cli"},
		{Name: "discovery:assets", State: adapter.CapabilityUnsupported, Reason: "P0 只接入 hook；资产发现另行计划", Surface: "cli"},
	}
}
```

- [ ] **Step 3: 写安装状态与 manifest。** `install.go` 定义：

```go
type InstallState struct {
	Product         string    `json:"product"`
	AdapterVersion  string    `json:"adapter_version"`
	PiVersion       string    `json:"pi_version,omitempty"`
	State           string    `json:"state"` // installed|unsupported|failed
	Reason          string    `json:"reason,omitempty"`
	ExtensionDir    string    `json:"extension_dir,omitempty"`
	ExtensionSHA256 string    `json:"extension_sha256,omitempty"`
	HelperStatePath string    `json:"helper_state_path,omitempty"`
	TimeoutMS       int       `json:"timeout_ms,omitempty"`
	FailMode        string    `json:"fail_mode,omitempty"`
	InstalledAt     time.Time `json:"installed_at"`
}
```

  0600 原子写；`WriteInstallState`/`RemoveInstallState` 在 path 为空时 no-op（与 Codex 一致）；卸载只删除该状态文件。扩展目录内写 `axivow-extension.json`（同上字段），卸载时只删除 manifest 列出的 `index.js` 与 manifest 自身，目录非空则保留。
- [ ] **Step 4: 写安装/卸载测试。** 临时 home 创建 `.pi/agent`；安装后 `index.js` 内容包含真实 helper state 路径、`timeoutMs` 与 fail mode；重复安装幂等；卸载后目录为空或不存在，用户自建文件保留；Pi 未安装时 no-op；已安装但版本低于 1.4.0 时返回错误、状态文件为 `unsupported`。
- [ ] **Step 5: 运行测试。** `go test ./agent/internal/adapter/pi/... -run 'Version|Capabilities|Install|Uninstall' -v`。

**验证：** 版本门槛、能力状态、幂等安装、最小卸载均有测试。

---

## Task 6: 运行时注册、配置与装配

**Files:**
- Modify: `agent/internal/runtime/catalog.go:49-63`
- Modify: `agent/internal/runtime/dlp.go:74-83`
- Modify: `agent/internal/runtime/surface.go:18-27`
- Modify: `agent/internal/runtime/policy_yaml.go`（scope 判定文案、redact 字段校验）
- Modify: `agent/internal/config/config.go`（`Config`/`IntegrationsConfig`/`applyDefaults`/`Validate`）
- Modify: `configs/agent.yaml`
- Modify: `agent/internal/integration/integration.go`（`InstallOptions`/`DefaultAdapters`）
- Create: `agent/internal/integration/pi.go`
- Modify: `agent/cmd/axivow-agent/main.go`（`shouldInstall`/安装装配）
- Test: `agent/internal/runtime/*_test.go`、`agent/internal/config/config_test.go`、`agent/internal/integration/integration_test.go`、`agent/internal/app/*_test.go`

**Interfaces:**
- Consumes: Task 5 的 Pi 包。
- Produces:
  - `runtime` 的 `piEvents`/`piSynchronousEvents`/可改写注册
  - `config.IntegrationsConfig.Pi PiIntegrationConfig`（保留现有 Codex 块）
  - `integration.Pi` 实现 `Adapter` + `HookHandler`
  - `InstallOptions.HelperStatePath/HookFailMode`（复用现有 `HookTimeoutSeconds`）

- [ ] **Step 1: 修正 scope 级同步判定并注册事件目录。**

  **先修共享语义，再注册 Pi。** 当前 `synchronousEventForAllProducts`/`redactableEventForAllProducts` 要求“每个已注册产品都必须支持该事件”。Pi 使用 `tool_call` 而不是 PascalCase 的 `PreToolUse`，直接注册 Pi 会让所有未写 `scope.products` 的既有 `PreToolUse` deny 策略在 `policy_yaml.go:132` 校验失败。正确语义是：**只检查声明了该事件的产品；未声明该事件的产品不参与判定，且至少要有一个产品声明该事件。** 对两个 `*ForAllProducts` 函数同时修改：

```go
func synchronousEventForAllProducts(name string) bool {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	seen := false
	for _, catalog := range catalogs {
		if !catalog.events[name] {
			continue // 该产品不产生此事件，不参与判定
		}
		seen = true
		if !catalog.synchronous[name] {
			return false // 声明了该事件但不是同步控制点
		}
	}
	return seen
}
```

  `redactableEventForAllProducts` 用同样的“跳过未声明产品、至少一个声明、声明者全部可改写”逻辑。新增测试：
  - 注册 Pi 后，`synchronousEventForScope("PreToolUse", nil)` 仍为 true（Claude/Codex 都声明且同步）；
  - `synchronousEventForScope("tool_call", nil)` 为 true（只有 Pi 声明）；
  - `synchronousEventForScope("PermissionRequest", nil)` 仍为 false（Claude 声明但不同步）；
  - `synchronousEventForScope("tool_result", nil)`、`synchronousEventForScope("input", nil)` 为 false（只改写/只观察）；
  - `redactableEventForScope("PreToolUse", nil)`、`redactableEventForScope("tool_call", nil)` 与 `redactableEventForScope("tool_result", nil)` 均为 true。

  同步更新 `policy_yaml.go:132-136` 的错误文案为“在所有声明该事件的产品上可同步阻断”。

  **redact 字段校验也必须按事件放宽。** 当前 block 模式只允许 `tool_input`/`tool_input.*` 字段；Pi 的 `tool_result` 输出脱敏字段是 `tool_content`，不放宽会导致 Pi 输出脱敏策略无法通过校验。改为：

```go
func redactFieldAllowed(event, field string) bool {
	switch event {
	case "tool_result":
		return field == "" || field == "tool_content" || strings.HasPrefix(field, "tool_content.")
	case "user_bash":
		return false
	default:
		// Claude/Codex 的 PreToolUse 与 Pi 的 tool_call 都改写入参。
		return field == "" || field == "tool_input" || strings.HasPrefix(field, "tool_input.")
	}
}
```

  新增测试：`tool_result` + `tool_content` 在 block 模式下通过；`tool_result` + `tool_input` 仍被拒绝；`user_bash` 不能 redact。同步更新 `policy_yaml.go:144-150` 的错误文案。

  然后注册 Pi 事件目录：

```go
var piEvents = []string{
	"session_start", "session_shutdown", "input",
	"turn_start", "turn_end", "model_select", "project_trust",
	"tool_call", "tool_result", "tool_execution_start", "tool_execution_end",
	"user_bash",
}

var piSynchronousEvents = []string{"tool_call", "user_bash"}

func init() {
	RegisterProductEvents("claude-code", claudeCodeEvents, claudeCodeSynchronousEvents)
	RegisterProductEvents("codex", codexEvents, codexSynchronousEvents)
	RegisterProductEvents("pi", piEvents, piSynchronousEvents)
	RegisterProductRedactable("claude-code", "PreToolUse")
	RegisterProductRedactable("codex", "PreToolUse")
	RegisterProductRedactable("pi", "tool_call", "tool_result")
}
```

- [ ] **Step 2: 注册字段白名单与运行表面。**

```go
case "pi":
	return append([]string(nil), piKnownFieldNames...)
```

```go
var piKnownFieldNames = []string{
	"prompt", "input_source", "command", "cwd", "exclude_from_context", "reason",
	"tool_name", "tool_call_id", "parent_tool_call_id", "tool_input", "tool_args",
	"tool_content", "is_error", "duration_ms", "result_length",
	"turn_index", "turn_timestamp", "tool_result_count", "model", "model_select_source", "mode",
}
```

```go
case "pi":
	// Pi 的 TUI/print/json/rpc 都加载扩展；SDK 嵌入需显式传扩展，未验证，
	// 因此只承认 CLI 表面信号，无法区分时返回 unknown。
	if os.Getenv("TERM_PROGRAM") == "vscode" {
		return "unknown"
	}
	return "cli"
```

- [ ] **Step 3: 加配置 schema 与校验。**

```go
type Config struct {
	Backend      BackendConfig      `yaml:"backend"`
	State        StateConfig        `yaml:"state"`
	Discovery    DiscoveryConfig    `yaml:"discovery"`
	Runtime      RuntimeConfig      `yaml:"runtime"`
	Probe        ProbeConfig        `yaml:"probe"`
	Integrations IntegrationsConfig `yaml:"integrations"`
}

type IntegrationsConfig struct {
	Codex CodexIntegrationConfig `yaml:"codex"`
	Pi    PiIntegrationConfig    `yaml:"pi"`
}

// PiIntegrationConfig controls the Pi extension installation. Enabled is a
// pointer so a missing key means enabled instead of Go's zero value (false).
type PiIntegrationConfig struct {
	Enabled *bool `yaml:"enabled"`
	// HookTimeoutSeconds bounds the extension→helper IPC. Range 1..10 seconds.
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
	// HookFailMode selects open/closed behavior when the helper is unreachable.
	HookFailMode string `yaml:"hook_fail_mode"`
}

func (c PiIntegrationConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}
```

  `applyDefaults`：`HookTimeoutSeconds=2`、`HookFailMode="open"`。`Validate`：超时 `1..10`；fail mode 只允许 `open`/`closed`。`configs/agent.yaml` 在现有 `integrations.codex` 块后增加：

```yaml
integrations:
  # 现有 codex 配置保持不变，仅追加 pi 块
  pi:
    enabled: true
    # 扩展→helper IPC 超时（秒，1–10）。
    hook_timeout_seconds: 2
    # helper 不可达时：open 放行、closed 阻断控制点。
    hook_fail_mode: open
```

- [ ] **Step 4: 扩展安装选项并装配。**

```go
type InstallOptions struct {
	Home             string
	ExePath          string
	AxivowConfigPath string
	SettingsPath     string
	ProductStatePath string
	// HookTimeoutSeconds bounds product hook handlers. Pi uses it as the
	// extension→helper IPC timeout (converted to milliseconds).
	HookTimeoutSeconds int
	// HookTimeoutShortSeconds remains Codex-specific.
	HookTimeoutShortSeconds int
	// HelperStatePath locates the per-user helper state file. Pi bakes it into
	// the installed extension; other adapters ignore it.
	HelperStatePath string
	// HookFailMode is Pi's configured open/closed behavior. Other adapters
	// ignore it.
	HookFailMode string
}
```

  `main.go` 修改点（现有 Codex 装配模式）：
  1. 在安装循环前计算 `statePath := helper.StatePath(cfg.EventSpoolPath())`，两处 `InstallOptions` 都填 `HelperStatePath: statePath` 与 `HookFailMode: piHookFailMode(cfg)`。
  2. 扩展 `shouldInstall`：

```go
func shouldInstall(install bool, cfg *config.Config, agentAdapter integration.Adapter) bool {
	if !install {
		return true
	}
	switch agentAdapter.Descriptor().ID {
	case "codex":
		return cfg == nil || cfg.Integrations.Codex.IsEnabled()
	case "pi":
		return cfg == nil || cfg.Integrations.Pi.IsEnabled()
	default:
		return true
	}
}
```

  3. 把超时改为按产品取值，避免把 Codex 的超时写给 Pi：

```go
func hookTimeoutSecondsForProduct(cfg *config.Config, product adapter.ProductID) int {
	if cfg == nil {
		return 0
	}
	switch product {
	case "codex":
		return cfg.Integrations.Codex.HookTimeoutSeconds
	case "pi":
		return cfg.Integrations.Pi.HookTimeoutSeconds
	default:
		return 0
	}
}

func piHookFailMode(cfg *config.Config) string {
	if cfg == nil || cfg.Integrations.Pi.HookFailMode == "" {
		return "open"
	}
	return cfg.Integrations.Pi.HookFailMode
}
```

  4. 跳过安装的提示改为按产品输出 `integrations.<product>.enabled=false`，不再硬编码 codex。

- [ ] **Step 5: 写 `integration/pi.go`。**

```go
type Pi struct{}

func NewPi() *Pi { return &Pi{} }

func (*Pi) Descriptor() adapter.Descriptor        { return pi.New().Descriptor() }
func (*Pi) InstanceID(home string) string         { return pi.PiInstanceID(home) }
func (*Pi) Capabilities(home string) []adapter.Capability { return pi.Capabilities(home) }

func (*Pi) Discover(context.Context, string, []string) inventory.Snapshot {
	// P0 只接 hook。Complete=false 让 app 标记该产品本次发现不完整，避免
	// 空快照触发墓碑；能力表明确标 discovery:assets unsupported。
	return inventory.Snapshot{Complete: false}
}

func (*Pi) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     "", // 不修改 Pi settings.json
		ProductStatePath: filepath.Join(axivowStateDir, "pi-integration.json"),
	}
}

func (*Pi) Install(opts InstallOptions) error {
	if _, err := os.Stat(pi.PiHome(opts.Home)); errors.Is(err, os.ErrNotExist) {
		return nil // 未安装 Pi：不创建产品目录，也不让服务启动日志报错
	}
	version, reason := pi.DetectVersion(opts.Home)
	timeoutSeconds, failMode := opts.HookTimeoutSeconds, opts.HookFailMode
	if timeoutSeconds == 0 { timeoutSeconds = 2 }
	if failMode == "" { failMode = "open" }
	state := pi.InstallState{Product: pi.ProductID(), AdapterVersion: pi.AdapterVersion(), PiVersion: version, InstalledAt: time.Now().UTC()}
	if version == "" || !pi.Supported(version) {
		if reason == "" {
			reason = "Pi 版本 " + version + " 低于 1.4.0"
		}
		state.State, state.Reason = "unsupported", reason
		_ = pi.WriteInstallState(opts.ProductStatePath, state)
		// 不创建 ~/.pi 目录，也不让 CLI 打印“已安装”。
		return fmt.Errorf("Pi 集成未安装：%s", reason)
	}
	if opts.HelperStatePath == "" {
		return errors.New("Pi 安装缺少 helper state 路径")
	}
	result, err := pi.InstallExtension(opts.Home, pi.ExtensionConfig{
		HelperStatePath: opts.HelperStatePath,
		TimeoutMS:       timeoutSeconds * 1000,
		FailMode:        failMode,
		PiVersion:       version,
		AdapterVersion:  pi.AdapterVersion(),
	})
	if err != nil {
		state.State, state.Reason = "failed", err.Error()
		_ = pi.WriteInstallState(opts.ProductStatePath, state)
		return err
	}
	state.State, state.ExtensionDir, state.ExtensionSHA256 = "installed", result.ExtensionDir, result.SHA256
	state.HelperStatePath, state.TimeoutMS, state.FailMode = opts.HelperStatePath, timeoutSeconds*1000, failMode
	return pi.WriteInstallState(opts.ProductStatePath, state)
}

func (*Pi) Uninstall(opts UninstallOptions) error {
	err := pi.UninstallExtension(opts.Home)
	_ = pi.RemoveInstallState(opts.ProductStatePath)
	return err
}

func (*Pi) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error {
	return pi.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
```

  在 `DefaultAdapters` 注册：`_ = r.Register(NewPi())`，并把默认注册表注释改为 Claude Code/Codex/Pi。`Install` 对“未安装 Pi”no-op；对“已安装但版本不足”返回错误并在状态文件记录 `unsupported`，避免 CLI 打印“已安装”。
- [ ] **Step 6: 写测试。** 断言：
  - 现有 `TestDefaultAdaptersIncludesClaudeAndCodex` 更新为包含 `pi`；`integration_test.go` 与 `app_internal_test.go` 的默认 adapter 数量/列表同步；
  - `integration_test.go` 默认注册表含 `pi`，且 Pi 实现 `HookHandler`；
  - `KnownFieldNamesFor("pi")` 与 normalize 产出一致；
  - `DetectSurfaceFor("pi")` 在普通终端返回 `cli`、VS Code 终端返回 `unknown`；
  - 配置缺省值、非法超时/失败模式报错；
  - `pi` 事件不在其他产品目录中生效。
- [ ] **Step 7: 运行测试与构建。**

```bash
go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent
```

**验证：** 三产品注册互不影响；Pi 配置严格校验；构建通过。

---

## Task 7: Kill Switch 按产品匹配进程

**Files:**
- Modify: `agent/internal/app/commands.go:184-268`
- Test: `agent/internal/app/commands_test.go`

**Interfaces:**
- Consumes: `platform.Process`（`PID`/`Name`/`Executable`）、`runtime.LoadSessionPID`。
- Produces: `isPiProcess(p platform.Process) bool`；端点级/会话级终止覆盖 Pi。

- [ ] **Step 1: 写失败测试。** 表驱动断言：
  - `Executable="/Users/x/.pi/agent/bin/pi"` → true；
  - `Name="pi"`、无 Executable → true；
  - `Executable="/usr/bin/node"` → false；
  - `Executable="/Users/x/.npm/lib/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js"` → false（进程可执行文件是 node，路径证据不足时不误杀）；
  - `Executable="C:\\Users\\x\\AppData\\Local\\pi\\pi.exe"` → true。
- [ ] **Step 2: 实现匹配。**

```go
// isPiProcess matches only Pi's own launcher. npm/standalone installs may run
// under node; without a command line we cannot prove the script path, so those
// are not matched and must be killed by the session PID path when known.
func isPiProcess(p platform.Process) bool {
	base := ""
	if p.Executable != "" {
		base = filepath.Base(p.Executable)
	}
	if base == "" || base == "." {
		base = p.Name
	}
	base = strings.ToLower(base)
	if base == "pi" || base == "pi.exe" {
		return true
	}
	return strings.Contains(strings.ToLower(p.Executable), string(filepath.Separator)+".pi"+string(filepath.Separator)+"agent"+string(filepath.Separator))
}
```

- [ ] **Step 3: 接入端点级与会话级终止。** 保持现有 Claude 路径不变，新增 `killManagedPiProcesses` 与 `killSessionPiProcess`，在同一个 Kill Switch 命令处理里与 Claude 路径并列执行；Pi 会话终止仍按 10 分钟新鲜度 + `isPiProcess` 匹配。`SessionPID` 结构当前只有 `session_id/pid/observed_at`，**不包含产品字段**，不要假设记录里有 `product`。Node 启动的 Pi 无法从可执行文件证明产品身份，记录为能力缺口，不误杀。
- [ ] **Step 4: 运行测试。**

```bash
go test ./agent/internal/app/... -run 'Kill|Process' -v
```

**验证：** Claude 既有测试不变；Pi 只匹配自身 launcher；node 启动的 Pi 不误杀并记录为能力缺口。

---

## Task 8: Backend Span Profile（可选，需契约评审）

**Files:**
- Modify: `backend/internal/runtime/spans.go:43-62`
- Modify: `backend/internal/runtime/runtime.go`
- Modify: `backend/internal/transport/http/runtime.go:68`
- Modify: `backend/internal/transport/agentgrpc/events.go`
- Test: `backend/internal/runtime/spans_test.go`

**Interfaces:**
- Consumes: `runtime_events.agent_product`（已存在，无迁移）。
- Produces: `BuildSpansForProduct(product string, events []Event) []Span`；Pi profile 映射 `tool_call/tool_execution_start/end` → tool span，`turn_start/end` → turn span。

- [ ] **Step 1: 与 Backend 负责人确认契约。** 这是 Backend 内部契约变更，先在 `docs/architecture/pi-adapter-hooks.md` 增加 Span 映射表，再改代码；未获确认前不合并。
- [ ] **Step 2: 写失败测试。** Pi 事件序列产生 tool span；Claude/Codex 现有 profile 快照不变；未知产品返回散点而非错误。
- [ ] **Step 3: 实现按产品注册 profile。** 保持现有 Claude 常量不变，新增 `registerSpanProfile("pi", ...)`；`BuildSpans` 保留为 Claude 默认包装。
- [ ] **Step 4: 运行测试。** `go test ./backend/internal/runtime/... ./backend/internal/transport/...`。

**验证：** 不改变现有产品 Trace；Pi 有独立 profile；无数据库迁移。

---

## Task 9: 端到端验证与验收

**Files:**
- Create: `test/integration/pi_hook_test.go`
- Create: `test/integration/pi_extension_harness.mjs`（可选，Node 假 Pi）
- Modify: `agent/internal/integration/integration_test.go`（如未在 Task 6 完成）

**Interfaces:**
- Consumes: Task 1 夹具、Task 2 扩展、Task 4 HandleHook、Task 6 helper 路由。
- Produces: 可重复的端到端断言与实机验收记录。

- [ ] **Step 1: 写 Go 端到端测试。** 启动 `helper.Start`，注册 `integration.Pi`，用 `httptest`/真实 loopback POST 12 个夹具；断言 HTTP body 与 golden 一致、spool 行数与字段正确、未授权请求 401、未注册产品 501。
- [ ] **Step 2: 写 Node 假 Pi harness。** 一个最小 `pi` API stub，加载 `axivow.js` 并依次触发 `session_start`、`tool_call`、`tool_result`、`user_bash`；断言 deny/redact 路径。用于不依赖模型的 CI。
- [ ] **Step 3: 实机验证（macOS 测试机 10.211.55.9）。** 安装 Pi 1.4.0 与 Axivow Agent；确认：
  - `pi --version` 被能力探测识别；
  - `~/.pi/agent/extensions/axivow/index.js` 被加载（`session_start` 事件到达 spool）；
  - `tool_call` deny 时 Pi 显示阻断且工具未执行；
  - `tool_call` redact 时命令参数被替换；
  - `tool_result` redact 时模型看到替换后的内容；
  - helper 停止时 `open` 放行、`closed` 阻断，spool 记 `not_applied`；
  - `pi --no-extensions` 启动时无事件，能力/覆盖度不声称已生效。
- [ ] **Step 4: 升级/卸载验证。** `pi update` 后扩展仍在；卸载 Axivow 后 `~/.pi/agent/extensions/axivow/` 无自有残留，`settings.json` 未被修改，用户扩展不受影响。
- [ ] **Step 5: 性能检查。** 记录扩展加载时间与 `tool_call` 决策 P95；目标：单次 IPC < 2s，扩展加载不改变 Pi 启动数量级。超过预算时在文档记录并限制观察事件。
- [ ] **Step 6: 运行完整验证。**

```bash
go test ./...
go vet ./...
go build ./agent/cmd/axivow-agent
node --test agent/internal/adapter/pi/extension/axivow.test.js
```

**验证：** 夹具链路、Node harness、实机 smoke 三层次均通过；失败场景有明确状态。

---

## Task 10: 文档与状态更新

**Files:**
- Modify: `agent/CLAUDE.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6
- Modify: `docs/architecture/phase-1-implementation-status.md`（若存在对应段落）
- Modify: `docs/architecture/pi-adapter-hooks.md`（把“待确认”更新为实测结论）
- Modify: `configs/agent.yaml`（若 Task 6 未完成）

- [ ] **Step 1: 更新 `agent/CLAUDE.md`。** 写明 Pi adapter 状态、扩展安装路径、三个控制点、配置项与已知缺口；不要把 P0 写成完整资产发现。
- [ ] **Step 2: 更新总设计 §6。** 增加 Pi 段：产品 ID、桥接形态、能力边界、与 Claude/Codex 的差异。
- [ ] **Step 3: 更新契约文档。** 把实机验证结果（版本输出、扩展加载、`input` 语义、`structuredContent` 行为、升级保留）从“待确认”改为“已核实”，并记录未解决项。
- [ ] **Step 4: 校对。** 运行 `grep -rn "TODO\|TBD\|待补充" docs/architecture/pi-adapter-hooks.md docs/superpowers/plans/2026-10-31-pi-agent-hook-adapter-implementation-plan.md`，预期无计划性占位符（“待实机确认”项除外）。

**验证：** 文档与实现一致；能力表没有夸大。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| Pi 无 per-extension 审批，全局扩展自动加载 | 安装即获得与用户相同权限 | 安装流程显式告知；扩展源码可审阅；状态文件记录 hash；卸载最小化 |
| `tool_call` 改参后 Pi 不复校验 | 脱敏可能破坏命令语义 | 只替换字符串值、保持结构；策略需显式 `products:["pi"]`；redact 失败显式 deny |
| 未知工具/非法参数跳过 `tool_call` | 该调用无 Pre 决策 | 工具不会执行；用 `tool_execution_end` 做审计兜底并标覆盖缺口 |
| 其他扩展先于/后于 Axivow 修改输入 | 看到或产生的输入不是原始值 | 记录扩展顺序不可知；只承诺自身决策；不与未知扩展竞争 |
| 并行工具调用 | 多个 `tool_call` 并发 | 扩展无跨调用状态；helper 每请求独立；spool 追加有锁 |
| helper 不可达 | 事件丢失或策略未执行 | `open` 放行并记 `not_applied`；`closed` 阻断控制点；扩展侧超时。P0 不做 CLI 本地回退，P1 可复用 `axivow-agent hook --agent pi` 的 stdin/stdout 路径 |
| `session_shutdown` 异步上报 | 进程退出时观察事件可能丢失 | 观察事件保持 fire-and-forget；接受该缺口并在覆盖度标注，不用它判断会话完整性 |
| `--no-extensions` / 用户删除扩展 | 完全无事件 | 能力表标 `unknown`；覆盖度按事件到达判断，不静态宣称 |
| Pi 升级改变扩展路径/事件名 | 采集中断 | 锁定 ≥1.4.0；启动时重新探测版本；契约测试覆盖 |
| 旧 `@mariozechner` 包仍被安装 | 版本判断错误 | 版本门槛拒绝 0.73.1；文档提示迁移 |
| Windows `powershell` 工具 | 只测 bash 会漏 | 控制点按工具名匹配全部工具，不按 shell 类型白名单 |
| 新增 Pi 改变未限定 products 的既有策略 | 未修正 scope 判定时，`PreToolUse` deny 策略会被校验失败 | Task 6 Step 1 先把 `*ForAllProducts` 改为“只看声明该事件的产品”，并加回归测试 |
| 其他扩展先阻断 | 我们可能记录 allow 但工具未执行 | 以 `tool_execution_start/end` 是否出现判断最终执行；不把 allow 当成功执行 |
| `tool_result` 图片块与 `structuredContent` | 图片与结构化结果无法检查；改写 `content` 会丢弃 `structuredContent` | DLP 只处理文本块；图片/`structuredContent` 标未检查；改写时显式丢弃 `structuredContent` 并记录 |
| 扩展加载性能 | 启动变慢 | 观察事件不阻塞（fire-and-forget）；控制事件才同步等待；记录 P95 |

**开放问题（Task 1/9 关闭）：**

1. `pi --version` 输出与 `managed-install.json` 格式。
2. 纯 JS 子目录扩展在 1.4.0 各模式的加载确认。
3. `tool_result` 改写与 `structuredContent` 的实际行为。
4. `input` 的 `handled` 是否可作为未来的阻断点。
5. Pi 升级是否保留扩展目录。

## 交付顺序与并行边界

1. **Task 1 先行**：契约与夹具冻结，其他任务都依赖它。
2. **Task 2、3、5 可并行**：扩展 JS、Go 解析/决策、adapter 安装互不写同一文件；Task 2 与 Task 3 以 Task 1 的 schema 为唯一接口。
3. **Task 4 依赖 Task 3**：HandleHook 复用解析与决策输出。
4. **Task 6 依赖 Task 5**：注册与装配需要 Pi 包公开符号。
5. **Task 7 可与 Task 6 并行**：只改 `app/commands.go` 与其测试。
6. **Task 8 由 Backend 负责人单写**，未获契约确认不合并。
7. **Task 9 最后执行**：需要 Task 2/4/6 全部就绪。
8. **Task 10 随实现同步更新**，不等到最后补文档。

单写共享文件：`agent/internal/integration/integration.go`、`agent/cmd/axivow-agent/main.go`、`agent/internal/runtime/{catalog,dlp,surface,decision}.go`、`agent/internal/config/config.go` 由 Agent 负责人按 Task 6 一次改完；其他任务不得并发修改。

## 验收标准

- [ ] `go test ./...`、`go vet ./...`、`go build ./agent/cmd/axivow-agent` 全部通过。
- [ ] `node --test agent/internal/adapter/pi/extension/axivow.test.js` 全部通过。
- [ ] 12 个夹具经 helper 链路产生与 golden 一致的决策；spool 字段、`emitted_*`、`not_applied` 正确。
- [ ] `tool_call` deny 阻止工具执行；redact 改写参数；`tool_result` redact 改写模型可见内容；`user_bash` deny 阻止命令。
- [ ] 观察事件在策略 deny 时只记 `would_block`，不输出阻断。
- [ ] helper 不可达时 `open` 放行、`closed` 阻断控制点；两种情况都有可观察记录。
- [ ] 卸载只移除 Axivow 自有文件；`settings.json`、用户扩展、sessions、auth.json 未被修改。
- [ ] 能力表如实报告：版本不足、未安装、SDK 嵌入、旧包、`--no-extensions` 均不声称已生效。
- [ ] 实机 smoke（macOS 测试机）完成并记录 Pi 版本、扩展加载、决策与失败场景结果。
- [ ] 文档与实现一致，未把 P0 hook 接入写成完整资产发现或企业策略能力。
