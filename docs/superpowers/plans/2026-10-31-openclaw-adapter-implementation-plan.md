# OpenClaw Adapter 实施计划

> 2026-12-05 注记：本文件为历史实施计划。文中 Step 6 的 `pnpm --dir frontend build` 属已退役前端方案，当前前端构建为 `cd frontend && npm run build`，以 `frontend/CLAUDE.md` 为准。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 在 OpenClaw 上具备资产发现、运行时事件采集、本地 DLP、已验证控制点阻断/改写与审计上报能力，并把 OpenClaw 纳入平台的会话、事件与治理视图。

**Architecture:** 双组件适配。Go 侧新增 `agent/internal/adapter/openclaw`（事件解析、标准化、决策、安装、能力）与 `agent/internal/integration/openclaw.go`（`integration.Adapter` 装配），复用现有 DLP、策略、JSONL spool、加密上传队列和 gRPC 传输；OpenClaw 侧新增进程内 TypeScript 桥接插件（typed plugin hooks），只做薄桥接：把事件发给本机 Axivow helper 或 `axivow-agent hook` 子进程，由 Go 侧完成策略权威判定。OpenClaw 没有 Claude Code 那种“每个事件回调外部进程”的 hook，阻断能力只能由 Gateway 进程内插件实现，因此不能照搬 Claude Code 的 Settings Hooks 路径。

**Tech Stack:** Go 1.26.10（标准库为主）、TypeScript/Node（OpenClaw Plugin SDK，仅编译期依赖 `openclaw` 包类型）、Go `//go:embed` 打包、现有 `integration.Registry`/`runtime`/`spool`/`transport`、React 现有展示页面（不新增前端组件）。

