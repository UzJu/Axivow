# AI Security Gateway P0–P3 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Axivow 仓库内交付可自托管、透明代理、支持请求/响应双向安全检测与脱敏的 AI Security Gateway，按 P0–P3 四个阶段完成从代理骨架到增强能力的全部建设。

**Architecture:** 数据面是独立 Go 进程（`cmd/axivow-gateway`），基于 `net/http` + `httputil.ReverseProxy`，检测、脱敏、审计同进程；控制面复用 Backend API 与 PostgreSQL，通过拉取式不可变 Bundle 下发路由、Provider、检测器、规则与配额。协议默认透传，按 Host/Path 识别后做只读提取；流式响应默认策略 A（holdback），敏感路由按 `streamingProfile: strict` 启用全缓冲策略 C。

**Tech Stack:** Go 1.26.10、严格 YAML 配置、`net/http`/`httputil`、OpenAPI 3.1、PostgreSQL 18、pgx/goose、React 19 + TypeScript + Umi Max v4 + Ant Design v6 + ProComponents v3（npm、Biome、Jest）、Docker Engine + Compose v2、Distroless nonroot。

**Spec:** [AI Security Gateway 技术架构](../../architecture/AI-Security-Gateway-Technical-Architecture.md)、[Backend 开发约定](../../../backend/CLAUDE.md)、[部署架构](../../architecture/deployment.md)、[协作约定](../../architecture/development-workflow.md)、[模型端点出口控制设计](../../design/security/2026-11-03-model-endpoint-egress-control.md)。

> **本版修订（7 个 subagent 审计后）**：删除 ClickHouse/MinIO/Redis；未验证的峰值、保留期、容量、EPS 改为待确认假设；T24–T31 移入附录候选；修复 P1 前端依赖、T16 流式字段丢失、M0 时序三个阻断项。

---

## 实现状态（2026-11-03）

- **已交付**：数据面（`backend/cmd/axivow-gateway` + `backend/internal/gateway/{routing,proxy,stream,inspect,protocol,pipeline,auth,quota,trace,events,metrics,audit,server}`）、控制面（`gateway/admin`，挂在 `/api/v1/gateway/`，`/bundles` 用 Bearer 令牌、ETag、ed25519 签名）、迁移 `00045`–`00048`、trace/事件异步写 PostgreSQL（`trace.storage`）、虚拟 Key、严格 YAML 配置；前端 5 个页面（应用、模型与路由、请求、可观测、用量与健康）。
- **已验证**：`go build ./backend/...`、`go vet`、`go test ./backend/internal/gateway/...`、前端 `tsc` / `build` / `vitest`（32 文件 318 用例）、OpenAI 与 Anthropic SSE 端到端脱敏测试、压测桩（32 并发 1s：41,645 请求、0 错误、p50 0.67ms、p99 2.30ms）。
- **本版补充**：trace 记录模型、Token、TTFT 与 inspect/upstream span；审计事件补全应用/模型/状态码；控制台可创建虚拟 Key、查看 trace 详情；新增 `gateway:read`/`gateway:write` 权限并服务端强制。
- **T22C 已实现**：KEK 信封加密（每凭证随机 DEK，AES-256-GCM），凭证存 `gateway_provider_credentials`；网关经 Bearer 服务通道拉取并短 TTL 缓存，按 `authHeader` 注入并剥离客户端原始凭证，拉取失败 502 失败关闭；`scripts/ci/gateway-import-boundary.sh` 保证数据面不链接 pgx。
- **T23 已实现**：按 Key RPM/TPM 令牌桶（`limits.defaultKeyRpm/defaultKeyTpm`），请求前预留、响应后按实际 usage 结算；`quota.ExtractUsage` 覆盖 OpenAI 与 Anthropic。
- **部署演练（2026-11-03）**：Linux 静态二进制在容器内挂载只读配置与 Secret 运行（Docker Hub 不可达，基座临时用本地 `python:3.12-slim`，未产出 distroless 镜像），验证 `/livez`、`/readyz`、Bundle 拉取与验签、Provider 凭证注入且剥离客户端密钥、请求与流式响应脱敏、trace/事件批量 ingest、`--healthcheck`、429 配额。600 rps × 10s：5,986 请求、0 错误、p50 0.43ms、p99 0.97ms（本机 mock 上游）。
- **SDK 回放（2026-11-03）**：OpenAI Python SDK `3.42.1` 与 Anthropic SDK `2.4.0` 流式请求网关，SDK 重组文本为 `[[PII_PHONE_CN]]`，`finish_reason=stop`、`message_stop` 正常；上游分别收到注入的 `Authorization`/`x-api-key`，客户端密钥被剥离，请求正文已脱敏。脚本见 `test/load/gateway/sdk_replay.py`。
- **真实上游验证（2026-11-04）**：网关以虚拟 Key 代理 DeepSeek Anthropic 兼容端点（`https://api.deepseek.com/anthropic`，`deepseek-v4-flash`），Anthropic Python SDK 流式与非流式调用均成功；请求侧脱敏使上游只收到占位符，响应侧脱敏把模型自行生成的手机号替换为 `[[PII_PHONE_CN]]`（新增非流式 JSON 检查路径）；上游凭证由网关注入、客户端密钥被剥离。测试密钥只存在于进程环境与加密存储，未写入仓库或日志。
- **镜像验证（2026-11-04）**：修复 Dockerfile（Backend/Worker CGO、Gateway 静态，运行时 `base-debian12:nonroot`，模块代理可用 build-arg 覆盖），成功构建 `axivow/backend:1.0.0`（151MB）；distroless 容器内 `/livez`、`/readyz`、`--healthcheck`、Bundle 拉取与流式脱敏均通过。
- **OpenAPI**：Gateway 控制台与服务端点已合并进 `api/openapi/axivow.yaml`（`/gateway/*`），不再维护独立契约文件。
- **控制台真实链路（2026-11-04）**：用控制台配置 Provider（DeepSeek，凭证加密存储）、路由与虚拟 Key，发布 Bundle 后由网关转发真实流量；请求记录出现真实应用/Key/模型/延迟/TTFT/流式与 DLP 命中规则（`pii.phone-request`，observe 告警），可观测按 `metadata.user_id` 分会话展示 Token/TTFT/调用链，用量页显示真实统计；敏感数据事件写入 `runtime_events(source='gateway')`。同时修复：无规则时审计不上报、审计缺 Key/应用/模型、非流式响应不脱敏、observe 规则误改正文、`Accept-Encoding` 导致检查被跳过、Key 重启后丢失、事件 ingest 冲突键错误。
- **测试补强（2026-11-04）**：新增 persist（真实 PostgreSQL，83.7%）、ingest 端点、block 响应、tool 参数脱敏、Accept-Encoding、observe 不改正文等测试；前端新增应用/路由/请求/可观测页面测试。Gateway 相关 Go 测试 100 个，前端 36 个测试文件 336 用例全部通过。
- **覆盖补强（2026-11-04，5 个并行 subagent）**：admin 72.9%、persist 83.7%、pipeline 95.6%、server 92.1%、inspect 79.4%、proxy 77.4%；新增 admin PG/HTTP 集成测试、启动/优雅退出/TLS/故障注入、配额结算、ingest 三端点、bench 基准与 run.sh/CI 包装、scripts/gateway/smoke.sh；OpenAPI 已合并进主契约；前端五页按原型校正并新增页面测试。修复：禁用 Key 未落库、/audit?limit=200 被截断、/traces 默认只返回 1 条、无规则 trace 丢模型、指标把 403 记为 200、示例 gateway.yaml 顶部字段导致无法启动。
- **正文捕获与 findings（2026-11-04）**：`trace.captureSample` 按 trace id 确定性采样，敏感决策（block/redact/alert 或命中规则）100% 捕获；只保存脱敏后的请求体，observe/alert 的原始正文不落库；响应体仅对非流式 redact 捕获（流式不额外缓冲）。新增 `gateway_trace_content` 写入与 `GET /gateway/traces/{id}/content`，可观测页「输入输出」「检测与评分」展示真实内容与 findings。迁移编号因并行任务占用改为 `00053`。
- **请求记录与版式（2026-11-04）**：请求记录改为“每个经过网关的请求原样记录”——请求行、请求头、请求体、响应状态/头/正文（单 body 上限 `audit.maxCaptureBytes`），401/429 等鉴权前失败也会记录；内容由 Backend 用 KEK 加密存 `gateway_request_logs`，读取写 `request_log_read` 审计。控制台请求详情展示原文；页面改为全宽，菜单顺序调整为 AI Gateway 在系统管理之前。
- **双接入模式与 Key 分组（2026-11-04）**：路由新增 `authMode: virtual | passthrough`；virtual 校验 Axivow 虚拟 Key 并注入 Provider 凭证，passthrough 保留客户端原始 Header、不注入/不剥离凭证（供已有企业网关接入）。虚拟 Key 增加 `name`/`group` 分类分组并随 Bundle 下发；`allowedModels` 白名单在数据面强制（403 `model_not_allowed`）。应用页重构为「虚拟 Key 接入 / 透传接入」两视图，接入信息明确为 Axivow 网关地址而非模型供应商地址。
- **收尾验证（2026-11-05）**：保留期脚本 `test/integration/gateway_retention_test.sh` 在真实 PostgreSQL 上全部 PASS（幂等建分区、跨天落分区、DROP 过期分区后当日保留、默认分区兜底）并已提交；passthrough 路由真实链路验证通过（不带 Axivow Key、携带客户端 Authorization 的请求经网关转发到 mock 上游返回 200，鉴权被正确跳过）；重新构建 `axivow/backend:1.0.0`（153MB）并在 distroless 容器内验证 `/livez`、`/readyz`、`--healthcheck` 与 Bundle 拉取；`docker compose config` 通过。1 小时 600 rps soak 已重新启动，结果待记录。
- **1 小时 soak 结果（2026-11-05）**：600 rps × 3600s，请求 2,114,070、错误 0，p50 0.51ms / p95 1.22ms / p99 2.70ms，TTFT p99 2.39ms；RSS 峰值 34.3MB、fd 峰值 47，无持续增长。首轮暴露并修复了内存兜底 store 无上限（6 分钟 430MB → 修复后稳定 ~33MB）。结果为 mock 上游的单实例稳定性验证，不等于真实供应商 50M/日容量承诺。
- **真实供应商网络实测（2026-11-05）**：控制台创建 DeepSeek Provider/路由/虚拟 Key，经签名 Bundle 由网关注入凭证转发到 `https://api.deepseek.com/anthropic`（`deepseek-v4-flash`）。修复 `loadgen` 只统计传输错误的问题（非 2xx 计错误，输出状态码分布与首个错误体）后：8 rps × 60s → 479 请求全部 200、0 错误、p50 835ms / p95 1.19s / p99 1.33s；20 rps × 15s → 299 请求全部 200、p50 852ms。流式请求 SSE 事件完整（`message_start` → `content_block_*` → `message_delta` → `message_stop`）。受 600 rpm 配额与真实费用限制，未验证 579 rps 的 50M/日真实供应商容量。
- **性能修复（2026-11-05）**：DLP 增加必需字面量预过滤与规则缓存（真实 33 条 request 规则 4KB 3.24ms→1.66ms）；修正 `MaxLen` 量词低估；流式 Detector 每 delta 单次扫描；无 redact/block 规则时 SSE 不再逐事件重写（observe-only 约 3.4–5 倍提速）；Framer 改缓冲读取（100 事件约 70µs→22µs）；路由精确 host 索引（1000 条约 6µs→70ns）并在 proxy 复用；请求记录按 50 条/200ms 批量上报并由 Backend 用 pgx.Batch 写入（600 rps 实测 5,970/5,971、0 丢弃）；新增按方向捕获上限；trace 元数据与正文批量写入；凭证缓存 singleflight；`/metrics` 增加四类队列丢弃指标；响应方向 alert/observe 命中写入 trace/audit/`runtime_events(direction=response)`（流式结束后一次扫描，超 1MiB 标记截断）。
- **仍未覆盖**：真实供应商网络下的 50M 请求/日容量与成本；风险评分仍无数据源；原型平台壳与部分数据字段差异保留。
- **验证口径**：600 rps、5,986 请求、0 错误、p99 0.97ms 是本机 mock 上游的单实例结果，不代表真实供应商网络下的生产容量。

---

## Global Constraints

以下约束适用于每一个任务，任务说明中不再重复。违反任意一条即视为任务未完成。

- Go 基线为 **1.26.10**；根 `go.mod` 使用 `go 1.26.0` + `toolchain go1.26.10`。新增依赖前必须说明用途、许可证与三平台兼容性。
- Axivow 自身配置**只来自严格校验的 YAML 文件**，通过 `--config` 指定；禁止 `os.Getenv`、dotenv、`${VAR}` 插值和容器 `environment:` 注入。未知字段、缺失必填项、越界值必须启动失败。
- YAML 不存密钥原文，只存 Secret 文件/凭证存储引用。日志、错误、审计、指标标签中禁止出现明文 Provider Key、API Key、会话密钥、完整 PII。
- Gateway 是**可选独立入口**，与 Backend 同源码、同 OCI 镜像、不同命令；数据面**不得在同步路径访问 PostgreSQL**。
- 首阶段检测只承诺**规则类**：RE2 正则、校验位（Luhn / 手机号数字 / 身份证校验）、Aho-Corasick 词典、熵检测。NER 与语义注入在 P3 作为实验能力，默认关闭。
- 复用 `backend/internal/dlp` 的 `Detector`/`ValidateDetectors`/`MergeBuiltins` 与 `backend/internal/assessment/secrets` 的规则，不新建第二套规则格式。
- 以下缓冲、并发与超时默认值是**可调假设**，不是实测结论；M0b 与压测后必须复核并记录在 `configs/gateway.yaml`：
  - strict 缓冲 8MiB、独立并发 32（隐含约 256MiB/实例，待压测确认）。
  - 请求体 32MiB、可检测请求体 2MiB、非流式响应缓冲 4MiB、单 SSE 事件 1MiB。
  - 检测超时 80ms（架构文档给的是 20–80ms 分级，首版取 80ms 是假设）。
  - 并发闸门 2000、审计队列 10000、批量 500、flush 2s 均为占位默认值。
- 数据面二进制不得依赖数据库驱动：`go list -deps ./backend/cmd/axivow-gateway` 不包含 `pgx`；Key、凭证、token 映射通过 Bundle 或控制面 API 获取。
- 禁止使用 git worktree；所有开发、测试、提交在当前工作目录完成。
- 规模输入：**5,000 万请求/日（你已确认）**。峰值 RPS、原始 trace 保留期、聚合保留期均为**待确认假设**：正文按 7 天原始 / 90 天聚合规划，实际值由你确认；峰值由压测标定。
- 存储方案是**待 POC 验证的设计建议**：PostgreSQL 按日分区 + 小时/分钟预聚合。若 3.5 亿行（50M×7 天，算术推导）下有界查询达不到目标，先评估索引、只读副本、归档，不引入第二套存储。
- 不引入 ClickHouse、MinIO/对象存储、Kafka、Redis。
- 文件所有权遵守 `docs/architecture/development-workflow.md`：共享 `api/`、`go.mod`、根级配置由集成负责人单写；每任务只修改自己列出的文件。
- 修改 `api/openapi/` 后必须运行仓库的 oapi-codegen 与 `cd frontend && npm run openapi`，生成物一并提交；不得手改 `src/services/ant-design-pro/`。
- 每个任务合入前必须执行其"验证"中的命令，并如实报告结果；未运行的检查不得报告通过。
- 不以健康检查成功、编译成功或单测通过冒充端到端能力；未实现的能力在代码、API 和文档中显式标注。

## 范围来源（区分用户要求与计划补充）

**用户明确要求（必须交付）**：

- 透明反向代理、SSE 透传、主流协议兼容、请求/响应双向检测与脱敏、阻断、审计。
- 复用现有 DLP/密钥规则；首阶段只承诺规则类检测。
- 现有 AI Gateway 菜单的四个占位页 + 新增可观测页；Langfuse 式 trace。
- Gateway 敏感数据告警并入现有「敏感数据事件」。
- 5,000 万请求/日；正文采样用户可选、默认 20%；分页最多 200 页并支持按时间定位。
- 不引入 ClickHouse；不引入未要求的基础设施。

**实现必需（计划补充，不是新产品能力）**：

- T0 基准工具、配置/Bundle/审计队列/指标、虚拟 Key、配额、trace 存储、测试与部署。
- M0a/M0b 拆分、T22K/T22C 拆分、SDK/安全测试、import 边界检查、TLS 热更新。
- PostgreSQL 分区 + 预聚合、7 天原始 / 90 天聚合、单页 200 / 200 页上限。

**可选增强（尚未确认，不承诺排期；开工前逐项确认）**：

- T25 L2 NER（实验能力，默认关闭）。
- T26 Gemini、T27 Azure/兼容厂商、T28 WebSocket（协议矩阵扩展）。
- T29 多副本与配额分摊。
- T31 灰度/回滚。
- T24 例外机制。
- T30 控制台的灰度状态、健康详情、接入引导。

**明确不引入**：ClickHouse、MinIO/对象存储、Kafka、Redis、Envoy/Higress。

### 待确认假设（本文不作为承诺）

| 假设 | 当前处理 | 需要确认 |
| --- | --- | --- |
| 峰值 RPS | 不写具体值，按压测标定 | 你 / 运维 |
| 原始 trace 保留 7 天、聚合 90 天 | 建议值，可配置 | 你 / 合规 |
| 正文捕获默认关闭 | 产品建议，最终由租户策略决定 | 你 |
| 单 trace 1–2 KB、正文 4 KB | 估算，仅用于容量规划 | POC 采样 |
| PostgreSQL 3.5 亿行下查询延迟 | 设计目标，必须 POC | POC |
| 写入 EPS 目标 | 不写死，压测后确定 | POC |
| 检测超时 80ms、并发 2000、轮询 15s | 占位默认值，待校准 | POC / 部署评审 |
| 正文采样选项 10/20/50/100/仅高风险 | 默认 20% 已确认，其余为实现建议 | 你 |
| 敏感事件 `source=gateway`、`endpoint_id` 可空 | 实现建议，用于并入现有列表 | 你 / Backend |

## Review Focus

