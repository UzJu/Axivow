# Pi Agent Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 在 Pi coding agent（`@earendil-works/pi-coding-agent`，CLI `pi`）上具备运行时事件采集、本地 DLP，以及 `tool_call`、`user_bash` 两个同步阻断点和 `tool_result` 输出改写能力。

**Architecture:** Pi 没有独立的外部 hook 协议，扩展是运行在 Pi 进程内的 TypeScript/JavaScript 模块。Axivow 在 `~/.pi/agent/extensions/axivow/` 安装一个无依赖 ESM 扩展；扩展把投影后的事件 POST 到现有 loopback helper（`/v1/hook/pi`），同步控制点等待 helper 决策并转换为 Pi 的 `{block}`、`event.input` 原地改写、`tool_result.content` 改写或抛错。Go 侧新增 `agent/internal/adapter/pi`，复用 `runtime.Policy/Decide`、DLP、spool、helper、`installfile` 与按产品泛化的运行时目录；产品注册、字段白名单、运行表面与 YAML 配置沿用现有模式。

**Tech Stack:** Go 1.26.10 标准库；Pi 扩展为纯 ESM JavaScript，使用 Pi 所在运行时（npm 形态要求 Node ≥22.19，standalone 为 Bun），只用两者都支持的 `node:` 内建、fetch 与 AbortController；不新增 Go/npm 依赖；不新增数据库迁移或 OpenAPI 契约。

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
| `tool_call` | 参数已校验、执行前触发；必须**原地修改** `event.input`（整体替换属性不改变实际执行参数），改动立即生效且**不再复校验**；返回 `{block?,reason?,terminate?}` 阻断；首个 block 终止后续 handler | `types.ts:1213-1285,1474-1483`；`agent-session.ts:658-672`；`runner.ts:1249-1267` |
| `tool_result` | 工具返回后、入库前；可返回 `{content?,details?,structuredContent?,isError?,usage?}` 改写；只换 `content` 会丢弃 `structuredContent` | `types.ts:1287-1303,1498-1509` |
| `user_bash` | 用户 `!`/`!!` 命令；handler 可返回 `{operations}` 或 `{result}` 接管；**抛错/非法返回会阻断命令**（0.86.0 起 fail-closed） | `types.ts:1172-1181,1485-1496`；`runner.ts:1283-1293` |
| `input` | 用户输入后、技能展开前；返回 `{action:"continue"\|"transform"\|"handled"}`；`handled` 的拦截语义未在 RPC/print 下验证 | `types.ts:1187-1207` |
| 观察事件 | `session_start/shutdown`、`turn_start/end`、`tool_execution_start/update/end`、`model_select` 等可供审计；`project_trust` 的 ctx 没有 sessionManager，P0 不注册 | `types.ts:775-884,980-1166` |
| 执行顺序 | 按扩展加载顺序 × 注册顺序串行 `await`；同一批 `tool_call` 判定串行，但工具**执行**默认并行，执行事件可与兄弟调用交错；dispatch 开始时快照 handler 列表 | `runner.ts:276-278,1100-1121`；`agent-loop.ts:596-660`；`packages/agent/src/agent.ts:261` |
| 超时 | 扩展 handler **没有通用超时**；只有 UI 对话框与 `pi.exec()` 可带 timeout | `runner.ts` 无 setTimeout；`docs/extensions.md` |
| 失败语义 | 一般事件异常记录后继续（fail-open）；`tool_call` 抛错转为 error tool result，**工具被阻断**（对工具 fail-closed）；`user_bash` 异常阻断命令 | `runner.ts:1111-1120,1249-1293` |
| 信任模型 | 全局扩展不弹逐扩展审批；项目扩展受 `project_trust`/`trust.json`/`defaultProjectTrust` 约束；未发现可配置的企业策略/MDM 接口（不是绝对保证） | `docs/security.md`；`loader.ts:856-858` |
| 版本门槛 | 0.18.0 HookAPI；0.35.0 HookAPI→ExtensionAPI（破坏性）；0.x 期间事件名多次改名；本计划锁定 **≥1.4.0** | `CHANGELOG.md`；GitHub releases |
| 已知生态坑 | 官方 `permission-gate.ts` 只拦 `bash`；Windows 还有 `powershell` 工具；未知工具/非法参数会跳过 `tool_call` 但仍不执行；`exposure:"hidden"` 不是执行边界（issue #10426）；扩展串行加载昂贵（issue #7957） | 官方 examples；issue #10426/#7957 |
| Axivow 现状 | 仓库内无任何 Pi 代码；Codex adapter/hook 与 `integrations.codex` 已落地，通用 hook 运行时（catalog/dlp/surface/decision/spool）已按产品泛化；`ProductID` 为自由 string；`agent_product` 数据库列无 CHECK/ENUM；新 adapter 无数据库/Proto 契约变更 | `agent/internal/integration/codex.go`；`agent/internal/config/config.go:17-48`；`agent/internal/adapter/types.go:6`；`backend/migrations/00003_runtime_policy_audit.sql:10` |

**仍需实机确认（Task 1/9 固化）：**

已在源码/文档层确认，虚拟机 smoke 只需复核一次：

1. `pi --version` 输出裸版本号并 exit 0（`main.ts:635-638`）；不依赖 `managed-install.json`。
2. 子目录 `extensions/axivow/index.js` 是官方支持的扩展入口（`loader.ts:770-783`）。
3. 只替换 `tool_result.content` 会丢弃 `structuredContent`（`types.ts` 注释与 `runner.ts:1190-1240`）。
4. `project_trust` 的 ctx 是 `ProjectTrustContext`，没有 `sessionManager`，且 handler 必须返回 `ProjectTrustEventResult`；P0 不注册该事件。

仍需实测：

5. `input` 的 `{action:"handled"}` 在 TUI/RPC/print 下的实际拦截效果（源码推断与模式无关；P0 不依赖）。
6. Pi 升级（`pi update`）是否保留 `~/.pi/agent/extensions/axivow/`。
7. 虚拟机回显工具验证：`applyInputPatch` 原地修改后，Pi 实际执行的工具参数确实是替换值（单元测试断言引用不变，实机再确认一次）。

### 调研冲突与处理

| 冲突点 | 处理 |
| --- | --- |
| 旧 npm 包与新仓库版本号不一致 | 以 `@earendil-works/pi-coding-agent` 与 GitHub `v1.4.0` 为准；能力探测同时校验包路径，避免把 0.73.1 当新版 |
| “hook” 与 “extension” 混用 | Pi 现行术语是 extension；文档与代码统一使用 `extension`，协议名保留 `axivow.pi.bridge/v1` |
| 一般事件 fail-open 与 `tool_call` fail-closed | 扩展必须显式 `try/catch`：普通观察事件吞掉异常；`tool_call`/`user_bash` 按 Axivow 配置的 `hook_fail_mode` 决定吞掉或抛出 |
| 工具并行与扩展串行 | 同一 `tool_call` 的 handler 串行；不同工具调用可并发；扩展不得持有跨调用可变状态 |

## 评审修正摘要

初版计划经三路评审（Pi 事实、安全、仓库契合度）后修正了以下问题。实现时必须按下表落点执行，不允许回退到初版表述。

| 初版问题 | 修正 | 落点 |
| --- | --- | --- |
| JS `project()` 没有 `user_bash` 分支，控制点只发空 payload（P0） | 补 `user_bash` 投影 + POST body 断言 | Task 2 |
| helper 不可达时声称“事件记 `not_applied`”，但扩展无 spool 写通道 | 删除该承诺；改为 daemon 恢复后按能力 `unknown`/覆盖缺口上报 | 设计决策 5、Task 5/6/9 |
| 900 KiB 裁剪后按无规则命中放行，无覆盖记录 | 信封加 `truncated`/`content_omitted`，helper 写 `AxivowCoverageGap` | Task 1/2/3/4 |
| `hook:runtime` 按版本静态标 supported；扩展被删/篡改/未加载仍称可用 | `hook:install` 校验文件+hash；`hook:runtime` 在 helper 内保持 `unknown`，由 daemon 按事件到达/覆盖缺口判断 | Task 5/6 |
| 安装状态只写 hash，从不校验 | `VerifyExtension`：missing/modified/foreign 降级能力并写状态 | Task 5 |
| 默认 `enabled=true` 即向所有用户 Pi 注入进程内代码，无逐扩展审批 | Pi 默认 `enabled=false`，显式开启；安装日志写明注入路径 | Task 6 |
| “redact 只对已验证工具启用”不可实现（Rule 无 tool 维度） | 删除该承诺；文档写明 redact 对所有匹配工具生效，用 detector/field 收窄 | 设计决策 8、Risks |
| 占位符未替换时仍输出 redact 并记 `emitted_redact` | `redactedPayload` 返回 `changed`；未变化记 `would_redact/not_applied` | Task 3/4 |
| `tool_result` deny→hide 分支不可达，golden 测的是死代码 | 策略校验拒绝 `tool_result` deny；不实现该分支，golden 断言校验拒绝 | Task 1/3 |
| node/Bun 启动的 Pi 会话级 Kill 自相矛盾 | 明确会话级终止不可用并记能力缺口，不误杀 | Task 7 |
| 图片块与 `structuredContent` 未区分，改写会静默丢弃 | 只对文本块做 DLP；上报块类型与 structuredContent 存在性并标未检查 | Task 1/2/3 |
| helper 进程的 `TERM_PROGRAM` 不能代表 Pi 终端 | 扩展在信封上报 `surface`/`term_program`，helper 优先使用 | Task 1/2/3/6 |
| loopback 仅前缀校验，`http://127.0.0.1:9@attacker/` 可绕过 | 用 `new URL()` 校验 protocol/hostname/userinfo/path/query | Task 2 |
| `hook_timeout_seconds` 允许 10s，但 helper 读写超时 5s | 收敛为 1–5s，默认 2s | Task 6 |
| 无 `RuleID` 的失败模式 deny 不写决策记录 | 只要 `Action != Allow` 就写决策，rule_id 可空 | Task 4 |
| 版本降级后不清理已安装扩展 | unsupported 时禁用/卸载自有扩展 | Task 5 |
| root 卸载可能跟随 symlink 删除任意文件 | 卸载逐级 `Lstat` 拒绝 symlink | Task 2 |
| Task 2/5 抢 `extension_embed.go`；Task 4/6 抢 `decision.go` | Task 2 独占 extension_embed，Task 5 只新建 adapter/install；Task 4 独占 decision.go | 交付顺序 |
| 未注册产品实际返回 404，不是 501 | 验收改为 404；501 只用于已注册无 HookHandler | Task 9 |
| 默认 adapter 数量断言不存在；缺 main_test/shouldInstall 覆盖 | 改为具体断言：注册表含 pi、Pi 实现 HookHandler、Pi enabled/nil 用例 | Task 6 |
| Pi 的 `session_start`/`session_shutdown` 不触发现有 run/会话结束 | Agent `currentRun` 与 Backend `SessionEnd` 按产品映射；Span 签名保留 decisions | Task 8 |
| `turn_timestamp` 未进 KnownFieldNames；`tool_result.input` 去向不明 | 补字段并对齐 normalize；`tool_result.input` 映射 `tool_input` | Task 3 |
| Task 8 的 `BuildSpansForProduct` 丢掉 decisions | 签名改为 `(product, sessionID, events, decisions)` | Task 8 |