**Spec:** [OpenClaw 官方文档](https://docs.openclaw.ai)、[OpenClaw 仓库](https://github.com/openclaw/openclaw)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)、[Codex adapter 计划先例](./2026-10-31-codex-hook-adapter-implementation-plan.md)、[开发工作流](../../architecture/development-workflow.md)。

## 调研方法与证据说明

本计划依据四路并行只读调研：① Axivow adapter 架构与 Claude Code 实现；② OpenClaw Hook/插件/事件机制；③ OpenClaw 运行时与外部集成面；④ Axivow 协议、事件 Schema 与计划文档约定。调研日期均为 2026-10-31。文中标注【官方】的结论来自 docs.openclaw.ai 或 GitHub 仓库；标注【二手】的来自社区与第三方报道，不作为关键决策的唯一依据。代码事实通过 codegraph 与源码核对。

## 调研结论（计划的前提）

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| 项目身份 | `openclaw/openclaw`：自托管个人 AI Agent，TypeScript/Node，MIT，约 39 万 star，维护活跃；同名游戏复刻项目 `pjasicek/OpenClaw` 无关 | 【官方】GitHub 仓库、npm registry |
| 版本方案 | CalVer；当前稳定 `2026.10.9`（2026-10-29），扩展稳定线 `2026.9.36`，预发布 `2026.10.10-beta.5` | 【官方】Releases 页 |
| 运行时 | Node `>=24.16.0 <25 \|\| >=26.1.0`（文档多页不一致，以 release 声明为准）；Bun 可选 | 【官方】安装页、Release notes |
| 进程模型 | 每主机一个常驻 Gateway 进程；默认 `127.0.0.1:18789`；同一端口承载 WS JSON-RPC、HTTP API、Control UI、插件路由 | 【官方】架构/Gateway 文档 |
| 协议 | WS 首帧 `connect`，之后 `{type:"req"\|"res"\|"event"}`；wire protocol v4；事件不重放，断线需重新订阅并取快照 | 【官方】协议文档 |
| 配置 | `~/.openclaw/openclaw.json`，JSON5（允许注释/尾逗号）；严格 schema，未知键导致启动失败（退出码 78）；`OPENCLAW_CONFIG_PATH` 可改路径 | 【官方】配置文档 |
| 两套 hook 系统 | ① 内部目录 hooks（`HOOK.md` + JS/TS handler，15 个事件，进程内，**不能阻断/改写**）；② typed plugin hooks（`api.on`，约 41 个事件，进程内，可修改/阻断/请求审批/接管回复） | 【官方】automation/hooks、plugins/hooks |
| 无外部进程 hook | OpenClaw 没有 Claude Code 式“事件 → 启动外部命令/HTTP 回调 → 返回裁决”的机制；阻断必须加载进程内 TypeScript 插件 | 【官方】两套 hook 文档均未提供该形态 |
| 关键事件语义 | `before_tool_call` 支持 `{block, blockReason, params, requireApproval}`；`before_agent_run` 支持 `{outcome:"block"}`；`message_sending`/`reply_payload_sending` 可取最后返回内容；`before_channel_ingress` fail-closed | 【官方】plugins/hooks/reference、tool-policy |
| 审批语义 | `requireApproval` 超时、取消、无审批通道均**阻断**（fail-closed）；默认超时 120s、上限 600s | 【官方】plugin-permission-requests |
| 超时语义 | handler 超时只结束 host 的等待，**不取消 handler 或其副作用**；决策类 handler 按 priority 顺序执行 | 【官方】hooks reference |
| 权限门控 | 非 bundled 插件需 `plugins.enabled` + `plugins.allow`；会话类 hook 需 `entries.<id>.hooks.allowConversationAccess: true`；`allowPromptInjection:false` 关闭 prompt 注入类 hook；`before_channel_ingress` 还需 `channel-ingress-transform-v1` capability | 【官方】plugins/hooks |
| 插件信任模型 | 插件是“trusted code, not sandboxed”，运行在 Gateway 进程内，拥有其文件/网络/env 权限；Plugin API 自述 **experimental**，要求锁版本逐版本验证 | 【官方】插件开发文档 |
| 观测盲区 | incognito 会话不派发 `llm_input`/`llm_output`；WS 事件不重放；`session.message` 正文默认可能不包含；内部 message 事件是“选定观察点”而非完整传输审计 | 【官方】事件文档 |
| OpenClaw 安全姿态 | 单 Gateway 单信任边界，明确不是敌对多租户隔离；社区已记录 CVE 与技能供应链投毒事件【二手，需保留来源限定】 | 【官方】security 文档；第三方安全报告 |
| Axivow adapter 接缝 | 唯一接口为 `integration.Adapter`（`Descriptor/InstanceID/Capabilities/Discover/Paths/Install/Uninstall`），可选 `ProjectRootsProvider`、`HookHandler`（`agent/internal/integration/integration.go:53-88`） | 源码 |
| 编译期注册 | `DefaultAdapters()` 是唯一命名具体产品的位置，当前注册 Claude Code 与 Codex（`integration.go:145-154`） | 源码 |
| 共享注册点 | 新产品还需在 `runtime/catalog.go:58-63`、`dlp.go:74-83`（`KnownFieldNamesFor`）、`surface.go:18-27`（`DetectSurfaceFor`）、`decision.go` 登记，否则能力/字段/标签缺失 | 源码 |
| 事件协议 | proto 与 `api/events/v1/runtime-event.schema.json` 已产品中立（`agent_product`/`adapter_version`/`surface`/`native_event_name`/`native_payload_json`），新增 adapter 不需要改共享 schema | `api/proto/axivow/agent/v1/agent.proto:221-258`、schema |
| 仓库现状 | 全仓没有 OpenClaw adapter、发现、文档或测试；只有“后续扩展”表述和前端图标/颜色元数据 | grep 结果 |
| 前端元数据 | `openclaw` 的产品名、图标、颜色已存在（`frontend/src/components/AIInventory/model.ts:18`、`icons.ts:65-96`、`pages/ai-models/model-view.ts:15`） | 源码 |
| 只读先例 | Codex adapter 已实现“只读发现、HookHandler 未接线”的模式；`adapter/codex/hook.go` 有解析/决策辅助但 `integration/codex.go` 故意不实现 `HookHandler` | 源码 |

**对方案的直接影响：**

1. OpenClaw 的阻断点必须由进程内 TS 插件实现，Axivow 的 Go 代码不能直接“回调外部进程”；插件必须足够薄，避免成为 Gateway 的稳定性与安全负担。
2. 事件与决策通道需要一条**同步请求/响应**路径（工具调用前阻断）和一条**异步批量**路径（观察事件），现有 Claude Code 的 JSONL spool 与 helper 机制可复用但需要按产品泛化。
3. 事件目录只能注册官方文档确认的事件；`message_sending` 返回值、`before_channel_ingress` 权限等细节需实机校准，未验证项一律标 `unknown`。
4. OpenClaw 单 Gateway 多会话共享一个进程，现有按进程的 Kill Switch 无法安全地按会话终止；本计划不扩展 Kill Switch，OpenClaw 端点保持不可 kill，后续单独设计。
5. OpenClaw 配置是 JSON5 且 schema 严格，安装器不能简单重写文件；安装机制必须在 Task 1 实机定案。

## 设计决策

1. **双组件形态。** Go adapter 负责发现、标准化、DLP、策略、spool、上报；TS 插件只做事件转发与决策回传。插件不实现策略、不保存状态、不做 DLP，避免两套逻辑漂移。
2. **决策走同步通道。** 阻断类事件（`before_tool_call`、`before_agent_run`、`message_sending`）由插件同步调用本机 Axivow helper（存在时），失败回退到 `axivow-agent hook --agent openclaw` 子进程；两者都不可用时按事件语义 fail-open，并写入覆盖缺口事件，绝不假装已阻断。
3. **观察走异步批量通道。** 观察类事件进入插件内有界队列，按时间/条数批量 POST 到 helper 新端点 `/v1/events/openclaw`；helper 不可用时降级为逐事件子进程，仍不可用则丢弃并上报缺口。队列上限、批量大小与超时进入 YAML 配置。
4. **事件目录只注册官方确认事件。** P0 观察事件：`session_start`、`session_end`、`llm_input`、`llm_output`、`before_tool_call`、`after_tool_call`、`message_received`、`message_sent`、`before_compaction`、`after_compaction`、`subagent_spawned`、`subagent_ended`。P0 同步控制点：`before_tool_call`（block/params）、`before_agent_run`（block）。`message_sending`/`reply_payload_sending` 的取消/改写先按 experimental 处理，Task 1 实机确认后再注册。
5. **执行状态只表达“已提交”。** OpenClaw 的 hook 返回值不提供事后“已生效”回执，spool 记录 `emitted_block` / `emitted_rewrite` / `not_applied`，不使用 `enforced`；平台不得显示为“已确认阻断”。
6. **安装优先使用 OpenClaw 自身机制。** 优先 `plugins.load.paths` + `plugins.entries.axivow-security.*` 配置或 `openclaw plugins install ./path`；直接改 `openclaw.json` 只作为回退，且必须保留注释/未知字段（JSON5），写入加锁、备份、原子替换。具体路径在 Task 1 实机定案并写入契约文档。
7. **所有权以插件 ID 命名空间 + 状态文件。** OpenClaw 配置没有通用自定义元数据区，不能假设可写 `managedBy` 字段；卸载只删除插件 ID `axivow-security` 相关条目、Managed 插件目录和 Axivow 状态文件，保留其他插件与用户配置。
8. **策略 scope 显式化。** 无 `scope.products` 的策略在 OpenClaw 上是否可阻断，沿用现有 `synchronousEventForScope` 语义（空 products 要求所有已注册产品都同步）；OpenClaw 上线初期要求策略显式写 `products: [openclaw]`，避免改变既有 Claude 策略行为。
9. **权限门控必须可观测。** 插件被禁用、未加入 allow、缺少 `allowConversationAccess`、`allowPromptInjection:false`、版本低于最低支持或未被验证、incognito 会话，都要在能力上报中给出明确状态与 reason，绝不当作安全通过。
10. **不做模型网关代理。** 通过 `models.providers` 把流量导向 Axivow AI Gateway 是后续独立方案（依赖尚未实现的 Gateway），本计划不包含；也不把 OpenClaw 自带 `security`/`policy` 视为 Axivow 策略引擎的替代。
11. **Kill Switch 不在本计划范围。** OpenClaw 每主机一个 Gateway，现有端点级/会话级 kill 逻辑只匹配 Claude 进程；本计划不扩展它，避免误杀或给出错误结论。OpenClaw 端点在控制台中不展示可用的 Kill Switch 能力，后续单独设计。
12. **文档基线先修正。** 顺手修正已过期的描述（`api/README.md:25` 称 proto 未生成、`phase-1-implementation-details.md:63` 称仅 Claude Code adapter、`agent/CLAUDE.md:39-42` 称占位），避免后续实现被错误基线误导。
13. **版本策略以最新稳定版为准。** 支持基线为 OpenClaw 当前最新稳定版（本计划基线 `2026.10.9`）；每次发布前对最新稳定版与最新 beta 跑同一套兼容测试，不在代码中写死上限。高于已验证版本时允许安装，但能力标 `unknown`；低于最低支持版本时拒绝安装。

## 范围与非目标

- **范围内：** OpenClaw 资产发现（agents/channels/plugins/skills/MCP/model providers/hooks/workspace）、P0 运行时事件采集、本地 DLP、spool 上报、`before_tool_call` 与 `before_agent_run` 阻断、`before_tool_call` 参数改写、逐事件/逐权限能力上报、插件与配置的安装/卸载/完整性状态、Backend 产品展示名、端到端验收与文档。
- **范围外：** Axivow AI Gateway 模型代理接入（`models.providers`）、`HOOK.md` 内部 hooks 作为策略执行路径、ClawHub 发布与供应链治理、OpenClaw 自带工具策略/沙箱的替代实现、Gateway WS 观察器作为主路径（可作后续降级方案）、Kill Switch 产品化（OpenClaw 不参与端点级/会话级 kill，保持现有 Claude 专属行为）、Hermes adapter、Windows 实机验收（本计划以 macOS 为验收基线，Windows 标 unknown）。
- **不做：** 修改 OpenClaw 的 `openclaw.json` 中非 Axivow 条目；改写 OpenClaw 的模型/provider/auth 配置；执行 OpenClaw 技能或插件代码；把 OpenClaw 专有概念（Baileys 会话、`systemRunPlan`、ACP harness）写入通用领域模型。

## Global Constraints

- Axivow 配置只从显式 YAML 读取；禁止用环境变量覆盖 Axivow 配置。`OPENCLAW_CONFIG_PATH`/`OPENCLAW_AGENT_DIR` 仅作为第三方产品自身的配置约定读取，必须在代码注释与 `docs/architecture/openclaw-adapter-hooks.md` 中说明理由。
- 插件队列上限、批量大小、决策超时、安装重试等可部署参数必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter 或插件中硬编码。
- 安装器只增量管理 Axivow 自有条目：保留用户插件、未知字段与顺序；写入必须加锁、备份、原子替换；卸载不得删除整个配置文件。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录；超时、崩溃、输出不合法一律记录覆盖缺口。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷丢弃并记录 gap，不原样上报。
- OpenClaw 插件运行在 Gateway 进程内：禁止重依赖、禁止同步阻塞、禁止在 hook 中执行外部命令以外的重活；所有 handler 必须有超时预算与异常捕获。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建；插件源码必须通过 `tsc --noEmit` 或等价类型检查。
- 涉及 `api/`、`backend/` 的改动遵循 `docs/architecture/development-workflow.md` 的契约先行与单写者规则；新增/修改共享文件前声明所有权。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `agent/internal/adapter/openclaw/adapter.go` | 产品元数据、版本探测、路径解析 |
| `agent/internal/adapter/openclaw/capabilities.go` | 逐事件/逐权限能力表与状态 |
| `agent/internal/adapter/openclaw/bridge.go` | 插件→Agent 信封解析、事件名注册 |
| `agent/internal/adapter/openclaw/hook.go` | 决策类事件处理、`HandleHook`、输出映射 |
| `agent/internal/adapter/openclaw/event.go` | 事件记录、session 身份、执行状态标签 |
| `agent/internal/adapter/openclaw/install.go` | 插件安装/卸载、状态文件、完整性校验 |
| `agent/internal/adapter/openclaw/config.go` | `openclaw.json` 只读解析与保留式合并 |
| `agent/internal/adapter/openclaw/testdata/hooks/` | P0 事件夹具与 golden 输出 |
| `agent/internal/discovery/openclaw/` | 资产发现（config/plugins/skills/MCP/models） |
| `agent/internal/integration/openclaw.go` | `integration.Adapter` 装配与 `HookHandler` |
| `agent/plugins/openclaw/` | TS 桥接插件源码、manifest、构建脚本、embed |
| `agent/internal/app/plugins.go`（新建或改造 `mods.go`） | 插件事件产品归因与 ingest |
| `agent/internal/helper/server.go` | 新增 `/v1/events/<product>` 批量观察入口 |
| `agent/internal/runtime/catalog.go` | 注册 `openclaw` 事件目录与同步/可改写点 |
| `agent/internal/runtime/dlp.go` | `KnownFieldNamesFor("openclaw")` |
| `agent/internal/runtime/surface.go` | `DetectSurfaceFor("openclaw")` |
| `agent/internal/runtime/decision.go` | OpenClaw 决策标签 |
| `agent/internal/app/probe.go` | 增加 OpenClaw 配置目录探针（如需） |
| `backend/internal/transport/agentgrpc/assets.go` | 产品展示名 |
| `frontend/...` | 仅当现有名称/图标缺失时补充（当前已存在） |
| `docs/architecture/openclaw-adapter-hooks.md` | 冻结事件目录、信封、决策、失败语义、版本矩阵 |
| `test/integration/openclaw_adapter_test.go` | 端到端夹具链路 |

---

## Task 1: 冻结 OpenClaw Adapter 契约与实机基线

**Files:**
- Create: `docs/architecture/openclaw-adapter-hooks.md`
- Create: `agent/internal/adapter/openclaw/testdata/hooks/README.md`
- Create: `agent/internal/adapter/openclaw/testdata/hooks/{session_start,session_end,llm_input,llm_output,before_tool_call,after_tool_call,message_received,message_sent,before_compaction,after_compaction,subagent_spawned,subagent_ended}.json`
- Modify: `docs/architecture/agent-distribution-and-hooks.md` §6
- Modify: `docs/architecture/README.md`（登记新文档）

**Interfaces:**
- Produces：桥接信封 v1、事件目录（P0/P1/experimental）、决策输出映射、版本矩阵、权限门控矩阵、失败语义表、安装机制结论；后续 Task 直接引用。

- [ ] **Step 1: 写契约文档**，章节固定为：版本门槛 / 事件目录 / 桥接信封 / 决策输出 / 失败语义 / 权限门控 / 安装与所有权 / 信任模型 / 已核实事实 / 仍需实机确认 / 夹具约定。
- [ ] **Step 2: 实机 spike（macOS 测试机，OpenClaw 最新稳定版与最新 beta）**，逐项记录证据：
  - 配置加载、`openclaw config schema`、`plugins.load.paths`、`openclaw plugins install ./path` 对 `openclaw.json` 的实际改动；
  - 直接编辑 JSON5 时注释与未知字段的保留行为；
  - 插件进程内能否访问 `127.0.0.1` 上的 Axivow helper；
  - P0 事件的真实 payload 字段（脱敏后生成夹具）；
  - `before_tool_call` 的 `block`/`params` 是否被实际执行；
  - `message_sending` 的取消/改写真实返回 schema；
  - `before_channel_ingress` 的 capability 与 fail-closed 行为；
  - incognito 会话对 `llm_input`/`llm_output` 的影响。
- [ ] **Step 3: 生成夹具**，每个事件一份，包含该事件全部文档字段；README 给出期望决策（空输出 / block / params / gap）。
- [ ] **Step 4: 更新总设计文档 §6**：把“OpenClaw 后续扩展”改为指向新契约文档，明确当前 P0 范围与未覆盖项。
- [ ] **Step 5: 评审**：逐条区分“官方确认/实机确认/未确认”；未确认项不得写成确定性结论。

**验证：** 每个夹具通过 `python3 -m json.tool`；文档链接可达；实机证据表无空缺项或明确标注未验证。

---

## Task 2: 共享注册点接入 OpenClaw

**Files:**
- Modify: `agent/internal/runtime/catalog.go:55-63`
- Modify: `agent/internal/runtime/dlp.go:60-83`
- Modify: `agent/internal/runtime/surface.go:18-27`
- Modify: `agent/internal/runtime/decision.go`
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`surface_test.go`、`decision_test.go`

**Interfaces:**
- Produces:
  - `RegisterProductEvents("openclaw", openclawEvents, openclawSynchronousEvents)`
  - `RegisterProductRedactable("openclaw", "before_tool_call")`
  - `KnownFieldNamesFor("openclaw") []string`
  - `DetectSurfaceFor("openclaw") string`（无证据时 `unknown`）
  - `DecisionLabelsFor("openclaw", d)` → `emitted_block` / `emitted_rewrite` / `not_applied`

- [ ] **Step 1: 写失败测试**：`TestOpenClawCatalogRegistersOfficialEvents` 断言 P0 事件可见、未确认事件不在目录；`TestOpenClawSynchronousEvents` 断言仅 `before_tool_call` 与 `before_agent_run`；`TestKnownFieldNamesOpenClaw` 断言字段集合与 normalize 一致；`TestOpenClawSurfaceUnknownWithoutEvidence`；`TestOpenClawDecisionLabels`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/runtime/ -run 'OpenClaw' -v`。
- [ ] **Step 3: 实现注册与字段表**：事件名使用 OpenClaw 原生 hook 名（如 `before_tool_call`），`NativeEventName` 保留原名；字段表只列 normalize 确实会产生字段。
- [ ] **Step 4: 运行回归**：`go test ./agent/internal/runtime/ ./agent/internal/adapter/claudecode/ ./agent/internal/adapter/codex/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): register OpenClaw runtime product"`。