1. **SSE 被破坏导致 SDK 报错**：任何流式路径的改动都必须通过 `stream` 包的 framer 测试与 `test/integration/gateway` 的 SDK 回放（T5、T16–T19）。
2. **敏感数据进入日志/审计**：审计结构体不得包含正文字段；证据只存掩码值（T7、T15）。
3. **租户/Key 越权**：虚拟 Key 绑定租户，Bundle 按租户编译，审计查询按组织校验（T22K、T22C）。
4. **observe 被误当成 block 或反之**：`would_block`/`would_redact` 与真实动作必须分开记录（T12）。
5. **strict 模式内存叠加**：8MiB × 并发，必须独立限流（T19）。
6. **控制面故障导致数据面不可用**：必须使用 last-known-good，失败语义可配置（T6）。
7. **前端重复建页或技术栈错误**：只替换 `/gateway` 下四个 `planned` 组件并新增一个可观测页；框架是 Umi Max v4 + antd v6 + npm，不是 Vite/pnpm（T14F、T24F）。
8. **数据面偷偷依赖数据库**：任何 `gateway` 数据面包 import `pgx` 或直连 PostgreSQL 都视为失败（T21、T22C）。

## 阶段总览

| 阶段 | 任务 | 周期（估） | 交付 | 退出标准 |
| --- | --- | --- | --- | --- |
| **P0 代理骨架** | T0–T7 | 3–4 周 | 透传代理、SSE、配置、Bundle、审计、指标 | 官方 SDK 直连可用；SSE 不中断；M0b 网关开销报告 |
| **P1 请求侧防护** | T8–T15、T14F、T22K | 4–5 周 | 协议提取、规则检测、请求脱敏、审计查询、虚拟 Key、应用与接入页 | OpenAI/Anthropic 请求检测可用；observe/block/redact 正确 |
| **P2 响应侧与治理** | T16–T23、T22C、T24T、T24S、T24F | 6–8 周 | 流式检测/脱敏、阻断、严格模式、配额、凭证、trace 存储、敏感事件整合、四个页面 | 流式脱敏通过 SDK 测试；阻断与严格模式语义正确 |
| **P3 交付收尾** | T32–T33 | 2–3 周 | 压测/soak、部署与运维 | 基准与 soak 达标；部署演练通过 |

总计约 **15–20 周**（不含 POC 评审、客户环境验证与返工）。这是按 3–4 名工程师并行、任务依赖不返工的估算，不是承诺；1–2 人需按比例放大。

## 前端信息架构与交付节奏

仓库**已有** AI Gateway 一级菜单和四个 `./planned` 页面骨架，另需新增「可观测」页；不新建一级菜单：

| 路径 | 页面 | 当前状态 | 本计划要做的事 |
| --- | --- | --- | --- |
| `/gateway/apps` | 应用与接入 | 占位 | 虚拟 Key、应用、接入地址、部署状态 |
| `/gateway/routes` | 模型与路由 | 占位 | Provider、路由、`streamingProfile`、限流 |
| `/gateway/requests` | 请求记录 | 占位 | 安全决策审计：请求元数据、决策、命中规则、掩码证据 |
| `/gateway/observability` | 可观测 | 新增 | Langfuse 式 trace：会话分组、调用链、输入输出、Token、评分 |
| `/gateway/usage` | 用量与健康 | 占位 | 用量、Token/成本、延迟分解、检测覆盖、流水线健康 |

约束（来自 `docs/design/interaction-and-data-contracts.md` 与 `frontend/CLAUDE.md`）：

1. **不新建一级菜单、不另起一套 Gateway 页面**；四个占位组件替换，另新增一个可观测页。
2. Gateway 未部署时，页面必须显示"未接入/无流量"，不得展示伪造的请求或健康数据。
3. 只记录**实际经过网关**的请求；不把端点观测混进 Gateway 请求记录。
4. 策略编辑不放在 Gateway 菜单：沿用「安全防护」下的规则配置与发布入口，Gateway 页面只提供跳转。
5. `/protection/model-access`（模型访问控制）是端点出口控制，不是 Gateway；两者在文案上必须区分。
6. 前端框架是 **Umi Max v4 + antd v6 + ProComponents v3 + npm**；不是 Vite/pnpm 多包结构。写任何 antd 组件前必须 `npx antd info <Component>`，提交前 `npm run lint`、`npx antd lint ./src`、`npm run build` 全部通过。
7. 原 `/runtime/observability` 是否迁移到 `/gateway/observability`、旧页面是否删除，**尚未确认**；开工前需你决定。端点 Agent 的采集覆盖仍留在终端详情的「发现覆盖」。

前端分三批交付，与后端能力同步，不集中到最后：

| 批次 | 阶段 | 页面 | 依赖 |
| --- | --- | --- | --- |
| 第一批 | P1 | `/gateway/apps` | T14、T15、T22K |
| 第二批 | P2 | `/gateway/requests`、`/gateway/routes`、`/gateway/observability`、`/gateway/usage` | T15、T22C、T23、T24T、T24S |
| 候选 | 未排期 | 灰度状态、健康详情、接入引导、例外管理 | 见附录；未确认前不排期 |

## 里程碑与评审门

| 里程碑 | 时点 | 评审内容 | 不通过的处理 |
| --- | --- | --- | --- |
| **M0a 直连基线** | T0 完成 | 直连 Mock 的 p50/p99、RSS、压测器自身开销 | 调整压测工具或环境 |
| **M0b 网关开销** | T5 完成 | 经网关的 ΔTTFT、p99、SSE 完整性、RSS | 回到设计调整缓冲/规则策略 |
| **M1 骨架** | T7 完成 | 透传正确性、SSE、Bundle 热更新、审计不丢 | 不进入 P1 |
| **M2 请求侧** | P1 结束（T14F 后） | 协议提取准确率、误报样本、改写合法性、应用与接入页 | 不进入 P2 |
| **M3 响应侧** | P2 结束（T24F 后） | 流式脱敏 SDK 兼容、阻断语义、严格模式、四个页面 | 不进入 P3 |
| **M4 交付** | T33 完成 | 压测/soak、控制台、部署演练 | 不出交付版本 |

## 实施顺序与并行边界

```text
T0 POC
 └─ T1 配置 ─ T2 服务 ─ T3 路由 ─ T4 代理 ─ T5 SSE
                                      └─ T6 Bundle ─ T7 审计/指标
                                                       │
P1: T8 协议框架 ─ T9 Anthropic ─ T10 Responses          │
     T11 规则编译 ─ T12 评估 ─ T13 改写 ─ T15 审计+查询   │
     T14 策略 API（依赖 T6）── T14F 应用页                │
     T22K 虚拟 Key（依赖 T6）                             │
                                                       ▼
P2: T16 事件模型 ─ T17 流式检测 ─ T18 流式脱敏 ─ T19 阻断/严格
     T20 Tool Calls ─ T21 会话映射
     T22C 凭证 ─ T23 配额 ─ T24T Trace ─ T24S 敏感事件 ─ T24F 前端四页
                                                       ▼
P3: T32 压测  T33 部署（候选能力见附录：候选能力）
```

并行建议：

- P0 内 T1→T2→T3→T4 串行；T5、T6、T7 可在 T4 接口稳定后并行。
- P1 内 T8/T9/T10 可按协议并行（不同文件）；T11→T12→T13 串行；T14、T15 可并行。
- P2 内 T16→T17→T18/T19 串行；T20、T21、T22C、T23 在 T18 接口稳定后可并行。
- P3 只保留 T32/T33；T25–T31 属于候选能力，未确认前不排期（见附录：候选能力）。

## 文件结构总览

```text
backend/
├── cmd/axivow-gateway/main.go
└── internal/gateway/
    ├── config/          # 配置类型、严格解析、校验
    ├── server/          # HTTP 生命周期、middleware、健康检查
    ├── routing/         # Host/Path 匹配、Provider 选择
    ├── proxy/           # ReverseProxy、Transport、超时
    ├── stream/          # SSE framer、检测器、事件改写
    ├── protocol/        # openai/ anthropic/ gemini/ 提取与重建
    ├── inspect/         # 规则编译、预过滤、评估
    ├── redact/          # 算子、token 映射
    ├── policy/          # Bundle 拉取、签名、热更新、编译
    ├── audit/           # 审计事件、队列、批量写
    ├── metrics/         # 指标
    ├── auth/            # 虚拟 Key、租户解析
    ├── upstream/        # 凭证、Provider 头注入
    ├── quota/           # RPM/TPM/预算
    └── admin/           # 控制面领域：Key/Provider/策略编译
```

测试与集成：

- 单测与代码同目录：`*_test.go`。
- 集成：`test/integration/gateway/`，使用合成数据与 Mock 上游。
- 基准：`backend/internal/gateway/...` 下的 `Benchmark*`；端到端压测工具放 `test/load/gateway/`。

前端（沿用现有 Ant Design Pro 工程，不新建应用）：

```text
frontend/
├── config/routes.ts                    # 已存在 /gateway 四页，替换 ./planned 组件
└── src/
    ├── pages/gateway/
    │   ├── apps/                       # 应用与接入
    │   ├── routes/                     # 模型与路由
    │   ├── requests/                   # 请求记录
    │   ├── observability/              # 可观测（从运行时安全迁入并重构）
    │   └── usage/                      # 用量与健康
    └── services/axivow/gateway.ts      # API 类型与请求函数（非生成代码）
```

---
## P0：代理骨架（T0–T7）

P0 的目标是"可用的透明代理"，不做任何内容检测。退出时官方 SDK 应能无感通过网关，SSE 不被缓冲，控制面停机不影响转发。

---

### T0：POC 基准工具

**目标**：在任何业务代码之前，先能测量网关开销。

**依赖**：无。

**文件**
- Create: `test/load/gateway/mockupstream/handler.go`（package mockupstream，可被测试导入）
- Create: `test/load/gateway/mockupstream/cmd/main.go`
- Create: `test/load/gateway/loadgen/main.go`
- Create: `test/load/gateway/README.md`
- Test: `test/load/gateway/mockupstream/handler_test.go`

**接口**
- Consumes: 无。
- Produces: `mockupstream.New(Config) http.Handler`（library）与两个可执行程序；`loadgen.Result{Count, P50, P95, P99, TTFT P50/P99, Errors, Reused int64}`。

**步骤**

- [ ] **Step 1：写 Mock 上游的失败测试**

`handler_test.go` 启动 Mock 上游（`httptest`），请求 3 个 SSE 事件，断言收到的字节包含 3 个 `data:` 与一个 `[DONE]`：

```go
func TestMockUpstreamEmitsSSE(t *testing.T) {
    srv := mockupstream.New(mockupstream.Config{Tokens: 3, Interval: time.Millisecond})
    ts := httptest.NewServer(srv)
    defer ts.Close()
    resp, err := http.Post(ts.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"stream":true}`))
    if err != nil { t.Fatal(err) }
    body, _ := io.ReadAll(resp.Body)
    if got := strings.Count(string(body), "data: "); got < 4 {
        t.Fatalf("want >=4 data lines, got %d: %s", got, body)
    }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./test/load/gateway/loadgen/ -run TestMockUpstreamEmitsSSE -v
```

预期：编译失败，`mockupstream` 未定义。

- [ ] **Step 3：实现 Mock 上游**

```go
package mockupstream

type Config struct {
    Delay    time.Duration // 首字节前延迟
    Tokens   int
    Interval time.Duration
    BodySize int
    ErrAt    int // 第 N 个事件后返回 500；0 表示不注入
}

func New(cfg Config) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        time.Sleep(cfg.Delay)
        fl, _ := w.(http.Flusher)
        w.Header().Set("Content-Type", "text/event-stream")
        w.WriteHeader(http.StatusOK)
        if fl != nil { fl.Flush() }
        for i := 0; i < cfg.Tokens; i++ {
            if cfg.ErrAt > 0 && i == cfg.ErrAt {
                http.Error(w, `{"error":{"message":"injected"}}`, http.StatusInternalServerError)
                return
            }
            fmt.Fprintf(w, "data: {\"i\":%d,\"t\":%d}\n\n", i, time.Now().UnixNano())
            if fl != nil { fl.Flush() }
            time.Sleep(cfg.Interval)
        }
        fmt.Fprint(w, "data: [DONE]\n\n")
        if fl != nil { fl.Flush() }
    })
}
```

- [ ] **Step 4：实现压测器**

要求（代码放 `loadgen/main.go`）：

- 开放模型：`-rate` 每秒请求数，`-duration`，`-concurrency` 上限。
- 每 goroutine 独立 `http.Client`，`Transport.MaxIdleConnsPerHost=64`。
- `httptrace` 记录 `GotConnInfo.Reused` 与 `GotFirstResponseByte`。
- 逐行读到 `data: [DONE]` 才算完成。
- 结果输出 JSON：`{"count":...,"p50_ms":...,"p95_ms":...,"p99_ms":...,"ttft_p50_ms":...,"ttft_p99_ms":...,"errors":...,"reused":...}`。
- 不引入第三方压测库。

- [ ] **Step 5：运行并生成基线**

```bash
go run ./test/load/gateway/mockupstream/cmd -addr :9080
go run ./test/load/gateway/loadgen -url http://127.0.0.1:9080/v1/chat/completions -rate 200 -duration 30s
```

把结果写入 `test/load/gateway/README.md`，明确标注"直连 Mock 基线，非网关开销"。

- [ ] **Step 6：提交**

```bash
git add test/load/gateway
git commit -m "test(gateway): add mock upstream and SSE load generator"
```

**验证**：`go test ./test/load/gateway/...` 通过；README 中有可复现命令与基线数据。

**风险**：压测器自身成为瓶颈。要求 Mock 与压测器 CPU <70%，否则降低 rate 或分机。

---

### T1：配置与进程入口

**目标**：网关能按严格 YAML 启动，错误配置立即失败。

**依赖**：T0。

**文件**
- Create: `backend/internal/gateway/config/config.go`
- Create: `backend/internal/gateway/config/config_test.go`
- Create: `backend/cmd/axivow-gateway/main.go`
- Create: `configs/gateway.yaml`（完整示例，含所有可选段的注释）

**接口**
- Produces:
  - `config.Load(path string) (config.Config, error)`
  - `config.Config` 字段：`Listen{Address, TLS{CertFile,KeyFile}}`、`ControlPlane{BaseURL, TokenFile, BundlePublicKeyFile, PollInterval, MaxStaleness}`、`Secrets{KEKFile}`、`Limits{...}`、`Timeouts{...}`、`FailureMode{Request, Response}`、`Audit{...}`、`Trace{ContentRetentionDays, CaptureSample, RollupRetentionDays}`。
  - `CaptureSample` 取值：`10%|20%|50%|100%|high_risk_only`，默认 `20%`。

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestLoadRejectsUnknownField(t *testing.T) {
    p := writeTemp(t, "listen:\n  address: \":8443\"\nunknownKey: 1\n")
    if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "unknownKey") {
        t.Fatalf("want unknown field error, got %v", err)
    }
}

func TestLoadRejectsMissingAddress(t *testing.T) {
    p := writeTemp(t, "listen: {}\n")
    if _, err := Load(p); err == nil {
        t.Fatal("want error for missing listen.address")
    }
}

func TestLoadAppliesDefaults(t *testing.T) {
    c, err := Load(writeTemp(t, validYAML))
    if err != nil { t.Fatal(err) }
    if c.Limits.MaxInspectBodyBytes != 2<<20 { t.Fatalf("inspect limit = %d", c.Limits.MaxInspectBodyBytes) }
    if c.Limits.MaxConcurrentStrict != 32 { t.Fatalf("strict concurrency = %d", c.Limits.MaxConcurrentStrict) }
    if c.Trace.CaptureSample != "20%" { t.Fatalf("capture sample = %s", c.Trace.CaptureSample) }
}

func TestLoadRejectsInvalidCaptureSample(t *testing.T) {
    p := writeTemp(t, validYAMLWith("trace:\n  captureSample: \"30%\"\n"))
    if _, err := Load(p); err == nil { t.Fatal("want invalid capture sample error") }
}

// 测试 helper（同文件）
func writeTemp(t *testing.T, body string) string {
    t.Helper()
    p := filepath.Join(t.TempDir(), "gateway.yaml")
    if err := os.WriteFile(p, []byte(body), 0o600); err != nil { t.Fatal(err) }
    return p
}
const validYAML = `
listen: { address: ":8443" }
controlPlane:
  baseURL: "https://backend.internal"
  tokenFile: "/etc/axivow/secrets/control-token"
  bundlePublicKeyFile: "/etc/axivow/secrets/bundle.pub"
limits:
  maxRequestBodyBytes: 33554432
  maxInspectBodyBytes: 2097152
  maxResponseBufferBytes: 4194304
  maxStrictBufferBytes: 8388608
  maxConcurrentStrict: 32
  maxSSEEventBytes: 1048576
  maxConcurrentRequests: 2000
failureMode: { request: open, response: open }
audit: { queueSize: 10000, batchSize: 500, flushInterval: 2s }
`
func validYAMLWith(extra string) string { return validYAML + extra }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/config/ -v
```

预期：包不存在或 `Load` 未定义。

- [ ] **Step 3：实现**

```go
package config

func Load(path string) (Config, error) {
    data, err := os.ReadFile(path)
    if err != nil { return Config{}, fmt.Errorf("读取配置 %s: %w", path, err) }
    dec := yaml.NewDecoder(bytes.NewReader(data))
    dec.KnownFields(true)
    var c Config
    if err := dec.Decode(&c); err != nil { return Config{}, fmt.Errorf("解析配置: %w", err) }
    c.applyDefaults()
    if err := c.Validate(); err != nil { return Config{}, err }
    return c, nil
}

func (c *Config) Validate() error {
    if strings.TrimSpace(c.Listen.Address) == "" { return errors.New("listen.address 必填") }
    if c.ControlPlane.BaseURL == "" { return errors.New("controlPlane.baseURL 必填") }
    if c.ControlPlane.TokenFile == "" { return errors.New("controlPlane.tokenFile 必填") }
    if c.Limits.MaxInspectBodyBytes > c.Limits.MaxRequestBodyBytes {
        return errors.New("maxInspectBodyBytes 不能大于 maxRequestBodyBytes")
    }
    if c.Limits.MaxConcurrentRequests <= 0 { return errors.New("maxConcurrentRequests 必须大于 0") }
    for name, v := range map[string]string{"request": c.FailureMode.Request, "response": c.FailureMode.Response} {
        if v != "open" && v != "closed" { return fmt.Errorf("failureMode.%s 必须是 open 或 closed", name) }
    }
    return nil
}
```