## 设计决策

1. **接入形态：进程内扩展 + 回环 helper IPC。** Pi 没有外部 hook 协议，唯一可拦截 `tool_call` 的是扩展。扩展只做投影、IPC 与返回值转换；策略、DLP、spool 都在 Go helper 中完成，避免把安全逻辑复制到 JS。
2. **安装载体：`~/.pi/agent/extensions/axivow/index.js`。** 利用 Pi 的全局目录自动发现，不修改 `settings.json`，不触碰项目 `.pi/extensions/`，不触发 project trust。卸载只删除自有目录中的自有文件。
3. **桥接协议版本化。** 扩展 POST `axivow.pi.bridge/v1` 信封到 `/v1/hook/pi`，复用 helper 的 capability 认证与 1 MiB 上限；helper 返回 `{action:"allow"\|"deny"\|"redact"}`。信封包含 `event`、`payload`、`session_id`、`pid`、`pi_version`、`mode`；`session_file` 只用于会话身份回退，不落库、不读取内容。
4. **P0 只声明两个同步阻断点。** `tool_call`（deny / redact 输入）与 `user_bash`（deny）。`tool_result` 只有 `redactable` 改写（替换文本输出），不是阻断点；`input` 只观察。策略 deny 在 `tool_result` 上在校验阶段被拒绝；实现不提供“隐藏结果”的 deny 分支，也不得把它宣传成阻断或撤销副作用。
5. **失败语义显式可配。** `hook_fail_mode: open`（默认）时扩展吞掉 IPC 异常并放行；`closed` 时 `tool_call` 抛出、工具被阻断，`user_bash` 抛出、命令被阻断；`tool_result` 在 closed 下也只能放行（Pi 不支持该事件阻断），明确标为能力缺口。**helper 停机时扩展没有 spool 写通道，不能声称逐事件记了 `not_applied`**；daemon 恢复后按 `hook:runtime=unknown` 与覆盖缺口上报。扩展自建 1–5 秒（1000–5000 ms）IPC 超时，由 `integrations.pi.hook_timeout_seconds` 决定，且不超过 helper 的 5s 读写超时。
6. **不伪造能力。** `hook:install` 必须校验扩展目录、manifest 与 SHA256；`hook:runtime` 在 helper 进程内无法确认 Pi 是否加载了扩展，**保持 `unknown`**，由 daemon 以事件到达/覆盖缺口判断，不能按版本静态宣称 `supported`。未达到 1.4.0、未安装、扩展被删/篡改、helper 不可达、未知工具跳过 `tool_call`、`--no-extensions` 启动时，都不得产生“已阻断”结论。
7. **数据最小化。** 不读取 `auth.json`、sessions JSONL、系统提示、模型请求/响应；`message_*`、`context*`、`provider_*` 事件 P0 不注册。已注册事件的投影字段（`input.text`、`tool_input`、`tool_content` 文本、≤900 KiB Raw）会落 spool 并上报 Backend；不把“未注册消息事件”表述成“任何正文都不离开端点”。
8. **`tool_call` 改写有边界。** 只对 `input` 中的字符串值做占位符替换并保持 JSON 结构；不新增/删除键，不处理图片。Pi 不会在 handler 改写后复校验。策略模型没有工具维度，**redact 会对所有匹配 event/field/detector 的工具生效**；必须用 detector/field 收窄，并接受改参可能破坏命令语义。策略作者不能假设“只对已验证工具”。
9. **版本与包迁移检测。** 能力探测优先执行 `pi --version`；解析失败时为 `unknown`。旧 `@mariozechner` 包（0.73.1）低于门槛，报告 `unsupported`，不回退到旧事件目录。
10. **Kill Switch 按产品匹配。** 端点级只杀已知安装树中的 `pi`/`pi.exe` 进程；npm/node 启动的 Pi 无法从可执行文件证明身份，不匹配、不误杀，会话级终止记为能力缺口。
11. **扩展完整性可验证。** 安装时记录 `index.js` 的 SHA256；`VerifyExtension` 在 helper 启动与 `--ensure-integration` 时比对，返回 `installed`/`missing`/`modified`/`foreign`；modified/missing 时能力降级并写 install state，不删除用户文件。
12. **裁剪必须留痕。** 超过 900 KiB 时扩展发送 `truncated:true`/`content_omitted:"size"` 元数据；helper 写 `AxivowCoverageGap`（`oversize_payload`）并把相关字段标 `not_collected`。`tool_call`/`user_bash` 在 open 模式下放行也要留痕，closed 模式下阻断；禁止把裁剪后的放行当作“已检查”。
13. **运行表面以 Pi 进程为准。** helper 进程的 `TERM_PROGRAM` 不能代表 Pi 终端；扩展在信封上报 `surface`（`ctx.mode`）与 `term_program`，helper 优先使用，缺失时 `unknown`。
14. **默认不注入。** Pi 无逐扩展审批，`integrations.pi.enabled` 默认 `false`；必须显式开启。安装/升级日志写明将向 `PiHome(home)/extensions/axivow` 注入进程内代码。

## 范围与非目标

**范围内（P0）：**

- Pi 扩展资产、桥接协议、信封解析、事件 normalize、DLP、决策输出、spool。
- `tool_call` 阻断与输入脱敏、`tool_result` 输出脱敏、`user_bash` 阻断。
- 扩展安装/卸载/所有权校验、版本探测、能力上报、YAML 配置、adapter 注册、Kill Switch、端到端测试。

**范围外（另立计划或 P1）：**

- Pi 资产发现（安装/MCP/Skills/AGENTS.md/AI BOM）——P0 的 `Discover` 返回空快照并标 `discovery:assets` unsupported。
- `input` 阻断、`session_before_*` 取消、`context`/`before_provider_*` 的模型流量 DLP（属于 Gateway 边界）。
- SDK 嵌入模式（扩展需显式传入，未验证）、企业强制策略（Pi 无此机制）、旧 0.x 版本支持。
- Backend Session/run 生命周期与 Span Profile（Task 8 为 P1、需契约评审；P0 可延后，但不得把 Pi Session/Trace 宣传为可用）。

**不做：**