**注意：** Claude Code 与 Codex 行为必须逐字节不变；OpenClaw 的同步点不得改变无 `products` 策略对既有产品的影响。

---

## Task 3: OpenClaw adapter 骨架、注册与能力基线

**Files:**
- Create: `agent/internal/adapter/openclaw/adapter.go`
- Create: `agent/internal/adapter/openclaw/capabilities.go`
- Create: `agent/internal/integration/openclaw.go`
- Modify: `agent/internal/integration/integration.go:145-154`
- Modify: `agent/internal/integration/integration_test.go`
- Modify: `backend/internal/transport/agentgrpc/assets.go:223-234`
- Test: `agent/internal/adapter/openclaw/adapter_test.go`、`capabilities_test.go`、`backend/internal/transport/agentgrpc/assets_test.go`

**Interfaces:**
- Produces:
  - `func New() *Adapter`，`Descriptor{ID:"openclaw", DisplayName:"OpenClaw", Lifecycle:LifecycleScaffold, Version:"0.1.0"}`
  - `func Version(home string) (string, error)`（调用 `openclaw --version`，解析 CalVer）
  - `func Capabilities(home string) []adapter.Capability`
  - `integration.OpenClaw` 实现 `Adapter` 7 个方法；初始不实现 `HookHandler`（Task 7 再接）