`main.go` 只做：解析 `--config` → `config.Load` → 构造 logger → 启动 server（T2）。**不得**读取任何环境变量。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/config/ -v
go vet ./backend/internal/gateway/config/ ./backend/cmd/axivow-gateway/
```

预期：PASS。

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/config backend/cmd/axivow-gateway
git commit -m "feat(gateway): strict YAML config and process entry"
```

**验收**：未知字段、缺字段、越界值均启动失败；默认值与架构文档一致。

---

### T2：HTTP 服务、中间件与生命周期

**目标**：提供 `livez`/`readyz`、panic 恢复、优雅关闭。

**依赖**：T1。

**文件**
- Create: `backend/internal/gateway/server/server.go`
- Create: `backend/internal/gateway/server/server_test.go`
- Create: `backend/internal/gateway/server/tls.go`
- Create: `backend/internal/gateway/server/tls_test.go`
- Create: `backend/internal/gateway/server/testdata/cert.pem`、`key.pem`（测试证书）

**接口**
- Produces:
  - `server.New(cfg config.Config, handler http.Handler, log *slog.Logger) *Server`
  - `(*Server).Handler() http.Handler`
  - `(*Server).Run(ctx context.Context) error`（收到 ctx 取消后 Shutdown，超时 60s）
  - `(*Server).SetReady(bool)`
  - `server.NewTLSReloader(certFile, keyFile string) (*TLSReloader, error)`；`GetCertificate` 原子热更新

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestLivezAlwaysOK(t *testing.T) {
    s := New(config.Config{}, http.NotFoundHandler(), slog.Default())
    rec := httptest.NewRecorder()
    s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
    if rec.Code != 200 { t.Fatalf("livez = %d", rec.Code) }
}

func TestReadyzReflectsState(t *testing.T) {
    s := New(config.Config{}, http.NotFoundHandler(), slog.Default())
    rec := httptest.NewRecorder()
    s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
    if rec.Code != 503 { t.Fatalf("want 503 before ready, got %d", rec.Code) }
    s.SetReady(true)
    rec = httptest.NewRecorder()
    s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
    if rec.Code != 200 { t.Fatalf("want 200 after ready, got %d", rec.Code) }
}

func TestPanicRecovered(t *testing.T) {
    h := recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }), slog.Default())
    rec := httptest.NewRecorder()
    h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
    if rec.Code != 500 { t.Fatalf("want 500, got %d", rec.Code) }
}

func TestTLSReloaderPicksUpNewCert(t *testing.T) {
    r, err := NewTLSReloader("testdata/cert.pem", "testdata/key.pem")
    if err != nil { t.Fatal(err) }
    first, _ := r.GetCertificate(&tls.ClientHelloInfo{})
    // 替换 testdata 证书后调用 Reload，断言 SerialNumber 变化
    if err := r.Reload(); err != nil { t.Fatal(err) }
    second, _ := r.GetCertificate(&tls.ClientHelloInfo{})
    if first.Leaf.SerialNumber.Cmp(second.Leaf.SerialNumber) == 0 { t.Fatal("cert not reloaded") }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/server/ -v
```

- [ ] **Step 3：实现**

```go
func (s *Server) Handler() http.Handler {
    mux := http.NewServeMux()
    mux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
    mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
        if !s.ready.Load() { http.Error(w, "not ready", http.StatusServiceUnavailable); return }
        w.WriteHeader(http.StatusOK)
    })
    mux.Handle("/", s.handler)
    return recoverMiddleware(mux, s.log)
}

func recoverMiddleware(next http.Handler, log *slog.Logger) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        defer func() {
            if v := recover(); v != nil {
                log.Error("panic", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
                http.Error(w, `{"error":{"message":"internal_error"}}`, http.StatusInternalServerError)
            }
        }()
        next.ServeHTTP(w, r)
    })
}
```

`Run` 使用 `http.Server{ReadHeaderTimeout: 10s, WriteTimeout: 0}`，`Shutdown` 超时 60s。

- [ ] **Step 4：运行测试与 vet**

```bash
go test ./backend/internal/gateway/server/ -v
go vet ./backend/internal/gateway/server/
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/server
git commit -m "feat(gateway): server lifecycle, health checks and panic recovery"
```

**验收**：`readyz` 在 Bundle 加载前返回 503；panic 不导致进程退出；Shutdown 有超时上限；TLS 证书可在不停机的情况下热更新。

---

### T3：路由与上游解析

**目标**：按 Host/Path 匹配路由，未命中返回 404，不做隐式转发。

**依赖**：T2。

**文件**
- Create: `backend/internal/gateway/routing/routing.go`
- Create: `backend/internal/gateway/routing/routing_test.go`

**接口**
- Produces:
  - `routing.Route{Hosts, Paths []string; Protocol, Provider, StreamingProfile string}`
  - `routing.New([]Route) (*Router, error)`
  - `(*Router).Match(host, path string) (Route, bool)`

匹配规则（必须写进测试）：

1. Host 精确匹配或 `*.example.com` 后缀匹配；大小写不敏感，忽略端口。
2. Path 按段前缀匹配：`/v1/chat` 匹配 `/v1/chat` 与 `/v1/chat/xxx`，不匹配 `/v1/chatx`。
3. 最长 Path 优先；同长度按声明顺序。
4. 未命中返回 `false`。

- [ ] **Step 1：写表驱动测试**

```go
func TestMatch(t *testing.T) {
    r, err := New([]Route{
        {Hosts: []string{"api.openai.com"}, Paths: []string{"/v1/chat"}, Protocol: "openai", Provider: "openai"},
        {Hosts: []string{"*.example.com"}, Paths: []string{"/v1/messages"}, Protocol: "anthropic", Provider: "internal"},
    })
    if err != nil { t.Fatal(err) }
    cases := []struct{ host, path string; ok bool; provider string }{
        {"api.openai.com:443", "/v1/chat/completions", true, "openai"},
        {"API.OPENAI.COM", "/v1/chat", true, "openai"},
        {"api.openai.com", "/v1/chatx", false, ""},
        {"llm.example.com", "/v1/messages", true, "internal"},
        {"example.com", "/v1/messages", false, ""},
        {"unknown", "/v1/chat", false, ""},
    }
    for _, c := range cases {
        got, ok := r.Match(c.host, c.path)
        if ok != c.ok || (ok && got.Provider != c.provider) {
            t.Errorf("%s %s: got (%v,%v), want (%v,%s)", c.host, c.path, got, ok, c.ok, c.provider)
        }
    }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/routing/ -v
```

- [ ] **Step 3：实现**

```go
type compiledRoute struct {
    route Route
    hosts []hostMatcher
    paths []string
}

func (r *Router) Match(host, path string) (Route, bool) {
    host = normalizeHost(host)
    var best Route
    bestLen := -1
    for _, cr := range r.routes {
        if !cr.matchHost(host) { continue }
        for _, p := range cr.paths {
            if pathMatch(p, path) && len(p) > bestLen {
                best, bestLen = cr.route, len(p)
            }
        }
    }
    return best, bestLen >= 0
}

func pathMatch(prefix, path string) bool {
    if !strings.HasPrefix(path, prefix) { return false }
    return len(path) == len(prefix) || path[len(prefix)] == '/'
}
```

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/routing/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/routing
git commit -m "feat(gateway): host and path routing"
```

**验收**：未命中不转发；`/v1/chatx` 不被误匹配。

---

### T4：反向代理与传输层

**目标**：透传请求/响应，支持 SSE 立即 flush，超时与取消正确。

**依赖**：T3。

**文件**
- Create: `backend/internal/gateway/proxy/proxy.go`
- Create: `backend/internal/gateway/proxy/proxy_test.go`

**接口**
- Consumes: `routing.Router`。
- Produces:
  - `proxy.NewTransport(config.Timeouts, config.Limits) *http.Transport`
  - `proxy.Handler(router *routing.Router, resolve func(providerID string) (*url.URL, bool), tr http.RoundTripper) http.Handler`

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestPassthroughPreservesRequestAndStreams(t *testing.T) {
    var gotPath, gotBody string
    upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        gotPath = r.URL.RequestURI()
        b, _ := io.ReadAll(r.Body)
        gotBody = string(b)
        w.Header().Set("Content-Type", "text/event-stream")
        w.WriteHeader(200)
        fmt.Fprint(w, "data: one\n\n")
        w.(http.Flusher).Flush()
        fmt.Fprint(w, "data: [DONE]\n\n")
    }))
    defer upstream.Close()
    u, _ := url.Parse(upstream.URL)
    r, _ := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1/chat"}, Provider: "p"}})
    h := Handler(r, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}))

    req := httptest.NewRequest(http.MethodPost, "http://gw.local/v1/chat?x=1", strings.NewReader(`{"a":1}`))
    rec := httptest.NewRecorder()
    h.ServeHTTP(rec, req)

    if gotPath != "/v1/chat?x=1" { t.Fatalf("path = %s", gotPath) }
    if gotBody != `{"a":1}` { t.Fatalf("body = %s", gotBody) }
    if !strings.Contains(rec.Body.String(), "data: [DONE]") { t.Fatalf("stream broken: %s", rec.Body.String()) }
}

func TestUnknownRoute404(t *testing.T) { /* 断言 404 且不调用上游 */ }

func TestUpstreamTimeout504(t *testing.T) { /* 上游 sleep > ResponseHeaderTimeout，断言 504 */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/proxy/ -v
```

- [ ] **Step 3：实现**

```go
func NewTransport(t config.Timeouts, l config.Limits) *http.Transport {
    return &http.Transport{
        DialContext:           (&net.Dialer{Timeout: t.UpstreamDial, KeepAlive: 30 * time.Second}).DialContext,
        TLSHandshakeTimeout:   t.UpstreamTLSHandshake,
        ResponseHeaderTimeout: t.UpstreamResponseHeader,
        IdleConnTimeout:       90 * time.Second,
        MaxIdleConns:          512,
        MaxIdleConnsPerHost:   64,
        MaxConnsPerHost:       128,
        ForceAttemptHTTP2:     true,
        DisableCompression:    true,
    }
}

func Handler(router *routing.Router, resolve func(string) (*url.URL, bool), tr http.RoundTripper) http.Handler {
    rp := &httputil.ReverseProxy{
        Transport: tr,
        Rewrite: func(pr *httputil.ProxyRequest) {
            target := pr.In.Context().Value(targetKey{}).(*url.URL)
            pr.SetURL(target)
            pr.Out.Host = target.Host
        },
        FlushInterval: -1,
        ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
            status := http.StatusBadGateway
            if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) { status = http.StatusGatewayTimeout }
            w.Header().Set("Content-Type", "application/json")
            w.WriteHeader(status)
            fmt.Fprintf(w, `{"error":{"message":"upstream_error","code":"%s"}}`, http.StatusText(status))
        },
    }
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        route, ok := router.Match(r.Host, r.URL.Path)
        if !ok { writeJSONError(w, http.StatusNotFound, "no_route"); return }
        target, ok := resolve(route.Provider)
        if !ok { writeJSONError(w, http.StatusBadGateway, "unknown_provider"); return }
        r = r.WithContext(context.WithValue(r.Context(), targetKey{}, target))
        rp.ServeHTTP(w, r)
    })
}
```

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/proxy/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/proxy
git commit -m "feat(gateway): transparent reverse proxy with SSE flushing"
```

**验收**：请求行/头/body 原样到达上游；SSE 首事件立即到达；未知路由 404；上游超时 504。

---

### T5：SSE Framer

**目标**：按规范逐事件解析，永不按 read 边界切分，超长事件可控。

**依赖**：T4。

**文件**
- Create: `backend/internal/gateway/stream/framer.go`
- Create: `backend/internal/gateway/stream/framer_test.go`

**接口**
- Produces:
  - `stream.Event{Type string; Data []byte; Raw []byte}`
  - `stream.NewFramer(io.Reader, maxEventBytes int) *Framer`
  - `(*Framer).Next() (Event, error)`；超限返回 `ErrEventTooLarge`

**步骤**

- [ ] **Step 1：写表驱动测试**

覆盖：LF、CRLF、裸 CR、多行 data、注释 `: ping`、字段冒号、空事件、`[DONE]`、1MiB 上限、EOF 时未闭合事件。

```go
func TestFramer(t *testing.T) {
    in := ": ping\n\nevent: delta\ndata: {\"a\":1}\ndata: {\"b\":2}\n\ndata: [DONE]\n\n"
    f := NewFramer(strings.NewReader(in), 1<<20)
    ev, err := f.Next()
    if err != nil || ev.Type != "delta" || string(ev.Data) != "{\"a\":1}\n{\"b\":2}" { t.Fatalf("%+v %v", ev, err) }
    ev, err = f.Next()
    if err != nil || string(ev.Data) != "[DONE]" { t.Fatalf("%+v %v", ev, err) }
    if _, err = f.Next(); err != io.EOF { t.Fatalf("want EOF, got %v", err) }
}

func TestFramerCRLFAndBareCR(t *testing.T) {
    for _, in := range []string{"data: a\r\n\r\n", "data: a\r\r", "data: a\n\n"} {
        f := NewFramer(strings.NewReader(in), 1<<20)
        ev, err := f.Next()
        if err != nil || string(ev.Data) != "a" { t.Fatalf("%q: %+v %v", in, ev, err) }
    }
}

func TestFramerTooLarge(t *testing.T) {
    f := NewFramer(strings.NewReader("data: "+strings.Repeat("x", 100)+"\n\n"), 50)
    if _, err := f.Next(); !errors.Is(err, ErrEventTooLarge) { t.Fatalf("got %v", err) }
}

func FuzzFramer(f *testing.F) {
    f.Add([]byte("data: a\n\n"))
    f.Add([]byte("data: a\r\r"))
    f.Fuzz(func(t *testing.T, b []byte) {
        fr := NewFramer(bytes.NewReader(b), 1<<20)
        for {
            if _, err := fr.Next(); err != nil { return }
        }
    })
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/stream/ -run TestFramer -v
```

- [ ] **Step 3：实现**

按架构文档 8.2 的 `ReadEvent` 逻辑实现，增加：

- 行缓冲使用 `bufio.Reader`，单行上限 `maxEventBytes`。
- `Raw` 保存原始事件字节，供未改写时原样转发。
- 裸 CR 的待定状态用一个 `pendingCR bool` 跨 Read 保留。
- 超限后进入 `RESYNC`：丢弃到下一个空行，返回 `ErrEventTooLarge` 一次，后续可继续读取。

- [ ] **Step 4：运行测试（含 fuzz）**

```bash
go test ./backend/internal/gateway/stream/ -v
go test ./backend/internal/gateway/stream/ -run TestFramer -fuzz FuzzFramer -fuzztime 30s
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/stream
git commit -m "feat(gateway): spec-compliant SSE framer"
```

**验收**：三种换行符、多行 data、注释、超限、EOF 全部覆盖；fuzz 30s 无 panic。

---

### T6：Bundle 拉取、签名与热更新

**目标**：控制面不可用时用 last-known-good；坏版本不替换当前版本。

**依赖**：T3、T4。

**文件**
- Create: `backend/internal/gateway/policy/bundle.go`
- Create: `backend/internal/gateway/policy/loader.go`
- Create: `backend/internal/gateway/policy/loader_test.go`

**接口**
- Produces:
  - `policy.Provider{ID string; BaseURL string; AuthHeader string; CredentialRef string}`
  - `policy.Bundle{Version string; ExpiresAt time.Time; Routes []routing.Route; Providers []policy.Provider}`
  - `policy.Loader` 与 `NewLoader(cfg, pub ed25519.PublicKey) *Loader`
  - `(*Loader).Refresh(ctx) error`、`Current() *Bundle`、`Stale(now time.Time) bool`
  - `policy.Verify(raw, sig []byte, pub ed25519.PublicKey) error`

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestRefreshRejectsBadSignature(t *testing.T) {
    old := &Bundle{Version: "1"}
    l := newTestLoader(t, old)          // httptest 返回 version=2 + 错误签名
    if err := l.Refresh(context.Background()); err == nil { t.Fatal("want signature error") }
    if l.Current().Version != "1" { t.Fatalf("current changed to %s", l.Current().Version) }
}

func TestRefresh304KeepsCurrent(t *testing.T) { /* ETag 命中，断言 Current 指针不变 */ }

func TestExpiredMarksStale(t *testing.T) {
    l := newTestLoader(t, &Bundle{Version: "1", ExpiresAt: time.Now().Add(-time.Minute)})
    if !l.Stale(time.Now()) { t.Fatal("want stale") }
}