- 不修改 Pi 的 `settings.json`、`auth.json`、sessions、mcp.json。
- 不自动批准 project trust，不绕过 `--no-extensions`。
- 不新增 Go 第三方依赖，不额外安装 Node.js；扩展使用 Pi 所在运行时（npm 形态需端点已有 Node ≥22.19，standalone 为 Bun）。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 配置。Pi 自身环境变量只可作为第三方产品观察，不采集凭证值。
- 所有默认时间、限额和失败模式必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter/扩展中硬编码可部署配置。
- 安装器只增量管理 Axivow 自有文件：写入 0600、目录 0700、临时文件 + rename；卸载不得删除整个用户目录或无关文件。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。Pi 不回执决策是否生效，`execution_status` 只使用 `emitted_deny`/`emitted_redact`/`not_applied`。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃并记 coverage gap；`session_file` 只作路径证据，不读取、不上报。
- 所有运行验证必须在指定的 macOS 测试虚拟机执行（见本地私有 `CLAUDE.local.md` 的 macOS 端点；计划与仓库文档不记录 IP、账号或密码）；虚拟机网络正常。构建、单元测试、扩展加载、控制点、失败路径、升级与卸载全部在虚拟机执行。**禁止在本机安装或运行 Pi、Axivow Agent 或其服务**；本机只允许静态阅读与编辑，不得把本机运行结果当作验证依据。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前在测试虚拟机运行 `go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent`；扩展测试在虚拟机运行 `node --test`。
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
| `agent/internal/adapter/errors.go` | `ErrNotApplicable`：产品未安装/版本不适用时的可识别跳过信号 |
| `agent/internal/adapter/pi/testdata/hooks/` | 11 个事件夹具 + README/golden |
| `agent/internal/integration/pi.go` | 实现通用 Adapter + HookHandler，装配 Paths/Install/Uninstall |
| `agent/internal/integration/integration.go` | `DefaultAdapters` 注册 Pi；`InstallOptions` 增加 helper 路径/超时/fail mode |
| `agent/internal/runtime/catalog.go` | `piEvents`、`piSynchronousEvents`、可改写事件注册 |
| `agent/internal/runtime/dlp.go` | `KnownFieldNamesFor("pi")` |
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
- Create: `agent/internal/adapter/pi/testdata/hooks/*.json`（11 个）
- Create: `agent/internal/adapter/pi/testdata/hooks/README.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6

**Interfaces:**
- Produces: 扩展→helper 信封 `axivow.pi.bridge/v1`、helper→扩展决策 schema、逐事件字段表与 golden；后续 Task 的夹具与断言以此为准。

- [ ] **Step 1: 写契约文档。** 固定以下内容，任何实现偏离必须先改文档：
  - 版本门槛：Pi `>=1.4.0`；旧 `@mariozechner` 包与 0.x 一律 `unsupported`。
  - 安装载体：`PiHome(home)/extensions/axivow/index.js`；`PiHome` 在当前用户下可被 `PI_CODING_AGENT_DIR` 覆盖。
  - 事件目录（P0 11 个）：`session_start`、`session_shutdown`、`input`、`turn_start`、`turn_end`、`model_select`、`tool_call`、`tool_result`、`tool_execution_start`、`tool_execution_end`、`user_bash`。`project_trust` 不注册：其 ctx 没有 `sessionManager`，且必须返回 `ProjectTrustEventResult`，不符合统一信封。
  - 同步阻断点：`tool_call`（deny/redact）、`user_bash`（deny）。
  - 仅改写点：`tool_result`（redact，替换文本输出；不是阻断点）。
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
  "surface": "cli",
  "term_program": "Apple_Terminal",
  "truncated": false,
  "content_omitted": "",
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
{"action":"redact","reason":"已脱敏","updated_text":"[已脱敏:api_key]"}
```

  `updated_text` 只用于 `tool_result`；扩展把文本块替换为这一段，图片块原样保留，`structuredContent` 丢弃。`truncated:true` 时 `content_omitted:"size"`，helper 必须写覆盖缺口。

- [ ] **Step 3: 写逐事件字段表。** 表头固定为：事件 | payload 字段（名称/类型/必填） | 进入 `Fields` | 进入 `KnownFieldNamesFor` | 控制能力 | 说明。明确：
  - `session_file`、`previousSessionFile`、`targetSessionFile` 不进入 `Fields`、不读取内容；`pid` 只用于会话 PID 记录。
  - `tool_result` 只投影 `content_text`（文本块拼接）、`content_types`（块类型）、`structured_content_present`（bool）；图片 base64 不进入 DLP，标未检查；`details` 不上报。
  - `tool_execution_end.result` 只上报长度，不上报正文；`durationMs` 可选，缺失表示工具未真正执行。
  - 信封 `truncated`/`content_omitted`/`surface`/`term_program` 进入 helper 解析，不进入 `Fields`。
  - 投影丢弃的字段（`previousSessionFile`、`targetSessionFile`、`details`、图片数据等）必须在契约文档逐项列出；覆盖状态用 `not_collected`，不得把“未投影”说成“未观察”或“已检查”。
- [ ] **Step 4: 生成 11 个夹具。** 每个文件包含完整信封与对应 payload，文件名 snake_case：

| 文件 | 关键 payload | 期望决策 |
| --- | --- | --- |
| `session_start.json` | `reason:"startup"` | `allow` |
| `session_shutdown.json` | `reason:"quit"` | `allow` |
| `input.json` | `text`, `source:"interactive"` | `allow`（P0 不阻断） |
| `turn_start.json` | `turnIndex:1` | `allow` |
| `turn_end.json` | `turnIndex:1`, `toolResultCount:1` | `allow` |
| `model_select.json` | `model`, `source:"set"` | `allow` |
| `tool_call.json` | `toolName:"bash"`, `input.command` | deny / redact 两套 golden |
| `tool_result.json` | `content` 含文本与图片块 → `content_text`/`content_types`/`structured_content_present` | redact 一套；deny 规则应在校验阶段被拒 |
| `tool_execution_start.json` | `toolName:"bash"`, `args` | `allow` |
| `tool_execution_end.json` | `isError:false`, `durationMs:12`；另备无 `durationMs` 用例 | `allow` |
| `user_bash.json` | `command:"rm -rf /tmp/x"`, `cwd` | deny |

- [ ] **Step 5: 写夹具 README。** 列出每个夹具的字段全集、必填/可选、预期 `Fields` 键、预期决策字节；注明全部为合成数据、不含真实凭据。
- [ ] **Step 6: 更新总设计文档 §6。** 在 Codex 段后增加 Pi 段：产品 ID `pi`、扩展载体、两个阻断点 + 一个输出改写点、能力边界（未发现企业策略、无 per-extension 审批、`--no-extensions` 可绕过）。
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
  let u;
  try {
    u = new URL(s.url);
  } catch {
    throw new Error("Axivow helper URL 无效");
  }
  if (
    u.protocol !== "http:" ||
    (u.hostname !== "127.0.0.1" && u.hostname !== "[::1]" && u.hostname !== "::1") ||
    u.port === "" ||
    u.username !== "" ||
    u.password !== "" ||
    (u.pathname !== "/" && u.pathname !== "") ||
    u.search !== "" ||
    u.hash !== ""
  ) {
    throw new Error("Axivow helper URL 必须是纯 loopback origin");
  }
  if (typeof s.capability !== "string" || s.capability.length < 32) {
    throw new Error("Axivow helper capability 无效");
  }
  return s;
}

function surfaceFor(ctx) {
  if (process.env.TERM_PROGRAM === "vscode") return "unknown";
  return ["tui", "rpc", "json", "print"].includes(ctx.mode) ? "cli" : "unknown";
}

function project(name, e) {
  switch (name) {
    case "session_start": return { reason: e.reason };
    case "session_shutdown": return { reason: e.reason };
    case "input": return { text: e.text, source: e.source };
    case "user_bash": return { command: e.command, cwd: e.cwd, exclude_from_context: e.excludeFromContext };
    case "turn_start": return { turnIndex: e.turnIndex, timestamp: e.timestamp };
    case "turn_end": return { turnIndex: e.turnIndex, toolResultCount: e.toolResults ? e.toolResults.length : 0 };
    case "model_select": return { model: { provider: e.model && e.model.provider, modelId: e.model && (e.model.id || e.model.modelId) }, source: e.source };
    case "tool_call": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, input: e.input };
    case "tool_result": {
      const blocks = Array.isArray(e.content) ? e.content : [];
      return {
        toolName: e.toolName,
        toolCallId: e.toolCallId,
        parentToolCallId: e.parentToolCallId,
        input: e.input,
        content_text: blocks.filter((b) => b && b.type === "text").map((b) => b.text || "").join("\n"),
        content_types: blocks.map((b) => (b && b.type) || "unknown"),
        structured_content_present: e.structuredContent !== undefined,
        isError: e.isError,
      };
    }
    case "tool_execution_start": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, args: e.args };
    case "tool_execution_end": return { toolName: e.toolName, toolCallId: e.toolCallId, parentToolCallId: e.parentToolCallId, isError: e.isError, durationMs: e.durationMs, resultLength: typeof e.result === "string" ? e.result.length : 0 };
    default: return {};
  }
}