- 能力条目（初始全 `unknown`/`unsupported`，安装并收到事件后才升级）：
  - `hook:runtime`、`hook:install`、`hook:bridge`
  - `hook:observe:<event>`（P0 12 个）
  - `hook:sync:before_tool_call`、`hook:sync:before_agent_run`
  - `hook:surface:gateway`、`hook:surface:cli`、`hook:surface:desktop`

- [ ] **Step 1: 写失败测试**：fake `openclaw --version` 覆盖低于最低支持版本、当前最新稳定版、更高未验证版本、无法探测；断言能力状态、reason 与生命周期；`DefaultAdapters` 包含 `openclaw`；未实现 HookHandler 时 `HookHandlerFor` 返回 false。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**版本探测、能力表与注册；`Paths` 返回 `SettingsPath = <home>/.openclaw/openclaw.json`、`ProductStatePath = Agent state dir/openclaw-integration.json`；Backend `productDisplayName("openclaw")` → `"OpenClaw"`。
- [ ] **Step 4: 运行**：`go test ./agent/... ./backend/internal/transport/agentgrpc/ && go vet ./agent/... && go build ./agent/cmd/axivow-agent`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): add OpenClaw adapter skeleton"`。

---

## Task 4: OpenClaw 资产发现

**Files:**
- Create: `agent/internal/discovery/openclaw/discover.go`
- Create: `agent/internal/discovery/openclaw/config.go`
- Create: `agent/internal/discovery/openclaw/config_test.go`
- Create: `agent/internal/discovery/openclaw/discover_test.go`
- Modify: `agent/internal/app/probe.go`（如需要文件探针）
- Test: `agent/internal/app/discovery_scope_test.go`