func TestLastKnownGoodOnStartup(t *testing.T) { /* 写入 LKG 文件，控制面不可用，断言加载成功 */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/policy/ -v
```

- [ ] **Step 3：实现**

```go
type Loader struct {
    baseURL, tokenFile, lkgPath string
    client *http.Client
    pub ed25519.PublicKey
    cur atomic.Pointer[Bundle]
    etag string
}

func (l *Loader) Refresh(ctx context.Context) error {
    req, _ := http.NewRequestWithContext(ctx, http.MethodGet, l.baseURL, nil)
    req.Header.Set("If-None-Match", l.etag)
    token, err := os.ReadFile(l.tokenFile)
    if err != nil { return fmt.Errorf("读取控制面令牌: %w", err) }
    req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
    resp, err := l.client.Do(req)
    if err != nil { return err }
    defer resp.Body.Close()
    if resp.StatusCode == http.StatusNotModified { return nil }
    if resp.StatusCode != http.StatusOK { return fmt.Errorf("bundle 状态码 %d", resp.StatusCode) }
    raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
    if err != nil { return err }
    sig, err := base64.StdEncoding.DecodeString(resp.Header.Get("X-Axivow-Signature"))
    if err != nil { return errors.New("签名头无效") }
    if err := Verify(raw, sig, l.pub); err != nil { return err }
    var b Bundle
    dec := yaml.NewDecoder(bytes.NewReader(raw)); dec.KnownFields(true)
    if err := dec.Decode(&b); err != nil { return fmt.Errorf("解析 bundle: %w", err) }
    if err := b.Validate(); err != nil { return err }
    l.cur.Store(&b)
    l.etag = resp.Header.Get("ETag")
    return writeLKG(l.lkgPath, raw)
}
```

`Current()` 返回只读指针；调用方不得修改 `Bundle` 内的切片。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/policy/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/policy
git commit -m "feat(gateway): signed bundle loader with last-known-good"
```

**验收**：坏签名/坏 YAML/304/过期/LKG 五种场景全部有测试；`Current()` 切换是原子的。

---

### T7：审计队列与指标

**目标**：审计不阻塞请求；队列满可观测；事件结构不含正文。

**依赖**：T4。

**文件**
- Create: `backend/internal/gateway/audit/event.go`
- Create: `backend/internal/gateway/audit/sink.go`
- Create: `backend/internal/gateway/audit/sink_test.go`
- Create: `backend/internal/gateway/metrics/metrics.go`
- Create: `backend/internal/gateway/metrics/metrics_test.go`

**接口**
- Produces:
  - `audit.Event`（只含元数据，见架构文档 13.7）
  - `audit.NewSink(size int, flush func(context.Context, []Event) error) *Sink`
  - `(*Sink).Emit(Event) bool`、`Run(ctx)`、`Dropped() uint64`
  - `metrics.Registry`：`IncRequest(route, status)`、`ObserveLatency(route, d)`、`IncDetect(rule, action)`、`Handler() http.Handler`

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestSinkDropsWhenFull(t *testing.T) {
    s := NewSink(1, func(context.Context, []Event) error { return nil })
    if !s.Emit(Event{EventID: "1"}) { t.Fatal("first emit should succeed") }
    if s.Emit(Event{EventID: "2"}) { t.Fatal("second emit should be dropped") }
    if s.Dropped() != 1 { t.Fatalf("dropped = %d", s.Dropped()) }
}

func TestSinkBatches(t *testing.T) {
    var got []Event
    s := NewSink(10, func(_ context.Context, b []Event) error { got = append(got, b...); return nil })
    ctx, cancel := context.WithCancel(context.Background()); defer cancel()
    go s.Run(ctx)
    s.Emit(Event{EventID: "1"}); s.Emit(Event{EventID: "2"})
    // 触发 flush（batch size 或 interval），断言 len(got)==2
}

func TestEventHasNoBodyField(t *testing.T) {
    // 用反射断言 Event 不包含名称含 Body/Content/Prompt 的字段
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/audit/ ./backend/internal/gateway/metrics/ -v
```

- [ ] **Step 3：实现**

`Sink` 使用带缓冲 channel；`Run` 按 `batchSize` 或 `flushInterval` 批量调用 `flush`；flush 失败时记录错误并把批次放回（有界重试一次），仍失败则丢弃并计数。

`metrics.Registry` 用 `sync.Map` + `atomic.Int64` 实现计数与固定桶直方图；`Handler` 输出 Prometheus 文本格式，**不引入第三方库**。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/audit/ ./backend/internal/gateway/metrics/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/audit backend/internal/gateway/metrics
git commit -m "feat(gateway): bounded audit queue and metrics"
```

**验收**：队列满不阻塞；丢弃计数可见；审计结构无正文字段。

---

### P0 退出检查

- [ ] `go test ./backend/internal/gateway/... ./test/load/gateway/... -race` 全绿。
- [ ] `go vet ./backend/internal/gateway/... ./backend/cmd/axivow-gateway/` 通过。
- [ ] 用 `curl` 和官方 SDK（openai-python、anthropic-sdk）直连网关，行为与直连 Mock 一致。
- [ ] 控制面停机后网关继续转发（LKG + 过期告警）。
- [ ] `test/load/gateway/README.md` 记录经网关的 ΔTTFT、p99、RSS，并标注环境。

---
## P1：请求侧防护（T8–T15、T14F、T22K）

P1 只做请求侧：识别协议、提取文本、跑规则、按策略 observe/block/redact。响应侧留到 P2。

---

### T8：协议框架与 OpenAI Chat 请求提取

**目标**：定义协议提取接口，完成 OpenAI Chat Completions 的文本定位。

**依赖**：T4。

**文件**
- Create: `backend/internal/gateway/protocol/protocol.go`
- Create: `backend/internal/gateway/protocol/openai.go`
- Create: `backend/internal/gateway/protocol/openai_test.go`
- Create: `backend/internal/gateway/protocol/testdata/openai_chat_*.json`

**接口**
- Produces:
  - `protocol.TextField{Path string; Value string}`
  - `protocol.Extractor` 接口：`Name() string`、`Match(host, path string) bool`、`ExtractRequest(body []byte) ([]TextField, error)`
  - `protocol.Registry`：`Register(Extractor)`、`For(host, path string) (Extractor, bool)`

**提取规则（写进测试）**

| 位置 | 处理 |
| --- | --- |
| `messages[*].content` 为字符串 | 提取 |
| `messages[*].content` 为数组 | 只提取 `type=text` 的 `text` |
| `role=tool` 的 `content` | 提取（字符串） |
| `messages[*].tool_calls[*].function.arguments` | 提取为文本（JSON 字符串） |
| `image_url`、`input_audio`、`file` | 跳过 |
| 未知字段 | 忽略，不影响其余提取 |

- [ ] **Step 1：写失败测试**

```go
func TestOpenAIExtractChat(t *testing.T) {
    body := []byte(`{"model":"gpt-4o","messages":[
      {"role":"system","content":"be nice"},
      {"role":"user","content":[{"type":"text","text":"my phone is 13800138000"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAA"}}]},
      {"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"x\":1}"}}]},
      {"role":"tool","tool_call_id":"c1","content":"result"}
    ]}`)
    fields, err := OpenAI{}.ExtractRequest(body)
    if err != nil { t.Fatal(err) }
    want := map[string]string{
        "$.messages[0].content": "be nice",
        "$.messages[1].content[0].text": "my phone is 13800138000",
        "$.messages[2].tool_calls[0].function.arguments": `{"x":1}`,
        "$.messages[3].content": "result",
    }
    for path, val := range want {
        if got, ok := fieldValue(fields, path); !ok || got != val {
            t.Errorf("%s: got %q ok=%v, want %q", path, got, ok, val)
        }
    }
    if len(fields) != len(want) { t.Errorf("unexpected extra fields: %+v", fields) }
}

func TestOpenAIExtractInvalidJSON(t *testing.T) {
    if _, err := (OpenAI{}).ExtractRequest([]byte(`{"messages":`)); err == nil {
        t.Fatal("want error")
    }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/protocol/ -v
```

- [ ] **Step 3：实现**

```go
type OpenAI struct{}

func (OpenAI) Name() string { return "openai" }
func (OpenAI) Match(host, path string) bool {
    return strings.HasSuffix(path, "/chat/completions")
}

func (OpenAI) ExtractRequest(body []byte) ([]TextField, error) {
    var req struct {
        Messages []struct {
            Role    string          `json:"role"`
            Content json.RawMessage `json:"content"`
            ToolCalls []struct {
                Function struct{ Arguments string `json:"arguments"` } `json:"function"`
            } `json:"tool_calls"`
        } `json:"messages"`
    }
    if err := json.Unmarshal(body, &req); err != nil {
        return nil, fmt.Errorf("解析 OpenAI 请求: %w", err)
    }
    var out []TextField
    for i, m := range req.Messages {
        prefix := fmt.Sprintf("$.messages[%d]", i)
        // content: string 或 parts 数组
        var s string
        if json.Unmarshal(m.Content, &s) == nil && s != "" {
            out = append(out, TextField{Path: prefix + ".content", Value: s})
        } else {
            var parts []struct{ Type, Text string }
            if json.Unmarshal(m.Content, &parts) == nil {
                for j, p := range parts {
                    if p.Type == "text" && p.Text != "" {
                        out = append(out, TextField{Path: fmt.Sprintf("%s.content[%d].text", prefix, j), Value: p.Text})
                    }
                }
            }
        }
        for k, tc := range m.ToolCalls {
            if tc.Function.Arguments != "" {
                out = append(out, TextField{
                    Path:  fmt.Sprintf("%s.tool_calls[%d].function.arguments", prefix, k),
                    Value: tc.Function.Arguments,
                })
            }
        }
    }
    return out, nil
}
```

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/protocol/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/protocol
git commit -m "feat(gateway): protocol extractor interface and OpenAI chat request"
```

**验收**：四种 content 形态覆盖；多模态字段跳过；非法 JSON 返回错误而不是 panic。

---

### T9：Anthropic Messages 请求提取

**目标**：覆盖 `system`、content blocks、`tool_result`、`tool_use.input`，且不触碰 `thinking`。

**依赖**：T8。

**文件**
- Create: `backend/internal/gateway/protocol/anthropic.go`
- Create: `backend/internal/gateway/protocol/anthropic_test.go`

**接口**：实现 `protocol.Extractor`。

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestAnthropicExtract(t *testing.T) {
    body := []byte(`{
      "model":"claude-sonnet-4-5",
      "system":[{"type":"text","text":"sys"},{"type":"text","text":"sys2","cache_control":{"type":"ephemeral"}}],
      "messages":[
        {"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAA"}}]},
        {"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"f","input":{"city":"SF","note":"call 13800138000"}}]},
        {"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"ok"}]}]}
      ]}`)
    fields, _ := (Anthropic{}).ExtractRequest(body)
    assertField(t, fields, "$.system[0].text", "sys")
    assertField(t, fields, "$.system[1].text", "sys2")
    assertField(t, fields, "$.messages[0].content[0].text", "hi")
    assertField(t, fields, "$.messages[1].content[0].input.note", "call 13800138000")
    assertField(t, fields, "$.messages[2].content[0].content[0].text", "ok")
    assertNoPathPrefix(t, fields, "$.messages[1].content[0].input.id")
    assertNoPathPrefix(t, fields, "$.messages[1].content[0].input.name")
}

func TestAnthropicSkipsThinking(t *testing.T) {
    body := []byte(`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"secret","signature":"sig"}]}]}`)
    fields, _ := (Anthropic{}).ExtractRequest(body)
    if len(fields) != 0 { t.Fatalf("thinking must not be extracted: %+v", fields) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/protocol/ -run TestAnthropic -v
```

- [ ] **Step 3：实现**

要点：