function applyInputPatch(target, patch) {  // Pi 只认 event.input 的原地修改。整体替换事件属性不会改变实际执行参数。
  if (!target || typeof target !== "object" || !patch || typeof patch !== "object") return false;
  let changed = false;
  if (Array.isArray(target) && Array.isArray(patch)) {
    for (let i = 0; i < Math.min(target.length, patch.length); i += 1) {
      if (typeof target[i] === "string" && typeof patch[i] === "string") {
        if (target[i] !== patch[i]) { target[i] = patch[i]; changed = true; }
      } else if (target[i] && patch[i] && typeof target[i] === "object" && typeof patch[i] === "object") {
        if (applyInputPatch(target[i], patch[i])) changed = true;
      }
    }
    return changed;
  }
  for (const key of Object.keys(patch)) {
    if (!(key in target)) continue; // 不新增/删除键
    if (typeof target[key] === "string" && typeof patch[key] === "string") {
      if (target[key] !== patch[key]) { target[key] = patch[key]; changed = true; }
    } else if (target[key] && patch[key] && typeof target[key] === "object" && typeof patch[key] === "object") {
      if (applyInputPatch(target[key], patch[key])) changed = true;
    }
  }
  return changed;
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
        surface: surfaceFor(ctx),
        term_program: process.env.TERM_PROGRAM || "",
        truncated: false,
        content_omitted: "",
        observed_at: new Date().toISOString(),
        payload: project(name, event),
      });
    } catch (err) {
      clearTimeout(timer);
      return failure(name, err);
    }
    if (new TextEncoder().encode(body).length > 900 * 1024) {
      const envelope = JSON.parse(body);
      envelope.truncated = true;
      envelope.content_omitted = "size";
      envelope.payload = {
        toolName: event.toolName,
        toolCallId: event.toolCallId,
        parentToolCallId: event.parentToolCallId,
        isError: event.isError,
        content_omitted: "size",
      };
      body = JSON.stringify(envelope);
      if (config.failMode === "closed" && (name === "tool_call" || name === "user_bash")) {
        clearTimeout(timer);
        throw new Error("Axivow 载荷超限，无法检查");
      }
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
    pi.on("tool_execution_start", (e, ctx) => observe("tool_execution_start", e, ctx));
    pi.on("tool_execution_end", (e, ctx) => observe("tool_execution_end", e, ctx));

    pi.on("tool_call", async (e, ctx) => {
      const d = await ask("tool_call", e, ctx);
      if (d.action === "deny") return { block: true, reason: d.reason || "Axivow 策略拒绝" };
      if (d.action === "redact") {
        const changed = applyInputPatch(e.input, d.updated_input);
        // 策略要求脱敏但没有实际改写：不能放行原始参数。
        if (!changed) return { block: true, reason: "Axivow 脱敏未生效，拒绝执行" };
      }
      return undefined;
    });

    pi.on("tool_result", async (e, ctx) => {
      const d = await ask("tool_result", e, ctx);
      if (d.action === "redact") {
        const text = typeof d.updated_text === "string" ? d.updated_text : "[Axivow] 工具结果已按策略隐藏";
        const nonText = (Array.isArray(e.content) ? e.content : []).filter((b) => b && b.type !== "text");
        return { content: [{ type: "text", text }, ...nonText] };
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

test("tool_call redact mutates input in place", async () => {
  const { handlers, ctx } = harness({ action: "redact", updated_input: { command: "echo [已脱敏:api_key]" } });
  const input = { command: "echo sk-test" };
  const event = { toolName: "bash", toolCallId: "c1", input };
  await handlers.get("tool_call")(event, ctx);
  assert.equal(event.input, input); // 引用不变，Pi 才能看到原地修改
  assert.deepEqual(input, { command: "echo [已脱敏:api_key]" });
});

test("tool_call redact without change blocks", async () => {
  const { handlers, ctx } = harness({ action: "redact", updated_input: { command: "echo sk-test" } });
  const out = await handlers.get("tool_call")({ toolName: "bash", toolCallId: "c1", input: { command: "echo sk-test" } }, ctx);
  assert.deepEqual(out, { block: true, reason: "Axivow 脱敏未生效，拒绝执行" });
});

test("tool_result redact returns text and keeps images", async () => {
  const { handlers, ctx } = harness({ action: "redact", updated_text: "[已脱敏]" });
  const out = await handlers.get("tool_result")({ toolName: "bash", toolCallId: "c1", input: {}, content: [{ type: "text", text: "secret" }, { type: "image", data: "..." }], isError: false }, ctx);
  assert.deepEqual(out, { content: [{ type: "text", text: "[已脱敏]" }, { type: "image", data: "..." }] });
});

test("user_bash deny throws", async () => {
  const { handlers, ctx } = harness({ action: "deny", reason: "no" });
  await assert.rejects(() => handlers.get("user_bash")({ command: "rm -rf /", cwd: "/tmp", excludeFromContext: false }, ctx), /no/);
});

test("user_bash payload carries command", async () => {
  let body;
  const handlers = new Map();
  const pi = { on: (n, f) => handlers.set(n, f) };
  const ctx = { cwd: "/tmp", mode: "tui", sessionManager: { getSessionId: () => "s1", getSessionFile: () => "/tmp/s1.jsonl" } };
  createAxivow(
    { helperStatePath: "/unused", timeoutMs: 100, failMode: "open", piVersion: "1.4.0", adapterVersion: "0.1.0" },
    { fetch: async (_url, init) => { body = JSON.parse(init.body); return { ok: true, text: async () => '{"action":"allow"}' }; }, readHelperState: () => ({ url: "http://127.0.0.1:1234", capability: "x".repeat(64) }) },
  )(pi);
  await handlers.get("user_bash")({ command: "rm -rf /tmp/x", cwd: "/tmp", excludeFromContext: false }, ctx);
  assert.equal(body.payload.command, "rm -rf /tmp/x");
  assert.equal(body.payload.cwd, "/tmp");
  assert.equal(body.payload.exclude_from_context, false);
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

- [ ] **Step 3: 运行扩展测试。** `node --test agent/internal/adapter/pi/extension/axivow.test.js`，预期全部通过（含 deny/redact/原地修改/无变化阻断/user_bash/失败模式用例）。
- [ ] **Step 4: 写模板渲染与安装器。** `extension_embed.go` 同时负责安装与卸载：安装写 `index.js` 与 `axivow-extension.json`；`UninstallExtension(home)` 读取 manifest，只删除其中列出的 `index.js` 与 manifest 自身，目录非空则保留。安装/卸载对目录与文件使用 `Lstat` 拒绝 symlink；用目录锁（`O_CREATE|O_EXCL` 的 `.axivow.lock`）串行化，超时返回错误。`RenderExtension` 对每个字符串字段单独 `json.Marshal` 后去掉外层引号，禁止用 `strings.Trim` 处理路径。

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

// lookupEnv is injectable so PiHome tests do not depend on the real process env.
var lookupEnv = os.LookupEnv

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
	if cfg.TimeoutMS < 1000 || cfg.TimeoutMS > 5000 {
		return nil, fmt.Errorf("Pi 扩展超时必须在 1000..5000 ms，实际 %d", cfg.TimeoutMS)
	}
	if cfg.FailMode != "open" && cfg.FailMode != "closed" {
		return nil, fmt.Errorf("Pi 扩展 fail mode 必须是 open/closed，实际 %q", cfg.FailMode)
	}
	quotedPath, err := json.Marshal(cfg.HelperStatePath)
	if err != nil {
		return nil, err
	}
	quotedVersion, err := json.Marshal(cfg.PiVersion)
	if err != nil {
		return nil, err
	}
	quotedAdapter, err := json.Marshal(cfg.AdapterVersion)
	if err != nil {
		return nil, err
	}
	body := strings.NewReplacer(
		placeholderHelper, string(quotedPath[1:len(quotedPath)-1]),
		placeholderTimeout, strconv.Itoa(cfg.TimeoutMS),
		placeholderFail, cfg.FailMode,
		placeholderVersion, string(quotedVersion[1:len(quotedVersion)-1]),
		placeholderAdapter, string(quotedAdapter[1:len(quotedAdapter)-1]),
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
	// 包内 var lookupEnv = os.LookupEnv，测试可覆盖，避免依赖真实环境。
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if dir, ok := lookupEnv("PI_CODING_AGENT_DIR"); ok && strings.TrimSpace(dir) != "" {
			return strings.TrimSpace(dir)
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

- [ ] **Step 5: 写安装器 Go 测试。** 临时 home 下创建 `.pi/agent`，断言 `index.js` 含真实路径、无占位符；`RenderExtension` 对非法超时/fail mode 返回错误；helper 路径含引号、反斜杠、换行时仍生成可被 `node --check` 解析的文件；未安装 Pi 时返回空结果且不创建目录。JS 测试补 URL 用例：`http://127.0.0.1:9@attacker/` 被拒绝，`http://[::1]:1234/` 接受。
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
  - `type bridgeDecision struct`（`action`/`reason`/`updated_input`/`updated_text`）
  - `func parseBridgeEvent(data []byte) (BridgeEvent, error)`
  - `func normalize(e BridgeEvent) (adapter.RuntimeEvent, error)`
  - `func writeDecision(w io.Writer, e BridgeEvent, d runtime.Decision, updatedInput json.RawMessage, updatedText string, changed bool) error`

- [ ] **Step 1: 写失败测试。** 覆盖：合法 `tool_call` 解析出 `tool_name/tool_call_id/tool_input`；未知顶层字段进入 `Extra` 不丢失；缺失 `schema` 报错；`tool_result` 的 `content_text` 进入 `tool_content`、`content_types` 进入 `tool_content_types`；`user_bash` 的 `command/cwd/exclude_from_context` 进入字段；观察事件在策略 deny 下仍输出 `{"action":"allow"}`；`truncated:true` 产生覆盖缺口。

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

- [ ] **Step 2: 实现信封解析。** 仿照 `agent/internal/adapter/codex/hook.go:55-120`：显式声明 `schema/adapter/adapter_version/pi_version/event/session_id/session_file/pid/cwd/mode/surface/term_program/truncated/content_omitted/observed_at/payload`，用 `UnmarshalJSON` 把未声明顶层字段保留到 `Extra`；校验 `schema == "axivow.pi.bridge/v1"`、`adapter == "pi"`、`event` 非空，错误信息包含具体字段。`truncated`/`content_omitted` 进入 HandleHook 的覆盖缺口逻辑，不进入 `Fields`。同时在包内实现 `addStringField`、`addRawField`、`decodeJSONValue`、`newEventID`、`orFallback`、`categoriesOf`（语义与 `claudecode/hook.go` 一致）；不要引用其他 adapter 包的未导出符号。
- [ ] **Step 3: 实现 payload 解析与 normalize。** 逐事件写入字段，字段集必须与 Task 1 的 `KnownFieldNamesFor("pi")` 完全一致：

```text
prompt, input_source, command, cwd, exclude_from_context, reason,
tool_name, tool_call_id, parent_tool_call_id, tool_input, tool_args,
tool_content, tool_content_types, structured_content_present,
is_error, duration_ms, result_length,
turn_index, turn_timestamp, tool_result_count, model, model_select_source, mode
```

  - `tool_result` 的 `input` 映射到 `tool_input`（参与 DLP），不得静默丢弃。

  - `tool_call`：`tool_input` 用 `decodeJSONValue` 保留数字精度；normalize 不新增或删除键。
  - `tool_result`：`content_text` → `Fields.tool_content`（只含文本块拼接）；`content_types` → `Fields.tool_content_types`；`structured_content_present` → `Fields.structured_content_present`。图片与 `structuredContent` 不检查并标 `not_checked`；`details` 不上报。
  - `tool_execution_end`：只记录 `result_length`，不记录 `result` 正文。
  - `turn_start`/`turn_end`：记录 `turn_index` 与 `turn_timestamp`（原始数值）。
  - `model_select`：只记录 provider/modelId/source，不记录完整 model 对象。
  - `session_file` 不进入 `Fields`；`pid` 不进入 `Fields`。
  - `RuntimeEvent.Surface` 使用信封的 `surface`（`surfaceFor(ctx)` 产生 `cli`/`unknown`），不回退到 helper 进程的 `TERM_PROGRAM`：

```go
func bridgeSurface(e BridgeEvent) adapter.Surface {
	switch e.Surface {
	case "cli":
		return adapter.Surface("cli")
	default:
		return adapter.Surface("unknown")
	}
}
```
- [ ] **Step 4: 实现决策输出。** 按设计决策 4/5。`tool_result` 的 `deny` 在 `policy_yaml.go` 校验阶段就会被拒绝，`writeDecision` 不输出隐藏结果的 deny 分支；保留 `redact` 与 observe 的 allow：

```go
func writeDecision(w io.Writer, e BridgeEvent, d runtime.Decision, updatedInput json.RawMessage, updatedText string, changed bool) error {
	out := bridgeDecision{Action: "allow"}
	switch e.Event {
	case "tool_call":
		switch d.Action {
		case runtime.ActionDeny:
			out = bridgeDecision{Action: "deny", Reason: orFallback(d.Reason, "Axivow 策略拒绝")}
		case runtime.ActionRedact:
			if !changed || len(updatedInput) == 0 {
				out = bridgeDecision{Action: "deny", Reason: "脱敏未生效，拒绝执行"}
			} else {
				out = bridgeDecision{Action: "redact", Reason: d.Reason, UpdatedInput: updatedInput}
			}
		}
	case "tool_result":
		// deny 不可达：策略校验拒绝非同步事件的 deny；这里只用 redact。
		if d.Action == runtime.ActionRedact && changed && updatedText != "" {
			out = bridgeDecision{Action: "redact", Reason: d.Reason, UpdatedText: updatedText}
		}
	case "user_bash":
		if d.Action == runtime.ActionDeny {
			out = bridgeDecision{Action: "deny", Reason: orFallback(d.Reason, "Axivow 策略拒绝")}
		}
	}
	return json.NewEncoder(w).Encode(out)
}
```

- [ ] **Step 5: 写 golden 测试。** 对每个夹具执行 `writeDecision`，与 README 中的期望字节比较；特别断言 observe 事件策略 deny 时输出 `allow`；`tool_result` 的 deny 规则由 `policy_yaml.go` 拒绝（不是 `writeDecision` 输出）；`tool_result` redact 输出 `updated_text`。
- [ ] **Step 6: 运行测试。** `go test ./agent/internal/adapter/pi/... -run 'Normalize|Decision' -v`。

**验证：** 11 个夹具全部有解析与决策断言；未知字段保留；无占位符。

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
  - `func effectiveDecision(event string, d runtime.Decision, updatedInput json.RawMessage, updatedText string, changed bool) runtime.Decision`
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
	updatedInput, updatedText, changed := redactedPayload(e, normalized.Fields, decision)
	effective := effectiveDecision(e.Event, decision, updatedInput, updatedText, changed)
	if spoolPath != "" {
		// 只把原生 payload 写入 Raw；信封里的 session_file/pid 不落库。
		recordBridgeEvents(spoolPath, e, e.Payload, p, dlp, effective, instanceID)
	}
	return writeDecision(stdout, e, decision, updatedInput, updatedText, changed)
}

// effectiveDecision keeps the spool label aligned with what the extension will
// actually do. A redact that produced no change is not emitted.
func effectiveDecision(event string, d runtime.Decision, updatedInput json.RawMessage, updatedText string, changed bool) runtime.Decision {
	switch event {
	case "tool_call":
		if d.Action == runtime.ActionRedact && (!changed || len(updatedInput) == 0) {
			d.Action, d.WouldAction, d.Reason = runtime.ActionDeny, "", "脱敏未生效，拒绝执行"
		}
	case "tool_result":
		// deny 不可达：策略校验拒绝非同步事件的 deny。若缓存被篡改，按
		// would_block/not_applied 记录，绝不记成 emitted_deny。
		if d.Action == runtime.ActionDeny {
			d.Action, d.WouldAction = runtime.ActionAllow, runtime.ActionDeny
		}
		if d.Action == runtime.ActionRedact && (!changed || updatedText == "") {
			d.Action, d.WouldAction = runtime.ActionAllow, runtime.ActionRedact
		}
	}
	return d
}
```

- [ ] **Step 3: 实现 redactedPayload。** 签名 `func redactedPayload(e BridgeEvent, fields map[string]any, d runtime.Decision) (updatedInput json.RawMessage, updatedText string, changed bool)`。
  - `tool_call`：读取 `Fields["tool_input"]`，先 `json.Marshal` 原始值，再 `runtime.ReplaceRedactionPlaceholders(v, d.Replacement)` 并再次 marshal；两者相等则 `changed=false`，返回 nil。只替换字符串值，不增删键。
  - `tool_result`：读取 `Fields["tool_content"]`（文本拼接）同法，返回 `updatedText`；`changed=false` 时 `updatedText=""`。
  - 序列化失败返回 `changed=false`。**spool 必须使用“实际发生”的有效决策**：`tool_call` 的 redact 未产生变化时有效决策为 deny（`emitted_deny`）；`tool_result` 的 redact 未产生变化时为 `WouldAction: redact`（`would_redact`/`not_applied`）。`tool_result` 的 deny 在策略校验阶段被拒绝，不实现“隐藏结果”分支；不得把未执行的改写记成已改写。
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
	if e.Truncated || e.ContentOmitted != "" {
		coverage = append(coverage, runtime.FieldCoverage{Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "oversize_payload"})
	}
	if types, ok := fields["tool_content_types"].([]any); ok {
		for _, t := range types {
			if t != "text" {
				coverage = append(coverage, runtime.FieldCoverage{Path: "tool_content", State: runtime.CoverageNotCollected, Reason: "non_text_block_not_inspected"})
				break
			}
		}
	}
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(p.DetectorSet(), raw)
	if !ok {
		scrubbedRaw = nil
		coverage = append(coverage, runtime.FieldCoverage{Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃"})
	}
	obs := runtime.EventRecord{
		EventID: newEventID(), NativeEventName: e.Event, AgentProduct: productID,
		ProductVersion: e.PiVersion, AdapterVersion: adapterVersion,
		Surface: bridgeSurface(e),
		NativeSessionID: sessionID, SessionSource: source,
		NativeToolID: e.toolCallID(), NativeSchemaVersion: bridgeSchema,
		OSUserID: runtime.OSUserID(), AgentInstanceID: instanceID,
		Fields: fields, Raw: scrubbedRaw, Coverage: coverage, ObservedAt: time.Now().UTC(),
	}
	_ = runtime.AppendEventRecord(spoolPath, obs)
	if d.RuleID == "" && d.Action == runtime.ActionAllow && d.WouldAction == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, d)
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID: newEventID(), NativeEventName: "AxivowPolicyDecision",
		AgentProduct: productID, ProductVersion: e.PiVersion, AdapterVersion: adapterVersion,
		Surface: bridgeSurface(e), NativeSessionID: sessionID,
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

**Interfaces:**
- Produces:
  - `pi.New() *pi.Adapter`
  - `pi.ProductID() string`、`pi.AdapterVersion() string`
  - `pi.PiHome(home) string`、`pi.ConfigPath(home) string`、`pi.ExtensionsDir(home) string`
  - `pi.PiInstanceID(home) string`
  - `pi.DetectVersion(home) (string, string)`
  - `pi.Supported(version) bool`
  - `pi.Capabilities(home) []adapter.Capability`
  - `pi.VerifyExtension(home, expectedSHA string) (state, reason string)`（`installed`/`missing`/`modified`/`foreign`）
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
	versionState := adapter.CapabilityUnknown
	if version != "" {
		if Supported(version) {
			versionState = adapter.CapabilitySupported
		} else {
			versionState = adapter.CapabilityUnsupported
			reason = "Pi 版本 " + version + " 低于 1.4.0；0.x 事件名不稳定"
		}
	}
	installState := adapter.CapabilityUnsupported
	installReason := "扩展未安装"
	if verifyState, verifyReason := VerifyExtension(home, ""); verifyState == "installed" && versionState == adapter.CapabilitySupported {
		installState = adapter.CapabilitySupported
		installReason = verifyReason
	} else if verifyState != "" {
		installReason = verifyReason
	}
	return []adapter.Capability{
		{Name: "pi.version", State: versionState, Reason: reason, ProductVersion: version, Surface: "cli"},
		{Name: "hook:install", State: installState, Reason: installReason, NativeSince: "1.4.0", Surface: "cli"},
		// 能力探测发生在 helper 进程，看不到 Pi 是否加载了扩展；首个事件到达前
		// 只能报 unknown，不能按版本静态宣称 supported。
		{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "首个 Pi 事件到达前无法确认扩展已加载；daemon 以事件到达/覆盖缺口为准", NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:control:tool_call", State: installState, Actions: []string{"observe", "deny", "redact"}, NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:control:tool_result", State: installState, Actions: []string{"observe", "redact"}, NativeSince: "1.4.0", Surface: "cli"},
		{Name: "hook:control:user_bash", State: installState, Actions: []string{"observe", "deny"}, NativeSince: "1.4.0", Surface: "cli"},
		{Name: "discovery:assets", State: adapter.CapabilityUnsupported, Reason: "P0 只接入 hook；资产发现另行计划", Surface: "cli"},
	}
}
```

  `VerifyExtension(home, expectedSHA)`：`expectedSHA` 为空时以 manifest 记录的 hash 为准；文件缺失 → `missing`；hash 不符 → `modified`；manifest 不属于 Axivow、目录/文件是 symlink → `foreign`。`hook:install`/`hook:control:*` 在 `modified`/`missing` 时降级为 `unsupported` 并写明原因；`hook:runtime` 始终 `unknown`。能力表中 redact 是 best-effort：后续扩展可能再次改写 `event.input`，因此 `hook:control:tool_call` 的 `redact` 动作必须在 Reason 里注明可被覆盖，不能与 deny 同等表述。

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

  0600 原子写；`WriteInstallState`/`RemoveInstallState` 在 path 为空时 no-op（与 Codex 一致）；卸载只删除该状态文件。扩展目录的 manifest 与卸载由 Task 2 的 `extension_embed.go` 负责，本任务不重复实现。
- [ ] **Step 4: 写安装/卸载与完整性测试。** 临时 home 创建 `.pi/agent`；安装后 `index.js` 内容包含真实 helper state 路径、`timeoutMs` 与 fail mode；重复安装幂等；卸载后目录为空或不存在，用户自建文件保留；Pi 未安装时返回 `ErrNotApplicable`；已安装但版本低于 1.4.0 时返回 `ErrNotApplicable`、状态文件为 `unsupported`。`VerifyExtension`：篡改 `index.js` → `modified`；删除 → `missing`；symlink/非 Axivow manifest → `foreign`；`Capabilities` 在 modified/missing 时把 `hook:install`/`hook:control:*` 降级为 `unsupported`。
- [ ] **Step 5: 运行测试。** `go test ./agent/internal/adapter/pi/... -run 'Version|Capabilities|Install|Uninstall' -v`。

**验证：** 版本门槛、能力状态、幂等安装、最小卸载均有测试。

---

## Task 6: 运行时注册、配置与装配

**Files:**
- Modify: `agent/internal/runtime/catalog.go:49-63`
- Modify: `agent/internal/runtime/dlp.go:74-83`
- Modify: `agent/internal/runtime/policy_yaml.go`（scope 判定文案、redact 字段校验）
- Modify: `agent/internal/config/config.go`（`Config`/`IntegrationsConfig`/`applyDefaults`/`Validate`）
- Modify: `configs/agent.yaml`
- Modify: `agent/internal/integration/integration.go`（`InstallOptions`/`DefaultAdapters`）
- Create: `agent/internal/integration/pi.go`
- Create: `agent/internal/adapter/errors.go`（`ErrNotApplicable`）
- Modify: `agent/cmd/axivow-agent/main.go`（`shouldInstall`/安装装配）
- Test: `agent/internal/runtime/*_test.go`、`agent/internal/config/config_test.go`、`agent/internal/integration/integration_test.go`、`agent/internal/app/*_test.go`

**Interfaces:**
- Consumes: Task 5 的 Pi 包。
- Produces:
  - `runtime` 的 `piEvents`/`piSynchronousEvents`/可改写注册
  - `config.IntegrationsConfig.Pi PiIntegrationConfig`（保留现有 Codex 块）
  - `integration.Pi` 实现 `Adapter` + `HookHandler`
  - `InstallOptions.HelperStatePath/HookFailMode`（复用现有 `HookTimeoutSeconds`）
  - `adapter.ErrNotApplicable`：产品未安装/版本不适用的可识别跳过信号，避免 CLI 误打印“已安装”或让 `--all` 整体失败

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
	"turn_start", "turn_end", "model_select",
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
	"tool_content", "tool_content_types", "structured_content_present", "is_error", "duration_ms", "result_length",
	"turn_index", "turn_timestamp", "tool_result_count", "model", "model_select_source", "mode",
}
```

**不修改 `runtime/surface.go`。** Pi 的运行表面取自信封 `surface`（由扩展基于 `ctx.mode` 与 `process.env.TERM_PROGRAM` 计算）；helper 进程的 `TERM_PROGRAM` 不可信。信封缺失或非法时 `bridgeSurface` 返回 `unknown`。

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
	// HookTimeoutSeconds bounds the extension→helper IPC. Range 1..5 seconds,
	// matching the helper's 5s read/write timeout.
	HookTimeoutSeconds int `yaml:"hook_timeout_seconds"`
	// HookFailMode selects open/closed behavior when the helper is unreachable.
	HookFailMode string `yaml:"hook_fail_mode"`
}

// Pi 与 Codex 不同：Pi 无逐扩展审批，缺失 enabled 键时默认关闭。
func (c PiIntegrationConfig) IsEnabled() bool {
	return c.Enabled != nil && *c.Enabled
}
```

  `applyDefaults`：`HookTimeoutSeconds=2`、`HookFailMode="open"`；`Enabled` 不设默认（nil 即 false）。`Validate`：超时 `1..5`；fail mode 只允许 `open`/`closed`。`configs/agent.yaml` 在现有 `integrations.codex` 块后增加：

```yaml
integrations:
  # 现有 codex 配置保持不变，仅追加 pi 块
  pi:
    # 默认关闭：Pi 无逐扩展审批，开启即向用户 Pi 进程注入扩展。
    enabled: false
    # 扩展→helper IPC 超时（秒，1–5，且不超过 helper 的 5s 读写超时）。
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
  2. 在 `agent/internal/adapter/errors.go` 新增 `var ErrNotApplicable = errors.New("产品接入不适用")`；Pi 未安装/版本不足时返回 `fmt.Errorf("%w: %s", adapter.ErrNotApplicable, reason)`。`main.go` 两处安装循环用 `errors.Is(err, adapter.ErrNotApplicable)` 识别为“跳过”，打印原因但不计入 `failures`；显式 `--agent pi` 时也打印同一原因，不伪装成功。
  3. 扩展 `shouldInstall`：

```go
func shouldInstall(install bool, cfg *config.Config, agentAdapter integration.Adapter) bool {
	if !install {
		return true
	}
	switch agentAdapter.Descriptor().ID {
	case "codex":
		return cfg == nil || cfg.Integrations.Codex.IsEnabled()
	case "pi":
		return cfg != nil && cfg.Integrations.Pi.IsEnabled()
	default:
		return true
	}
}
```

  4. 把超时改为按产品取值，避免把 Codex 的超时写给 Pi。必须替换两处调用点：`main.go:178-179`（helper 安装循环内联的 Codex 超时字段）与 `main.go:364-365`（`runManageCommand` 使用 `hookTimeoutSeconds`/`hookTimeoutShortSeconds`）；`hookTimeoutShortSeconds` 保持 Codex 专用。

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
		return fmt.Errorf("%w: 未安装 Pi", adapter.ErrNotApplicable)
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
		if version != "" {
			// 已知版本过低：移除自有扩展，避免旧 Pi 继续加载不兼容代码。
			_ = pi.UninstallExtension(opts.Home)
		}
		// 不创建 ~/.pi 目录，也不让 CLI 打印“已安装”；调用方按跳过处理。
		return fmt.Errorf("%w: %s", adapter.ErrNotApplicable, reason)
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

  在 `DefaultAdapters` 注册：`_ = r.Register(NewPi())`，并把默认注册表注释改为 Claude Code/Codex/Pi。`Install` 对“未安装 Pi/版本不足”返回 `adapter.ErrNotApplicable` 包装错误：CLI 打印跳过原因、不计失败；状态文件记录 `unsupported`。
- [ ] **Step 6: 写测试。** 断言：
  - 现有 `TestDefaultAdaptersIncludesClaudeAndCodex` 扩展为包含 `pi`，并断言 Pi 实现 `HookHandler`；`main_test.go` 增加 Pi `enabled=false` 与 nil cfg 的 `shouldInstall` 用例；不再断言“默认 adapter 数量”，以免误报。
  - `KnownFieldNamesFor("pi")` 与 normalize 产出一致；
  - 信封 `surface` 为 `cli` 时 `RuntimeEvent.Surface=cli`；缺失/非法为 `unknown`；不依赖 helper 的 `TERM_PROGRAM`；
  - 配置缺省值、非法超时/失败模式报错；Pi 默认 `enabled=false`；
  - Codex 超时设为 120s、Pi 为 2s 时，Pi 的 `InstallOptions.HookTimeoutSeconds` 仍为 2，不被 Codex 值污染；
  - 既有 Claude/Codex 策略夹具在注册 Pi 前后通过 `ParsePolicyYAML` 的结果逐字节一致（快照回归），`PreToolUse`/`PermissionRequest` 的可阻断/可改写判定不变；
  - `pi` 事件不在其他产品目录中生效；
  - Pi 未安装/版本不足时 `Install` 返回 `adapter.ErrNotApplicable`，CLI 不计失败；
  - daemon 侧覆盖：Pi 进程存在、扩展已安装但 15 分钟无 Pi 事件时，写 `AxivowCoverageGap`（reason `no_events_observed`）。若本轮不实现该检测，`hook:runtime` 必须保持 `unknown` 并在契约文档标注缺口。
- [ ] **Step 7: 运行测试与构建。**

```bash
go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent
```

**验证：** 三产品注册互不影响；Pi 配置严格校验；构建通过。

---

## Task 7: Kill Switch 按产品匹配进程

**Files:**
- Modify: `agent/internal/app/commands.go:108-128,196-280`
- Test: `agent/internal/app/app_internal_test.go`（现有 `TestIsClaudeProcess` 同文件；`commands_test.go` 不存在）

**Interfaces:**
- Consumes: `platform.Process`（`PID`/`Name`/`Executable`）、`runtime.LoadSessionPID`。
- Produces: `isPiProcess(p platform.Process) bool`；端点级终止覆盖 Pi；会话级对 node/Bun 启动的 Pi 明确不可用。

- [ ] **Step 1: 写失败测试。** 表驱动断言：
  - `Executable="/Users/x/.pi/agent/bin/pi"` → true；
  - `Name="pi"`、无 Executable → true；
  - `Executable="/usr/bin/node"` → false；
  - `Executable="/Users/x/.npm/lib/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js"` → false（进程可执行文件是 node，路径证据不足时不误杀）；
  - `Name="pi.exe"`、无 Executable → true（Windows 用例用 `Name`，避免在 macOS/Linux 上 `filepath.Base` 不解析反斜杠）。
- [ ] **Step 2: 实现匹配。**

```go
// isPiProcess matches Pi's own launcher. npm/standalone installs may run under
// node; without a command line we cannot prove the script path, so those are
// recorded as a capability gap and are not matched or killed.
func isPiProcess(p platform.Process) bool {
	base := ""
	if p.Executable != "" {
		base = filepath.Base(p.Executable)
	}
	if base == "" || base == "." {
		base = p.Name
	}
	base = strings.ToLower(base)
	if base != "pi" && base != "pi.exe" {
		return false
	}
	exe := strings.ToLower(p.Executable)
	if strings.Contains(exe, string(filepath.Separator)+".pi"+string(filepath.Separator)+"agent"+string(filepath.Separator)) ||
		strings.Contains(exe, "pi-coding-agent") {
		return true
	}
	// 没有可执行路径时只认进程名；有路径但不在已知安装树内不杀，避免误杀同名程序。
	return p.Executable == "" && strings.EqualFold(p.Name, "pi")
}
```

- [ ] **Step 3: 接入端点级与会话级终止。** 保持现有 Claude 路径不变，新增 `killManagedPiProcesses` 与 `killSessionPiProcess`，在同一个 Kill Switch 命令处理里与 Claude 路径并列执行；Pi 会话终止按 10 分钟新鲜度 + `isPiProcess` 匹配。`SessionPID` 结构当前只有 `session_id/pid/observed_at`，**不包含产品字段**，不要假设记录里有 `product`。**node/Bun 启动的 Pi 无法从可执行文件证明产品身份，会话级终止不可用，必须记录为能力缺口，不误杀。** PID 复用与同用户伪造 `pid` 的残余风险在契约文档标注；P1 可补 UID/进程启动时间。
- [ ] **Step 4: 运行测试。**

```bash
go test ./agent/internal/app/... -run 'Kill|Process' -v
```

**验证：** Claude 既有测试不变；Pi 只匹配已知安装树的 launcher；node 启动的 Pi 不误杀并记录为能力缺口。

---

## Task 8: Pi Session/run 生命周期与 Backend Span Profile（P1，需契约评审）

**Files:**
- Modify: `agent/internal/app/events.go:167-179`（`currentRun` 按产品识别 run 起点）
- Modify: `backend/internal/storage/postgres/runtime.go:100-190`（会话结束按产品映射）
- Modify: `backend/internal/runtime/spans.go:62`（保留 decisions 参数）
- Modify: `backend/internal/runtime/runtime.go`
- Modify: `backend/internal/transport/http/runtime.go:68`
- Modify: `backend/internal/transport/agentgrpc/events.go`
- Test: `agent/internal/app/events_test.go`、`backend/internal/runtime/spans_test.go`、`backend/internal/storage/postgres/runtime_test.go`

**Interfaces:**
- Consumes: `RuntimeEvent.AgentProduct`、`EventRecord.AgentProduct`（已存在，无迁移）。
- Produces:
  - Agent 侧 `startsRun(product, eventName) bool`：Pi 的 `session_start` 起新 run；Claude/Codex 保持 `SessionStart`/`PreCompact`。
  - Backend 侧 `endsSession(product, eventName) bool`：Pi 的 `session_shutdown` 结束会话/run；Claude/Codex 保持 `SessionEnd`。
  - `BuildSpansForProduct(product, sessionID string, events []StoredEvent, decisions []Decision) []Span`；保留现有 `BuildSpans(sessionID, events, decisions)` 作为 Claude 默认包装。

- [ ] **Step 1: 与 Backend 负责人确认契约。** 这是跨模块契约变更，先在 `docs/architecture/pi-adapter-hooks.md` 增加 run/会话结束与 Span 映射表，再改代码；未获确认前不合并。P0 只要求事件入库时可延后本任务，但不得把 Pi Session/Trace 宣传为可用。
- [ ] **Step 2: 写 Agent run 边界失败测试。** `AgentProduct:"pi"` + `NativeEventName:"session_start"` 必须产生非空 `SessionRunId`；后续 `tool_call` 复用同一 run；Claude/Codex 的 `SessionStart`/`PreCompact` 行为不变。
- [ ] **Step 3: 实现 `currentRun` 按产品识别起点。**

```go
func startsRun(product, eventName string) bool {
	switch product {
	case "pi":
		return eventName == "session_start"
	default:
		return eventName == "SessionStart" || eventName == "PreCompact"
	}
}

func (a *App) currentRun(product, sessionID, eventName string) string {
	if sessionID == "" {
		return ""
	}
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if startsRun(product, eventName) {
		a.runByID[sessionID] = "run-" + newRunID()
	}
	return a.runByID[sessionID]
}
```

  调用点 `events.go:157` 改为 `a.currentRun(rec.AgentProduct, rec.NativeSessionID, rec.NativeEventName)`。
- [ ] **Step 4: 实现 Backend 会话结束映射。** 把 `NativeEventName == "SessionEnd"` 的硬编码改为 `endsSession(product, eventName)`；Pi 的 `session_shutdown` 结束 run，Claude/Codex 保持 `SessionEnd`。补测试确认 Pi 会话不会永远 `active`。
- [ ] **Step 5: 实现按产品 Span profile。** 修正签名为 `BuildSpansForProduct(product, sessionID string, events []StoredEvent, decisions []Decision) []Span`，保留 decision span；Pi profile 映射 `tool_call`/`tool_execution_start`/`tool_execution_end` → tool span，`turn_start`/`turn_end` → turn span。`BuildSpans` 保留为 Claude 默认包装，现有调用点与快照不变。
- [ ] **Step 6: 运行测试。** `go test ./agent/internal/app/... ./backend/internal/runtime/... ./backend/internal/storage/postgres/... ./backend/internal/transport/...`。

**验证：** Pi 会话能创建并结束 run；Claude/Codex Trace 快照不变；Pi 有独立 profile；无数据库迁移。

---

## Task 9: 端到端验证与验收（测试虚拟机）

**Files:**
- Create: `test/integration/pi_hook_test.go`
- Create: `test/integration/pi_extension_harness.mjs`（可选，Node 假 Pi）
- Modify: `agent/internal/integration/integration_test.go`（如未在 Task 6 完成）

**Interfaces:**
- Consumes: Task 1 夹具、Task 2 扩展、Task 4 HandleHook、Task 6 helper 路由。
- Produces: 可重复的端到端断言与测试虚拟机验收记录。

**验证环境：** 所有 Agent 构建、测试、安装、扩展加载、控制点、失败路径、升级与卸载都在本地私有 `CLAUDE.local.md` 指定的 macOS 测试虚拟机执行；虚拟机网络正常。**禁止在本机安装或运行 Pi、Axivow Agent 或其服务**；本机只允许静态阅读、编辑与本地不涉及 Agent 运行的语法检查。计划不记录虚拟机地址与凭据。先把包含本计划改动的分支同步到虚拟机（例如 `git fetch` + `git checkout`，或 `rsync`），在虚拟机内运行构建与测试。

- [ ] **Step 1: 在虚拟机同步代码并跑基线。** 同步分支到虚拟机工作目录，运行 `go test ./agent/...`、`go vet ./agent/...`、`go build ./agent/cmd/axivow-agent`，记录 Go、Pi、OS 版本与服务状态；基线失败先修，不进入 Pi 验证。
- [ ] **Step 2: 写 Go 端到端测试并在虚拟机运行。** 启动 `helper.Start`，注册 `integration.Pi`，用真实 loopback POST 11 个夹具；断言 HTTP body 与 golden 一致、spool 行数与字段正确、未授权请求 401、未注册产品 404、已注册无 HookHandler 501。
- [ ] **Step 3: 写 Node 假 Pi harness 并在虚拟机运行。** 一个最小 `pi` API stub，加载 `axivow.js` 并依次触发 `session_start`、`tool_call`、`tool_result`、`user_bash`；断言 deny/redact 路径，并断言 `tool_call` redact 原地修改同一 `input` 对象（引用不变），不是替换事件属性。用于不依赖模型的 CI。
- [ ] **Step 4: 虚拟机实机验证。** 安装 Pi 1.4.0 与 Axivow Agent；确认：
  - `pi --version` 被能力探测识别；
  - `~/.pi/agent/extensions/axivow/index.js` 被加载（`session_start` 事件到达 spool）；
  - `tool_call` deny 时 Pi 显示阻断且工具未执行；
  - `tool_call` redact 时命令参数被替换；
  - `tool_result` redact 时模型看到替换后的内容；
  - `user_bash` deny 时用户 `!` 命令被阻止；
  - helper 停止时 `open` 放行、`closed` 阻断控制点，并记录可观察的降级状态（扩展侧无 spool 写入时，daemon 恢复后按能力 `unknown`/覆盖缺口上报）；
  - `pi --no-extensions` 启动时无事件，能力/覆盖度不声称已生效。
- [ ] **Step 5: 升级/卸载验证（虚拟机）。** `pi update` 后扩展仍在；卸载 Axivow 后 `~/.pi/agent/extensions/axivow/` 无自有残留，`settings.json` 未被修改，用户扩展不受影响。
- [ ] **Step 6: 性能检查（虚拟机）。** 记录扩展加载时间与 `tool_call` 决策 P95；目标：单次 IPC < 2s，扩展加载不改变 Pi 启动数量级。超过预算时在文档记录并限制观察事件。
- [ ] **Step 7: 在虚拟机运行完整验证。**

```bash
go test ./...
go vet ./...
go build ./agent/cmd/axivow-agent
node --test agent/internal/adapter/pi/extension/axivow.test.js
```

**验证：** 夹具链路、Node harness、虚拟机实机 smoke 三层次均通过；失败场景有明确状态。

---

## Task 10: 文档与状态更新

**Files:**
- Modify: `agent/CLAUDE.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6
- Modify: `docs/architecture/phase-1-implementation-status.md`（若存在对应段落）
- Modify: `docs/architecture/pi-adapter-hooks.md`（把“待确认”更新为实测结论）
- Modify: `configs/agent.yaml`（若 Task 6 未完成）

- [ ] **Step 1: 更新 `agent/CLAUDE.md`。** 写明 Pi adapter 状态、扩展安装路径、两个阻断点 + 一个输出改写点、配置项与已知缺口；不要把 P0 写成完整资产发现。
- [ ] **Step 2: 更新总设计 §6。** 增加 Pi 段：产品 ID、桥接形态、能力边界、与 Claude/Codex 的差异。
- [ ] **Step 3: 更新契约文档。** 把实机验证结果（版本输出、扩展加载、`input` 语义、`structuredContent` 行为、升级保留）从“待确认”改为“已核实”，并记录未解决项。
- [ ] **Step 4: 校对。** 运行 `grep -rn "TODO\|TBD\|待补充" docs/architecture/pi-adapter-hooks.md docs/superpowers/plans/2026-10-31-pi-agent-hook-adapter-implementation-plan.md`，预期无计划性占位符（“待实机确认”项除外）。

**验证：** 文档与实现一致；能力表没有夸大。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| Pi 无 per-extension 审批，全局扩展自动加载 | 安装即获得与用户相同权限 | 默认 `enabled=false`；安装流程显式告知；源码可审阅；`VerifyExtension` 校验 hash；卸载最小化 |
| `tool_call` 改参后 Pi 不复校验 | 脱敏可能破坏命令语义 | 只替换字符串值、保持结构；策略需显式 `products:["pi"]`；redact 失败显式 deny |
| 未知工具/非法参数跳过 `tool_call` | 该调用无 Pre 决策 | 工具不会执行；用 `tool_execution_end` 做审计兜底并标覆盖缺口 |
| 其他扩展先于/后于 Axivow 修改输入 | 看到或产生的输入不是原始值 | 记录扩展顺序不可知；只承诺自身决策；不与未知扩展竞争 |
| 并行工具调用 | 同一批 `tool_call` 判定串行，工具执行并行，事件可与兄弟执行交错 | 扩展无跨调用状态；helper 每请求独立；spool 追加有锁 |
| helper 不可达 | 事件丢失或策略未执行 | `open` 放行；`closed` 阻断控制点；扩展侧超时。扩展无法写 spool，不能声称记了 `not_applied`；daemon 恢复后按覆盖缺口/`hook:runtime=unknown` 上报。P0 不做 CLI 本地回退，P1 可复用 `axivow-agent hook --agent pi` 的 stdin/stdout 路径 |
| `session_shutdown` 异步上报 | 进程退出时观察事件可能丢失 | 观察事件保持 fire-and-forget；接受该缺口并在覆盖度标注，不用它判断会话完整性 |
| `--no-extensions` / 用户删除扩展 | 完全无事件 | 能力表标 `unknown`；覆盖度按事件到达判断，不静态宣称 |
| Pi 升级改变扩展路径/事件名 | 采集中断 | 锁定 ≥1.4.0；启动时重新探测版本；契约测试覆盖 |
| 旧 `@mariozechner` 包仍被安装 | 版本判断错误 | 版本门槛拒绝 0.73.1；文档提示迁移 |
| Windows `powershell` 工具 | 只测 bash 会漏 | 控制点按工具名匹配全部工具，不按 shell 类型白名单 |
| 新增 Pi 改变未限定 products 的既有策略 | 未修正 scope 判定时，`PreToolUse` deny 策略会被校验失败 | Task 6 Step 1 先把 `*ForAllProducts` 改为“只看声明该事件的产品”，并加回归测试 |
| 其他扩展先阻断 | 我们可能记录 allow 但工具未执行 | `tool_execution_start/end` 只证明进入工具管线；用 `durationMs` 是否存在 + `tool_result` 是否出现判断执行证据，不把 allow 当成功执行 |
| `tool_result` 图片块与 `structuredContent` | 图片与结构化结果无法检查；改写 `content` 会丢弃 `structuredContent` | DLP 只处理文本块；图片/`structuredContent` 标未检查；改写时显式丢弃 `structuredContent` 并记录 |
| 扩展加载性能 | 启动变慢 | 观察事件不阻塞（fire-and-forget）；控制事件才同步等待；记录 P95 |
| observe 事件无背压 | 高频工具调用可能堆积未完成 fetch | 扩展侧限制在途请求数（建议 8）并在超限时记录丢弃计数；helper 每请求独立；P1 补持久化缺口 |
| helper 不可达时逐事件无记录 | 扩展无 spool 写通道，不能声称记了 `not_applied` | daemon 侧按“Pi 进程存在 + 扩展已安装 + 长时间无事件”写 `AxivowCoverageGap`；P0 不实现时 `hook:runtime` 保持 unknown |

**开放问题（Task 1/9 关闭）：**

1. `pi --version` 输出与 `managed-install.json` 格式。
2. 纯 JS 子目录扩展在 1.4.0 各模式的加载确认。
3. `input` 的 `handled` 拦截效果（源码推断与模式无关；P0 不依赖）。
4. `input` 的 `handled` 是否可作为未来的阻断点。
5. Pi 升级是否保留扩展目录。

## 交付顺序与并行边界

1. **Task 1 先行**：契约与夹具冻结，其他任务都依赖它。
2. **Task 2 先于 Task 5；Task 3 可与 Task 2 并行。** Task 5 依赖 Task 2 的 `PiHome`/`ExtensionConfig`/`InstallExtension`/`UninstallExtension`；Task 3 只依赖 Task 1 的 schema。Task 4 独占 `runtime/decision.go`，Task 6 不再修改该文件。
3. **Task 4 依赖 Task 3**：HandleHook 复用解析与决策输出。
4. **Task 6 依赖 Task 5**：注册与装配需要 Pi 包公开符号。
5. **Task 7 可与 Task 6 并行**：只改 `app/commands.go` 与其测试。
6. **Task 8 由 Backend 负责人单写**，未获契约确认不合并。
7. **Task 9 最后执行**：需要 Task 2/4/6 全部就绪。
8. **Task 10 随实现同步更新**，不等到最后补文档。

单写共享文件：`agent/internal/integration/integration.go`、`agent/cmd/axivow-agent/main.go`、`agent/internal/runtime/{catalog,dlp,policy_yaml}.go`、`agent/internal/config/config.go` 由 Agent 负责人按 Task 6 一次改完；`agent/internal/runtime/decision.go` 由 Task 4 独占修改。其他任务不得并发修改。

## 验收标准

- [ ] `go test ./...`、`go vet ./...`、`go build ./agent/cmd/axivow-agent` 全部通过。
- [ ] `node --test agent/internal/adapter/pi/extension/axivow.test.js` 全部通过。
- [ ] 11 个夹具经 helper 链路产生与 golden 一致的决策；spool 字段、`emitted_*`、`not_applied` 正确。
- [ ] `tool_call` deny 阻止工具执行；redact 原地修改 `event.input` 且虚拟机回显工具确认实际执行参数被替换；`tool_result` redact 改写模型可见内容；`user_bash` deny 阻止命令。
- [ ] 观察事件在策略 deny 时只记 `would_block`，不输出阻断。
- [ ] helper 不可达时 `open` 放行、`closed` 阻断控制点；两种情况都有可观察记录。
- [ ] 卸载只移除 Axivow 自有文件；`settings.json`、用户扩展、sessions、auth.json 未被修改。
- [ ] 能力表如实报告：版本不足、未安装、SDK 嵌入、旧包、`--no-extensions` 均不声称已生效。
- [ ] 所有运行验证在测试虚拟机完成并记录 Go/Pi/OS 版本、服务状态与失败场景结果；本地运行不作为验收依据。
- [ ] 实机 smoke（测试虚拟机）完成并记录 Pi 版本、扩展加载、决策与失败场景结果。
- [ ] 文档与实现一致，未把 P0 hook 接入写成完整资产发现或企业策略能力。