**Interfaces:**
- Produces: `Discover(ctx, home, workspaces)` → `inventory.Snapshot`，`agent_product="openclaw"`，资产类型映射：
  - `agents.entries.*` → `agent`；`workspace` → `workspace`
  - `channels.*` → `plugin`（渠道插件）
  - `plugins.entries.*` / `plugins.load.paths` → `plugin`
  - `skills.*` / workspace 技能目录 → `skill`
  - `mcp.servers.*` → `mcp_server`
  - `models.providers.*` → `model_endpoint`
  - `hooks.internal.entries.*` → `hook`
- `SourceKey` 统一加 `openclaw:` 前缀；tombstone 按产品与 home 隔离。

- [ ] **Step 1: 写失败测试**：用 JSON5 样例（含注释、尾逗号、未知字段）断言解析成功且未知字段保留；缺少文件时返回空快照而非错误；非 JSON5 语法返回明确错误；资产前缀与 scope 正确。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现配置读取**：按 Task 1 定案的方式（优先 OpenClaw CLI 导出，回退受限 JSON5 解析）；只读，不执行 OpenClaw 代码；只提取安全目标需要的字段，原值不落日志。
- [ ] **Step 4: 实现资产映射**，不读取技能正文以外的敏感内容；SKILL.md 只记录路径与元数据。
- [ ] **Step 5: 运行**：`go test ./agent/internal/discovery/openclaw/ ./agent/internal/app/ -v`。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): discover OpenClaw assets"`。

---

## Task 5: 桥接插件与安装/卸载

**Files:**
- Create: `agent/plugins/openclaw/openclaw.plugin.json`
- Create: `agent/plugins/openclaw/package.json`
- Create: `agent/plugins/openclaw/tsconfig.json`
- Create: `agent/plugins/openclaw/src/index.ts`
- Create: `agent/plugins/openclaw/embed.go`
- Create: `agent/plugins/openclaw/build.sh`（或 `scripts/build-openclaw-plugin.sh`）
- Create: `agent/internal/adapter/openclaw/install.go`
- Create: `agent/internal/adapter/openclaw/install_test.go`
- Modify: `agent/internal/adapter/openclaw/config.go`（保留式合并）
- Modify: `agent/internal/integration/openclaw.go`
- Modify: `scripts/package-agent.sh`
- Modify: `agent/CLAUDE.md`（新增 `agent/plugins/openclaw` 目录说明）

**Interfaces:**
- Produces:
  - 插件 manifest：`id: "axivow-security"`、`activation.onCapabilities: ["hook"]`、`compat.minGatewayVersion`、`compat.pluginApi`。
  - `func Install(opts InstallOptions) error`：校验版本门控 → 复制插件到 Managed 目录 → 写入/启用配置条目（按 Task 1 定案方式）→ 写状态文件（含插件版本、配置哈希、安装时间、所有权证据）。
  - `func Uninstall(opts UninstallOptions) error`：只移除 `axivow-security` 条目、Managed 插件目录与状态文件。
  - `func Verify(home string) (state string, err error)`：`ok`/`missing`/`modified`/`foreign`。