- `system` 既可能是 string，也可能是 `[{type,text}]`。
- `content` 既可能是 string，也可能是 block 数组。
- 对 `tool_use.input` 递归遍历**字符串叶子**，路径形如 `...input.<key>`；跳过 `type`、`id`、`name`。
- `thinking` / `redacted_thinking` 整体跳过。
- `image`、`document` 的 `source.data` 跳过。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/protocol/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/protocol
git commit -m "feat(gateway): Anthropic messages request extraction"
```

**验收**：`thinking` 与结构性字段绝不进入检测；递归 `tool_use.input` 有深度上限（建议 8，待确认，防爆栈）。

---

### T10：OpenAI Responses 请求提取

**目标**：覆盖 `instructions`、`input` 字符串与 items。

**依赖**：T8。

**文件**
- Create: `backend/internal/gateway/protocol/openai_responses.go`
- Create: `backend/internal/gateway/protocol/openai_responses_test.go`

**步骤**

- [ ] **Step 1：写失败测试**

覆盖：

- `input` 为字符串；
- `input` 为 items：`{type:"message", content:[{type:"input_text", text:"..."}]}`；
- `instructions` 为字符串；
- `input_image` / `input_file` 跳过。

```go
func TestResponsesExtract(t *testing.T) {
    body := []byte(`{"model":"gpt-5","instructions":"sys","input":[
      {"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]},
      {"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:..."}]}
    ]}`)
    fields, _ := (Responses{}).ExtractRequest(body)
    assertField(t, fields, "$.instructions", "sys")
    assertField(t, fields, "$.input[0].content[0].text", "hello")
    if len(fields) != 2 { t.Fatalf("unexpected fields: %+v", fields) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/protocol/ -run TestResponses -v
```

- [ ] **Step 3：实现**

`input` 先尝试 string；失败再按 items 解析。items 只处理 `type=message` 的 `input_text` / `output_text`。

- [ ] **Step 4：运行测试并提交**

```bash
go test ./backend/internal/gateway/protocol/ -v
git add backend/internal/gateway/protocol
git commit -m "feat(gateway): OpenAI Responses request extraction"
```

**验收**：字符串与 items 两种形态都覆盖；不支持的 parts 被跳过而不是报错。

---

### T11：检测规则编译与预过滤

**目标**：复用 `backend/internal/dlp` 与 `assessment/secrets`，编译成不可变规则集，万级规则下仍有预过滤。

**依赖**：T8。

**文件**
- Create: `backend/internal/gateway/inspect/compile.go`
- Create: `backend/internal/gateway/inspect/ahocorasick.go`
- Create: `backend/internal/gateway/inspect/compile_test.go`
- Create: `backend/internal/gateway/inspect/ahocorasick_test.go`

**接口**
- Produces:
```go
type Rule struct {
    ID        string `yaml:"id"`
    Detector  string `yaml:"detector"`
    Direction string `yaml:"direction"` // request | response
    Action    string `yaml:"action"`    // allow | alert | redact | block
    Mode      string `yaml:"mode"`      // "" | observe | block
    Replacement string `yaml:"replacement"`
    Streaming string `yaml:"streaming"` // incremental | buffered
}
type Hit struct { RuleID, Detector string; Start, End int; Confidence float64 }
type Compiled struct { /* 不可变 */ }
func Compile(detectors []dlp.Detector, rules []Rule) (*Compiled, error)
func (c *Compiled) Scan(field protocol.TextField) []Hit
```

**实现要求**

1. `detectors` 通过 `dlp.ValidateDetectors`；`rules` 引用不存在的 category 直接报错。
2. 每条 detector 编译为 `*regexp.Regexp`；用 `re.LiteralPrefix()` 提取字面量前缀，非空则加入 Aho-Corasick。
3. `Scan` 先跑 AC 得到候选规则 ID，再对候选跑正则；无字面量前缀的规则始终运行。
4. 命中后用 `Validator` 过滤：`none`、`luhn`、`phone_digits`。
5. 计算每条规则的 `Lmax`（模式最大固定长度），供流式 holdback 使用；无法确定时标记 `strict-buffered`。
6. `Compiled` 只读；编译失败不产生半成品。

- [ ] **Step 1：写失败的 AC 测试**

```go
func TestACMatchesAcrossChunks(t *testing.T) {
    ac := NewAC([]string{"AKIA", "ghp_", "13800138000"})
    var found []string
    for _, chunk := range []string{"xxAK", "IAyy", "zzghp_"} {
        for _, m := range ac.Feed([]byte(chunk)) { found = append(found, m.Pattern) }
    }
    if !contains(found, "AKIA") || !contains(found, "ghp_") { t.Fatalf("found=%v", found) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/inspect/ -v
```

- [ ] **Step 3：实现 AC 与编译**

AC：标准 Trie + failure links + output links，`Feed` 保留跨块状态，`Reset` 清空。

编译：

```go
func Compile(detectors []dlp.Detector, rules []Rule) (*Compiled, error) {
    if err := dlp.ValidateDetectors(detectors); err != nil { return nil, err }
    byCat := map[string]dlp.Detector{}
    for _, d := range detectors { byCat[d.Category] = d }
    var c Compiled
    var literals []string
    for _, r := range rules {
        d, ok := byCat[r.Detector]
        if !ok { return nil, fmt.Errorf("规则 %s 引用未知 detector %s", r.ID, r.Detector) }
        re, err := regexp.Compile(d.Pattern)
        if err != nil { return nil, fmt.Errorf("规则 %s 正则非法: %w", r.ID, err) }
        prefix, _ := re.LiteralPrefix()
        if prefix != "" { literals = append(literals, prefix) }
        c.rules = append(c.rules, compiledRule{rule: r, re: re, validator: d.Validator, lmax: maxPatternLen(d.Pattern)})
    }
    c.ac = NewAC(literals)
    return &c, nil
}
```

- [ ] **Step 4：运行测试与基准**

```bash
go test ./backend/internal/gateway/inspect/ -v
go test ./backend/internal/gateway/inspect/ -bench BenchmarkScan -benchmem
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/inspect
git commit -m "feat(gateway): compiled detection rules with Aho-Corasick prefilter"
```

**验收**：千级/万级规则（规模待定）下 10KB 文本的 `BenchmarkScan` 有数据；无前缀规则不被漏跑。

---

### T12：请求侧评估与决策

**目标**：把命中映射为 allow/alert/redact/block，observe 只记录 `would_*`。

**依赖**：T11。

**文件**
- Create: `backend/internal/gateway/inspect/evaluate.go`
- Create: `backend/internal/gateway/inspect/evaluate_test.go`

**接口**
```go
type Decision struct {
    Action  string // allow | alert | redact | block
    Findings []Finding
    Edits   []protocol.Edit
}
type Edit = protocol.Edit // 定义见 T13：{FieldPath string; Start, End int; Replacement string}
func (c *Compiled) Evaluate(fields []protocol.TextField, policyMode string) Decision
```

**规则**

1. 任一条 `mode=block` 且 `action=block` 命中 → `block`，立即返回。
2. 否则任一 `redact` 命中 → `redact`，收集所有 edits。
3. 否则任一 `alert` → `alert`。
4. `policyMode=observe` 时，所有动作降级为 `allow`，但 `Findings` 中保留 `would_block`/`would_redact`。

- [ ] **Step 1：写失败测试**

```go
func TestEvaluateBlockWins(t *testing.T) { /* block + redact 同时命中，断言 block */ }
func TestEvaluateObserveNeverBlocks(t *testing.T) {
    d := compiledWith(rule{Action: "block"}).Evaluate(fields("AKIA..."), "observe")
    if d.Action != "allow" { t.Fatalf("observe must not block: %+v", d) }
    if d.Findings[0].EffectiveAction != "would_block" { t.Fatalf("%+v", d.Findings) }
}
func TestEvaluateCollectsMultipleEdits(t *testing.T) { /* 两个手机号 → 2 个 edits */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/inspect/ -run TestEvaluate -v
```

- [ ] **Step 3：实现**

按上述优先级；`Findings` 必须包含 `RuleID`、`Detector`、`FieldPath`、`Start`、`End`、`EffectiveAction`、`MaskedEvidence`。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/inspect/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/inspect
git commit -m "feat(gateway): request evaluation and decision precedence"
```

**验收**：block 优先；observe 永不阻断；多命中不丢 edit。

---

### T13：请求体改写与重编码

**目标**：只替换命中的字符串叶子，保持 JSON 合法与 `Content-Length` 正确。

**依赖**：T12。

**文件**
- Create: `backend/internal/gateway/protocol/walk.go`
- Create: `backend/internal/gateway/protocol/walk_test.go`
- Create: `backend/internal/gateway/protocol/rewrite.go`
- Create: `backend/internal/gateway/protocol/rewrite_test.go`

**接口**
```go
// Edit 定义在 protocol 包，供 inspect 与改写共用
type Edit struct {
    FieldPath   string
    Start, End  int
    Replacement string
}

// WalkStrings 按 JSON 路径遍历字符串叶子，给出原始字节区间
func WalkStrings(body []byte, fn func(path string, start, end int, value string) error) error

// ApplyEdits 在原始字节上做局部替换
func ApplyEdits(body []byte, edits []Edit) ([]byte, error)
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestWalkStringsOffsets(t *testing.T) {
    body := []byte(`{"a":"x","b":["y"]}`)
    var got []string
    err := WalkStrings(body, func(path string, start, end int, v string) error {
        if string(body[start:end]) != strconv.Quote(v) { t.Errorf("%s offset mismatch", path) }
        got = append(got, path)
        return nil
    })
    if err != nil { t.Fatal(err) }
    if strings.Join(got, ",") != "$.a,$.b[0]" { t.Fatalf("paths=%v", got) }
}

func TestWalkStringsNestedAndWhitespace(t *testing.T) {
    body := []byte("{\n  \"a\": { \"b\": [\"x\\u003c\", \"y\"] }\n}")
    var got []string
    if err := WalkStrings(body, func(path string, start, end int, v string) error {
        if string(body[start:end]) != strconv.Quote(v) { t.Errorf("%s offset mismatch: %q", path, body[start:end]) }
        got = append(got, path)
        return nil
    }); err != nil { t.Fatal(err) }
    if strings.Join(got, ",") != "$.a.b[0],$.a.b[1]" { t.Fatalf("paths=%v", got) }
}

func TestApplyEditsKeepsValidJSON(t *testing.T) {
    body := []byte(`{"a":"call 13800138000","b":2}`)
    out, err := ApplyEdits(body, []Edit{{FieldPath: "$.a", Start: 6, End: 19, Replacement: "[[PHONE_1]]"}})
    if err != nil { t.Fatal(err) }
    var v map[string]any
    if err := json.Unmarshal(out, &v); err != nil { t.Fatalf("invalid json: %s", out) }
}

func TestApplyEditsDoesNotHTMLEscape(t *testing.T) {
    out, err := ApplyEdits([]byte(`{"a":"x"}`), []Edit{{FieldPath: "$.a", Start: 5, End: 8, Replacement: "a<b&c"}})
    if err != nil { t.Fatal(err) }
    if bytes.Contains(out, []byte(`<`)) { t.Fatalf("html escaped: %s", out) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/protocol/ -run "TestWalk|TestApply" -v
```

- [ ] **Step 3：实现**

`WalkStrings` 使用 `json.Decoder.Token()` 递归；在读取值 token **之前**记录 `dec.InputOffset()`，读完后记录区间。对象成员的值起点要跳过冒号与空白，不能直接用 key 之后的偏移；用嵌套、空白、`\uXXXX` 三类测试锁定。

`ApplyEdits`：

1. 按 `Start` 升序排序，检查区间不重叠。
2. 逐段拼接：`out = append(out, body[last:start]...)`，再 `out = append(out, quoteNoHTML(replacement)...)`。
3. `quoteNoHTML` 使用 `json.Encoder` + `SetEscapeHTML(false)`，避免 `<`、`>`、`&` 被转义。
4. 返回新字节；调用方重算长度。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/protocol/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/protocol
git commit -m "feat(gateway): byte-offset JSON walker and local edits"
```

**验收**：替换后 JSON 合法；偏移在多字节字符与转义下正确；区间重叠直接报错。

---

### T14：策略管理 API 与 Bundle 编译

**目标**：控制面可配置路由、Provider、检测器、规则，并发布/回滚不可变 Bundle。

**依赖**：T6。

**文件**
- Modify: `api/openapi/openapi.yaml`（新增 `/api/v1/gateway/*`）
- Create: `backend/internal/gateway/admin/policy.go`
- Create: `backend/internal/gateway/admin/policy_test.go`
- Create: `backend/internal/transport/http/gateway_policy.go`
- Create: `backend/internal/transport/http/gateway_policy_test.go`
- Create: `backend/internal/storage/postgres/gateway.go`
- Create: `backend/migrations/00038_gateway_policy.sql`（当前最大为 00037，按实际分配顺延）
- Modify: `backend/internal/identity/rbac.go`
- Modify: `backend/internal/identity/rbac_test.go`

**接口**
- `admin.Publish(ctx, orgID string, draft Draft) (Revision, error)`
- `admin.Rollback(ctx, orgID, revisionID string) (Revision, error)`
- `admin.CompileBundle(rev Revision, key ed25519.PrivateKey) ([]byte, error)`
- HTTP：`GET/PUT /api/v1/gateway/policy`、`POST .../publish`、`POST .../rollback`、`GET /api/v1/gateway/bundles`

**步骤**

- [ ] **Step 1：先改 OpenAPI 契约并生成类型**

在 `api/openapi/openapi.yaml` 增加 schema：`GatewayPolicyDraft`、`GatewayRevision`、`GatewayBundle`。运行仓库既有的 `oapi-codegen` 生成命令（见 `scripts/`），确认生成物变化。

- [ ] **Step 2：写失败测试**

```go
func TestPublishCreatesImmutableRevision(t *testing.T) { /* 发布两次，断言 revision 递增且旧版本内容不变 */ }
func TestRollbackPublishesCopy(t *testing.T) { /* 回滚到 v1，断言生成新 revision 而不是删除 */ }
func TestBundleSignatureVerifies(t *testing.T) {
    raw, _ := CompileBundle(rev, priv)
    sig := ed25519.Sign(priv, raw)
    if err := policy.Verify(raw, sig, priv.Public().(ed25519.PublicKey)); err != nil { t.Fatal(err) }
}
```

- [ ] **Step 3：运行确认失败**

```bash
go test ./backend/internal/gateway/admin/ ./backend/internal/transport/http/ -run Gateway -v
```

- [ ] **Step 4：实现**

- 迁移：`gateway_policy_revisions(id, org_id, version, document jsonb, created_by, created_at)` 与 `gateway_policy_pointers(org_id, revision_id)`。
- RBAC：在 `backend/internal/identity/rbac.go` 新增 `gateway:read`、`gateway:write`、`gateway:publish`、`gateway:admin`、`gateway:audit:read`，映射到内置角色（platform_admin 全部；安全管理员 read/write/publish/audit:read；只读角色 read）；`rbac_test.go` 断言授权与拒绝。
- 发布：校验 → 插入新 revision → 更新 pointer → 审计。
- Bundle：`policy.Bundle` + `routing.Route` + `dlp.Detector` + `inspect.Rule` 序列化为 YAML，`X-Axivow-Signature` 用 ed25519 签名。
- Bundle 端点使用服务身份（Bearer token 来自 T1 的 `controlPlane.tokenFile`），不复用浏览器会话。

- [ ] **Step 5：运行测试与 vet**

```bash
go test ./backend/internal/gateway/admin/ ./backend/internal/transport/http/ -v
go vet ./backend/internal/gateway/admin/ ./backend/internal/transport/http/
```

- [ ] **Step 6：提交**

```bash
git add api/openapi backend/internal/gateway/admin backend/internal/transport/http backend/internal/storage/postgres backend/migrations
git commit -m "feat(gateway): policy revisions and signed bundle API"
```

**验收**：revision 不可变；回滚生成新版本；Bundle 签名可被数据面校验；所有写操作有审计；未授权的 `gateway:*` 请求返回 403。

---

### T15：请求侧审计、证据脱敏与查询 API

**目标**：记录命中与决策但不记录原文，并提供请求记录页所需的审计查询接口。

**依赖**：T12、T7。

**文件**
- Modify: `backend/internal/gateway/audit/event.go`
- Create: `backend/internal/gateway/audit/mask.go`
- Create: `backend/internal/gateway/audit/mask_test.go`
- Create: `backend/internal/transport/http/gateway_audit.go`
- Create: `backend/internal/storage/postgres/gateway_audit.go`
- Modify: `api/openapi/openapi.yaml`
- Modify: `backend/internal/gateway/proxy/proxy.go`（接入评估）

**接口**
- `audit.FindingSummary{RuleID, Detector, FieldPath, Action string; Count int}`
- `audit.Mask(value string) string`
- HTTP：`GET /api/v1/gateway/audit?from=&to=&decision=&key_id=&limit=&cursor=`

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestMaskPhone(t *testing.T) {
    if got := Mask("13800138000"); got != "138****8000" { t.Fatalf("got %s", got) }
}
func TestMaskNeverReturnsFullSecret(t *testing.T) {
    for _, v := range []string{"AKIAIOSFODNN7EXAMPLE", "ghp_abcdefghijklmnopqrstuvwxyz0123456789"} {
        if Mask(v) == v { t.Fatalf("secret leaked: %s", Mask(v)) }
    }
}
func TestAuditJSONHasNoRawValue(t *testing.T) {
    ev := Event{Findings: []FindingSummary{{RuleID: "r1", Detector: "pii.phone_cn", Count: 1}}}
    raw, _ := json.Marshal(ev)
    if strings.Contains(string(raw), "13800138000") { t.Fatal("raw PII in audit") }
}
func TestAuditQueryRequiresPermission(t *testing.T) { /* 无 gateway:audit:read → 403 */ }
func TestAuditQueryScopedByOrg(t *testing.T) { /* 跨组织不可见 */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/audit/ ./backend/internal/transport/http/ -run "Audit|Mask" -v
```

- [ ] **Step 3：实现**

`Mask`：长度 ≥8 保留前 3 后 4；长度 <8 全部替换为 `***`（4–7 位保留首尾会暴露过多，不作默认）。密钥类（含 `AKIA`、`ghp_`、`sk-` 前缀）只保留前缀 4 字符。档位是默认假设，可配。

代理接入：在 T4 的 `Handler` 内、转发前新增评估步骤：`ExtractRequest` → `Evaluate` → 按决策阻断、收集 edits 并 `ApplyEdits` 改写 → `audit.Emit`。

审计查询：按组织校验，时间范围必填，游标分页，只返回元数据与 `FindingSummary`；禁止返回 `Evidence` 原文，`MaskedEvidence` 可以返回。查询上限与 trace 一致（单页 200，最多 200 页）。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/audit/ ./backend/internal/gateway/proxy/ ./backend/internal/transport/http/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/audit backend/internal/gateway/proxy backend/internal/transport/http backend/internal/storage/postgres api/openapi
git commit -m "feat(gateway): request audit, masked evidence and query API"
```

**验收**：审计 JSON 不含原始敏感值；查询按组织隔离、游标分页、无原文；`gateway:audit:read` 缺失返回 403。

---

### T14F：前端——应用与接入（P1）

**目标**：把 `/gateway/apps` 从 `./planned` 替换为可用页面；请求记录页依赖审计查询，移到 P2 的 T24F。

**依赖**：T14、T15、T22K。

**文件**
- Modify: `frontend/config/routes.ts`
- Create: `frontend/src/pages/gateway/apps/index.tsx`
- Create: `frontend/src/pages/gateway/apps/service.ts`
- Create: `frontend/src/pages/gateway/apps/index.test.tsx`
- Create: `frontend/src/services/axivow/gateway.ts`
- Modify: `frontend/src/access.ts`
- Modify: `frontend/src/locales/*/menu.ts`（全部 locale）

**接口**
- Consumes: `GET/POST /api/v1/gateway/keys`、`POST /api/v1/gateway/keys/{id}/disable`、`GET /api/v1/gateway/bundles`（仅取版本/健康字段）。
- Produces: `src/services/axivow/gateway.ts` 中的 `GatewayKey` 类型与请求函数。

**步骤**

- [ ] **Step 1：写失败测试**

```tsx
it('shows not-deployed state instead of empty table', async () => {
  mockGateway({ deployed: false, items: [] });
  render(<AppsPage />);
  expect(await screen.findByText('Gateway 尚未部署')).toBeInTheDocument();
  expect(screen.queryByRole('table')).not.toBeInTheDocument();
});
```

- [ ] **Step 2：运行确认失败**

```bash
cd frontend && npm run test -- gateway/apps
```

- [ ] **Step 3：实现**

先查询 antd API，再写代码：

```bash
npx antd info ProTable && npx antd info ModalForm && npx antd info Popconfirm
```

- `apps`：ProTable 列出 Key（名称、应用、允许模型、状态、创建时间）；`ModalForm` 创建；创建成功后用 `Modal` 只展示一次 secret，并提示"关闭后无法再次查看"；禁用用 `Popconfirm`。
- 权限：`access.ts` 增加 `canGateway: has('gateway:read')`；五个 `/gateway/*` 路由都加 `access: 'canGateway'`。菜单显隐只影响体验，后端仍强制校验。
- 页面不做客户端授权判断；按钮可见性只控制体验。

- [ ] **Step 4：运行校验**

```bash
cd frontend && npm run lint && npx antd lint ./src && npm run build
```

- [ ] **Step 5：提交**

```bash
git add frontend
git commit -m "feat(console): gateway apps page"
```

**验收**：Key 可创建/禁用且 secret 只显示一次；未部署时显示明确状态；五个路由按 `canGateway` 显示。

**风险**：secret 进入前端状态/日志。要求创建后立即清空表单与本地状态，不写入 URL、localStorage 或 console。

---

### P1 退出检查

- [ ] `go test ./backend/internal/gateway/... -race` 全绿。
- [ ] 用真实（脱敏）样本跑 OpenAI/Anthropic/Responses 三种请求，命中与未命中都符合预期。
- [ ] observe 模式不改变任何请求字节；block 返回 403；redact 后上游收到合法 JSON。
- [ ] 策略发布 → 网关在下一个轮询周期内生效（默认 15s，假设，可配）；回滚可验证。
- [ ] 审计中无原始敏感值。
- [ ] `/gateway/apps` 可用；请求记录页在 P2 交付，未部署态不展示伪造流量。

---
## P2：响应侧与治理（T16–T23、T22C、T24T、T24S、T24F）

P2 完成双向防护与租户治理。核心难点是流式改写与严格模式，必须先做完 T16–T19 再并行其余任务。

---

### T16：响应事件模型（OpenAI / Anthropic）

**目标**：把 SSE 事件解析成统一的"文本增量 + 重建函数"，后续检测与改写只依赖这个抽象。

**依赖**：T5。

**文件**
- Create: `backend/internal/gateway/stream/adapter.go`
- Create: `backend/internal/gateway/protocol/stream_openai.go`
- Create: `backend/internal/gateway/protocol/stream_anthropic.go`
- Create: `backend/internal/gateway/protocol/stream_openai_test.go`
- Create: `backend/internal/gateway/protocol/stream_anthropic_test.go`

**接口**
```go
type Delta struct {
    Text    string
    Index   int
    ToolID  string
    rebuild func(string) (stream.Event, error)
}
func (d Delta) WithText(text string) (stream.Event, error) { return d.rebuild(text) }

type StreamAdapter interface {
    Name() string
    Parse(ev stream.Event) (Delta, error)
    Terminal(reason string) ([]stream.Event, error)
}
```

**解析规则**

| 协议 | 文本来源 | 终止事件 |
| --- | --- | --- |
| OpenAI Chat | `choices[i].delta.content`（string） | `data: [DONE]`；阻断时发送带 `finish_reason=content_filter` 的 chunk + `[DONE]` |
| Anthropic | `content_block_delta` 且 `delta.type=text_delta` 的 `delta.text` | `message_stop`；阻断时发送 `message_delta`（`stop_reason=refusal`）+ `message_stop` |
| OpenAI Responses | `response.output_text.delta` 的 `delta` | `response.completed` |

- [ ] **Step 1：写失败测试**

```go
func TestOpenAIParseTextDelta(t *testing.T) {
    ev := stream.Event{Data: []byte(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"138"},"finish_reason":null}]}`)}
    d, err := OpenAIStream{}.Parse(ev)
    if err != nil || d.Text != "138" { t.Fatalf("%+v %v", d, err) }
    out, err := d.WithText("[[PHONE_1]]")
    if err != nil { t.Fatal(err) }
    if !strings.Contains(string(out.Data), "[[PHONE_1]]") { t.Fatalf("got %s", out.Data) }
    if !strings.Contains(string(out.Data), `"id":"c1"`) { t.Fatalf("non-text fields lost: %s", out.Data) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/protocol/ -run "TestOpenAIParse|TestAnthropicParse" -v
```

- [ ] **Step 3：实现**

OpenAI：

```go
// quoteNoHTML 避免 json.Marshal 默认把 < > & 转成 < 等，保持字节最小变化。
func quoteNoHTML(s string) []byte {
    var buf bytes.Buffer
    enc := json.NewEncoder(&buf)
    enc.SetEscapeHTML(false)
    _ = enc.Encode(s)
    return bytes.TrimRight(buf.Bytes(), "\n")
}

func (OpenAIStream) Parse(ev stream.Event) (Delta, error) {
    // 必须保留所有未知字段：tool_calls、usage、finish_reason、reasoning_content、
    // system_fingerprint、logprobs 等都不能在重建时丢失。
    var top map[string]json.RawMessage
    if err := json.Unmarshal(ev.Data, &top); err != nil { return Delta{}, err }
    var choices []map[string]json.RawMessage
    if err := json.Unmarshal(top["choices"], &choices); err != nil || len(choices) == 0 {
        return Delta{}, nil
    }
    var delta map[string]json.RawMessage
    if err := json.Unmarshal(choices[0]["delta"], &delta); err != nil { return Delta{}, nil }
    var text string
    if raw, ok := delta["content"]; ok { _ = json.Unmarshal(raw, &text) }
    var index int
    _ = json.Unmarshal(choices[0]["index"], &index)
    return Delta{
        Text:  text,
        Index: index,
        rebuild: func(newText string) (stream.Event, error) {
            delta["content"] = json.RawMessage(quoteNoHTML(newText))
            d, err := json.Marshal(delta)
            if err != nil { return stream.Event{}, err }
            choices[0]["delta"] = d
            c, err := json.Marshal(choices)
            if err != nil { return stream.Event{}, err }
            top["choices"] = c
            data, err := json.Marshal(top)
            if err != nil { return stream.Event{}, err }
            return stream.Event{Type: ev.Type, Data: data, Raw: append([]byte("data: "), append(data, '\n', '\n')...)}, nil
        },
    }, nil
}
```

Anthropic：同样保留原始 JSON map；只在 `content_block_delta` + `text_delta` 时返回文本；重建时只改 `delta.text`，保留 `index`、`type` 与其余字段；`input_json_delta` 不重建。

**必须有的 golden fixture**（`protocol/testdata/stream/`）：

| fixture | 断言 |
| --- | --- |
| OpenAI content + tool_calls 混合 chunk | 重建后 `tool_calls` 完整保留 |
| OpenAI usage-only 末尾 chunk | 原样透传，不重建 |
| OpenAI `reasoning_content` chunk | 重建后字段仍在 |
| Anthropic `input_json_delta` | 原样透传 |
| Anthropic `text_delta` + `index` | 重建后 index/type 不变 |

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/protocol/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/stream backend/internal/gateway/protocol
git commit -m "feat(gateway): streaming event adapters preserving unknown fields"
```

**验收**：非文本事件（`message_start`、`content_block_stop`、`[DONE]`）原样透传；重建不丢失 `tool_calls`、`usage`、`reasoning_content` 等未知字段；golden fixture 全部通过。

---

### T17：流式检测器（holdback）

**目标**：跨事件检测，滞后 `H = Lmax-1`，命中时绝不把完整敏感值发出。

**依赖**：T11、T16。

**文件**
- Create: `backend/internal/gateway/stream/detector.go`
- Create: `backend/internal/gateway/stream/detector_test.go`

**接口**
```go
type StreamDetector struct { /* ... */ }
func NewStreamDetector(c *inspect.Compiled) *StreamDetector
// Feed 追加文本，返回可以安全转发的文本（已脱敏）
func (d *StreamDetector) Feed(text string) string
// Flush 在流结束时返回剩余文本（已脱敏）
func (d *StreamDetector) Flush() string
func (d *StreamDetector) Hits() []inspect.Hit
```

**算法（必须按此实现）**

```text
buf = hold + chunk
H   = maxLmax - 1
if len(buf) <= H: hold = buf; return ""
cut = len(buf) - H

matches = scan(buf)                      // 全量扫描，不是只扫 buf[:cut]
for _, m := range matches:
    if m.Start >= cut: continue          // 起点仍在 hold 区，下一轮处理
    if m.End > cut:
        cut = m.Start                    // 匹配跨越边界：把整个匹配留在 hold
    else:
        applyRedaction(buf, m)

emit  = buf[:cut]
hold  = buf[cut:]
return emit
```

关键点：

- `H` 取所有参与流式规则的 `Lmax` 最大值（不含标记为 `buffered` 的规则）。
- 扫描必须覆盖整个 `buf`，否则跨边界匹配会漏。
- 跨边界匹配把 `cut` 前移到匹配起点，保证不会发出匹配的前半段。
- `Flush` 时对剩余 `buf` 全量扫描；若仍有未确认匹配（流被截断），按策略告警并返回原文（记录 `upstream_truncated`）。

- [ ] **Step 1：写失败测试**

（`compiledPhoneRule` 是测试辅助函数，在 `detector_test.go` 内构造一条 `Lmax=11` 的手机号规则。）

```go
func TestDetectorNeverEmitsFullPhone(t *testing.T) {
    d := NewStreamDetector(compiledPhoneRule()) // Lmax=11
    var out strings.Builder
    for _, chunk := range []string{"138", "0013", "8000"} {
        out.WriteString(d.Feed(chunk))
    }
    out.WriteString(d.Flush())
    if strings.Contains(out.String(), "13800138000") { t.Fatalf("phone leaked: %q", out.String()) }
    if !strings.Contains(out.String(), "[[PHONE_") { t.Fatalf("not redacted: %q", out.String()) }
}

func TestDetectorMatchSpanningBoundary(t *testing.T) {
    d := NewStreamDetector(compiledPhoneRule())
    a := d.Feed("call 1380013") // 匹配未完成
    b := d.Feed("8000 now")
    if strings.Contains(a+b, "13800138000") { t.Fatalf("leaked: %q%q", a, b) }
}

func TestDetectorFlushWithoutMatch(t *testing.T) {
    d := NewStreamDetector(compiledPhoneRule())
    if got := d.Feed("hello"); got != "" { t.Fatalf("should hold tail, got %q", got) }
    if got := d.Flush(); got != "hello" { t.Fatalf("flush = %q", got) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/stream/ -run TestDetector -v
```

- [ ] **Step 3：实现**

按上述伪代码。注意 `H=0`（无流式规则）时退化为直接转发。

- [ ] **Step 4：运行测试与 fuzz**

```bash
go test ./backend/internal/gateway/stream/ -v -race
go test ./backend/internal/gateway/stream/ -run TestDetector -fuzz FuzzDetector -fuzztime 30s
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/stream
git commit -m "feat(gateway): stateful stream detector with holdback"
```

**验收**：手机号分三段、跨边界、无命中、截断四种场景全部不泄露；fuzz 无 panic。

---

### T18：流式脱敏与事件重建

**目标**：把检测器输出写回 SSE 事件，保持 SDK 可解析。

**依赖**：T17。

**文件**
- Modify: `backend/internal/gateway/proxy/proxy.go`
- Create: `backend/internal/gateway/proxy/stream_response.go`
- Create: `backend/internal/gateway/proxy/stream_response_test.go`
- Create: `test/integration/gateway/sdk/openai_test.go`
- Create: `test/integration/gateway/sdk/anthropic_test.go`
- Create: `test/integration/gateway/sdk/testdata/*.jsonl`

**接口**
```go
func (h *handler) streamResponse(w http.ResponseWriter, resp *http.Response, route routing.Route, d *StreamDetector) error
```

**步骤**

- [ ] **Step 1：写失败测试**

使用 `httptest` + Mock 上游逐事件发送；断言：

- 输出仍是合法 SSE；
- 手机号被替换；
- `[DONE]` 原样出现；
- 非文本字段（`id`、`model`）保持；
- 客户端收到的事件数量可以变化，但拼接后的文本正确。

```go
func TestStreamRedaction(t *testing.T) {
    evs := []string{
        `data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"138"}}]}` + "\n\n",
        `data: {"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"00138000"}}]}` + "\n\n",
        `data: [DONE]` + "\n\n",
    }
    out := runStream(t, evs, compiledPhoneRule())
    if strings.Contains(out, "13800138000") { t.Fatalf("leaked: %s", out) }
    if !strings.Contains(out, "[[PHONE_") { t.Fatalf("not redacted: %s", out) }
    if !strings.Contains(out, "[DONE]") { t.Fatalf("missing done: %s", out) }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/proxy/ -run TestStreamRedaction -v
```

- [ ] **Step 3：实现**

循环：

1. `framer.Next()`
2. `adapter.Parse(ev)`
3. 若 `Delta.Text != ""`：`emit := det.Feed(delta.Text)`；若 `emit != ""`，用 `delta.WithText(emit)` 重建事件并写出 + Flush。
4. 若无可发文本：原样写 `ev.Raw` + Flush（保证 `[DONE]`、`message_stop` 及时到达）。
5. 结束：`det.Flush()`，若非空则用一个合成的文本事件写入（同协议结构），再转发终止事件。

注意：`Flush` 产生的文本必须挂在最后一个可用的文本事件上；若流已结束且没有可用事件，记录 `flush_after_terminal` 并丢弃剩余（同时告警）。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/proxy/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/proxy
git commit -m "feat(gateway): streaming redaction with event rebuild"
```

**验收**：OpenAI/Anthropic 两种流都能被官方 SDK 解析；`[DONE]`/`message_stop` 不被吞；SDK 回放（openai-python、anthropic-sdk-python、Vercel AI SDK）对脱敏后的文本、tool_calls、usage 与直连一致。

---

### T19：响应阻断与严格模式（A/C）

**目标**：实现 `finish_reason=content_filter`、`event: error`，以及路由级 strict 全缓冲。

**依赖**：T18。

**文件**
- Create: `backend/internal/gateway/proxy/block.go`
- Create: `backend/internal/gateway/proxy/strict.go`
- Create: `backend/internal/gateway/proxy/strict_test.go`
- Create: `test/integration/gateway/security/ssrf_test.go`
- Create: `test/integration/gateway/security/smuggling_test.go`
- Create: `test/integration/gateway/security/bomb_test.go`
- Create: `test/integration/gateway/security/header_test.go`
- Modify: `backend/internal/gateway/config/config.go`（`maxStrictBufferBytes`、`maxConcurrentStrict`）

**接口**
- `(*handler).blockStream(w, adapter, reason)`：发送终止事件并关闭。
- `(*handler).strictBuffer(ctx, resp, route) ([]byte, error)`：受 `maxStrictBufferBytes` 与 `maxConcurrentStrict` 限制。

**步骤**

- [ ] **Step 1：写失败测试**

（`newStrictHandler(maxBytes)` 是测试辅助函数，返回一个只启用 strict 缓冲的 handler。）

```go
func TestBlockEmitsContentFilter(t *testing.T) {
    out := runBlockingStream(t)
    if !strings.Contains(out, `"finish_reason":"content_filter"`) { t.Fatalf("got %s", out) }
    if !strings.Contains(out, "[DONE]") { t.Fatal("missing DONE") }
}

func TestStrictBufferLimit(t *testing.T) {
    h := newStrictHandler(8) // 8 bytes
    _, err := h.strictBuffer(context.Background(), strings.NewReader(strings.Repeat("x", 9)))
    if !errors.Is(err, ErrStrictTooLarge) { t.Fatalf("got %v", err) }
}

func TestStrictConcurrencyLimit(t *testing.T) {
    // 并发 32 个阻塞缓冲，第 33 个应返回 ErrStrictBusy
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/proxy/ -run "TestBlock|TestStrict" -v
```

- [ ] **Step 3：实现**

阻断：

- OpenAI：发送 `choices[].delta={}, finish_reason="content_filter"` 的 chunk，再发 `[DONE]`。
- Anthropic：发送 `message_delta`（`stop_reason="refusal"`）+ `message_stop`。
- 硬阻断：`event: error` + `{"type":"error","error":{"type":"api_error","message":"blocked_by_policy"}}`。

严格模式：

1. 响应头先发（SSE），每 15s `: ping`。
2. 读取 body 到有界 buffer，超限返回 `ErrStrictTooLarge`。
3. 全量检测；命中按策略 redact/block。
4. 发送缓冲内容（按原字节或改写后）。
5. 并发用带缓冲 channel 实现信号量，满返回 `ErrStrictBusy`（503）。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/proxy/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/proxy backend/internal/gateway/config
git commit -m "feat(gateway): response blocking and strict buffering mode"
```

**验收**：阻断后 SDK 能识别 `content_filter`/`refusal`；strict 超限与并发满都 fail-closed；保活不打断长缓冲；安全用例（SSRF、CL+TE 走私、解压炸弹、JSON 深度炸弹、Header 注入）全部通过。

---

### T20：Tool Calls 缓冲与处理

**目标**：按 index 缓冲完整参数，再检测/脱敏，最后完整下发。

**依赖**：T16、T17。

**文件**
- Create: `backend/internal/gateway/stream/toolcalls.go`
- Create: `backend/internal/gateway/stream/toolcalls_test.go`
- Modify: `backend/internal/gateway/protocol/stream_openai.go`
- Modify: `backend/internal/gateway/protocol/stream_anthropic.go`

**接口**
```go
type ToolBuffer struct { /* index → strings.Builder */ }
func (b *ToolBuffer) Add(index int, id, name, fragment string)
func (b *ToolBuffer) Complete(index int) (ToolCall, bool)
func (b *ToolBuffer) FlushAll() []ToolCall
```

**步骤**

- [ ] **Step 1：写失败测试**

- OpenAI：三个 `delta.tool_calls[0].function.arguments` 片段拼接成完整 JSON；
- Anthropic：`input_json_delta.partial_json` 片段拼接；
- 参数中含手机号 → 脱敏后仍是合法 JSON。

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/stream/ -run TestTool -v
```

- [ ] **Step 3：实现**

- OpenAI：在 `finish_reason == "tool_calls"` 时完成；若流结束未见 finish_reason，按 `[DONE]` 前最后一帧完成。
- Anthropic：在 `content_block_stop` 时完成对应 index。
- 完成后：解析 JSON → 对字符串叶子脱敏 → 重新序列化 → 以单个 `arguments` 分片下发。
- 解析失败：不下发改写，按原片段透传并记录 `tool_args_unparsed`。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/stream/ ./backend/internal/gateway/protocol/ -v
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/stream backend/internal/gateway/protocol
git commit -m "feat(gateway): buffered tool call inspection"
```

**验收**：参数完整后才检测；改写后 JSON 合法；解析失败不丢内容。

---

### T21：会话 Token 映射

**目标**：同一会话同一实体映射到同一占位符，支持可逆与不可逆两种模式。

**依赖**：T13。

**文件**
- Create: `backend/internal/gateway/redact/token.go`
- Create: `backend/internal/gateway/redact/token_test.go`
- Create: `backend/internal/gateway/redact/store.go`（接口）
- Create: `backend/internal/gateway/redact/store_local.go`（数据面 LRU + 控制面 API 客户端）
- Create: `backend/internal/transport/http/gateway_tokens.go`（控制面查询 API）
- Create: `backend/internal/storage/postgres/gateway_tokens.go`

**接口**
```go
type Tokenizer struct { /* HMAC key */ }
func NewTokenizer(master []byte) *Tokenizer
func (t *Tokenizer) Token(sessionID, entityType, value string) string // [[PHONE_a1b2c3]]
func (t *Tokenizer) Verify(sessionID, entityType, token string) bool

// ControlStore 只在控制面使用
type ControlStore interface {
    Put(ctx context.Context, sessionID, token, entityType string, plaintext []byte, ttl time.Duration) error
    Get(ctx context.Context, sessionID, token string) ([]byte, bool, error)
}

// Lookup 是数据面接口：本地 LRU + 控制面 API，不直接读 PostgreSQL
type Lookup interface {
    Get(ctx context.Context, sessionID, token string) ([]byte, bool, error)
}
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestTokenDeterministicWithinSession(t *testing.T) {
    tk := NewTokenizer([]byte("master"))
    a := tk.Token("s1", "phone", "13800138000")
    b := tk.Token("s1", "phone", "13800138000")
    if a != b { t.Fatalf("%s != %s", a, b) }
}
func TestTokenIsolatedAcrossSessions(t *testing.T) {
    tk := NewTokenizer([]byte("master"))
    if tk.Token("s1", "phone", "13800138000") == tk.Token("s2", "phone", "13800138000") {
        t.Fatal("sessions must not share tokens")
    }
}
func TestTokenCannotBeForged(t *testing.T) {
    tk := NewTokenizer([]byte("master"))
    if tk.Verify("s1", "phone", "[[PHONE_deadbeef]]") { t.Fatal("forged token accepted") }
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/redact/ -v
```

- [ ] **Step 3：实现**

```go
func (t *Tokenizer) Token(sessionID, entityType, value string) string {
    h := hmac.New(sha256.New, t.sessionKey(sessionID))
    h.Write([]byte(entityType)); h.Write([]byte{0}); h.Write([]byte(norm.NFKC(value)))
    sum := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h.Sum(nil))[:8]
    return fmt.Sprintf("[[%s_%s]]", strings.ToUpper(entityType), strings.ToLower(sum))
}
```

`sessionKey` 用 HKDF(master, salt=tenant, info=sessionID)。

Store：控制面写 PostgreSQL 表 `gateway_token_map(org_id, session_id, token, entity_type, ciphertext bytea, expires_at)`；数据面**不直接读表**，通过控制面 `GET /internal/gateway/tokens/{session}/{token}` 查询，并做 LRU 缓存（TTL 可配，默认 10 分钟，待确认）。控制面不可用时不还原原文，记录 `token_lookup_degraded`；确定性 token 的生成不依赖数据库。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/redact/ -v
bash scripts/ci/gateway-import-boundary.sh
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/redact backend/internal/storage/postgres backend/internal/transport/http
git commit -m "feat(gateway): deterministic session tokenization via control-plane lookup"
```

**验收**：同会话稳定、跨会话隔离、伪造 token 无法通过校验；数据面不直接访问 PostgreSQL；控制面不可用时降级不阻断。

---

### T22K：虚拟 Key（P1）

**目标**：应用身份认证；Key 由控制面创建、随 Bundle 下发，数据面只读缓存，不访问数据库。

**依赖**：T6。

**文件**
- Create: `backend/internal/gateway/auth/key.go`
- Create: `backend/internal/gateway/auth/key_test.go`
- Create: `backend/internal/gateway/admin/keys.go`
- Create: `backend/internal/transport/http/gateway_keys.go`
- Create: `backend/internal/transport/http/gateway_keys_test.go`
- Create: `backend/migrations/00039_gateway_keys.sql`（按实际分配顺延）
- Modify: `api/openapi/openapi.yaml`

**接口**
```go
type Identity struct { TenantID, AppID, KeyID string; AllowedModels []string }
type Verifier struct { /* Bundle 中的 key 元数据 + 服务端 HMAC 密钥 */ }
func (v *Verifier) Verify(raw string) (Identity, error) // 常数时间比较
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestKeyFormat(t *testing.T) { /* axg_<id>_<secret> 解析；缺段/多余段拒绝 */ }
func TestConstantTimeCompare(t *testing.T) { /* subtle.ConstantTimeCompare */ }
func TestDisabledOrExpiredKeyRejected(t *testing.T) { /* 401 */ }
func TestAllowedModelsEnforced(t *testing.T) { /* 模型不在白名单 → 403 */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/auth/ ./backend/internal/transport/http/ -run "Key" -v
```

- [ ] **Step 3：实现**

- 格式 `axg_<key_id>_<secret>`；secret 存 HMAC-SHA256；Key 只在创建响应中出现一次。
- 控制面写入 `gateway_keys` 表；发布策略时把 `key_id`、哈希、租户、应用、允许模型、状态编译进 Bundle。
- 数据面只读 Bundle 缓存校验，不访问 PostgreSQL；禁用/过期/允许模型检查在数据面完成。
- 权限：`gateway:read` / `gateway:write`；创建/禁用写管理审计。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/auth/ ./backend/internal/transport/http/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/auth backend/internal/gateway/admin backend/internal/transport/http backend/migrations api/openapi
git commit -m "feat(gateway): virtual keys distributed via bundle"
```

**验收**：Key 只在创建响应中出现一次；禁用/过期/模型越权被拒绝；数据面无数据库驱动依赖。

---

### T22C：Provider 凭证（P2）

**目标**：上游凭证信封加密存储，数据面按需取用并注入，永不落日志；数据面不直接读数据库。

**依赖**：T6、T22K。

**文件**
- Create: `backend/internal/gateway/upstream/credentials.go`
- Create: `backend/internal/gateway/upstream/credentials_test.go`
- Create: `backend/internal/gateway/admin/credentials.go`
- Create: `backend/internal/transport/http/gateway_credentials.go`
- Create: `backend/migrations/00042_gateway_credentials.sql`（按实际分配顺延）
- Create: `scripts/ci/gateway-import-boundary.sh`
- Modify: `api/openapi/openapi.yaml`

**接口**
```go
type Store struct { /* 控制面 KEK + 数据面缓存 */ }
func (s *Store) Put(ctx context.Context, orgID, providerID string, plaintext []byte) error // 控制面
func (s *Store) Fetch(ctx context.Context, orgID, providerID string) ([]byte, error)       // 控制面 API
func (s *Store) Inject(r *http.Request, providerID string) error                            // 数据面
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestCredentialRoundTrip(t *testing.T) {
    s := newStoreWithKEK(t, bytes.Repeat([]byte{1}, 32))
    if err := s.Put(context.Background(), "org", "openai", []byte("sk-test")); err != nil { t.Fatal(err) }
    got, err := s.Fetch(context.Background(), "org", "openai")
    if err != nil || string(got) != "sk-test" { t.Fatalf("%q %v", got, err) }
}
func TestCredentialNeverLogged(t *testing.T) { /* 错误路径断言字符串不含 sk-test */ }
func TestGatewayBinaryHasNoDatabaseDriver(t *testing.T) {
    // go list -deps ./backend/cmd/axivow-gateway 不包含 pgx
}
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/upstream/ -v
```

- [ ] **Step 3：实现**

- 信封加密：KEK 从 Secret 文件读（32 字节），每凭证随机 DEK，AES-256-GCM；密文存 `gateway_provider_credentials`。
- 数据面不读该表：控制面提供 `GET /internal/gateway/credentials/{id}`（服务身份），数据面短 TTL 缓存；Bundle 只出现 `credentialRef`。
- 注入：按 Provider 配置设置 `Authorization: Bearer` / `x-api-key` / `api-key`；**剥离客户端原始 Provider 凭证**（除非路由显式允许透传）。
- CI 增加 import 边界检查：`go list -deps ./backend/cmd/axivow-gateway | grep -q pgx` 必须为空。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/upstream/ -v -race
bash scripts/ci/gateway-import-boundary.sh
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/upstream backend/internal/gateway/admin backend/internal/transport/http backend/migrations api/openapi scripts/ci
git commit -m "feat(gateway): provider credentials with control-plane fetch"
```

**验收**：凭证错误不回显；客户端原始凭证默认不转发；数据面二进制不包含数据库驱动。

---

### T23：配额与用量

**目标**：RPM/TPM 限额与 token 计量，流式下也能结算。

**依赖**：T22K、T18。

**文件**
- Create: `backend/internal/gateway/quota/quota.go`
- Create: `backend/internal/gateway/quota/quota_test.go`
- Create: `backend/internal/gateway/quota/usage.go`
- Create: `backend/internal/gateway/quota/usage_test.go`

**接口**
```go
type Limiter interface {
    Allow(keyID string, tokens int, now time.Time) bool
}
func NewLocalLimiter(rpm, tpm int) Limiter   // 进程内令牌桶

type Usage struct { Input, Output, Total int; Source string } // actual | estimated
func ExtractUsage(protocol string, ev stream.Event) (Usage, bool)
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestRPM(t *testing.T) { /* 60 次/分钟，第 61 次拒绝 */ }
func TestTPMReserveThenSettle(t *testing.T) { /* 预留 100，实际 80，断言余额回补 */ }
func TestUsageFromOpenAIFinalChunk(t *testing.T) { /* stream_options.include_usage 的 usage 字段 */ }
func TestUsageFromAnthropicEvents(t *testing.T) { /* message_start input_tokens + message_delta output_tokens */ }
func TestUsageEstimatedMarked(t *testing.T) { /* 无 usage 时 Source=="estimated" */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/quota/ -v
```

- [ ] **Step 3：实现**

- 令牌桶：按 key 维护 `tokens` 与 `lastRefill`，`sync.Mutex` 保护；P3 多副本时按实例分摊配额（同一接口）。
- TPM：请求前按可配的字符/token 比估算（默认约 4 字符/token，待校准） + `max_tokens` 预留；响应后按实际结算，差额回补。
- Usage：OpenAI 末尾 chunk；Anthropic `message_start`/`message_delta`；缺失时估算并标记 `estimated`。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/quota/ -v -race
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/quota
git commit -m "feat(gateway): rpm/tpm quotas and usage accounting"
```

**验收**：超额返回 429 + `Retry-After`；estimated 不伪装为精确。

---

### T24T：Trace 存储与查询 API（P2）

**目标**：为可观测页提供 trace/span/generation 的写入、采样、正文捕获与查询；安全审计仍然不记录正文。

**依赖**：T15、T18、T21。

**文件**
- Create: `backend/internal/gateway/trace/model.go`
- Create: `backend/internal/gateway/trace/capture.go`
- Create: `backend/internal/gateway/trace/writer.go`
- Create: `backend/internal/gateway/trace/query.go`
- Create: `backend/internal/gateway/trace/store_postgres.go`
- Create: `backend/internal/gateway/trace/trace_test.go`
- Create: `backend/internal/storage/postgres/gateway_traces.go`
- Create: `backend/migrations/00040_gateway_traces.sql`
- Create: `backend/internal/transport/http/gateway_traces.go`
- Modify: `api/openapi/openapi.yaml`

**接口**
```go
type Trace struct {
    ID, SessionID, AppID, KeyID string
    Model, Provider, RouteID, Status string
    StartedAt time.Time
    LatencyMS, TTFTMS int
    InputTokens, OutputTokens int
    CostUSD float64
    Findings []FindingSummary
}
type Span struct {
    TraceID, SpanID, ParentID, Kind, Name string
    StartMS, DurationMS int
    Status string
}
type Query struct {
    From, To time.Time
    AppID, Model, Status, SessionID string
    Cursor string
    Limit  int // 默认 50，上限 200
}
type Store interface {
    Write(ctx context.Context, traces []Trace, spans []Span) error
    Query(ctx context.Context, q Query) (Page, error)
    Get(ctx context.Context, id string) (TraceDetail, error)
}
type ContentStore interface {
    Put(ctx context.Context, traceID string, content []byte, ttl time.Duration) error
    Get(ctx context.Context, traceID string) ([]byte, bool, error)
}
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestQueryCursorAndOrder(t *testing.T) {
    st := newTestStore(t)
    writeN(t, st, 3)
    page, err := st.Query(context.Background(), Query{From: time.Now().Add(-time.Hour), To: time.Now(), Limit: 2})
    if err != nil || len(page.Items) != 2 || page.NextCursor == "" { t.Fatalf("%+v %v", page, err) }
    next, _ := st.Query(context.Background(), Query{From: time.Now().Add(-time.Hour), To: time.Now(), Limit: 2, Cursor: page.NextCursor})
    if len(next.Items) != 1 { t.Fatalf("cursor page = %d", len(next.Items)) }
}
func TestCaptureOffByDefault(t *testing.T) { /* 默认不写正文；Get 返回 not found */ }
func TestCaptureSampleDeterministic(t *testing.T) { /* 同一 trace id 多次判定结果一致 */ }
func TestBlockAlwaysCaptured(t *testing.T) { /* block/redact/alert 100% 捕获 */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/trace/ -v
```

- [ ] **Step 3：实现**

- 模型：trace → span/generation；span 记录网关、检测、上游、流式四段。
- 存储：`Store` 接口；PostgreSQL 按日分区（按 7 天保留假设，行数 = 50M × 天数，待确认），span 以有界 JSONB 存在 trace 行；查询必须带时间范围，单页上限 200。
- 分页：后端 keyset/cursor，禁止 `OFFSET` 深分页；前端显示页码、页大小与跳页，但只允许在有界窗口（默认前 200 页 / 10,000 条）内跳转，超出必须缩小时间范围或按 trace id 精确查询。
- 采样：按 trace id 哈希做确定性采样；比例可配（10% / 20% / 50% / 100% / 仅高风险，默认 20%）；block/redact/alert 100%。
- 正文：关闭时只写元数据；开启时先脱敏，再 gzip + AES-GCM 写入 `gateway_trace_content` 日分区表，TTL 7 天，按 trace id 读取。
- API：`/traces`、`/traces/{id}`、`/traces/{id}/content`、`/sessions/{id}/traces`；权限 `gateway:trace:read` / `gateway:trace:content`；读取正文写审计。
- 安全审计接口不因本任务改变，仍不含正文。

- [ ] **Step 4：运行测试与基准**

```bash
go test ./backend/internal/gateway/trace/ -v -race
go test ./backend/internal/gateway/trace/ -bench BenchmarkWrite -benchmem
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/trace backend/internal/storage/postgres backend/internal/transport/http backend/migrations api/openapi
git commit -m "feat(gateway): trace store, sampling and query API"
```

**验收**：默认不捕获正文；采样确定且高风险 100%；查询必须带时间范围、支持游标；读取正文有审计；在 POC 确定的基线行数下达到可接受的首屏延迟（目标值由 POC 标定；不达标先调索引/分区/只读副本，不引入第二套存储）。

---

### T24S：Gateway 告警写入敏感数据事件（P2）

**目标**：Gateway 的 DLP 命中并入现有「敏感数据事件」列表，支持来源筛选与 trace 跳转；不另建第二套告警口径。

**依赖**：T15、T24T。

**文件**
- Create: `backend/migrations/00041_runtime_event_source.sql`
- Modify: `backend/internal/runtime/sensitive.go`
- Modify: `backend/internal/runtime/runtime.go`
- Modify: `backend/internal/storage/postgres/sensitive_events.go`
- Modify: `backend/internal/storage/postgres/runtime_ingest.go`
- Modify: `backend/internal/storage/postgres/runtime.go`
- Create: `backend/internal/storage/postgres/sensitive_events_gateway_test.go`
- Create: `backend/internal/gateway/events/sensitive.go`
- Create: `backend/internal/gateway/events/sensitive_test.go`
- Modify: `backend/internal/transport/http/sensitive_events.go`
- Modify: `api/openapi/openapi.yaml`
- Modify: `frontend/src/pages/runtime/data-events/index.tsx`（来源筛选、网关行）
- Create: `frontend/src/pages/runtime/data-events/gateway-link.test.tsx`

**接口**
```go
type GatewaySensitiveEvent struct {
    OrgID, AppID, RouteID, TraceID, Model, Direction, Decision string
    Categories []string
    Detections []runtime.SensitiveDetection
    ObservedAt time.Time
}
func (w *Writer) Write(ctx context.Context, ev GatewaySensitiveEvent) error
```

**步骤**

- [ ] **Step 1：写失败测试**

```go
func TestGatewayEventAppearsInSensitiveList(t *testing.T) {
    w := newWriter(t)
    _ = w.Write(context.Background(), GatewaySensitiveEvent{
        OrgID: "org", AppID: "app", TraceID: "trace_1", Direction: "request",
        Categories: []string{"pii.phone_cn"}, ObservedAt: time.Now(),
    })
    page, err := store.ListSensitiveEvents(context.Background(), "org", runtime.SensitiveEventFilter{Source: "gateway"})
    if err != nil || len(page.Items) != 1 || page.Items[0].Source != "gateway" { t.Fatalf("%+v %v", page, err) }
}
func TestGatewayEventIdempotent(t *testing.T) { /* 同一 trace+direction 写两次只有一行 */ }
func TestAgentRowsUnchanged(t *testing.T) { /* source 默认 agent，旧查询结果不变 */ }
```

- [ ] **Step 2：运行确认失败**

```bash
go test ./backend/internal/gateway/events/ ./backend/internal/storage/postgres/ -run Sensitive -v
```

- [ ] **Step 3：实现**

- 迁移：`runtime_events` 增加 `source text NOT NULL DEFAULT 'agent'`；`endpoint_id` 改为可空；CHECK 约束（agent 必须有 endpoint，gateway 可无）；唯一索引 `(organization_id, source, event_id)`。
- 兼容性：排查所有读取 `runtime_events` 的查询，INNER JOIN endpoints 改为 LEFT JOIN；`runtime_ingest` 的 agent 写入路径保持 NOT NULL 语义并加回归测试；`installation_id` 对 gateway 用 `gateway:<org>`，不复用 agent 安装身份。
- 写入：`source='gateway'`、`agent_product='ai-gateway'`、`native_event_name='GatewayRequest'|'GatewayResponse'`；`normalized_fields` 写 `_axivow_dlp` 与 `_axivow_gateway`（app_id/route_id/trace_id/model/decision）。
- 查询：`SensitiveEventFilter` 增加 `Source`；列表查询返回 source 与网关字段。
- 前端：敏感数据事件页增加来源筛选（全部/Agent/Gateway）；网关行显示应用、模型、trace 链接，不显示主机；Agent 行保持现状。

- [ ] **Step 4：运行测试**

```bash
go test ./backend/internal/gateway/events/ ./backend/internal/storage/postgres/ -v
cd frontend && npm run test -- data-events
```

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway/events backend/internal/runtime backend/internal/storage/postgres backend/internal/transport/http backend/migrations api/openapi frontend/src/pages/runtime/data-events
git commit -m "feat(gateway): write gateway findings into sensitive data events"
```

**验收**：网关告警出现在敏感数据事件；来源筛选可用；网关行不显示主机且有 trace 链接；Agent 行与旧查询不变；不保存正文。

---

### T24F：前端——模型与路由、请求记录、可观测、用量与健康（P2）

**目标**：把 `/gateway/routes`、`/gateway/requests`、`/gateway/observability`、`/gateway/usage` 从占位替换为可用页面；把原「运行时安全 → 可观测性」迁移并重构到网关；策略编辑仍留在「安全防护」。

**依赖**：T15、T22C、T23、T24T、T24S。

**文件**
- Modify: `frontend/config/routes.ts`（新增 `/gateway/observability`；`/runtime/observability` 的保留/删除待确认）
- Delete（待确认后执行）: `frontend/src/pages/runtime/observability/index.tsx`（端点采集覆盖仍由终端详情的「发现覆盖」提供，不迁入网关）
- Create: `frontend/src/pages/gateway/routes/index.tsx`
- Create: `frontend/src/pages/gateway/routes/service.ts`
- Create: `frontend/src/pages/gateway/routes/index.test.tsx`
- Create: `frontend/src/pages/gateway/requests/index.tsx`
- Create: `frontend/src/pages/gateway/requests/service.ts`
- Create: `frontend/src/pages/gateway/requests/index.test.tsx`
- Create: `frontend/src/pages/gateway/observability/index.tsx`
- Create: `frontend/src/pages/gateway/observability/service.ts`
- Create: `frontend/src/pages/gateway/observability/index.test.tsx`
- Create: `frontend/src/pages/gateway/usage/index.tsx`
- Create: `frontend/src/pages/gateway/usage/service.ts`
- Modify: `frontend/src/services/axivow/gateway.ts`

**步骤**

- [ ] **Step 1：写失败测试**

```tsx
it('shows trace list and capture state', async () => {
  mockTraces({ total: 50000000, items: [{ id: 't1', session: 's1', model: 'gpt-5', latency: '1.24s', tokens: 812 }] });
  render(<ObservabilityPage />);
  expect(await screen.findByText('50,000,000 条 trace')).toBeInTheDocument();
  expect(screen.getByText('trace_…')).toBeInTheDocument();
  expect(screen.getByText(/结果已截断/)).toBeInTheDocument();
  expect(screen.getByText('1 / 200')).toBeInTheDocument();
});
```

- [ ] **Step 2：运行确认失败**

```bash
cd frontend && npm run test -- gateway/observability
```

- [ ] **Step 3：实现**

- `routes`：Provider 列表（名称、Base URL、凭证引用、状态）；路由列表（Host、Path、协议、Provider、`streamingProfile`）；`streamingProfile` 用 `Segmented`/`Radio` 展示 `experience` 与 `strict`，并附风险说明；顶部"编辑检测规则"跳转 `/protection/sensitive-data`。
- `requests`：ProTable 列：时间、应用/Key、模型、Provider、决策（allow/alert/redact/would_block/block）、命中规则、状态码、总延迟、TTFT、是否流式；筛选按时间/决策/应用，提供"定位时间"；分页为页码 + 页大小 + 跳页，最多 200 页；空态区分"未部署"与"无请求"。
- `observability`：Langfuse 式 trace 视图。左侧按会话分组的 trace 列表（游标分页、已加载/上限、结果截断提示）；右侧详情含调用链瀑布（网关/检测/上游/流式）、输入输出（受正文捕获控制）、Token/成本、检测与评分、元数据；筛选区提供"定位时间"，顶部显示查询范围、命中数、返回上限、采样率、保留期与正文捕获开关。
- `usage`：两个标签——"用量"（RPM/TPM、token 区分 `actual`/`estimated`、成本、请求量、模型分布）与"健康与覆盖"（延迟分解、检测覆盖率与缺口表、流水线健康、最近异常、配置新鲜度）。原可观测页的运维指标全部落在这里。
- 迁移：若确认删除 `/runtime/observability`，旧路径重定向到 `/gateway/observability`；否则保留旧页并在文案上区分。端点覆盖能力保持在终端详情，不复制到网关页。

- [ ] **Step 4：运行校验**

```bash
cd frontend && npm run lint && npx antd lint ./src && npm run build
```

- [ ] **Step 5：提交**

```bash
git add frontend
git commit -m "feat(console): gateway routes, requests, observability and usage pages"
```

**验收**：四个页面可用；若确认删除 `/runtime/observability`，重定向生效且无死链；可观测页展示 trace、正文捕获状态与结果截断提示；请求记录只含实际经过网关的请求；用量页包含用量与健康/覆盖两个标签；`estimated` 用量不显示为精确值。

---

### P2 退出检查

- [ ] `go test ./backend/internal/gateway/... ./test/integration/gateway/... -race` 全绿。
- [ ] OpenAI/Anthropic 官方 SDK 对流式脱敏后的响应解析正常（文本、事件、`[DONE]`/`message_stop`）。
- [ ] 阻断场景客户端能识别 `content_filter` / `refusal` / `event: error`。
- [ ] strict 模式：8MiB 上限、32 并发、保活、fail-closed 全部有测试。
- [ ] 多轮对话同一手机号得到相同占位符。
- [ ] 配额超额返回 429；审计查询无原文。
- [ ] `/gateway/routes` 与 `/gateway/usage` 可用；`estimated` 用量明确标注。

---
## P3：交付收尾（T32–T33）

P3 只做压测与部署；T25–T31 属于候选能力，未确认前不排期（见附录：候选能力）。

---

### T32：性能与 soak 回归

**目标**：把 P0 的基线固化为 CI 回归，防止后续阶段劣化。

**依赖**：T0、T17、T18。

**文件**
- Create: `backend/internal/gateway/inspect/bench_test.go`
- Create: `backend/internal/gateway/stream/bench_test.go`
- Create: `backend/internal/gateway/trace/bench_test.go`
- Create: `test/load/gateway/run.sh`
- Create: `.github/workflows/gateway-bench.yml`（若仓库使用 GitHub Actions；否则放 `scripts/ci/gateway-bench.sh`）

**步骤**

- [ ] **Step 1：写基准**

覆盖：`Compile`、`Scan`（10/1000/10000 规则 × 1KB/10KB）、`Framer`、`Detector.Feed`、`Handler` 透传与流式。

- [ ] **Step 2：建立基线**

```bash
go test ./backend/internal/gateway/... -bench . -benchmem -count 10 > baseline.txt
```

- [ ] **Step 3：回归脚本**

`run.sh`：跑 bench → `benchstat baseline.txt current.txt` → 任一 p99/耗时回归 >10% 且 p<0.05 时退出非零。

- [ ] **Step 4：soak**

每夜 1 小时：1k 并发流 + 检测开启，监控 goroutine/RSS/fd；结束后断言回落到 ±5%。

- [ ] **Step 5：提交**

```bash
git add backend/internal/gateway test/load/gateway .github scripts/ci
git commit -m "test(gateway): performance baselines and regression gate"
```

**验收**：CI 能拦截明显劣化；基准数据可复现；soak 无泄漏。

---

### T33：部署与运维加固

**目标**：Compose profile、证书轮换、LKG 备份、runbook 可执行。

**依赖**：T6、T22C、T32。

**文件**
- Create: `deployments/docker/compose.gateway.yaml`（或修改现有 compose 增加 profile）
- Create: `docs/operations/gateway-runbook.md`
- Create: `scripts/gateway/smoke.sh`
- Modify: `configs/gateway.yaml`（补充 TLS、trace 段的部署示例）

**步骤**

- [ ] **Step 1：Compose**

```yaml
services:
  gateway:
    profiles: ["gateway"]
    image: axivow/backend:${VERSION}
    command: ["/usr/local/bin/axivow-gateway", "--config", "/etc/axivow/gateway.yaml"]
    ports: ["8443:8443"]
    volumes:
      - ./configs:/etc/axivow:ro
      - ./secrets:/etc/axivow/secrets:ro
    read_only: true
    security_opt: ["no-new-privileges:true"]
    cap_drop: ["ALL"]
```

- [ ] **Step 2：校验**

```bash
docker compose -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml config --quiet
```

- [ ] **Step 3：runbook**

覆盖：启动/停止、健康检查、证书轮换、LKG 恢复、控制面故障、上游故障、回滚、PostgreSQL 分区创建/过期 DROP、trace/正文容量与磁盘告警、正文表不可用时的降级。

- [ ] **Step 4：smoke**

`smoke.sh`：`/livez`、`/readyz`、一次透传请求、一次 SSE 请求、审计可查。

- [ ] **Step 5：提交**

```bash
git add deployments configs scripts/gateway docs/operations
git commit -m "chore(gateway): compose profile, smoke test and runbook"
```

**验收**：Compose 校验通过；smoke 全绿；runbook 步骤在测试 VM 上实际走通。

---

### P3 退出检查

- [ ] T32 基准回归与 soak 达标；阈值由 M0b 基线确定，不是固定数字。
- [ ] T33 Compose profile、runbook、PostgreSQL 分区/保留期演练在测试 VM 上走通。
- [ ] 四个前端页面已在 P2 验收；P3 不新增页面。
- [ ] 候选能力未启用，则不执行其验收，也不在发布说明中声称已交付。

---
## 测试策略

### 分层

| 层级 | 范围 | 工具 | 运行时机 |
| --- | --- | --- | --- |
| 单元 | 每个包的纯逻辑（framer、检测、脱敏、路由、配置） | `go test` | 每次提交 |
| 集成 | 代理 + Mock 上游 + Bundle 控制面 | `go test ./test/integration/gateway/...` | 每次 PR |
| SDK 兼容 | 官方 SDK 回放真实响应 fixture | `test/integration/gateway/sdk` | 每次 PR（P2 起） |
| Fuzz | framer、JSON walker、脱敏、策略解析 | `go test -fuzz` | nightly + 关键 PR |
| 基准 | 编译、扫描、转发、流式 | `go test -bench` + benchstat | nightly |
| 压测 | 开放模型、长流、慢客户端 | `test/load/gateway` | 每阶段退出前 |
| Soak | 1 小时 1k 并发流 | 同上 | nightly（P2 起） |
| 安全 | SSRF、走私、炸弹、越权、密钥泄漏 | 集成测试 + 人工检查 | 每阶段退出前 |
| 端到端 | 控制台 + 网关 + Mock 上游 | Playwright | P3 起 |

### 测试数据规则

- 只使用合成数据；fixture 中的手机号、身份证、密钥必须是明显的测试值（如 `13800138000`、`AKIAIOSFODNN7EXAMPLE`）。
- 禁止把真实客户流量、真实 Key 写入 fixture 或基准文件。
- 脱敏测试必须同时有"正例命中"和"反例不命中"。

### 必须存在的测试清单

| 能力 | 测试 |
| --- | --- |
| SSE 规范 | 三种换行、多行 data、注释、`[DONE]`、1MiB 上限、EOF 未闭合 |
| 跨块匹配 | 手机号拆三段、匹配跨事件边界、无命中、截断 |
| 流式脱敏 | OpenAI/Anthropic 两种协议、事件重建、`[DONE]`/`message_stop` 保留 |
| 阻断 | `content_filter`、`refusal`、`event: error` 三种终止 |
| 严格模式 | 8MiB 上限、32 并发、保活、fail-closed |
| Tool Calls | 片段拼接、脱敏后 JSON 合法、解析失败降级 |
| 会话映射 | 同会话稳定、跨会话隔离、伪造 token 拒绝 |
| 租户隔离 | 跨租户 Key、Bundle、审计查询 |
| 密钥安全 | 审计/日志/错误响应中无明文 |
| 故障 | 检测 panic/超时、上游超时、控制面停机、客户端断开 |

---

## 文件所有权与并行规则

| 区域 | 文件 | 所有者 | 规则 |
| --- | --- | --- | --- |
| 数据面核心 | `backend/internal/gateway/{config,server,routing,proxy}` | 数据面负责人 | 单人串行修改 |
| 协议 | `backend/internal/gateway/protocol/*` | 协议负责人 | 每个协议独立文件，可并行 |
| 检测 | `backend/internal/gateway/inspect/*` | 检测负责人 | `Compile` 接口冻结后其他人只读 |
| 流式 | `backend/internal/gateway/stream/*` | 流式负责人 | 与检测负责人共同评审 |
| 控制面 | `backend/internal/gateway/admin/*`、`storage/postgres/gateway*.go`、`transport/http/gateway*.go` | 控制面负责人 | 与数据面通过 Bundle 契约解耦 |
| 共享契约 | `api/openapi/openapi.yaml` | 集成负责人单写 | 先合并契约再写实现 |
| 配置 | `configs/gateway.yaml`、`go.mod` | 集成负责人单写 | 新增依赖需评审 |
| 前端 | `frontend/src/pages/gateway/*`、`frontend/config/routes.ts` | 前端负责人 | 遵循 `frontend/CLAUDE.md`；只替换 `/gateway` 五个 planned 组件 |
| 测试工具 | `test/load/gateway/*`、`test/integration/gateway/*` | 测试负责人 | 不依赖生产代码内部实现 |

并行约束（必须遵守）：

1. 同一文件任何时刻只有一个写入者。
2. 跨模块先定接口：`Extractor`、`Delta`、`StreamDetector`、`Limiter`、`Bundle` 五个接口冻结后才允许并行。
3. 任何人不得为了"方便"修改别人负责的文件；需要变更时先提接口变更，由所有者改。
4. `api/openapi`、`go.mod`、根配置、迁移编号由集成负责人统一分配。

---

## 周计划

| 周 | 阶段 | 主要任务 | 周验收 |
| --- | --- | --- | --- |
| W1 | P0 | T0 直连基线、T1 配置 | 压测工具可跑；配置校验通过 |
| W2 | P0 | T2 服务、T3 路由 | 健康检查、优雅关闭、路由匹配 |
| W3 | P0 | T4 代理、T5 framer、M0b | 透传与 SSE 通过；网关开销报告 |
| W4 | P0 | T6 Bundle、T7 审计/指标、M1 | 控制面停机不宕机；M1 通过 |
| W5 | P1 | T8 OpenAI、T9 Anthropic | 两种请求提取通过 |
| W6 | P1 | T10 Responses、T11 规则编译 | 扫描基准有数据 |
| W7 | P1 | T12 评估、T13 改写 | observe/block/redact 正确 |
| W8 | P1 | T14 策略 API、T15 审计+查询 | 发布→生效→回滚闭环；审计可查 |
| W9 | P1 | T22K 虚拟 Key、T14F 应用页、M2 | 应用接入闭环；M2 通过 |
| W10 | P2 | T16 事件模型、T17 检测器 | 跨块不泄露 |
| W11 | P2 | T18 流式脱敏、T20 Tool Calls | SDK 解析正常 |
| W12 | P2 | T19 阻断/严格、T21 会话映射 | 阻断与多轮一致 |
| W13 | P2 | T24T Trace 存储（PostgreSQL 分区 + 聚合） | 查询基准有数据（行数按实际保留期） |
| W14 | P2 | T22C 凭证、T23 配额 | 凭证注入与配额正确 |
| W15 | P2 | T24S 敏感事件 | 网关告警可在敏感事件查到 |
| W16 | P2 | T24F 前端：路由、请求记录 | 两页可用 |
| W17 | P2 | T24F 前端：可观测、用量；M3 | 四页可用；M3 通过 |
| W18 | P3 | T32 压测、soak | 基准与 soak 达标 |
| W19 | P3 | T33 部署、M4 | 部署演练通过；M4 通过 |

> 周计划是排期假设，不是承诺。每个里程碑不通过时不进入下一阶段，宁可延后。

---

## 风险登记册

| ID | 风险 | 触发信号 | 缓解 | 责任 |
| --- | --- | --- | --- | --- |
| R1 | 流式改写导致 SDK 报错 | 客户端解析异常、事件缺失 | T18 的 SDK 回放；改写默认关闭，按路由开启 | 流式负责人 |
| R2 | holdback 使 TTFT 明显变差 | ΔTTFT p99 超 5ms | 按 `Lmax` 分级；长模式标 buffered | 流式负责人 |
| R3 | 中文 NER 不达标 | 评测 P/R 低于阈值 | 默认关闭；只承诺规则类 | 检测负责人 |
| R4 | 注入检测误杀正常业务 | observe 样本中误报率高 | 默认 alert；阻断需显式开启 | 检测负责人 |
| R5 | 会话标识不可得 | 多轮占位符不一致 | 降级到 key+前缀 hash；产品说明限制 | 脱敏负责人 |
| R6 | strict 模式内存叠加 | RSS 超预算 | 8MiB 上限 + 32 并发 + 503 | 代理负责人 |
| R7 | 控制面故障导致全量拒绝 | 网关 503 激增 | LKG + failureMode 可配 + 演练 | 控制面负责人 |
| R8 | 规则数量增长导致 p99 劣化 | 基准回归 | AC 预过滤；必要时 Vectorscan POC | 检测负责人 |
| R9 | 协议演进导致提取失效 | 新字段/新路径 | 未知字段透传；解析失败降级 | 协议负责人 |
| R10 | 文件冲突导致返工 | 多 Agent 同改一文件 | 所有权表 + 接口先行 | 集成负责人 |

---

## 任务完成定义（DoD）

每个任务合入前必须满足：

- [ ] 代码与测试同目录，测试覆盖任务列出的全部场景。
- [ ] `go test ./backend/internal/gateway/... -race` 与 `go vet` 通过（前端任务用 `npm run lint && npx antd lint ./src && npm run build`）。
- [ ] 无新增依赖；若必须新增，已在任务说明中记录用途、许可证与三平台兼容性，并经评审。
- [ ] 配置项已同步到 `configs/gateway.yaml` 示例、`config` 校验与本文档对应任务。
- [ ] 错误路径不泄露密钥、PII、上游地址。
- [ ] 审计字段齐全，且不含正文。
- [ ] 文档更新：涉及行为的任务更新架构文档对应章节；涉及 API 的任务更新 OpenAPI。
- [ ] 提交信息符合 `feat(gateway):` / `fix(gateway):` / `test(gateway):` 约定。
- [ ] 实际执行过的验证命令与结果写入 PR 描述；未运行的检查明确标注。

---

## 附录：任务索引

| ID | 任务 | 阶段 | 依赖 | 主要文件 |
| --- | --- | --- | --- | --- |
| T0 | POC 基准工具 | P0 | — | `test/load/gateway/*` |
| T1 | 配置与入口 | P0 | T0 | `gateway/config`、`cmd/axivow-gateway` |
| T2 | 服务与生命周期 | P0 | T1 | `gateway/server` |
| T3 | 路由 | P0 | T2 | `gateway/routing` |
| T4 | 反向代理 | P0 | T3 | `gateway/proxy` |
| T5 | SSE Framer | P0 | T4 | `gateway/stream` |
| T6 | Bundle | P0 | T3/T4 | `gateway/policy` |
| T7 | 审计与指标 | P0 | T4 | `gateway/audit`、`gateway/metrics` |
| T8 | OpenAI 提取 | P1 | T4 | `gateway/protocol` |
| T9 | Anthropic 提取 | P1 | T8 | `gateway/protocol` |
| T10 | Responses 提取 | P1 | T8 | `gateway/protocol` |
| T11 | 规则编译 | P1 | T8 | `gateway/inspect` |
| T12 | 评估决策 | P1 | T11 | `gateway/inspect` |
| T13 | 请求改写 | P1 | T12 | `gateway/protocol` |
| T14 | 策略 API | P1 | T6 | `gateway/admin`、`transport/http` |
| T14F | 前端：应用与接入 | P1 | T14/T15/T22K | `frontend/src/pages/gateway/apps` |
| T15 | 审计脱敏与查询 API | P1 | T12/T7 | `gateway/audit`、`gateway/proxy`、`transport/http`、`storage/postgres` |
| T16 | 事件模型 | P2 | T5 | `gateway/stream`、`gateway/protocol` |
| T17 | 流式检测 | P2 | T11/T16 | `gateway/stream` |
| T18 | 流式脱敏 | P2 | T17 | `gateway/proxy` |
| T19 | 阻断/严格模式 | P2 | T18 | `gateway/proxy`、`gateway/config` |
| T20 | Tool Calls | P2 | T16/T17 | `gateway/stream`、`gateway/protocol` |
| T21 | 会话映射 | P2 | T13 | `gateway/redact`、`storage/postgres` |
| T22K | 虚拟 Key | P1 | T6 | `gateway/auth`、`gateway/admin`、`transport/http` |
| T22C | Provider 凭证 | P2 | T6/T22K | `gateway/upstream`、`gateway/admin`、`transport/http` |
| T23 | 配额/用量 | P2 | T22K/T18 | `gateway/quota` |
| T24T | Trace 存储与查询 API | P2 | T15/T18/T21 | `gateway/trace`、`storage/postgres` |
| T24S | Gateway 告警写入敏感数据事件 | P2 | T15/T24T | `gateway/events`、`runtime/sensitive.go`、`data-events` |
| T24F | 前端：路由/请求/可观测/用量 | P2 | T15/T22C/T23/T24T/T24S | `frontend/src/pages/gateway/{routes,requests,observability,usage}` |
| T32 | 性能/soak | P3 | T0/T17/T18 | `gateway/*/bench_test.go`、`test/load` |
| T33 | 部署/运维 | P3 | T6/T22C/T32 | `deployments`、`configs`、`docs/operations` |

---

## 与架构文档的对应关系

| 架构章节 | 对应任务 |
| --- | --- |
| 6 高性能代理架构 | T1–T5 |
| 7 请求与响应处理 | T8–T13、T18 |
| 8 Streaming 方案 | T5、T16–T20 |
| 9 安全检测体系 | T11–T12 |
| 10 数据脱敏 | T13、T21 |
| 11 安全策略引擎 | T11–T14 |
| 12 插件架构 | T11（编译期插件接口） |
| 13 数据面/控制面 | T6、T14、T22K、T22C |
| 13.11 规模与存储分层 | T24T、T33 |
| 13.12 敏感数据事件整合 | T24S |
| 15 技术选型 | 全局约束 |
| 17 核心模块 | 文件结构总览 |
| 18 API 与接口 | T14、T22K、T22C |
| 18.5 控制台页面 | T14F、T24F |
| 18.6 Trace API | T24T |
| 19 性能测试 | T0、T32 |
| 20 高可用 | T6、T19 |
| 21 安全测试 | 测试策略 |
| 22 部署 | T33 |
| 23 阶段计划 | 本文档 |

> 计划与架构冲突时，以架构文档的安全语义为准；计划只负责顺序、文件和验收，不得自行放宽缓冲上限、失败语义或检测范围。

---

## 附录：候选能力（不排期，需单独立项）

以下能力曾在讨论中出现，但**不是你的明确要求**，也不在本次交付范围。保留描述仅供后续评估；未确认前不排期、不写入发布说明。

| 原任务 | 能力 | 前置条件 |
| --- | --- | --- |
| T24 | 例外机制（按应用/路径/规则、带过期） | 产品确认首版是否需要 |
| T25 | L2 NER（本地模型，默认关闭） | 中文评测集、模型选型、性能数据 |
| T26 | Gemini 协议支持 | 协议矩阵确认 |
| T27 | Azure OpenAI 与兼容厂商 | 协议矩阵确认 |
| T28 | WebSocket / Realtime 策略 | 明确只做允许/拒绝、不做内容检测 |
| T29 | 多副本与配额分摊 | 部署形态确认 |
| T30 | 控制台灰度状态、健康详情、接入引导 | 界面评审 |
| T31 | 灰度/回滚 | 发布流程确认 |

这些能力如果启动，必须单独出计划、单独验收，不得回填进已交付的 P0–P2 验收项。