- 桥接插件骨架：`register(api)` 中注册 Task 7 的事件；本 Task 只实现无副作用的注册与 `before_tool_call` 空 handler。

- [ ] **Step 1: 写失败测试**：保留用户插件与未知字段；重复安装幂等；升级替换自有条目；卸载只删自有内容；损坏配置返回 error 且不覆盖；低于最低支持版本时拒绝安装并给出 reason；高于已验证版本时允许安装但能力标 `unknown`；Managed 目录权限 `0700`、状态文件 `0600`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现插件构建**：TypeScript 编译到 `dist/`，`embed.go` 用 `//go:embed dist` 打包；构建脚本在 CI 中先 `npm ci && npm run build`，产物不提交（或按仓库约定提交 dist，需在 Task 1 决定）。
- [ ] **Step 4: 实现安装/卸载**：复用 `adapter/installfile` 的锁/备份/原子写；配置合并保留注释与顺序（若 Task 1 证明无法安全合并，则改用 OpenClaw CLI 并记录）。
- [ ] **Step 5: 扩展打包脚本**：把插件产物摘要纳入 release index（对齐 `mods_sha` 的先例）。
- [ ] **Step 6: 运行**：`go test ./agent/internal/adapter/openclaw/ -v`、插件类型检查、`go build ./agent/cmd/axivow-agent`。
- [ ] **Step 7: 提交**：`git commit -m "feat(agent): install OpenClaw bridge plugin"`。

---

## Task 6: helper 观察事件批量入口与产品归因泛化

**Files:**
- Modify: `agent/internal/helper/server.go`（新增 `/v1/events/<product>`）
- Modify: `agent/internal/app/mods.go`（或新建 `agent/internal/app/plugins.go`）
- Modify: `agent/cmd/axivow-agent/main.go`（如需新命令或路由）
- Test: `agent/internal/helper/server_test.go`、`agent/internal/app/plugins_test.go`

**Interfaces:**
- Produces:
  - `POST /v1/events/openclaw`：请求体为 `{"schema":"axivow.openclaw.bridge/v1","events":[...]}`，响应 `{"accepted": n, "rejected": [...]}`；仅 loopback。
  - `func ingestPluginEvents(product string, payload []byte) error`：复用现有 `ingestModsEvent` 的 DLP、spool、coverage 路径，产品归因参数化。
- 约束：批量上限（条数/字节）进 YAML；单条解析失败不影响其余事件；重复 `event_id` 幂等。

- [ ] **Step 1: 写失败测试**：批量正常写入；单条畸形被拒绝且其余成功；超限请求返回 413；非 loopback 拒绝；产品归因正确（不再硬编码 `claude-code`）。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**：抽出现有 Mods ingest 的通用部分；Claude Code 行为保持不变（回归测试）。
- [ ] **Step 4: 运行**：`go test ./agent/internal/helper/ ./agent/internal/app/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): add product-agnostic plugin event ingest"`。

---

## Task 7: 观察事件标准化与 spool

**Files:**
- Create: `agent/internal/adapter/openclaw/bridge.go`
- Create: `agent/internal/adapter/openclaw/event.go`
- Create: `agent/internal/adapter/openclaw/hook.go`（观察部分）
- Test: `agent/internal/adapter/openclaw/bridge_test.go`、`event_test.go`
- Modify: `agent/internal/adapter/openclaw/capabilities.go`（收到事件后升级状态）

**Interfaces:**
- Produces:
  - `type BridgeEvent struct { Schema, EventName, GatewayVersion, PluginVersion string; Event, Ctx json.RawMessage; ReceivedAt int64 }`
  - `func normalize(e BridgeEvent) adapter.RuntimeEvent`
  - `func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, instanceID string) error`（本 Task 只处理观察事件，输出为空）
- 字段映射（P0）：
  - `sessionId` → `NativeSessionID`；`sessionKey`、`agentId`、`runId`、`toolCallId`、`channel`、`accountId`、`senderId` 进入 `Fields`
  - `before_tool_call`：`toolName`、`params`、`toolKind`、`toolInputKind`、`derivedPaths`
  - `llm_input`：`system`、`prompt`、`history`（按大小截断并标 coverage）
  - `llm_output`：`output`、`usage`
  - `message_received`/`message_sent`：`content`、`from`/`to`、`channelId`、`success`
  - `session_end`：`reason`；`endedTranscript` 只记录可用性，不读取正文
  - `before/after_compaction`、`subagent_*`：按文档字段映射
- 未知字段保留在 `Raw`；超过 1 MiB 截断并写 coverage。

- [ ] **Step 1: 写失败测试**：用 Task 1 夹具逐事件断言字段、native id、未知字段保留、DLP 脱敏、畸形输入写 gap、超大 payload 截断、incognito 字段缺失标 `not_observed`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现解析与 normalize**，复用 `runtime.ScrubFieldsFor("openclaw", ...)`、`runtime.AppendEventRecord`。
- [ ] **Step 4: 运行**：`go test ./agent/internal/adapter/openclaw/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): normalize OpenClaw observe events"`。

---

## Task 8: 阻断与改写决策

**Files:**
- Modify: `agent/internal/adapter/openclaw/hook.go`
- Modify: `agent/internal/adapter/openclaw/event.go`
- Test: `agent/internal/adapter/openclaw/hook_test.go`

**Interfaces:**
- Produces：`writeDecision(w io.Writer, e BridgeEvent, d runtime.Decision, redacted json.RawMessage) error`
- 决策映射（Task 1 实机校准后冻结）：

| 事件 | 策略结果 | 输出 |
| --- | --- | --- |
| `before_tool_call` | allow / 无规则 | 空对象 `{}` |
| `before_tool_call` | deny | `{"block":true,"blockReason":"..."}` |
| `before_tool_call` | redact，`params` 为对象且可安全改写 | `{"params":{...}}` |
| `before_tool_call` | redact，但无法安全改写 | `{"block":true,"blockReason":"无法安全改写参数"}` |
| `before_agent_run` | deny | `{"outcome":"block","reason":"..."}` |
| `before_agent_run` | 其他 | 空对象 |
| `message_sending` | 若已确认 schema | 按契约输出；未确认则**不注册**该同步点 |
| 其他事件 | 任意 | 空输出（观察） |

- 执行状态：`deny` → `emitted_block`；`redact` → `emitted_rewrite`；无法输出 → `not_applied`，并写 coverage gap。

- [ ] **Step 1: 写失败测试**：覆盖上表；额外覆盖 `params` 非对象、序列化失败、超时、helper 不可用回退、策略 scope 不含 openclaw 时只观察。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**，复用 `runtime.Decide` 与 `runtime.ReplaceRedactionPlaceholders`；只在 `synchronousEventForProduct("openclaw", event)` 为真时输出阻断。
- [ ] **Step 4: 实现插件同步调用**：`before_tool_call`/`before_agent_run` 通过 helper 或子进程获取决策，设置严格超时；超时按 fail-open 并记录 `not_applied`。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/openclaw/ -v`、插件类型检查。
- [ ] **Step 6: 提交**：`git commit -m "feat(agent): enforce OpenClaw tool and agent gates"`。

---

## Task 9: 权限门控与覆盖缺口能力上报

**Files:**
- Modify: `agent/internal/adapter/openclaw/capabilities.go`
- Modify: `agent/internal/adapter/openclaw/config.go`
- Modify: `agent/internal/adapter/openclaw/install.go`
- Test: `agent/internal/adapter/openclaw/capabilities_test.go`

**Interfaces:**
- Produces:
  - `func GateState(home string) GateReport`，字段：`PluginsEnabled`、`PluginAllowed`、`PluginDenied`、`ConversationAccess`、`PromptInjection`、`ChannelIngressCapability`、`VersionSupported`、`State`（`ok`/`disabled`/`not_allowed`/`missing_permission`/`unsupported_version`/`untested_version`/`unknown`）、`Reason`。
  - 能力条目按 GateReport 输出 `supported`/`unsupported`/`unknown`，并给出 reason；安装时若 `plugins.enabled=false` 或 `plugins.deny` 命中，拒绝安装并明确提示。
- 覆盖缺口：incognito、事件缺失、插件被禁用、权限撤销、版本漂移都映射到 `FieldCoverage` 或能力 reason。

- [ ] **Step 1: 写失败测试**：逐项构造配置组合，断言状态与 reason；`allowPromptInjection:false` 时相关能力 `unsupported`；高于已验证版本 `untested_version` 且能力 `unknown`；低于最低支持版本 `unsupported_version`；配置不可读 `unknown`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现** GateReport 与能力映射；安装流程读取同一逻辑，避免两处判断漂移。
- [ ] **Step 4: 运行**：`go test ./agent/internal/adapter/openclaw/ -v`。
- [ ] **Step 5: 提交**：`git commit -m "feat(agent): report OpenClaw hook gating and coverage"`。

---

## Task 10: 端到端验证与验收

**Files:**
- Create: `test/integration/openclaw_adapter_test.go`
- Modify: `docs/architecture/openclaw-adapter-hooks.md`（验收记录）
- Modify: `api/README.md:25`、`docs/architecture/phase-1-implementation-details.md:63`、`agent/CLAUDE.md:39-42`（修正过期描述）

- [ ] **Step 1: 夹具链路测试**：夹具 → `HandleHook` → 断言 spool 记录（`agent_product="openclaw"`、原生事件名、native id、无密钥）与决策输出。
- [ ] **Step 2: 安装往返测试**：临时 home 安装 → 校验插件目录、配置条目、状态文件 → 卸载 → 校验用户内容原样保留。
- [ ] **Step 3: helper 路径测试**：helper 启动时同步决策与本地路径一致；helper 不可用时回退子进程；两者都不可用时记录 `not_applied` 与 gap。
- [ ] **Step 4: 实机验收（macOS 测试机）**：安装 OpenClaw 最新稳定版（当前 2026.10.9）与最新 beta，分别安装 Axivow Agent 与插件；执行一次工具调用与一次消息收发，确认事件到达 Backend、Trace 可见、`before_tool_call` deny 生效、权限缺失时能力显示 blocked 而非安全。
- [ ] **Step 5: 失败路径验收**：插件被禁用、`allowConversationAccess` 缺失、版本高于已验证版本（能力 `unknown` 但可安装）、版本低于最低支持（拒绝安装）、incognito 会话、配置被篡改（`Verify=modified`）、插件崩溃（Gateway 不受影响或影响可恢复）。
- [ ] **Step 6: 全量验证**：`go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent && pnpm --dir frontend build`（若前端有改动）。
- [ ] **Step 7: 提交**：`git commit -m "test: cover OpenClaw adapter end to end"`。

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| Plugin API 标注 experimental，CalVer 高频发布 | 事件名/字段/门控随版本变化，适配器随时失效 | 版本矩阵 + `compat.minGatewayVersion` + 能力探测；未验证版本一律 `unknown`；Task 1 实机基线 |
| 插件运行在 Gateway 进程内，非沙箱 | 插件崩溃/死循环直接影响 OpenClaw；安全产品成为攻击面 | 薄桥接、异常捕获、严格超时、无重依赖；hook 内只做转发 |
| 无外部进程 hook | 无法像 Claude Code 一样用独立进程隔离 | 接受进程内模型；决策逻辑仍由 Go 进程完成 |
| 配置为 JSON5 且 schema 严格 | 直接改写可能丢注释或被拒 | 优先 OpenClaw CLI/加载路径；回退时保留式解析、备份、原子写 |
| 超时不取消 handler | “已超时”但副作用可能已发生 | 记录 `not_applied`/gap，不声称阻断或撤销 |
| 权限门控可被操作员关闭 | 零事件但安装成功 | GateReport 显式上报；安装时提示；不默认视为安全 |
| 事件不重放、incognito 无模型事件 | 审计存在缺口 | 全部映射为 coverage gap；能力 reason 说明 |
| `message_sending` 返回 schema 未确认 | 改写/取消可能无效 | Task 1 实机确认前不注册该同步点 |
| OpenClaw 端点自身高风险（CVE/供应链）【二手】 | 探针所在主机可能已被攻陷 | 不把 OpenClaw 当安全边界；最小采集；凭证脱敏；审计来源标注 |
| 多产品同步语义 | 无 `products` 策略行为变化 | OpenClaw 初期要求显式 `products`；补回归测试 |
| 共享文件所有权 | 与 Codex/Claude 改动冲突 | 按 development-workflow 声明所有权；小步合入 |
| 文档漂移 | 后续实现依据错误 | Task 10 修正 `api/README.md`、`phase-1-implementation-details.md`、`agent/CLAUDE.md` |

**已核实（2026-10-31）：**

1. OpenClaw 稳定版 `2026.10.9`，MIT，Node `>=24.16.0 <25 || >=26.1.0`，默认 `127.0.0.1:18789`。
2. 无外部进程 hook；阻断只能由进程内 typed plugin hooks 实现。
3. 内部目录 hooks 15 个事件、不能阻断；typed plugin hooks 约 41 个事件。
4. `before_tool_call` 支持 block/params/requireApproval；审批超时 fail-closed。
5. 权限门控键名：`plugins.enabled/allow/deny`、`entries.<id>.hooks.allowConversationAccess`、`allowPromptInjection`、`channel-ingress-transform-v1`。
6. 插件 API experimental；插件在 Gateway 进程内、非沙箱。
7. Axivow 事件协议已产品中立，新增 adapter 不需要改 proto/schema。
8. `DefaultAdapters()` 是唯一编译期注册点；`runtime/catalog.go`、`dlp.go`、`surface.go`、`decision.go` 需要登记新产品。

**仍需实机确认（Task 1）：**

1. `plugins.load.paths` 与 `openclaw plugins install ./path` 对 `openclaw.json` 的实际改动与幂等性。
2. JSON5 直接编辑时注释/未知字段的保留行为。
3. 插件进程内访问本机 Axivow helper 的网络与权限行为。
4. `message_sending`/`reply_payload_sending` 的取消/改写真实返回 schema。
5. `before_channel_ingress` 的 capability 声明与 fail-closed 实测。
6. incognito 会话的判定字段与事件缺口表现。

## 交付顺序与并行边界

```text
Task 1 契约冻结与实机基线
  ├─ Task 2 共享注册点 ─┬─ Task 7 事件标准化 ─ Task 8 阻断决策 ─ Task 9 能力门控 ─┐
  ├─ Task 3 adapter 骨架 ───────────────────────────────────────────────────────┤
  ├─ Task 4 资产发现（可与 3 并行，互不改文件）──────────────────────────────────┤
  └─ Task 5 插件与安装 ─ Task 6 helper 批量入口 ────────────────────────────────┴─ Task 10 验收
```

- Task 2 与 Task 4 无依赖，可并行；两者不修改同一文件。
- Task 3 依赖 Task 2 的注册接口；Task 5 依赖 Task 1 的安装结论；Task 6 依赖 Task 5 的信封定义。
- Task 7 依赖 Task 2 与 Task 6；Task 8 依赖 Task 7；Task 9 依赖 Task 7/8。
- Task 10 最后执行；实机验收不可省略。

## 验收标准

- OpenClaw 资产（agents/channels/plugins/skills/MCP/model providers/hooks）能在控制台按产品呈现，未知字段不丢失。
- P0 运行时事件能在 Backend Trace 中按产品、事件名、session、run、tool 正确呈现。
- `before_tool_call` deny 与 `before_agent_run` block 在实机验证中确实阻止对应操作；其他事件只观察。
- `before_tool_call` redact 只在能生成合法 `params` 时改写；否则显式 block，不静默放行。
- 插件/配置安装卸载幂等，保留用户内容；插件被禁用、权限缺失、版本不匹配时安装拒绝或能力显式 blocked，不显示为安全。
- 所有失败路径记录为 `not_applied` 或 coverage gap，不出现“已确认阻断”的错误结论。
- OpenClaw 端点不展示可用的 Kill Switch 能力，控制台不会给出可终止的误导信息。
- 对当前最新 OpenClaw 稳定版与最新 beta 的兼容测试通过；更高版本允许安装并在能力上标 `unknown`。
- `go test ./...`、`go vet ./...`、目标构建与插件类型检查全部通过；macOS 实机验收记录写入契约文档。
