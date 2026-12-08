# AI Security Gateway 技术架构

> 状态：2026-11-03 设计提案；Gateway 已实现 P0–P3，当前运行状态见 [`docs/operations/gateway-runbook.md`](../operations/gateway-runbook.md)。
> 日期：2026-11-03
> 适用范围：Axivow 可选 AI Security Gateway（`backend/cmd/axivow-gateway`、`backend/internal/gateway/`）。
> 结论置信度标注约定：**【已确认】** 有源码或官方文档直接依据；**【公开数据】** 有可追溯的公开资料；**【工程推断】** 基于协议/运行时原理的推演；**【待 POC】** 必须实测才能定论。

## 目录

1. [项目背景与建设目标](#1-项目背景与建设目标)
2. [AI Gateway 基础原理](#2-ai-gateway-基础原理)
3. [开源项目调研](#3-开源项目调研)
4. [开源项目技术对比](#4-开源项目技术对比)
5. [AI API 协议兼容性研究](#5-ai-api-协议兼容性研究)
6. [高性能代理架构](#6-高性能代理架构)
7. [请求与响应处理机制](#7-请求与响应处理机制)
8. [Streaming 技术方案](#8-streaming-技术方案)
9. [AI 安全检测体系](#9-ai-安全检测体系)
10. [数据脱敏技术方案](#10-数据脱敏技术方案)
11. [安全策略引擎](#11-安全策略引擎)
12. [插件架构](#12-插件架构)
13. [数据面与控制面设计](#13-数据面与控制面设计)
14. [Go 与 Higress 技术路线对比](#14-go-与-higress-技术路线对比)
15. [最终技术选型](#15-最终技术选型)
16. [整体架构设计](#16-整体架构设计)
17. [核心模块设计](#17-核心模块设计)
18. [API 与内部接口设计](#18-api-与内部接口设计)
19. [性能及压力测试方案](#19-性能及压力测试方案)
20. [高可用与故障处理](#20-高可用与故障处理)
21. [安全测试与兼容性测试](#21-安全测试与兼容性测试)
22. [部署架构](#22-部署架构)
23. [分阶段开发计划](#23-分阶段开发计划)
24. [技术风险与待验证事项](#24-技术风险与待验证事项)
25. [最终结论](#25-最终结论)
- [附录 A：20 个关键工程问题](#附录-a20-个关键工程问题)
- [附录 B：参考来源](#附录-b参考来源)

---

## 1. 项目背景与建设目标

### 1.1 背景

Axivow 的定位是统一的 AI 安全平台，覆盖 Agent、Skill、MCP 与 Prompt。现有架构中，端点 Agent 能看到的是"AI Agent 运行时的可见事件"——Hook 参数、工具调用、部分会话内容。这带来两个结构性盲区：

1. **完整模型请求/响应不可见**。Hook 只能看到 Agent 组装出的局部内容，看不到真正发往模型的完整 HTTP Body，也看不到模型返回的完整响应流。
2. **端点侧无法做出口内容治理**。DLP、Prompt Injection、敏感数据外发都发生在"请求离开企业边界之前"，端点 Agent 无法可靠阻断直连供应商的流量。

因此平台需要一个部署在 AI 应用与模型供应商之间的独立入口——AI Security Gateway。它在**不改变 AI 应用调用方式**的前提下透明转发请求与响应，并在转发链路中执行安全检测、脱敏、阻断和审计。

这一能力与 `docs/design/security/2026-11-03-model-endpoint-egress-control.md` 中的"网关收口"执行面一致：配置准入、DNS、系统代理、网关四层叠加，网关负责"让请求过不去"并提供集中审计，而不是替代其他三层。

### 1.2 现有架构约束（必须遵守）

| 约束 | 来源 | 对网关设计的影响 |
| --- | --- | --- |
| Gateway 是**可选独立进程/容器**，与 Backend 同源码、同 OCI 镜像、不同入口 | `docs/architecture/deployment.md`、`backend/CLAUDE.md` | 不能做成 Envoy 旁挂的独立技术栈；默认不引入第二套运行时 |
| 配置**只来自 YAML 文件**，严格校验未知字段，禁止环境变量/插值/CLI 业务 flag | 根 `CLAUDE.md`、`backend/CLAUDE.md` | 数据面配置必须能表达为版本化 YAML + 控制面下发 bundle |
| YAML 不存密钥原文，只存 Secret 文件或凭证存储引用 | 同上 | 上游 Provider Key 采用引用 + 受控文件加载，日志禁止回显 |
| 模块化单体优先，未经评审不拆微服务 | `docs/architecture/backend-stack.md` | 网关是 Backend 的一个入口，不是新服务群 |
| PostgreSQL 为权威元数据存储；不在同步路径依赖数据库 | `backend/CLAUDE.md` | 数据面决策读本地 bundle，不读库 |
| 运行镜像 Distroless nonroot，无 shell/包管理器 | `deployment.md` | 依赖必须是静态可编译或随镜像内置的运行时资源 |
| 现有构建已包含 CGO（tree-sitter 静态扫描） | `go.mod` | CGO 并非绝对禁区，但网关不应依赖重型 C/C++ 运行时 |
| 观察≠阻断；无法检查必须标记为未检查 | 根 `CLAUDE.md` 安全约定 | 审计与 UI 必须区分检测、策略决定、端点执行与覆盖缺口 |

### 1.3 建设目标

**核心目标**：一个高性能、透明代理、协议兼容、具备双向安全检测能力的企业级 AI Security Gateway。

具体指标（设计目标，需 POC 验证，见第 19 章）：

1. **透明性**：官方 SDK（OpenAI/Anthropic/Google）无需改动即可接入；未知路径、未知字段透传不破坏。
2. **流式优先**：默认不关闭 SSE；响应检测在流式模式下有明确的能力边界与安全窗口说明。
3. **低开销**：无检测策略时接近纯反向代理；开启规则检测后额外延迟可控。
4. **可治理**：策略、规则、Provider、Key 由控制面管理并热更新；数据面不依赖数据库。
5. **可解释**：每次决策都有审计记录，且记录本身不成为新的敏感数据泄露点。

### 1.4 非目标

- 不是模型 API 中转/聚合站（不做计费转售、模型市场）。
- 不做 Agent 运行时安全（那是端点 Agent 的职责）。
- 不做 MCP Gateway（MCP 协议治理单独设计）。
- 不做 Skill 静态扫描（那是 Worker + 沙箱的职责）。
- 不在首阶段做跨地域高可用、多活、自动扩缩容。

### 1.5 已确认的产品决策

| 决策 | 结论 | 影响章节 |
| --- | --- | --- |
| 技术路线 | **Go 自研数据面**，不基于 Higress/Envoy | 第 14–15 章 |
| 首阶段检测范围 | **只承诺规则类检测**（PII 正则、校验位、凭证、词典）；NER 与语义注入标为实验能力 | 第 9 章、第 24 章 |
| 规则基础 | **复用** `backend/internal/dlp` 检测器与 `assessment/secrets` 规则 | 第 11 章 |
| 阶段范围 | **P0–P2 承诺交付，P3 收尾**；L2/多协议/多副本/灰度/例外为候选，未确认前不排期 | 第 23 章 |
| 流式安全策略 | 默认 A（流式 + holdback）；敏感路由按路由启用 C（全缓冲严格模式） | 8.8.1 |

---

## 2. AI Gateway 基础原理

### 2.1 网关在链路中的位置

```mermaid
flowchart LR
    subgraph Client[AI 应用 / Agent]
        SDK[官方 SDK 或 OpenAI 兼容客户端]
    end
    subgraph GW[AI Security Gateway]
        L[监听/TLS] --> A[认证与租户识别]
        A --> R[路由与上游解析]
        R --> P[协议识别与结构化提取]
        P --> D[检测/脱敏/策略]
        D --> F[上游转发]
        F --> DR[响应检测/脱敏]
        DR --> O[返回客户端]
    end
    subgraph Up[模型供应商]
        U1[OpenAI]
        U2[Anthropic]
        U3[Gemini]
        U4[兼容厂商]
    end
    SDK -->|HTTPS / SSE| L
    F -->|HTTPS, 连接池复用| U1 & U2 & U3 & U4
```

关键点：网关**不是**一个会重写协议的中间层。它首先是反向代理，安全能力是插入转发链路的过滤器。

### 2.2 三种代理模式

| 模式 | 定义 | 网关需要做什么 | 风险 |
| --- | --- | --- | --- |
| **透明透传 Passthrough** | 原样转发 method/path/header/body | 仅按 Host/Path 路由；不解码、不重组 | 最低；无法做内容检测 |
| **结构化旁路 Structured Inspection** | 解析 JSON 提取待检测文本，但**只读不改** | 解析 + 定位文本字段 + 检测 | 解析失败必须回退透传，不能丢请求 |
| **改写 Rewrite** | 对 Body 做脱敏/注入后重新编码 | 完整缓冲或流式改写 | 最高；可能破坏 SDK 行为、签名、长度、流式语义 |

本方案的默认策略：**总是先透传，检测能力按路径与 Content-Type 增量启用；改写只在策略明确要求且协议结构已识别时执行**。

### 2.3 协议识别的层次

1. **传输层**：HTTP/1.1 vs HTTP/2、TLS SNI、连接复用。
2. **路由层**：`Host` + `Path`（如 `/v1/chat/completions`、`/v1/messages`、`/v1beta/models/{model}:streamGenerateContent`）。
3. **结构层**：`Content-Type`（`application/json`、`text/event-stream`）+ JSON 顶层结构特征（`messages` / `input` / `contents` / `system`）。
4. **字段层**：按协议模板定位文本（见第 5 章）。

任一层识别失败 → 降级为透传并记录 `coverage_gap`，而不是拒绝请求。

### 2.4 数据面与控制面的最小划分

- **数据面**：单进程、无状态、只读本地配置 bundle；负责转发、检测、脱敏、审计事件产生。
- **控制面**：Backend 现有能力（身份、策略、审计、Provider 管理）；负责策略编译、版本化下发、审计落库。

首阶段**不做**独立控制面服务：控制面复用 Backend API Server 与 PostgreSQL，网关进程通过拉取式 bundle 同步配置。

---
## 3. 开源项目调研

> 说明：本章结论以源码、官方文档与仓库元数据为准。标注【源码】表示已核对核心代码；【文档】表示官方文档；【未验证】表示需要 POC。

### 3.1 MLX Tool（用户给出的地址）

- `https://github.com/unixsec/mlx-tool` 返回 **404**，仓库不存在。
- GitHub 用户 `unixsec` 存在，其公开仓库中有 `unixsec/mlx-toolkit`（2026-11-02 创建，MIT，Python，star 极少）。
- `mlx-toolkit` 的定位是：把 Apple Silicon Mac 变成私有 LLM 服务器，基于 mlx-lm / mlx-vlm，提供 OpenAI 兼容（部分多模态支持 Anthropic API）接口。
- **结论**：它是本地模型推理服务，不是 AI 网关，不具备反向代理、流量治理或安全检测能力，不能作为网关基础。不能根据项目名称推测其功能。

### 3.2 Higress

| 维度 | 事实 |
| --- | --- |
| 架构 | Go 控制面 + Envoy(C++) 数据面 + Istio CRD + 独立 Console |
| 插件 | Wasm（Go/Rust/JS），沙箱隔离 |
| 协议 | `ai-proxy` 插件支持 OpenAI/Anthropic/Gemini/Bedrock 等 provider 抽象，并可转换为 Claude 协议 |
| 流式 | `wasm-go` 提供 `ProcessStreamingRequestBodyBy` / `ProcessStreamingResponseBodyBy`；`ai-proxy` 已实现逐 chunk 与 SSE 事件级处理【源码】 |
| 请求 Body | 按 Envoy/Wasm 的 buffer limit 缓冲；响应可逐 chunk 改写【源码】 |
| 检测 | `ai-security-guard` 提供流式检测与脱敏框架，但其默认检测后端是**外部内容安全服务**（阿里云内容安全），不是本地引擎【源码/文档】 |
| 许可证 | Apache-2.0 |
| 活跃度 | 高（当日仍有提交） |

**对 Axivow 的价值**：协议适配与 SSE 分帧的实现可参考；`ai-security-guard` 的插件形态可参考，但检测引擎必须替换。

**需要注意**：README 提到 `checkResponse` 生效时流式可能退化为非流式，与代码中的流式 handler 存在表述冲突，若采用需 POC 验证。

### 3.3 LiteLLM

| 维度 | 事实 |
| --- | --- |
| 语言/架构 | Python（FastAPI/uvicorn/granian）+ Rust 原生扩展 |
| 定位 | 100+ 提供商的统一 OpenAI 兼容代理、虚拟 Key、预算、路由回退 |
| 流式 | 支持；通过 httpx/aiohttp 连接池与 HTTP/2【源码】 |
| 插件 | Python callback；guardrail 三阶段（pre_call / during_call / post_call），支持 BLOCK / MASK【源码】 |
| 请求/响应改写 | 支持（pre_call hook） |
| 阻断 | 支持（抛 HTTPException） |
| 许可证 | **MIT，但 `enterprise/` 目录为商业许可** |
| 活跃度 | 高（约 62k star） |

**对 Axivow 的价值**：多提供商适配表、虚拟 Key/预算模型、guardrail 三阶段语义可参考。

**不建议**：作为数据面基础。Python 运行时在 CPU 密集检测下会阻塞事件循环，且与 Axivow 的 Go 单 module 模型冲突。

### 3.4 Bifrost

| 维度 | 事实 |
| --- | --- |
| 语言/架构 | Go + fasthttp，模块化（core / transports / framework） |
| 定位 | 统一 23+ 提供商的 OpenAI 兼容网关，强调低延迟与故障转移 |
| 插件 | Go 插件：进程内 / `.so` / WASM【源码注释】 |
| Hook 链 | `HTTPTransportPreAuthHook → PreLLMHook → HTTPTransportStreamChunkHook → PostLLMHook`，支持短路与错误恢复【源码】 |
| 流式 | 每个 chunk 可处理后置 hook【源码】 |
| 许可证 | Apache-2.0；README 将 guardrails、聚类、MCP 等标为"企业部署"能力，OSS 与商业边界需法务确认 |
| 活跃度 | 高（约 9k star） |

**对 Axivow 的价值**：同为 Go，其插件 hook 链设计（尤其是流式 chunk hook 与短路语义）最值得直接借鉴；fasthttp 的取舍可作为性能对照。

### 3.5 Envoy AI Gateway / Agent Router

| 维度 | 事实 |
| --- | --- |
| 架构 | Go 控制面 + Envoy 数据面；通过 ext_proc 调用外部处理器 |
| 关键接口 | `extproc.Processor`、`BodyMutation`、`ImmediateResponse`【源码】 |
| 流式 | 支持；body 的处理模式（BUFFERED vs STREAMED）需按配置确认【未验证】 |
| 阻断 | 支持（`ImmediateResponse`） |
| 许可证 | Apache-2.0 |
| 变化 | 已更名 **Agent Router**，迁至 `theagentrouter/agent-router`；CRD 与镜像名不变 |

**对 Axivow 的价值**：如果要走"代理引擎 + 外部检测"路线，这是最成熟的参考；但其默认 ext_proc 超时（200ms）与失败语义需要显式配置。

### 3.6 Agent Gateway

| 维度 | 事实 |
| --- | --- |
| 语言/架构 | Rust（hyper/axum） |
| 定位 | Agent/MCP/A2A 流量代理 |
| 安全 | 内置 guardrail + webhook（Reject/mask、FailOpen/FailClosed）、CEL RBAC【文档】 |
| 许可证 | Apache-2.0 |
| 活跃度 | 中高（约 6k star） |

**对 Axivow 的价值**：Rust 数据面的工程范式、webhook guardrail 的失败语义可参考；与 AI API 网关的职责边界值得借鉴（它把 MCP/A2A 单独处理）。

### 3.7 Apache APISIX

| 维度 | 事实 |
| --- | --- |
| 架构 | Lua/OpenResty + etcd；插件可外置（Go/Java/Python runner） |
| AI 插件 | `ai-proxy`、`ai-prompt-guard` 等；流式 flush 间隔可配，keepalive pool 可配【源码/文档】 |
| 改写 | `override.request_body`、协议转换 |
| 阻断 | 支持（返回 400）【源码】 |
| 许可证 | Apache-2.0 |
| 活跃度 | 高（约 17k star） |

**对 Axivow 的价值**：Lua 侧流式 flush 与连接池参数可作为性能调优参考；但 Lua 的调试与维护成本高，不适合深度 DLP。

### 3.8 Kong AI Gateway

| 维度 | 事实 |
| --- | --- |
| 架构 | Kong Gateway（Lua/OpenResty）+ AI 插件 |
| 流式 | `parse-sse-chunk` 等过滤器；支持 enable-buffering【源码】 |
| 检测 | `ai-prompt-guard` 正则拦截；`ai-sanitizer` 明确为 **Enterprise** |
| 许可证 | OSS 为 Apache-2.0；关键 AI 安全能力在商业版 |
| 活跃度 | 高（约 44k star） |

**对 Axivow 的价值**：过滤器管道（parse-request → normalize → parse-sse-chunk）是清晰的实现范式；商业许可边界必须提前确认。

### 3.9 其他值得关注的项目

| 项目 | 事实 | 判断 |
| --- | --- | --- |
| Portkey Gateway | TypeScript/Node，MIT + 企业版；主仓 2026-05 后无推送 | 可参考产品形态；维护状态需评估 |
| Traefik AI Gateway | 核心 MIT，AI 能力在 Traefik Hub（商业） | 不适合作为开源基础 |
| TensorZero | Rust，Apache-2.0，LLM 可观测/优化 | 观察，不是代理基础 |
| llm-d | Kubernetes 推理编排，Apache-2.0 | 不在本问题范围 |

---

## 4. 开源项目技术对比

### 4.1 基础能力对比

| 项目 | 语言 | 数据面 | 插件隔离 | SSE 流式 | 流式改写 | 提前阻断 | 连接池 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Higress | Go + C++ | Envoy | Wasm 沙箱 | ✅ | ✅【源码】 | ✅ | Envoy cluster |
| LiteLLM | Python | FastAPI | 进程内 | ✅ | ✅ | ✅ | httpx/HTTP2 |
| Bifrost | Go | fasthttp | 进程内/.so/WASM | ✅ | ✅【源码】 | ✅【源码】 | fasthttp |
| Envoy AI GW | Go + C++ | Envoy | 进程隔离（ext_proc） | ✅ | ✅（BodyMutation） | ✅（ImmediateResponse） | Envoy |
| Agent Gateway | Rust | hyper | 进程内 + webhook | ✅ | 未确认 | ✅ | hyper |
| APISIX | Lua | OpenResty | Lua/外置 runner | ✅ | ✅ | ✅【源码】 | cosocket |
| Kong | Lua | OpenResty | Lua | ✅ | ✅ | ✅【源码】 | cosocket |

### 4.2 安全能力对比

| 项目 | 内置 DLP | PII 脱敏 | 凭证检测 | Prompt Injection | 说明 |
| --- | --- | --- | --- | --- | --- |
| Higress | 插件框架（后端为云 SaaS） | 有限（MultiModalGuard 模式） | 插件自研 | 插件/外部 | 检测引擎需替换 |
| LiteLLM | Guardrail 集成 | 依赖外部 | 依赖外部 | 依赖外部 | 无本地 DLP |
| Bifrost | 企业版 | 企业版 | 企业版 | 企业版 | OSS 边界需确认 |
| Envoy AI GW | 无（redaction 仅日志） | ❌ | ❌ | ❌ | 只做流量与凭据 |
| Agent Gateway | Guardrail webhook | 外部 | 外部 | 外部 | 需要自建检测服务 |
| APISIX | `ai-prompt-guard` 正则 | 有限 | 有限 | 正则 | 无 DLP 引擎 |
| Kong | `ai-prompt-guard`（OSS）/ `ai-sanitizer`（EE） | EE | EE | 正则/EE | 关键能力商业版 |

**共同结论**：没有一个开源项目提供"本地、可解释、可流式、可脱敏"的完整 DLP 引擎。安全检测必须自研或集成专业 DLP。

### 4.3 许可证与商业限制

| 项目 | 许可证 | 商业使用限制 |
| --- | --- | --- |
| Higress | Apache-2.0 | 无 |
| Bifrost | Apache-2.0 | 部分企业功能需商业授权（需法务确认边界） |
| Envoy AI Gateway / Agent Router | Apache-2.0 | 无 |
| Agent Gateway | Apache-2.0 | 无 |
| APISIX | Apache-2.0 | 无 |
| Kong | Apache-2.0（OSS） | AI 安全关键插件为 Enterprise |
| LiteLLM | MIT + `enterprise/` 商业许可 | 企业目录不可免费使用 |
| Portkey | MIT + 企业版 | 企业功能需授权 |
| Traefik | MIT（核心） | AI 网关为商业产品 |

### 4.4 可复用能力清单

| 来源 | 可复用的具体能力 | 复用方式 |
| --- | --- | --- |
| Higress | SSE 分帧、provider 抽象、流式事件处理 | 阅读实现，按 Go 接口重写 |
| Bifrost | 插件 hook 链（PreLLM / StreamChunk / PostLLM）、短路语义 | 直接借鉴接口设计 |
| Envoy AI GW | ext_proc 的 BodyMutation / ImmediateResponse 语义 | 设计参考，不引入 Envoy |
| APISIX | 流式 flush 间隔、keepalive pool 参数 | 配置参考 |
| Kong | 过滤器管道（parse-request → normalize → parse-sse-chunk） | 设计参考 |
| LiteLLM | 多提供商适配表、虚拟 Key/预算模型 | 产品模型参考 |
| Agent Gateway | guardrail webhook 的 FailOpen/FailClosed 语义 | 设计参考 |

### 4.5 为什么最终不选任何开源网关作为底座

| 理由 | 说明 |
| --- | --- |
| 检测引擎缺失 | 所有项目的安全能力都是"调用外部服务"或"简单正则"，没有本地 DLP |
| 流式改写语义不可控 | Envoy/Wasm/OpenResty 的缓冲与 flush 行为需要大量 POC 才能确认 |
| 运行时分裂 | 引入第二套运行时（Envoy/Wasm/Lua/Python）与 Axivow 的 Go 单体模型冲突 |
| 许可证边界 | Kong/LiteLLM/Bifrost 的关键能力在商业版 |
| 维护成本 | 三到四个组件的版本联动，长期升级成本高 |

**但保留借鉴**：协议适配、SSE 分帧、插件 hook 设计可以直接参考；如果未来需要边缘统一入口，Envoy AI Gateway 是首选的外部代理层。

---
## 5. AI API 协议兼容性研究

### 5.1 协议识别方式

网关按以下顺序识别协议，任一失败即降级为透传：

1. **Host**（如 `api.openai.com`、`api.anthropic.com`、`generativelanguage.googleapis.com`）——来自路由配置，不依赖客户端。
2. **Path**（如 `/v1/chat/completions`、`/v1/messages`、`/v1beta/models/{model}:streamGenerateContent`）。
3. **Content-Type**（`application/json`、`text/event-stream`）。
4. **JSON 顶层结构特征**（`messages` / `input` / `contents` / `system`）——仅用于 Host/Path 无法判定时。

不依赖 `User-Agent`（可伪造），不依赖 SDK 特征。

### 5.2 协议兼容性矩阵

| 厂商/协议 | 路径 | 鉴权 | 流式格式 | 文本位置 | Tool Call 形态 |
| --- | --- | --- | --- | --- | --- |
| OpenAI Chat Completions | `/v1/chat/completions` | `Authorization: Bearer` | SSE `data:` + `[DONE]` | `messages[].content`（string 或 parts） | `tool_calls[].function.arguments` 增量字符串 |
| OpenAI Responses | `/v1/responses` | 同上 | 具名事件 SSE（`event:` + `data:`） | `input`（string 或 items）/ `output[].content[].text` | `function_call` item + `function_call_arguments.delta` |
| Anthropic Messages | `/v1/messages` | `x-api-key` + `anthropic-version` | `event:` + `data:`，无 `[DONE]` | `system`、`messages[].content[].text` | `tool_use.input`（对象）；流式 `input_json_delta.partial_json` |
| Google Gemini | `/v1beta/models/{model}:generateContent`、`:streamGenerateContent?alt=sse` | `x-goog-api-key` 或 `?key=` | SSE（`alt=sse`）或 JSON 数组流 | `contents[].parts[].text`、`systemInstruction.parts[].text` | `functionCall{name,args}`，通常单帧完整 |
| Azure OpenAI | `/openai/deployments/{dep}/chat/completions?api-version=`；新 Foundry `/openai/v1/` | `api-key` 或 Entra `Bearer` | 同 OpenAI | 同 OpenAI | 同 OpenAI |
| 阿里云百炼（兼容模式） | `/compatible-mode/v1/chat/completions` | Bearer | OpenAI 形 + `[DONE]` | 同 OpenAI | OpenAI 形 |
| 阿里云百炼（原生 DashScope） | `/api/v1/services/aigc/text-generation/generation` | Bearer | SSE，`output.choices[].message.content` | `input.messages[].content` | 有限 |
| DeepSeek | `/chat/completions`；另有 `/anthropic/v1/messages` | Bearer | OpenAI 形 | 同 OpenAI + `reasoning_content` | OpenAI 形 |
| Kimi / Moonshot | `/v1/chat/completions` | Bearer | OpenAI 形 | 同 OpenAI | OpenAI 形 |
| 智谱 GLM | `/api/paas/v4/chat/completions` | Bearer | OpenAI 形 | 同 OpenAI + `reasoning_content` | OpenAI 形（`tool_stream` 控制流式参数） |
| 火山方舟 | `/api/v3/chat/completions` | Bearer | OpenAI 形 | 同 OpenAI + `reasoning_content` | OpenAI 形；model 可为 `ep-xxx` |

**核实说明**：

- 表中"OpenAI 形"表示路径、鉴权、SSE 帧格式与 OpenAI Chat Completions 兼容；私有字段（`reasoning_content`）原样透传。
- Gemini 的流式是**增量**片段（每个事件是一个完整的 `GenerateContentResponse` 信封，`parts[].text` 只含本段新增文本），不是累计快照。这一点已通过官方示例与第三方实现交叉核实；早期资料中"累计"的说法不成立。
- OpenAI Responses 的终止事件是 `response.completed`；是否额外发送 `[DONE]` 官方文档未明示，**标记为待实测**。
- 各厂商的 beta header（`anthropic-beta` 等）必须原样透传。

### 5.3 文本内容定位规则

这是检测与脱敏的取数依据。只对**文本叶子**做检测；只对确认可改写的字段做替换。

| 协议 | 字段路径 |
| --- | --- |
| OpenAI Chat 请求 | `$.messages[*].content`（string）或 `$.messages[*].content[*].text`（`type=text`）；`role=tool` 的 `content`；`$.messages[*].tool_calls[*].function.arguments`（JSON 字符串） |
| OpenAI Chat 响应 | `$.choices[*].message.content`；`$.choices[*].delta.content` |
| OpenAI Responses 请求 | `$.instructions`；`$.input`（string）或 `$.input[*].content`（string 或 `[*].text`） |
| OpenAI Responses 响应 | `$.output[*].content[*].text`；`$.output[*].arguments` |
| Anthropic 请求 | `$.system`（string 或 `[*].text`）；`$.messages[*].content`（string 或 `[*].text`）；`tool_result.content[*].text`；`tool_use.input`（对象，递归字符串叶子） |
| Anthropic 响应 | `$.content[*].text`；流式 `delta.text` / `delta.partial_json` |
| Gemini 请求 | `$.contents[*].parts[*].text`；`$.systemInstruction.parts[*].text` |
| Gemini 响应 | `$.candidates[*].content.parts[*].text` |
| Embeddings | `$.input`（string 或 string[]） |
| DashScope 原生 | `$.input.messages[*].content`；`$.output.choices[*].message.content` |

**永不修改**：

- `thinking` / `redacted_thinking` 及其 `signature`（签名校验会导致 400）；
- `cache_control`（改了就丢缓存）；
- `id`、`model`、`type`、`name`、`index`；
- 图片/音频 base64、`file_id`、`fileData`；
- 工具 schema（`parameters`、`input_schema`）。

### 5.4 三种代理模式

| 模式 | 定义 | 实现成本 | 兼容性风险 | 适用 |
| --- | --- | --- | --- | --- |
| **透明代理 Passthrough** | 原样转发 | 低 | 最低 | 默认 |
| **协议转换 Translation** | 把一个厂商协议转成另一个 | 高（N×M 适配器） | 高（私有字段丢失、SDK 校验失败） | 仅按路由显式配置 |
| **请求增强 Enrichment** | 注入字段（system、user id、`stream_options`） | 中 | 中（破坏前缀缓存、可能 400） | 仅按路由显式开启 |

**推荐**：默认 Passthrough；检测是"只读旁路"；改写只在策略命中时对最小片段执行；协议转换不作为产品默认能力。

### 5.5 Streaming 事件形态对比

| 协议 | 帧格式 | 终止语义 | 工具参数分片 |
| --- | --- | --- | --- |
| OpenAI Chat | `data: {chunk}\n\n` | `data: [DONE]` | `delta.tool_calls[i].function.arguments` 增量字符串，按 `index` 拼接 |
| OpenAI Responses | `event: <type>` + `data: {json}` | `response.completed`（`[DONE]` 待实测） | `response.function_call_arguments.delta` / `.done` |
| Anthropic | `event:` + `data:` | `message_stop`，无 `[DONE]` | `input_json_delta.partial_json`，按 `index`/`content_block` 拼接 |
| Gemini（`alt=sse`） | `data: {GenerateContentResponse}` | 连接关闭 | `functionCall` 通常单帧完整 |
| Gemini（默认） | JSON 数组流 | 连接关闭 | 同上 |
| DashScope 原生 | `data:` + `output.choices[].message.content` | 最后帧 `finish_reason=stop` | 有限 |

网关要点：

- 按**空行**分帧，不能按 TCP read 边界。
- Anthropic 需要维护 `index → content block` 状态机（`content_block_start` 建立，`content_block_delta` 追加，`content_block_stop` 结束）。
- Gemini 的 SSE 事件是增量而不是累计，直接拼接即可；但每个事件都带完整信封字段，改写时保留。
- `[DONE]` 不是 SSE 规范的一部分，只对 OpenAI 兼容协议有意义。

### 5.6 兼容性风险清单

| 风险 | 表现 | 规避 |
| --- | --- | --- |
| 反序列化丢未知字段 | 上游收到被裁剪的请求 | 透传路径禁用 struct；改写用局部替换 |
| HTML 转义改变字节 | `<` 变 `<`，缓存失效 | `SetEscapeHTML(false)` |
| 数字精度丢失 | 大整数变 float64 | `UseNumber()` 或不解析数值 |
| 改写破坏 prompt cache | 成本上升 | 只改最后一条 user 消息；未命中不改 |
| 改写 `thinking` 签名 | 400 | 黑名单字段永不改 |
| tool 参数跨帧 | 逐片改写破坏 JSON | 缓冲完整后处理 |
| Azure 路径差异 | deployment 在 path、`api-version` 必填 | 路由模板支持路径变量与查询保留 |
| 压缩响应 | 检测到乱码 | 先解压再检测；改写后重编码 |
| Content-Length 不一致 | 客户端挂起/截断 | 改写后重算；SSE 不设 |
| 严格 SDK 校验 | 客户端抛错 | 只改文本叶子，保留结构 |
| beta header 被过滤 | 功能不可用 | 全量透传非 hop-by-hop 头 |
| 不可解析体 | 被误判为错误 | 标记 `not_inspected` 并透传 |

### 5.7 不可解析但必须支持的类型

- `audio/speech`、`audio/transcriptions`（multipart 与二进制）；
- 图片生成返回（`b64_json` / URL）；
- 文件上传（`/v1/files`）；
- Gemini Files API；
- WebSocket（OpenAI Realtime、Gemini Live）；
- 大 base64 内联数据。

处理：限额内透传并标记 `not_inspected`；超限直接透传；**绝不因解析失败拒绝请求**。

---
## 6. 高性能代理架构

### 6.1 结论先行

数据面采用 **Go 自研**：`net/http` + `httputil.ReverseProxy` + 自定义 `RoundTripper`/`ModifyResponse` + 自定义检测接口。理由是工程约束而非语言偏好：

1. 仓库已是单一 Go module，网关必须与 Backend 同源码、同镜像、同发布版本（`deployment.md`）。
2. 检测、脱敏、策略、审计需要与转发**同进程**共享上下文（租户、策略版本、会话映射），跨进程调用会把每次请求变成 RPC。
3. LLM 请求的端到端延迟由模型生成（数百毫秒到数秒）主导，代理层开销相对很小（工程推断，需 M0b 实测）；Rust/Envoy 的尾延迟优势在本场景是否显著尚未验证，工程成本更高是定性判断而非量化结论。
4. Envoy 的检测外置路径（ext_proc）默认每条消息 `message_timeout=200ms`，超时返回 504/500，需显式 `failure_mode_allow` 才 fail-open——这恰好说明"代理引擎 + 外部检测服务"的默认语义对安全网关并不友好。

**但**：如果未来出现"必须先做边缘 TLS/多租户路由/WAF"且团队已有 Envoy 运维能力，可以在 Go 网关前面加一层 Envoy，检测仍在 Go 进程内。这不是首阶段方案。

### 6.2 Go 反向代理的核心机制

| 机制 | 行为 | 对本项目的含义 |
| --- | --- | --- |
| `ReverseProxy.ServeHTTP` | 复制请求、删除 hop-by-hop 头、调用 Transport、拷贝响应 | 默认已是正确的透传语义 |
| `FlushInterval` | 负值=每次 Write 后立即 flush；0=不周期 flush | SSE 必须立即 flush |
| `flushInterval()` 内部逻辑 | `Content-Type: text/event-stream` 或 `ContentLength == -1` 时**强制返回 -1** | 即使忘记设置，SSE 通常也不会被缓冲；但代理层自己包装 Writer 时仍要正确实现 `Flush` |
| `BufferPool` | 响应拷贝缓冲池（默认 32KB） | 复用缓冲，降低分配 |
| `ModifyResponse` | 在写回客户端前修改响应 | 响应检测/脱敏的挂载点 |
| `ErrorHandler` | 上游错误时接管响应 | 必须返回结构化错误且不泄漏上游地址 |
| `Director` / `Rewrite` | 改写请求 | 用 `Rewrite`（Go 1.20+），`SetURL` 会清理不安全的转发头 |

**已确认的坑**（来自 Go 标准库源码与文档）：

1. `http.Client.Timeout` 包含读取 body 的时间，会把长流截断；应使用 `Transport.ResponseHeaderTimeout` + `context` 控制。
2. `http.Server.WriteTimeout` 从读完请求头开始计时，长流会被中断；长连接场景应设为 0 或使用 `ResponseController.SetWriteDeadline` 按请求设置。
3. 包装 `http.ResponseWriter` 时必须实现 `Unwrap() http.ResponseWriter`，否则 `ResponseController.Flush` 返回 `ErrNotSupported`，SSE 会卡在 bufio 中。
4. `ReverseProxy` 带 body 的请求不可重放（未设置 `GetBody`），连接复用失败时 Transport 不会自动重试；流式响应一旦写出更不可能重试。
5. 默认 `MaxIdleConnsPerHost = 2`，高并发下会不断新建连接；必须按上游显式设置。

> 来源：Go 标准库源码 `net/http/httputil/reverseproxy.go`、`net/http/transport.go`、`net/http/responsecontroller.go`、`net/http/client.go`；文档 <https://pkg.go.dev/net/http/httputil>。

### 6.3 连接复用与连接池

```go
tr := &http.Transport{
    DialContext: (&net.Dialer{
        Timeout:   3 * time.Second,
        KeepAlive: 30 * time.Second,
    }).DialContext,
    TLSHandshakeTimeout:   5 * time.Second,
    ResponseHeaderTimeout: 120 * time.Second, // 只限制响应头，不截断流
    IdleConnTimeout:       90 * time.Second,
    MaxIdleConns:          512,
    MaxIdleConnsPerHost:   64,   // 默认仅 2，必须调整
    MaxConnsPerHost:       128,  // 防止单上游打满本地端口/内存
    ForceAttemptHTTP2:     true,
    DisableCompression:    true, // 保持上游原始 Content-Encoding，避免二次压缩
}
```

要点：

- **按上游（Provider host）分池**是 Transport 内建行为（key 为 scheme+addr+proxy+TLS 配置）。不要在网关层自己做连接池。
- `DisableCompression: true` 表示不自动加 `Accept-Encoding: gzip` 也不自动解压。若客户端自己带了 `Accept-Encoding`，上游可能返回 gzip；此时**检测前必须解压**，且回写时要保持原编码或重新压缩（见 7.7）。
- 复用率指标：通过 `httptrace.GotConnInfo.Reused` 与自定义 `DialContext` 计数获取，作为线上 SLO 之一。

### 6.4 超时分层

| 层级 | 参数 | 建议 | 说明 |
| --- | --- | --- | --- |
| 客户端读请求头 | `http.Server.ReadHeaderTimeout` | 10s | 防慢速攻击 |
| 客户端读请求体 | `ReadTimeout` 或按路由 | 30s / 大上传单独放宽 | 与最大 body 配合 |
| 客户端写响应 | `WriteTimeout` | **0**（或 `SetWriteDeadline`） | 长流不可用固定值 |
| 上游建连 | `Dialer.Timeout` | 3s | |
| 上游 TLS | `TLSHandshakeTimeout` | 5s | |
| 上游响应头 | `ResponseHeaderTimeout` | 60–120s | 推理模型首包可能很慢 |
| 上游流空闲 | 自定义看门狗 | 60–120s 无字节则取消 | **不能用绝对 deadline**，生成可持续数分钟 |
| 检测 | `context.WithTimeout` | 20–80ms（假设，待 POC 标定） | 超时按 fail-open/closed 策略处理 |
| 整体请求 | `context` 传播 | 由客户端断开驱动 | 客户端断开 → 取消上游 |

**看门狗**：包装响应 body 的 Reader，每次成功读取后重置一个 `time.AfterFunc`；超时则取消上游请求。这比设置 `Client.Timeout` 安全，因为 LLM 的输出节奏本身可能不均匀。

### 6.5 内存与 GC

四个内存来源，必须分别设上限：

| 来源 | 上限策略 |
| --- | --- |
| 请求体缓冲（检测用） | 有界前缀缓冲 256KB–2MB；超过则只做流式旁路/采样，并标记 `truncated` |
| 响应体缓冲（非流式 JSON 重写） | 仅 `Content-Length ≤ 4MB` 的 `application/json` 才全量缓冲 |
| SSE 事件缓冲 | 单事件上限 1MiB（可配）；超长事件直接转发并记录 `event_too_large` |
| 并发连接 | 全局/租户级信号量；超限 429/503 |

优化手段：

- `sync.Pool` 复用 32KB 拷贝缓冲（`ReverseProxy.BufferPool` 已支持）。
- 避免 `io.ReadAll` 后再 `bytes.NewReader` 的二次拷贝；小 JSON 可接受，SSE 绝不。
- 流式路径零拷贝：`io.TeeReader` 把字节同时喂给检测器与上游，检测器内部只保留滑动窗口。
- 监控 `runtime/metrics`：`/memory/classes/heap/objects:bytes`、`/sched/pauses/total/gc:seconds`、`/sched/goroutines:goroutines`。

### 6.6 背压

正确做法是**让检测慢直接变成读得慢**，通过 TCP 窗口回压上游，而不是无界排队：

```text
上游 → Response.Body → TeeReader(检测器) → 客户端 Write
                         ↑
              检测器未返回 → Read 不返回 → Write 停 → TCP 窗口收缩
```

- 同步检测：天然背压，内存有界。
- 异步检测：必须有**有界队列 + 丢弃策略 + drop 指标**，禁止"异步且无界"。
- 慢客户端：`ResponseWriter.Write` 阻塞会阻塞该请求的 goroutine，但不会阻塞其他连接（Go 每连接一个 goroutine）；需配合 `WriteTimeout` 或空闲看门狗清理。

### 6.7 故障隔离

| 故障 | 处理 |
| --- | --- |
| 检测 panic | 每请求 `recover`，记录堆栈，按 fail-open/closed 决策 |
| 检测超时 | `context` deadline 强制返回；不等待检测器自行退出 |
| 检测持续失败 | 熔断 30s，期间跳过检测并在指标中标记 `degraded` |
| 上游 5xx/超时 | 透传状态；按上游熔断，半开探测 |
| 控制面不可用 | 使用 last-known-good bundle；`/readyz` 标记 degraded，不退出 |
| 单请求内存超限 | 拒绝并返回 413；不 OOM 整个进程 |

**Fail-open vs fail-closed** 必须按策略类配置，而不是全局开关：

- Prompt Injection 检测超时 → fail-open + 告警（否则一个检测故障等于全员不可用）。
- 凭证外发阻断规则超时 → fail-closed（宁可不发）。
- 两者都必须在审计中记录"未完成检测"，不能写成"通过"。

### 6.8 协议版本

- **HTTP/1.1**：默认，SSE 最兼容。上游绝大多数 Provider 支持。
- **HTTP/2**：`ForceAttemptHTTP2: true`；端到端 h2 下 flush 语义仍由 `ResponseController` 保证。注意 h2 没有 chunked，但 SSE 依然按流 flush。
- **HTTP/3**：Go 标准库无 HTTP/3 server；`quic-go` 是主要实现；其 API 稳定性与单 listener 扩展性需按当前版本复核（本文不将其作为已确认结论）。**首阶段不做**；需要时在边缘 LB 终止 HTTP/3，回源用 h1/h2。
- **WebSocket**：OpenAI Realtime、Gemini Live 使用 WebSocket。`ReverseProxy` 支持 Upgrade 透传（Go 1.12+），但**无法做内容级检测**（帧协议、二进制音频）。首阶段策略：按 Host/Path 允许或拒绝，检测能力标记为 `unsupported`。

### 6.9 TLS

| 模式 | 适用 | 说明 |
| --- | --- | --- |
| 网关终止 TLS | 企业内网统一入口 | 证书热更新用 `tls.Config.GetCertificate` + 原子指针替换 |
| SNI 透传 | 需要端到端加密、网关只做路由 | Go 的 `httputil.ReverseProxy` 不直接支持 TCP 透传，需要单独的 TCP 代理路径 |
| mTLS | 应用身份认证 | `ClientCAs` + `tls.RequireAndVerifyClientCert`；证书 SAN 映射到应用身份 |

首阶段：**网关终止 TLS**，应用用 API Key 认证；mTLS 作为可选增强。

---

## 7. 请求与响应处理机制

### 7.1 处理流水线

```mermaid
flowchart TD
    A[接收请求] --> B[认证: 虚拟 Key（必选）/ JWT、mTLS（可选）]
    B --> C[租户与应用识别]
    C --> D[路由: Host + Path + model 字段]
    D --> E[协议识别: Content-Type + JSON 结构]
    E -->|识别失败| Z[纯透传 + coverage_gap]
    E -->|识别成功| F[请求体处理策略]
    F --> G[L0 结构解析 → L1 规则/DLP → 决策]
    G -->|block| H[返回 403 + 审计]
    G -->|redact| I[改写请求体]
    G -->|allow/warn| J[转发上游]
    I --> J
    J --> K[响应头处理]
    K --> L{响应类型}
    L -->|SSE| M[流式事件检测/脱敏]
    L -->|JSON 小体| N[全量检测/脱敏]
    L -->|二进制/未知| O[流式透传 + 标记未检查]
    M --> P[写回客户端]
    N --> P
    O --> P
```

### 7.2 请求体读取策略

核心原则：**能流式就不缓冲；必须缓冲时给出明确上限和降级行为**。

| 请求类型 | 策略 | 理由 |
| --- | --- | --- |
| 无 body（GET/HEAD） | 直接转发 | — |
| `application/json` ≤ 2MB | 全量缓冲 → 解析 → 检测/改写 → 重设 `Content-Length` | Prompt Injection、DLP 需要完整结构 |
| `application/json` > 2MB | 流式旁路 + 采样；只对前 N 字节做结构解析 | 避免大 body 推高内存与 TTFT |
| `multipart/form-data`、`audio/*`、二进制 | 流式透传，不做文本检测 | 无文本语义；标记 `not_inspected` |
| 图片 base64（在 JSON 内） | 只检测文本字段，跳过 base64 数据 | 图像内容检测需要 OCR/视觉模型，不在数据面同步做 |

**注意**：重新编码 JSON 会改变字节序列（键顺序、空格、HTML 转义）。若上游使用 prompt caching（Anthropic `cache_control`、OpenAI 自动前缀缓存），改写会让缓存失效。因此：

- 检测模式（只读）**绝不能**重新序列化，必须原样透传原始字节。
- 改写模式只在策略命中时执行，且尽量避免改动未命中的部分（见 7.5 的"局部替换"）。

### 7.3 响应处理策略

| 响应类型 | 策略 |
| --- | --- |
| `text/event-stream` | 逐事件流式检测；可改写（脱敏）或中断 |
| `application/json` 且 `Content-Length ≤ 4MB` | 全量读取 → 检测/脱敏 → 重算 `Content-Length` |
| `application/json` 且长度未知或 > 4MB | 流式透传 + 旁路检测（只告警） |
| `audio/*`、`image/*`、`application/octet-stream` | 直接流式透传，标记 `not_inspected` |
| 上游错误（4xx/5xx） | 透传状态码与 body；可选做错误信息脱敏（避免回显内部地址） |

**关键约束**：一旦响应头已写回客户端，状态码不可更改。响应侧"阻断"只能通过中断连接或发送错误事件实现（见第 8 章）。

### 7.4 JSON 解析与"不丢未知字段"

- **只读检测**：使用 `json.Decoder` + `json.RawMessage` 遍历，或 `gjson` 类只读查询；不反序列化到固定 struct。
- **需要改写**：使用保留顺序的解析方式，或对原文做**局部字节替换**（见下）。
- **禁止**：`map[string]interface{}` 直接 `json.Marshal` 回写——键顺序随机、数字精度丢失（大整数变 float64）、HTML 转义改变字节。这会破坏 prompt cache，甚至触发 SDK 校验失败。
- 数字精度：`json.Decoder.UseNumber()` 或直接不解析数值字段。

**局部替换优先于整体重编码**：在原始字节中找到待替换字符串的起止位置，只替换该片段，其余字节保持不变。前提是解析器能给出字节偏移（`json.Decoder.InputOffset()` 可辅助）。

### 7.5 脱敏后的重新编码

当必须整体重编码时：

```go
var buf bytes.Buffer
enc := json.NewEncoder(&buf)
enc.SetEscapeHTML(false) // 避免 < > & 被转成 < 等，保持最小差异
if err := enc.Encode(v); err != nil { return nil, err }
```

- `SetEscapeHTML(false)` 是必须的：默认会转义 `<`、`>`、`&`，导致 prompt 内容字节变化、缓存失效。
- 重新编码后必须同步 `Content-Length`；否则 HTTP/1.1 客户端会挂起或读截断。
- SSE 响应没有 `Content-Length`，改写不涉及长度同步（但仍不能改变事件边界，见 8.6）。

### 7.6 大 body 与多模态

- 单请求上限建议 32MB（可配），超限 413。
- 多模态 base64 内联会让 body 迅速膨胀；跳过 base64 字段的文本检测，只对同级的 `text` 字段检测。
- 流式请求（如 OpenAI 的 `stream: true` 只是响应流式，请求体仍是完整 JSON）：请求侧不存在 SSE 上传。
- 文件上传（`/v1/files`、`/v1/audio/transcriptions`）走 multipart，首阶段只透传 + 记录元数据。

### 7.7 压缩

- 上游返回 `Content-Encoding: gzip/br/zstd` 时，检测前必须解压。
- 解压后的 body 可能远大于压缩前；必须在解压时设置上限（如 4× 原始 `Content-Length`，且绝对上限 8MB），防止 zip bomb。
- 回写策略：**改写过就重新压缩或去掉 `Content-Encoding` 并重算长度**；未改写就原样透传压缩字节，避免不必要开销。
- 客户端 `Accept-Encoding` 默认透传；SSE 场景建议不主动请求压缩（多数 Provider 也不会压缩 SSE）。

### 7.8 头部处理

| 头 | 处理 |
| --- | --- |
| `Authorization` / `x-api-key` / `api-key` | 客户端凭据用于网关认证；上游凭据由网关按 Provider 配置注入，**不转发客户端原始凭据** |
| `Host` | 用 `Rewrite` + `SetURL`，上游 Host 取目标地址 |
| `X-Forwarded-For` / `X-Forwarded-Host` | 默认不信任客户端传入值；需要时由网关重新生成 |
| `Connection` / `Transfer-Encoding` / `Upgrade` 等 | hop-by-hop，`ReverseProxy` 自动剥离 |
| `Content-Length` | 未改写时原样；改写后重算；SSE 响应禁止设置 |
| `anthropic-beta`、`X-Request-Id`、厂商自定义头 | **全量透传**，不做白名单过滤 |
| `Accept-Encoding` | 透传；若网关需要检测压缩响应，先解压再按 7.7 处理 |

### 7.9 代码骨架

```go
type Gateway struct {
    proxy    *httputil.ReverseProxy
    pipeline *Pipeline        // 认证 → 路由 → 协议识别 → 检测
    sem      chan struct{}    // 并发闸门
    bufs     sync.Pool
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    select {
    case g.sem <- struct{}{}:
        defer func() { <-g.sem }()
    default:
        writeError(w, http.StatusServiceUnavailable, "gateway_busy")
        return
    }

    ctx, decision, err := g.pipeline.Prepare(r)
    if err != nil {
        writeError(w, http.StatusBadRequest, "invalid_request")
        return
    }
    if decision.Block {
        writeError(w, http.StatusForbidden, "blocked_by_policy")
        return
    }
    if decision.ReplaceBody != nil {
        r.Body = io.NopCloser(bytes.NewReader(decision.ReplaceBody))
        r.ContentLength = int64(len(decision.ReplaceBody))
        r.Header.Set("Content-Length", strconv.Itoa(len(decision.ReplaceBody)))
    }
    r = r.WithContext(ctx)
    g.proxy.ServeHTTP(w, r)
}
```

`Prepare` 内部按 7.2 的策略决定"读多少、是否改写"；`proxy.ModifyResponse` 按 7.3 决定响应处理方式。

---
## 8. Streaming 技术方案

### 8.1 为什么流式是核心难点

AI API 的价值有一半在首 Token 延迟（TTFT）。任何"读完再发"的方案都会把 TTFT 从几百毫秒推到数秒到数十秒。但安全检测天然需要上下文：

- 一个手机号可能被拆成 `138` + `0013` + `8000` 三个 delta。
- tool call 的 JSON 参数是逐片拼接的，单片不是合法 JSON。
- 响应已经发给客户端后，无法撤回。

因此本方案的基本立场是：**检测可以流式做，脱敏必须付出可控的滞后，阻断只能作用于未来字节**。三者不能混为一谈。

### 8.2 SSE 解析的正确做法

SSE 不是"按 chunk 读 JSON"。正确的解析规则（WHATWG 规范）：

| 规则 | 说明 |
| --- | --- |
| 行结束符 | CRLF、LF、裸 CR 三种；块末的 `\r` 可能只是 CRLF 的前半，必须留到下一块判断 |
| 事件边界 | **空行**才派发事件 |
| 多行 data | 多个 `data:` 行用 `\n` 连接成一个 data 值 |
| 注释 | `:` 开头，常用于 keepalive（`: ping`） |
| 字段解析 | 冒号后只去掉一个空格；字段名大小写敏感 |
| BOM | 开头 BOM 必须丢弃 |
| 结束语义 | OpenAI 用 `data: [DONE]`（非规范约定）；Anthropic 用 `event: message_stop`；Gemini 以连接关闭结束 |

**Chunked 传输与 SSE 正交**：Go 的 `http.Client` 已经解掉 chunked，`Body.Read` 的边界是任意的——一个事件可能跨多次 Read，一次 Read 可能含多个事件。**绝不能按 Read 边界切事件**。

```go
// 逐行增量读取一个 SSE 事件；不缓冲整条流
func ReadEvent(r *bufio.Reader) (typ string, data []byte, err error) {
    var lines [][]byte
    started := false
    for {
        b, e := r.ReadBytes('\n')
        if len(b) == 0 && e != nil {
            return "", nil, e
        }
        b = bytes.TrimRight(b, "\r\n")
        if len(b) == 0 { // 空行：事件结束
            if started {
                return typ, bytes.Join(lines, []byte("\n")), nil
            }
            continue
        }
        started = true
        if b[0] == ':' { // 注释 / keepalive
            continue
        }
        field, value, _ := bytes.Cut(b, []byte(":"))
        value = bytes.TrimPrefix(value, []byte(" "))
        switch string(field) {
        case "data":
            lines = append(lines, value)
        case "event":
            typ = string(value)
        }
    }
}
```

工程防护（参考 Higress `sse_framing.go` 的实现思路）：

- 单事件上限 1MiB；超限进入 RESYNC 状态，丢弃到下一个空行，记录 `event_too_large`。
- 流结束时若存在未闭合事件，先按已有内容 flush（部分上游不发最后的空行）。
- 裸 CR 与 `\r\n` 的待定状态必须持久化到下一次 Read。

> 规范来源：WHATWG HTML Standard, Server-sent events（<https://html.spec.whatwg.org/multipage/server-sent-events.html>）；RFC 9112 §7.1 Chunked Transfer Coding（<https://www.rfc-editor.org/rfc/rfc9112>）。实现参考：Higress `ai-proxy/provider/sse_framing.go`。

### 8.3 增量检测：有状态自动机 + 滞后窗口

**结论：基于固定长度模式的检测可以流式可靠完成；基于无界正则/全文语义的检测不能。**

两种实现路径：

| 路径 | 机制 | 滞后 |
| --- | --- | --- |
| 无状态窗口扫描 | 每次对 `[i-W, i)` 窗口重新匹配，窗口间重叠 `Lmax-1` | 检测延迟 ≤ W |
| 有状态自动机 | Aho-Corasick / Hyperscan streaming，状态跨块保留 | 转发滞后 `H = Lmax-1` |

`Lmax` 是**固定模式的最大长度**（含分隔符）。若规则含无界量词（`.*`、`+`），则不存在有限 `H`，必须限长（例如 `{0,4096}`）或接受边界漏检。

```go
type StreamDetector struct {
    ac   *ac.Automaton // 多模式匹配，状态可跨块
    hold []byte        // 尚未确认的尾部
    h    int           // Lmax - 1
}

// Feed 返回可以安全转发的字节；剩余部分留在 hold 中等待下一块
func (d *StreamDetector) Feed(chunk []byte) []byte {
    buf := append(d.hold, chunk...)
    if len(buf) <= d.h {
        d.hold = buf
        return nil
    }
    cut := len(buf) - d.h

    // 必须全量扫描 buf，而不是只扫 buf[:cut]：
    // 起点在 cut 之前、终点在 cut 之后的匹配，前半段不能被发出。
    for _, m := range d.scan(buf) {
        if m.Start >= cut {
            continue
        }
        if m.End > cut {
            cut = m.Start // 匹配跨越边界：整个匹配留给下一轮
            continue
        }
        d.redactInPlace(buf, m)
    }

    out := buf[:cut]
    d.hold = append(buf[:0], buf[cut:]...)
    return out
}
```

**为什么不能只扫描 `buf[:cut]`**：一条长度不超过 `Lmax` 的匹配可能起点在 `cut` 之前、终点在 `cut` 之后。只扫前半段看不到它，就会把匹配的前半段发出；下一轮再命中时，客户端已经收到部分敏感值。上面的写法把这类匹配的 `cut` 前移到匹配起点，保证"要么整段留在 hold，要么整段被替换后发出"。

典型 `Lmax` 与滞后量：

| 模式 | Lmax | 滞后 H |
| --- | --- | --- |
| 中国手机号 `1[3-9]\d{9}` | 11B | 10B |
| 银行卡 16–19 位（含 3 个分隔符） | ~23B | 22B |
| AWS AK `AKIA[0-9A-Z]{16}` | 20B | 19B |
| GitHub PAT `ghp_` + 36 | 40B | 39B |
| PEM 头 `-----BEGIN ... PRIVATE KEY-----` | ~27B | 26B |
| JWT（`eyJ...` 三段） | 可达 1–4KB | 1–4KB（滞后大，TTFT 影响需实测） |

工程含义：**按规则的最大长度给脱敏规则分级**。滞后 ≤ 64B 的规则可以默认开启流式脱敏；滞后在 KB 级的规则（JWT、长 base64、长 PEM）默认只做"命中即中断/告警"，不做边流边改。

### 8.4 流式 JSON 与转义：必须解析后改写

每个 SSE 事件的 `data:` 都是**完整 JSON**（OpenAI/Anthropic/Gemini 均如此），所以逐事件 `json.Unmarshal` 即可，不需要 partial JSON tokenizer。

**禁止在原始字节上做字符串替换。** 原因：

- JSON 字符串里的 `\"`、`\\`、`\uXXXX` 会让字节偏移不等于字符偏移。
- 在转义序列中间替换会产出非法 JSON，客户端直接抛错。
- 多字节 UTF-8 字符可能被切断。

正确做法：

```text
原始事件字节 → json.Unmarshal 到 map/RawMessage
            → 取出 delta.content 字符串（已解码）
            → 在字符串上做检测/替换
            → 重新 json.Marshal 整个事件
            → 写 "data: {...}\n\n" → Flush
```

改写后长度变化是**安全的**：SSE 响应没有 `Content-Length`，客户端按事件边界解析，不依赖长度。代价是 usage 的 token 统计与改写后文本不再一致，需要在审计中标注。

**必须原样保留的非文本字段**：`id`、`model`、`created`、`system_fingerprint`、`finish_reason`、`usage`、`index`、Anthropic 的 `message.id`/`usage`、Gemini 的 `safetyRatings`/`usageMetadata`。只改文本叶子。

### 8.5 三个核心场景

#### 场景 A：请求侧脱敏

```mermaid
sequenceDiagram
    participant C as 客户端
    participant G as 网关
    participant U as 上游模型
    C->>G: POST /v1/messages (完整 JSON)
    G->>G: 读取完整请求体（≤ 上限）
    G->>G: 解析 → 定位文本 → 检测 → 替换
    G->>G: 重新序列化 + 重算 Content-Length
    G->>U: 转发脱敏后的请求
    U-->>G: 响应（流式/非流式）
    G-->>C: 转发响应
```

结论：**请求侧"边收边检测"可行，"边收边转发"不可行**（改写需要完整 JSON 才能重新编码）。请求体通常在客户端一次性上传，缓冲带来的额外延迟是读取 body 的时间，用户几乎无感。

若请求本身是 chunked 流式上传（少见），则复用场景 B 的 holdback 机制按块改写并重新分块。

#### 场景 B：响应侧脱敏（流式）

```mermaid
sequenceDiagram
    participant U as 上游模型
    participant G as 网关
    participant C as 客户端
    U-->>G: data: {"delta":{"content":"138"}}
    G->>G: 追加到检测状态；hold 尾部
    U-->>G: data: {"delta":{"content":"0013"}}
    G->>G: 仍不完整，继续 hold
    U-->>G: data: {"delta":{"content":"8000"}}
    G->>G: 命中手机号 → 替换为 [[PHONE_1]]
    G-->>C: data: {"delta":{"content":"[[PHONE_1]]"}}
    Note over G,C: 事件边界可能被合并，拼接语义不变
    U-->>G: data: [DONE]
    G-->>C: data: [DONE]（原样）
```

关键点：

1. **只滞后尾部**，不缓冲整条流。
2. 跨事件匹配时，事件 N 的尾部要等事件 N+1 到达才能定稿；表现为 delta 的分布变化，客户端拼接结果不变。
3. `[DONE]` / `message_stop` 必须原样、及时转发。
4. 非文本字段（`finish_reason`、`usage`）必须保留。

#### 场景 C：响应侧阻断

```mermaid
sequenceDiagram
    participant U as 上游模型
    participant G as 网关
    participant C as 客户端
    U-->>G: 已转发 1.2KB 正常内容
    U-->>G: 出现凭据片段
    G->>G: 策略 = block
    G-->>C: data: {"delta":{"content":""},"finish_reason":"content_filter"}
    G-->>C: data: [DONE]
    G->>U: 取消上游请求
    Note over C: 已收到的内容无法撤回
```

**硬事实**：已经写给客户端的内容不可撤回。可选手段只有：

| 手段 | 客户端表现 | 推荐度 |
| --- | --- | --- |
| `finish_reason=content_filter` / Anthropic `stop_reason=refusal` + 正常终止 | 正常结束、内容截断，可编程识别 | ★ 首选 |
| `event: error` + 错误 JSON | 官方 SDK 抛 APIError，保留已收内容 | 硬阻断时使用 |
| 直接关闭连接 | 连接错误，与网络故障不可区分 | 兜底 |
| 注入提示文本 delta | 冒充模型输出，污染对话 | 不单独使用 |

### 8.6 改写对事件边界与 SDK 的影响

- 据各 SDK 文档与实现，OpenAI Python/JS、Anthropic、Vercel AI SDK 按事件拼接 delta，不假设事件数量或边界（需以当前版本复核）。
- 因此"把两个事件的文本合并到一个事件"在语义上安全，但会让某些 UI 的逐字动画变粗。
- 不要改变事件类型（`content_block_delta` 仍是 `content_block_delta`），不要改变 `index`。
- Anthropic 的 `content_block_start` 与 `content_block_stop` 必须成对保留；如果某 block 的内容被全部删掉，仍需保留 start/stop 事件（空 block）。

### 8.7 Tool Calls

| 协议 | 形态 |
| --- | --- |
| OpenAI Chat | `delta.tool_calls[i].function.arguments` 是**增量 JSON 字符串**，按 `index` 拼接 |
| OpenAI Responses | `response.function_call_arguments.delta` / `.done` |
| Anthropic | `content_block_delta.delta.partial_json`，纯片段，可在字符串或转义中间切断 |
| Gemini | `functionCall` 通常单帧完整返回 |

**结论：tool call 参数必须按 index 缓冲完整后再处理。** 单片不是合法 JSON，逐片改写会破坏结构。缓冲到 `content_block_stop` / `finish_reason=tool_calls` 后：

1. 解析完整 arguments；
2. 对字符串值做检测/脱敏；
3. 重新序列化；
4. 作为一个或若干个合法分片下发（各 SDK 按字符串拼接，合并安全）。

代价：该 tool call 的"参数开始输出"到"参数可执行"之间多了一次检测延迟。对本场景可接受（工具调用本来就要等参数完整）。

### 8.8 能力三分表

| 类别 | 可实现方式 | 典型能力 | 说明 |
| --- | --- | --- | --- |
| **可流式可靠实现** | 有状态自动机 + `H=Lmax-1` 滞后 + 逐事件重编码 | 手机号/身份证/银行卡/邮箱脱敏；AK/SK/Token 命中阻断；固定敏感词；跨 delta 的已知攻击串 | 滞后与模式长度成正比，需按规则分级 |
| **只能缓冲实现** | 完整读取后再处理 | tool call 参数校验；需要完整结构的 JSON schema 检查；需要全文语义的 Prompt Injection 分类；长距离关联（"密码是…"超过 H） | 会牺牲 TTFT，必须显式配置 |
| **固有安全窗口** | 无法消除，只能缩小与审计 | 已发送前缀不可撤回；超出 holdback 的尾部违规；跨轮次的上下文攻击；图片/音频内嵌信息；模型隐式推理内容 | 在 UI 与审计中必须如实标注 |

#### 8.8.1 什么是"固有安全窗口"（决策说明）

用一个具体时间线说明：

```text
t0  模型开始输出："根据您提供的资料，账户信息如下："
t1  网关已转发这 21 个字符，客户端已经渲染
t2  模型继续输出："AKIAIOSFODNN7EXAMPLE"
t3  网关在 t2 的字节中匹配到 AWS Access Key
    → 命中 block，终止流
```

- t1 之前的内容已经到达客户端，**无法撤回**。这就是"不可逆窗口"。
- t2 的密钥本身是否泄露，取决于网关有没有在确认前扣住尾部字节（holdback）。若 `H ≥ 20`，密钥的最后一个字节还没发出，命中时可以整段拦下 → **密钥本身没有完整外发**。
- 若违规必须看完整段才能判断（全文语义、跨段落拼凑的机密），流式过程中无法确认，只能缓冲或事后告警 → 这就是"语义窗口"。

三类窗口：

| 窗口 | 定义 | 能否消除 | 控制手段 |
| --- | --- | --- | --- |
| **检测滞后窗口** | 为确认一个模式必须扣住的字节 | 可缩小到 `Lmax-1` | holdback |
| **不可逆窗口** | 违规开始前已经发出的内容 | **不能**（除非全缓冲） | 只能接受或全缓冲 |
| **语义窗口** | 需要全文才能判断的违规 | 流式下不能 | 全缓冲，或只告警 |

能承诺与不能承诺的边界：

| 威胁 | 流式模式下能否保证"未完整外发" |
| --- | --- |
| 固定长度凭证（AK/SK、Token、私钥头） | ✅ 可以（`H ≥ 模式长度`） |
| 手机号 / 身份证 / 银行卡 | ✅ 可以 |
| 跨 delta 拼接的已知攻击串 | ✅ 可以（前提是模式有界） |
| 长距离 / 全文语义泄露 | ❌ 不能，只能事后告警或终止 |
| 违规开始前已输出的正常内容 | ❌ 不能撤回（通常本身不敏感） |
| 模型隐式推理出的敏感信息 | ❌ 无法判定 |

**已采用的组合：A 为默认，C 在路由级启用。**

| 策略 | 做法 | TTFT 影响 | 安全窗口 | 使用范围 |
| --- | --- | --- | --- | --- |
| **A 体验优先（默认）** | 纯 holdback（数十字节） | 滞后数十字节；TTFT 影响为工程推断，待 POC | 仅"违规前已发送内容" + 语义窗口 | 所有未显式标记的路由 |
| **C 严格（路由级）** | 全缓冲 → 全量检测 → 再发送 | 等于完整生成时间（秒到数十秒） | 无内容窗口（在缓冲上限内） | 能访问密钥/内部系统的敏感路由 |

**B（前置缓冲 100ms）不采用**：holdback 已能覆盖固定模式从第一个字节起的情况；100ms 会对所有请求生效，却只对"开场语义级泄露"有一点帮助。如果确实需要"开头即拦截"，应直接把该路由设为 C，而不是折中。

**C 的实现语义（必须明确）**：

1. 若上游响应为 SSE：收到响应头后先向客户端发送响应头，并每隔 15s 发送 SSE 注释 `: ping` 保活（按 SSE 规范注释应被忽略；主流 SDK 行为需验证）；非流式 JSON 不发送中间响应。
2. 上游 body 全量写入有界缓冲（默认上限 8MB，可配）。
3. 缓冲完成后做全量检测（与请求侧同一规则集，作用于完整响应）。
4. 检测通过后，把缓冲内容按原字节或改写后的内容发送。
5. 超过缓冲上限：**fail-closed**。若响应头尚未发送，返回 502 + `response_too_large_for_strict`；若已发送（SSE 保活模式），发送 `event: error` 后关闭连接。记录审计，不降级为 A（降级等于静默放弃严格模式）。
6. 客户端在缓冲期间断开：取消上游请求，丢弃缓冲。
7. C 模式下响应侧阻断没有"已发送前缀"问题，因为正文尚未发送。
8. **严格模式必须单独限流**：默认并发 32，避免 `8MB × 并发数` 的内存叠加（100 并发即为 800MB）。

无论选择哪种策略，审计都必须记录"是否可能已发送违规前的前缀"，不能写成"未泄露"。

### 8.9 前置缓冲（评估后未采用）

曾考虑在流开始时按时间缓冲 100ms 再转发（原策略 B），用于覆盖"开场即泄露"。评估后不采用：

- holdback 已经从第一个字节起覆盖固定长度模式；
- 100ms 对所有请求生效，但只对"开场语义级泄露"有一点帮助；
- 这类路由应直接设为 C，而不是折中。

v1 不暴露该配置项；保留说明仅用于未来评估。

### 8.10 连接生命周期

| 事件 | 处理 |
| --- | --- |
| 客户端断开 | `r.Context().Done()` → 取消上游请求 → 记录已发送字节数与命中规则 |
| 上游中断 | flush 未闭合事件；严格 JSON 校验失败则丢弃该事件并记录 `upstream_truncated` |
| 上游长时间静默 | 空闲看门狗（60–120s）取消，返回 504 或已发送部分后终止 |
| 网关优雅关闭 | 先停止接收新连接，等待已有流完成或到 drain 超时；超时后发送终止事件 |
| keepalive | 上游可能发 `: ping`；网关应透传或自行生成，防止中间层超时 |

**必须关闭中间层缓冲**：NGINX `proxy_buffering off` + `X-Accel-Buffering: no`；Envoy 不要开启 buffer filter；Go 侧设置 `FlushInterval=-1` 并正确实现 `Flush`。

### 8.11 综合代码结构

```go
type SSEProxy struct {
    src    io.ReadCloser
    dst    http.ResponseWriter
    framer *SSEFramer        // 8.2
    rewriter EventRewriter   // 按协议实现：OpenAI/Anthropic/Gemini
    flush  func() error      // ResponseController.Flush
}

func (p *SSEProxy) Run(ctx context.Context) error {
    for {
        ev, err := p.framer.Next()
        if err != nil {
            return err
        }
        out, action := p.rewriter.Rewrite(ev) // 可能返回 nil（继续 hold）
        if action == ActionBlock {
            p.rewriter.WriteTerminal(p.dst, "content_filter")
            return errBlocked
        }
        if len(out) > 0 {
            if _, err := p.dst.Write(out); err != nil {
                return err
            }
            _ = p.flush()
        }
        if p.framer.Done() {
            return nil
        }
    }
}
```

`EventRewriter` 按协议实现（OpenAI Chat / Responses / Anthropic / Gemini），共享同一个 `StreamDetector` 与同一套脱敏映射。

---
## 9. AI 安全检测体系

### 9.1 分层模型

| 层 | 能力 | 典型耗时（量级，需实测） | 同步可用 | 覆盖边界 |
| --- | --- | --- | --- | --- |
| **L0 协议与结构** | 识别协议、定位文本字段、JSON/SSE 解析 | 10–100 μs / KB | 是 | 只解决"从哪取文本"，不做判定 |
| **L1 规则与本地 DLP** | RE2 正则、校验位、词典（Aho-Corasick）、熵检测 | 0.1–5 ms / 请求 | 是 | PII、凭证、内部资产、固定敏感词 |
| **L2 轻量模型** | NER、注入分类器（ONNX/小型 transformer） | 10–100 ms | 有条件（需严格超时） | 姓名/地址、语义化注入；中文准确率需自建评测 |
| **L3 AI 语义复核** | 大模型判定 | 0.5–5 s | **否** | 只能异步/抽样，作为告警增强 |

硬约束：**L3 不得成为每次请求的同步必经路径**。默认配置下 L3 关闭；开启后也只对 L2 高分样本异步复核，结果回写为告警，不回溯阻断已经完成的请求。

### 9.2 请求侧检测

| 检测项 | 手段 | 建议动作 |
| --- | --- | --- |
| 手机号 / 邮箱 / 身份证 / 银行卡 | RE2 + 校验位（`phone_digits`、ISO 7064 MOD 11-2、Luhn） | 脱敏 |
| 姓名 / 地址 | L2 NER（中文需自建评测） | 告警或脱敏（按置信度） |
| AK/SK / API Token / JWT / 私钥 | 厂商前缀 + 结构头 + 熵 + 关键词邻近 | **阻断**（默认） |
| 数据库连接串 | `scheme://user:pass@host` 结构 + 关键参数 | 阻断或脱敏 |
| 内网 IP / 内部域名 / 系统路径 | `netip` + CIDR + 域名后缀词典 + 上下文 | 告警 |
| 企业机密 / 项目代号 | 自定义词典（Aho-Corasick）+ 大小写/全半角/简繁归一化 | 告警或阻断（按租户） |
| Prompt Injection | L1 特征（角色覆盖、指令分隔符、编码绕过）+ L2 分类器 | 告警；高分可阻断 |
| 越权意图 | L2/L3 语义 | 仅告警 |

### 9.3 响应侧检测

响应侧与请求侧的差异：

- **无法预知内容**：只能在生成过程中识别。
- **无法撤回**：已发送内容不可收回。
- **必须保留协议结构**：改写后仍要是合法 JSON/SSE。

检测项与请求侧基本一致，但动作默认更保守：

| 情况 | 请求侧 | 响应侧 |
| --- | --- | --- |
| 高置信凭证 | block | 流式：`finish_reason=content_filter` 终止；非流式：脱敏或替换为错误 |
| 高置信 PII | redact | redact（流式滞后 ≤ 64B 时）；否则告警 |
| 低置信 PII / NER | alert | alert |
| 内部信息泄露 | alert / block（按策略） | alert（默认），可配置终止 |
| Prompt Injection 诱导输出 | — | alert |

### 9.4 规则引擎实现

**正则引擎约束**：Go `regexp` 是 RE2，线性时间、无回溯，因此天然免疫 ReDoS；但不支持 lookaround 和 backreference。现有 `backend/internal/dlp` 的 detector 已按此约束编写。自定义规则必须：

- 加载时编译，失败即拒绝整个策略版本（不能静默跳过）。
- 用"匹配超集 + 后置校验"替代 lookaround。例如"前后不是数字"改为匹配候选再检查边界。
- 用校验器替代复杂正则（Luhn、身份证校验位）。

**规则数量与延迟**：规则规模达到千级/万级时，逐条 `MatchString` 是 O(k·n)，不可接受（当前 `dlp` 目录为百级，未来规模上限待定）。此时必须：

```text
文本 → Aho-Corasick 预过滤（每条规则提取必需字面量）
     → 只对候选规则跑正则
     → 命中后做校验器与上下文判定
```

如果单遍多正则成为瓶颈，再评估 Vectorscan（Hyperscan 的 BSD-3 fork；Hyperscan 5.4 是最后的 BSD 版本，5.5 起为 Intel 专有许可）。引入 CGO 依赖需要单独评审，首阶段不默认启用。

**归一化**：检测前做 NFKC 归一化（全角→半角）、大小写折叠、零宽字符剔除；匹配位置需要映射回原文偏移，否则脱敏会改错位置。

### 9.5 Prompt Injection 的现实

必须如实说明：

- 现有开源分类器（如 DeBERTa 系列）在**同分布测试集**上报告很高准确率，但在真实流量、非英文、同义改写、编码绕过下会显著下降。
- 分类器只能作为 L2 增强，不能作为唯一阻断依据。
- 更可靠的 L1 信号是结构性特征：角色标记覆盖（`system:`、`<|im_start|>`）、指令分隔符注入、base64/Unicode 转义后的指令、工具描述中的隐藏指令。
- 对无法判定的情况，输出"未判定"，不要输出"安全"。

### 9.6 检测结果的证据模型

每条命中必须携带：

```go
type Finding struct {
    RuleID     string
    Detector   string   // 分类，如 pii.phone_cn
    Direction  string   // request | response
    Protocol   string   // openai | anthropic | gemini | ...
    Field      string   // $.messages[2].content[0].text
    Start, End int      // 字节偏移（相对该字段原文）
    Confidence float64
    Evidence   string   // **已脱敏**的片段，如 138****8000
    Action     string   // alert | redact | block | would_block
}
```

约束（与仓库既有约定一致）：

- 审计中**绝不保存原始敏感值**；`Evidence` 只保存掩码值。
- 无法定位字段时，`Field` 标记为协议推断值，不伪造精确路径。
- 流式场景下 `Start/End` 相对于拼接后的逻辑文本，不承诺与单个事件对应。

### 9.7 能力矩阵

| 能力 | 请求侧 | 响应侧 | 流式可靠 | 依赖 |
| --- | --- | --- | --- | --- |
| PII 正则类 | ✅ | ✅ | ✅（滞后 ≤ 64B） | 无 |
| PII 校验位类 | ✅ | ✅ | ✅ | 无 |
| 凭证/密钥 | ✅ | ✅ | ✅（短模式） | 无 |
| 内部资产 | ✅ | ✅ | ✅ | 内网 CIDR/域名词典 |
| 企业词典 | ✅ | ✅ | ✅ | 词典维护 |
| NER（姓名/地址） | ⚠️ | ⚠️ | ⚠️（需缓冲） | L2 模型 |
| Prompt Injection | ⚠️ | ⚠️ | ⚠️（结构特征可流式，语义需缓冲） | L1+L2 |
| 多模态内容 | ❌ | ❌ | ❌ | 需 OCR/ASR/视觉模型 |
| 加密/编码内容 | ❌ | ❌ | ❌ | 仅能做熵提示 |

---

## 10. 数据脱敏技术方案

### 10.1 脱敏算子

| 算子 | 示例 | 可逆 | 适用 |
| --- | --- | --- | --- |
| `mask` | `138****8000` | 否 | 展示、日志、审计证据 |
| `replace` | `[[PHONE_1]]` | 否（无映射时） | 发往模型 |
| `redact` | 删除 | 否 | 阻断式处理 |
| `hash` | `sha256(value)[:8]` | 否 | 需要稳定关联但不可还原 |
| `tokenize` | `[[PHONE_a1b2c3]]` | 是（需映射表） | 多轮对话、需要还原原文 |

现有 Presidio 的 Anonymizer 提供 Replace/Redact/Mask/Hash/Encrypt 等算子；但它的 `Encrypt` 使用 AES-CBC + 随机 IV，**同一个值每次密文不同**，不能直接用作跨轮占位符。需要自己实现确定性 token。

### 10.2 可逆 Token 设计

```text
token = base32(HMAC-SHA256(K_session, entity_type || "\x00" || NFKC(value)))[:8]
占位符 = "[[PHONE_a1b2c3]]"

K_session = HKDF(master_key, salt=tenant_id, info=session_id)
master_key 存放在 KMS/Secret 文件，进程内存中只保留派生密钥
```

性质：

- **确定性**：同会话、同类型、同值 → 同占位符。这保证多轮对话中模型看到一致指代。
- **不可伪造**：没有 `K_session` 无法构造出能被校验通过的 token。
- **会话隔离**：不同会话的同值得到不同占位符，避免跨会话关联。

映射表：

| 字段 | 说明 |
| --- | --- |
| `tenant_id` / `session_id` | 分区键 |
| `token` | 占位符 |
| `entity_type` | 分类 |
| `ciphertext` | AES-GCM 加密的原文 |
| `expires_at` | 与会话 TTL 对齐 |
| `created_at` | 审计 |

存储位置：首阶段放 PostgreSQL（既有存储），数据面通过控制面下发的会话密钥工作，**不在请求路径读库**。需要还原时，数据面用 `session_id` + `token` 向控制面查询（异步或带本地 LRU 缓存）。

### 10.3 多轮对话一致性

问题：用户第一轮说了手机号，网关替换为 `[[PHONE_a1b2c3]]`；第二轮用户又说同一个手机号，模型上下文里已经有一个占位符。如果第二轮生成不同的占位符，模型会把它们当成两个不同实体。

解决：

1. **会话标识**：优先使用客户端显式 header（如 `x-axivow-conversation-id`）；其次使用网关在首轮响应中注入的会话 ID 并由客户端回传（需要客户端配合）；最后降级为 `api_key_hash + messages 前缀 hash`（历史被编辑时会换桶，仅作降级）。
2. **会话级映射**：同一会话内所有请求共享 `K_session` 与映射表。
3. **上下文中的占位符**：网关发往上游的历史消息里已经包含占位符，**不要再次脱敏**（否则会嵌套 `[[PHONE_[[PHONE_...]]]]`）。检测前先跳过已知 token 模式。
4. **TTL**：映射表与会话 TTL 对齐；会话结束后保留短期（如 1 小时）用于异步审计，然后删除。

### 10.4 JSON 结构内脱敏

规则：

- 只改字符串**值**，不改 key、结构、类型。
- 已知 token 模式直接跳过。
- 同一字符串内多处命中按偏移顺序替换，避免偏移错乱。
- `tool_use.input` 是对象，需要递归遍历其字符串叶子；但**不得修改** `id`、`name`、`type`、`schema` 等结构性字段。
- 图片/音频 base64 字段直接跳过（并标记 `not_inspected`）。

### 10.5 流式脱敏

见第 8 章。核心约束复述：

- 滞后 `H = Lmax - 1`；`Lmax > 256B` 的模式默认不参与流式改写。
- 必须在解析后的字符串上替换，不能在原始字节上替换。
- 改写后重新序列化整个事件；保留非文本字段。
- 占位符长度变化不影响 SSE（无 Content-Length），但会让 usage token 统计失真。

### 10.6 多模态边界

必须明确写进产品文档与审计：

| 内容 | 能否检测 | 说明 |
| --- | --- | --- |
| 文本 | ✅ | 本方案主体 |
| 图片 | ❌ | 需要 OCR/视觉模型；网关不做同步图像理解 |
| 音频 | ❌ | 需要 ASR |
| 视频 | ❌ | 同上 |
| 文件上传（multipart） | ❌ | 首阶段只透传并记录元数据 |
| base64 内联数据 | ❌ | 体积大，跳过 |

标记为 `not_inspected` 不等于安全；控制台必须以"未检查"展示，而不是绿色通过。

### 10.7 还原原文的风险

可逆脱敏的核心矛盾：

- **不还原**：模型看到占位符，输出里也是占位符，用户拿到的是 `[[PHONE_a1b2c3]]`，体验受损。
- **还原**：模型可能复述占位符，网关把原文填回去；如果模型把占位符放到了不该出现的位置（例如工具参数、URL），就会把敏感数据带到新的外发路径。

建议：

1. **默认不还原**，由应用自行决定是否接受占位符。
2. 开启还原时，只替换**精确匹配本会话 token** 的片段，替换后再过一次出口 DLP。
3. 还原操作必须审计（`restored_count`），并记录还原发生在哪个字段。
4. 对 `tool_use.input` 中的占位符默认不还原（防止把 PII 注入到工具调用参数里）。

### 10.8 策略动作矩阵

| 场景 | 默认动作 | 可配置 |
| --- | --- | --- |
| 凭证/私钥外发 | block | 可降为 alert |
| 高置信 PII 请求 | redact | 可改 alert / block |
| 中置信 PII 请求 | alert | 可改 redact |
| 高置信 PII 响应 | redact（短模式）/ alert（长模式） | 是 |
| 内部信息泄露 | alert | 可改 block |
| Prompt Injection 高分 | alert | 可改 block（请求侧） |
| 响应侧已发送后命中 | 终止流 | 可改为仅告警 |
| 例外命中 | 跳过对应规则 | 必须带过期时间 |

### 10.9 审计中的证据脱敏

审计事件只保存：

- 规则 ID、分类、方向、协议、字段路径；
- 命中数量与偏移；
- **掩码后的证据**（`138****8000`、`AKIA****`）；
- 决策与执行结果（`would_*` 与真实动作分开）。

禁止保存：完整请求/响应正文、未脱敏的证据、上游凭证、会话密钥。

---
## 11. 安全策略引擎

### 11.1 设计原则：复用，而不是另造一套 DLP

仓库已经有一套可复用的敏感数据识别基础：

| 现有资产 | 位置 | 网关可复用的部分 |
| --- | --- | --- |
| `Detector`（Category/Pattern/Validator/Enabled/Builtin） | `backend/internal/dlp/detector.go` | 检测器目录、`ValidateDetectors`、`MergeBuiltins`、内置检测器 |
| 校验器 `luhn`、`phone_digits` | 同上 | 降低卡号/手机号误报 |
| 密钥识别规则（含熵检测、关键词邻近） | `backend/internal/assessment/secrets/rules.go` | AK/SK、Token、PEM、连接字符串 |
| 策略 YAML 约定（`apiVersion: axivow/v1`、`mode: observe\|block`、`failureMode`、版本与过期） | `backend/internal/dlp/policy.go`、`backend/internal/dlp/bundle.go` | 文档形状、严格解析、规范化渲染 |
| Bundle 版本/过期/状态语义 | `agent/internal/runtime/policy.go` | 数据面缓存与 fail-open/closed 语义 |

**不复用**的是 `dlp.Rule` 本身：它的 `Event`/`Field` 语义绑定 Agent 控制点（`PreToolUse`、`tool_input` 前缀），而网关的"事件"是 HTTP 事务，"字段"是协议 JSON 路径。因此新增 `GatewayRule`，但检测器目录共用。

### 11.2 策略文档形状

```yaml
apiVersion: axivow/v1
kind: GatewayPolicyBundle
metadata:
  name: default
  version: "2026-11-03T09:00:00Z-17"
spec:
  # 数据面在 bundle 不可用/过期时的行为；按策略类分别配置
  failureMode:
    request: open        # open | closed
    response: open
  scope:
    organizations: ["*"]
    applications: ["*"]  # 虚拟 Key / 应用 ID
  providers:
    - id: openai
      baseURL: https://api.openai.com
      credentialRef: openai-prod       # 只存引用，不存明文
      rewrite: { stripAuthorization: true }
    - id: anthropic
      baseURL: https://api.anthropic.com
      credentialRef: anthropic-prod
  routes:
    - match:
        hosts: ["api.openai.com"]
        paths: ["/v1/chat/completions", "/v1/responses"]
      protocol: openai
      provider: openai
      streamingProfile: experience    # experience（默认）| strict（见 8.8.1）
    - match:
        hosts: ["api.anthropic.com"]
        paths: ["/v1/messages"]
      protocol: anthropic
      provider: anthropic
      streamingProfile: experience
  detectors:            # 与 dlp.Detector 同构；为空时使用内置目录
    - category: pii.phone_cn
      pattern: '\b1[3-9]\d{9}\b'
      validator: phone_digits
      enabled: true
  rules:
    - id: block-cloud-keys
      direction: request
      match:
        protocols: [openai, anthropic]
      detector: secret.aws_access_key
      action: block
      mode: block
      streaming: buffered        # 该规则不参与流式改写
    - id: redact-pii-request
      direction: request
      match:
        protocols: ["*"]
      detector: pii.phone_cn
      action: redact
      replacement: "[[PHONE_{{token}}]]"   # {{token}} 替换为会话级确定性 token（见 10.2）
      mode: block
    - id: redact-pii-response
      direction: response
      detector: pii.phone_cn
      action: redact
      streaming: incremental     # 参与流式脱敏，滞后 = Lmax-1
    - id: alert-prompt-injection
      direction: request
      detector: injection.classifier_v1
      action: alert
      mode: observe
  exceptions:
    - id: allow-internal-test
      applications: ["app-e2e"]
      paths: ["/v1/embeddings"]
      rules: ["redact-pii-request"]
      expiresAt: "2026-12-31T00:00:00Z"
```

约束（与现有策略一致）：

- 严格解析，未知字段拒绝（`yaml.Decoder.KnownFields(true)`）。
- `mode` 只允许 `observe`/`block`；规则级 `mode` 可覆盖全局。
- 规则引用不存在的 detector 直接拒绝。
- 例外必须带 `expiresAt`，过期自动失效并记录审计。
- 策略文档只存 `credentialRef`，明文密钥由 Secret 文件/凭证存储提供。

### 11.3 评估顺序

```text
1. 认证 → 得到 application / tenant
2. 路由匹配 → 得到 provider / protocol
3. 例外匹配（应用 × 路径 × 规则）→ 命中则跳过对应规则，记录 exception_id
4. 请求规则（按 priority 升序）
   ├─ 命中 block  → 立即返回 403，不再转发
   ├─ 命中 redact → 记录替换，继续评估其余规则
   └─ 命中 alert  → 记录，继续
5. 执行改写（如有）→ 转发
6. 响应规则（同上）
7. 生成审计事件
```

冲突解决：

- **deny 优先**：任一条 block 命中即阻断，与顺序无关。
- **多规则脱敏**：按 priority 顺序应用；后一条规则在前一条的结果上继续匹配（避免重叠替换冲突，需要记录已替换区间）。
- **observe 模式**：只记录 `would_block` / `would_redact`，不改变流量；这与运行时 observe 语义一致（本地规则引擎已删除，端点在 observe 下不改变流量）。

### 11.4 动作语义

| 动作 | 请求侧 | 响应侧 | 审计字段 |
| --- | --- | --- | --- |
| `allow` | 透传 | 透传 | 不记录（或采样） |
| `alert` | 透传 + 告警 | 透传 + 告警 | `action=alert` |
| `redact` | 改写后转发 | 改写后转发 / 流式改写 | `action=redact`, `detector`, `count` |
| `block` | 403，不转发 | 终止流 + `content_filter` | `action=block`, `detector` |
| `observe` | 只记录 `would_*` | 只记录 | `action=would_block/would_redact` |

### 11.5 规则编译

数据面启动时把策略编译成不可变运行时结构，热更新时整体替换：

```go
type CompiledPolicy struct {
    Version    string
    Request    []CompiledRule   // 按 priority 排序
    Response   []CompiledRule
    Exceptions []Exception
    // 预过滤：所有固定字面量/关键词 → Aho-Corasick 自动机
    Prefilter *ac.Automaton
    // 每个模式的 Lmax，用于决定是否可流式脱敏
    MaxPatternLen int
}
```

编译步骤：

1. **正则编译**：Go `regexp`（RE2）不支持回溯、lookaround、backreference。现有 `dlp.Detector` 已按 RE2 编写；自定义规则必须在加载时编译失败即拒绝，而不是运行时静默跳过。
2. **校验器绑定**：`luhn`、`phone_digits`、`none`。
3. **长度分类**：计算每个规则的 `Lmax`；`Lmax > 256B` 的规则标记 `streaming: buffered`（不做边流边改）。
4. **预过滤**：把所有规则的固定前缀/关键词构建 Aho-Corasick；没有命中预过滤的文本直接跳过正则匹配。这是规则规模扩大后保持低延迟的关键。
5. **不可变性**：编译结果只读，通过原子指针替换；进行中的请求继续使用旧版本。

### 11.6 策略下发与热更新

复用现有 Bundle 语义（`backend/internal/dlp/bundle.go`、`agent/internal/runtime/cache.go` 的"拉取 + 本地缓存"模式）：

```mermaid
sequenceDiagram
    participant CP as 控制面 (Backend API)
    participant DB as PostgreSQL
    participant GW as Gateway
    CP->>DB: 保存策略 revision（不可变）
    GW->>CP: GET /api/v1/gateway/policy-bundle?current=17 (Authorization: gateway token)
    CP-->>GW: 200 + bundle YAML + ETag/version + expiresAt
    GW->>GW: 严格解析 → 校验 → 编译 → 原子替换
    GW->>GW: 写入本地 last-known-good 文件
    Note over GW: 304 Not Modified 时不做任何事
    Note over GW: 控制面不可用时继续使用 last-known-good
```

| 失败场景 | 行为 |
| --- | --- |
| 控制面 5xx / 超时 | 继续用 last-known-good；`/readyz` 标记 `policy_stale` |
| bundle 解析/校验失败 | 拒绝该版本，保留旧版本，上报 `policy_invalid` |
| bundle 过期且 `failureMode=closed` | 请求侧拒绝（503/403），响应侧终止 |
| bundle 过期且 `failureMode=open` | 降级 observe，继续服务并告警 |
| 首次启动无缓存且控制面不可用 | 按配置的 `failureMode`：closed 拒绝全部，open 纯透传并标记 `unconfigured` |

**轮询间隔**：默认 15s，可配；网关侧加随机抖动避免集群同时打控制面。

### 11.7 例外（Exception）

例外是否为刚需尚未确认；若产品决定提供，按以下约束设计（当前不纳入 P0–P2 交付）：

- 例外必须显式绑定 `applications`、`rules`、`expiresAt`，不允许"全局永久例外"。
- 例外命中必须写入审计（`exception_id`、命中次数），并在控制台可见。
- 例外过期后自动失效，不依赖人工清理。
- 例外不能关闭 `block` 类凭证规则，只能关闭 `redact`/`alert` 类规则（可配置白名单）。

### 11.8 与 Agent 侧策略的关系

网关策略与端点策略是**两套独立的执行面**，不能互相替代：

| | Agent 策略 | 网关策略 |
| --- | --- | --- |
| 作用对象 | 本机 Agent 事件（Hook/Mods） | 经过网关的 HTTP 请求/响应 |
| 覆盖范围 | 装有 Agent 的端点 | 主动接入网关的应用 |
| 动作 | allow/deny/redact（受控制点能力限制） | allow/alert/redact/block |
| 策略来源 | `RuntimePolicyBundle` | `GatewayPolicyBundle` |

两者共享检测器目录与规则 ID 命名空间，但分别发布、分别记录执行结果。控制台必须分别展示"策略期望"与"实际执行面"。

---

## 12. 插件架构

### 12.1 为什么不做事后插件市场

首阶段的扩展性需求是"新增一种检测器 / 新增一个 Provider 协议 / 新增一种脱敏动作"，不是"让第三方在运行时加载任意代码"。因此：

| 方案 | 隔离性 | 性能 | 部署复杂度 | 首阶段结论 |
| --- | --- | --- | --- | --- |
| **编译期接口（推荐）** | 进程内，靠超时/recover | 最优 | 零 | 采用 |
| Go `plugin` 包 | 差（版本/依赖必须完全匹配，CGO 限制） | 好 | 高 | 不用 |
| Wasm 插件 | 好（沙箱） | 中（跨 VM 调用、无法共享大对象） | 中 | 预留，不作首阶段 |
| 独立进程 + gRPC | 最好 | 差（每请求 RPC） | 高 | 不用 |

理由：检测逻辑需要访问原始字节、共享编译后的自动机、在同一 context 内完成超时控制。跨进程/跨 VM 会把这些优势全部抵消。

### 12.2 核心接口

```go
// 请求处理阶段；返回值决定是否继续
type RequestStage interface {
    Name() string
    // 只读检查，不得修改 body
    Inspect(ctx context.Context, req *RequestView) (Verdict, error)
}

// 可改写阶段；只有明确支持改写的插件才实现
type RequestRewriter interface {
    Rewrite(ctx context.Context, req *RequestView) ([]byte, error) // 返回新 body
}

type ResponseStage interface {
    Name() string
    // 流式：chunk 是增量字节；返回 nil 表示继续 hold
    ProcessChunk(ctx context.Context, chunk []byte, last bool) ([]byte, error)
}

// 检测器是最小扩展单元
type Detector interface {
    ID() string
    // 返回命中的 span（字节偏移）与分类；不修改输入
    Scan(text []byte) []Hit
}

type Hit struct {
    DetectorID string
    Category   string
    Start, End int
    Confidence float64
}
```

设计要点：

- `Inspect` 与 `Rewrite` 分离：大多数插件只读，避免误改。
- 流式接口按 chunk 工作，插件内部自己维护状态；网关只负责调用顺序与超时。
- `Hit` 用字节偏移而非字符串，便于在原文上做替换。
- 所有接口都接收 `context.Context`，插件必须尊重取消。

### 12.3 执行顺序

```text
AuthN → Route → RequestInspect(按注册顺序) → RequestRewrite(仅一个) 
      → Upstream → ResponseHeaders → ResponseChunk(按注册顺序) → Client
```

- 插件注册顺序即执行顺序；顺序在配置文件里显式声明，不依赖 init 顺序。
- 同一阶段允许多个只读检测器并行执行（goroutine + WaitGroup），但有全局并发上限。
- 改写阶段同一请求只允许一个插件生效，避免多个改写互相覆盖。

### 12.4 故障隔离

| 风险 | 措施 |
| --- | --- |
| 插件 panic | 每阶段 `defer recover()`，记录插件名与堆栈，按策略 fail-open/closed |
| 插件超时 | 每次调用一个 `context.WithTimeout`；超时不等待插件自行返回 |
| 插件写坏数据 | 改写结果做 JSON 合法性校验；校验失败则放弃改写并透传原文 + 告警 |
| 插件内存膨胀 | 单次 `Hit` 数量上限、单次输出上限；超出直接失败 |
| 插件顺序依赖 | 显式声明依赖（`After: ["pii"]`），编译期检测环 |

### 12.5 什么时候才引入外部插件

满足全部条件才考虑：

1. 客户需要在**不重新发布网关**的情况下新增检测规则或协议适配；
2. 该逻辑可以用 Wasm 实现，且不需要访问宿主机资源；
3. 已有性能数据证明 Wasm 开销可接受（同一插件在二进制内 vs Wasm 的 p99 差异）。

否则，新增能力 = 新增一个 Go 包 + 重新发布。这在自托管单镜像模型下成本很低。

---
## 13. 数据面与控制面设计

### 13.1 数据面

**进程**：`backend/cmd/axivow-gateway`，与 Backend 同源码、同镜像、独立容器（`deployment.md` 已预留）。

职责：

1. TLS 终止（可选 mTLS）；
2. Host/Path 路由与协议识别；
3. 应用认证（虚拟 Key（必选）/ JWT、mTLS（可选））；
4. 上游 Provider 与凭证选择；
5. 策略匹配与检测执行；
6. 请求/响应改写、流式脱敏、阻断；
7. 转发（连接池、超时、重试、熔断）；
8. 用量计量（RPM/TPM/Tokens）；
9. 审计事件产生与异步投递；
10. 指标与健康检查。

**不变量**（必须在代码评审中守住）：

- 数据面**不在同步路径访问 PostgreSQL**。
- 数据面**不保存明文 Provider Key 到磁盘**；内存中按需解密并短 TTL 缓存。
- 数据面**不记录原始请求/响应正文**。
- 数据面**不因控制面故障而停止服务**（除非显式配置 fail-closed）。
- 数据面**不把"未检查"报告为"通过"**。

### 13.2 控制面

复用 Backend 现有能力，不新建服务：

| 能力 | 落点 |
| --- | --- |
| 租户 / 用户 / RBAC | `backend/internal/identity` |
| 应用与虚拟 Key | 新增 `backend/internal/gateway` 的 key 域，复用 identity 的授权 |
| Provider 与凭证引用 | 新增 provider 域；凭证密文存 PostgreSQL，KEK 在 Secret 文件 |
| 路由与模型目录 | 新增 route/model 域 |
| 策略与规则 | 复用 `backend/internal/dlp` 的检测器目录；新增 `GatewayPolicyBundle` 编译 |
| Bundle 编译与签名 | 新增，复用现有 ed25519 签名基础设施（Agent 策略已用） |
| 审计 | 既有 `backend/internal/audit` + 新的 gateway 请求日志域 |
| 用量聚合 | 新增聚合任务（Worker） |

控制面**不接触**：请求正文、检测命中的原文、数据面内存中的会话密钥。

### 13.3 配置分发

采用**拉模式 + 不可变 Bundle**：

```mermaid
sequenceDiagram
    participant GW as Gateway
    participant API as Backend API
    participant DB as PostgreSQL
    GW->>API: GET /api/v1/gateway/bundles?tenant=... (If-None-Match: "17")
    API->>DB: 读取已发布 revision
    API-->>GW: 304 或 200 + bundle + version + expiresAt + signature
    GW->>GW: 校验签名 → 严格解析 → 编译 → 原子替换
    GW->>GW: 写 last-known-good（含 checksum）
```

Bundle 内容：

```text
- bundle_version / schema_version / generated_at / expires_at
- routes（host/path → provider/protocol）
- providers（base_url、credential_ref、超时/熔断参数）
- detectors（与 dlp.Detector 同构）
- rules（GatewayRule）
- applications（key_id → hash、租户、允许模型、配额）
- quotas
- exceptions
```

要求：

- **不可变**：每次发布生成新 revision，不原地修改。
- **签名**：复用 ed25519，网关内置公钥；签名失败拒绝加载。
- **原子替换**：`atomic.Pointer[CompiledConfig]`；编译失败保留旧版并上报。
- **last-known-good**：本地文件 + checksum；启动时优先加载并校验。
- **陈旧检测**：超过 `max_staleness` 进入 degraded；`/readyz` 返回 503 或降级状态（按配置）。

**为什么不用推送（gRPC stream / xDS）**：拉模式让"控制面不可用"变成一个可定义的状态（stale），而不是连接状态；实现简单、可缓存、易排障。等出现"秒级策略生效"的真实需求再评估推送。

### 13.4 身份与 Key

虚拟 Key 格式：`axg_<key_id>_<secret>`。

| 数据 | 存储 |
| --- | --- |
| `key_id` | 明文（索引） |
| `secret` 的 HMAC-SHA256 | 密文/哈希（不可逆） |
| 租户、应用、允许模型、配额、DLP Profile | 元数据 |
| 状态（active/disabled/expired）、过期时间 | 元数据 |

- 比较使用常数时间比较。
- 客户端 Provider 原始 `Authorization` **默认剥离**，由网关注入配置的上游凭证；需要透传时按路由显式配置。
- 支持禁用、轮换（双 Key 并存窗口）、过期。
- 服务间调用可选 mTLS；用户级可选 OIDC JWT。

### 13.5 上游凭证

信封加密：

```text
KEK（Secret 文件 / 外部 KMS）
  └─ 每凭证随机 DEK
       └─ AES-256-GCM(Provider Key)
```

- YAML 只出现 `credentialRef`。
- 密文带 `kid`，支持 KEK 轮换。
- 数据面按 Bundle 引用懒加载，内存缓存 TTL 5–10 分钟。
- 日志、错误、审计中永不出现明文或密文。

### 13.6 配额与计量

| 配额 | 实现 |
| --- | --- |
| RPM | 令牌桶/滑动窗口，按 tenant/app/key |
| TPM | 请求前按 prompt 估算 + `max_tokens` 预留；响应后按实际结算 |
| 成本估算 | 按模型价格表估算成本，仅用于内部用量分析，不做计费或转售 |

流式用量：

- OpenAI 兼容：请求时注入 `stream_options.include_usage=true`（仅当路由显式允许改写请求体），末尾 chunk 带全量 `usage`。
- Anthropic：`message_start` 的 `input_tokens` + `message_delta` 的 `output_tokens`。
- 拿不到 usage 时用 tokenizer 估算，标记 `usage_source=estimated`，**不得伪装为精确值**。

> 注意：注入 `stream_options` 属于请求增强，必须在路由上显式开启；对不支持该字段的厂商会造成 400。

### 13.7 审计模型

请求级审计（写入 gateway 请求日志域，不与管理审计混表）：

```text
event_id, schema_version, occurred_at
tenant_id, app_id, key_id, key_hash_prefix
request_id, trace_id, route_id
requested_model, upstream_provider, upstream_model
config_version, policy_version
decision (allow|block|redact|flag)
matched_rule_ids[], action
http_status, error_class
latency{total, gateway, upstream, ttft}
tokens{input, output, total, source}
cost_estimate, currency（可选，仅内部估算）
stream, cache_hit
client_ip_hash, user_agent
coverage{inspected, skipped, truncated, not_inspected[]}
```

**不写**：正文、Authorization、Provider Key、完整 PII、原始命中片段。

写入策略：

- 有界内存队列 + 批量写（500 条或 1–5s）。
- 队列满时丢弃并计数（`audit_dropped_total`），不阻塞请求。
- block / DLP 命中 / 错误 100% 记录；allow 可采样。
- 与管理配置审计通过 `request_id` 关联，不混表。

### 13.8 可观测性

指标（Prometheus 文本格式或 OTLP）：

- 请求数/状态码/租户/模型；
- 延迟直方图：total、gateway overhead、upstream、TTFT；
- 上游错误率、熔断状态；
- 检测命中/阻断数（按规则）；
- 配置版本、stale 秒数、bundle 加载失败数；
- 审计队列深度与丢弃数；
- 连接复用率；
- 检测覆盖率（已检查/跳过/截断/未检查）与按原因的缺口计数。

端点 Agent 的采集覆盖（权限不足、产品未支持的事件）不属于网关可观测性；两者分别在控制台展示，不能用"经过网关"推断端点已全覆盖。

日志：结构化 JSON，只带 ID 与决策，不带正文。

Trace：支持 W3C `traceparent` 透传；首阶段可不引入完整 OTel SDK，先保证 trace id 贯穿。

### 13.9 高可用

- 网关**无状态**，N 副本置于 LB/NGINX 后。
- HTTP/SSE 不需要会话亲和；WebSocket/Realtime 长连接假设由客户端重连恢复（需验证）。
- `/livez`：进程存活。
- `/readyz`：bundle 已加载且未过期；不在探针里调用上游。
- 优雅退出：LB 摘流 → 停止接收 → 排空在途（≤60s）→ 退出。
- 配置一致性靠 `bundle_version`：控制面统计各节点版本，落后告警。

### 13.10 与 MCP / Agent Runtime / Skill 安全的边界

判断标准是**协议语义 + 执行点**，不是产品名：

| 流量/场景 | 归属 |
| --- | --- |
| 模型推理请求（chat/completions、responses、embeddings、images/audio） | AI Security Gateway |
| MCP JSON-RPC（initialize、tools/list、tools/call、resources） | MCP Gateway（独立域，不在本方案内） |
| 端点本地 Hook/Mods、工具执行前后、Kill Switch | Agent Runtime Security |
| Skill/Plugin/Prompt 工件评估、供应链 | Skill Security（Worker + 沙箱） |

共享 identity / policy / audit / DLP 规则库，但**分别报告覆盖率**。禁止把"经过网关"表述为"覆盖全部 AI 使用"。

### 13.11 数据规模与存储分层

**规模假设（用于容量设计，不是承诺）**：

| 指标 | 假设 |
| --- | --- |
| 请求量 | 5,000 万 / 日（已确认）；峰值 RPS 待压测标定 |
| Trace / 请求元数据 | 5,000 万条 / 日（100%） |
| 正文捕获 | 由租户/路由选择：10% / 20% / 50% / 100% / 仅高风险，默认 20%；阻断/脱敏/告警始终 100% |
| 原始 trace 保留 | 7 天（约 3.5 亿行） |
| 聚合保留 | 90 天 |
| 单 trace 元数据 | 约 1–2 KB |
| 单条正文 | 平均约 4 KB，单条截断上限 64 KB |

**存储方案：单 PostgreSQL，不引入 ClickHouse/MinIO**：

| 数据 | 存储 | 保留 | 查询方式 |
| --- | --- | --- | --- |
| 控制面（Key、Provider、策略、配额） | PostgreSQL | 长期 | 点查 |
| 请求审计（元数据、决策、掩码证据） | PostgreSQL 按日分区；`BRIN(started_at)` + `(org_id, started_at DESC, id)` | 90 天 | 时间范围 + 过滤，游标分页 |
| Trace / Span / Generation | PostgreSQL 按日分区；span 以有界 JSONB 存在 trace 行，避免再拆亿级子表 | 原始 7 天 | 时间范围 + 过滤，单页上限 200 |
| 正文（脱敏后） | 独立 `gateway_trace_content` 日分区；应用层 gzip + AES-GCM | 7 天 | 详情页按 trace id 读取 |
| 分钟/小时聚合 | `gateway_rollup_minute` / `gateway_rollup_hour`，Worker 批量写入 | 90 天 | 看板只读汇总表 |

**容量与写入**：

- 容量为估算：7 天 trace 元数据约 350–700 GB；正文按 20% 采样约 280 GB 原始，压缩后容量取决于压缩比与实际正文大小，按实测校准。
- 写入按实例批量（500–1000 行或 200ms）执行；批量大小按实际峰值压测确定，不做逐条插入。
- 过期按分区 `DROP`，不做大范围 `DELETE`；聚合表同理。
- 数据库磁盘、WAL 和备份容量按上述上限预留，Runbook 给出扩容步骤。

**查询边界（必须写进 UI）**：

- 原始 trace 查询最多 7 天；超过 7 天只返回聚合。
- 单页最多 200 条，默认 50；超过上限提示缩小时间范围或增加筛选。
- 分页使用 keyset/cursor，不使用 `OFFSET` 深分页；UI 显示页码，但只能在有界窗口（默认前 200 页 / 10,000 条）内跳转。
- 时间定位放在筛选区（按时间跳到某一点），不放在分页栏；超出翻页窗口时用时间定位缩小范围。
- 总数是近似值（`count(*)` 限量或汇总表估算），不承诺精确。
- 阻断/脱敏/告警请求不受正文采样影响，100% 捕获。
- 正文采样比例由租户/路由配置：10% / 20% / 50% / 100% / 仅高风险，默认 20%。
- 关闭正文捕获时，trace 元数据、Token、检测结果仍然保留。

**为什么暂不引入 ClickHouse/Kafka/Redis**：

- 时间范围有界、分页有上限、看板读预聚合，PostgreSQL 日分区**是否**能覆盖 3.5 亿行的目标查询尚未验证；先用 POC 证明 p95，不达标再评估只读副本、索引或归档，而不是预先引入第二套存储。
- 写入用批量 HTTP/`COPY`，不需要 Kafka；审计队列仍在进程内。
- 配额与撤销用进程内 + Bundle；多副本按实例分摊配额，不引入 Redis。

### 13.12 与敏感数据事件的整合

Gateway 的 DLP 命中不仅写网关审计，还必须进入现有「敏感数据事件」列表，避免同一个告警在控制台有两个互不相通的口径。

写入模型：

| 字段 | 网关事件取值 |
| --- | --- |
| `runtime_events.source` | `gateway`（Agent 事件默认 `agent`） |
| `endpoint_id` | `NULL`（网关请求不属于某个端点） |
| `installation_id` | `gateway:<org_id>`（保持唯一约束可用） |
| `agent_product` | `ai-gateway` |
| `native_event_name` | `GatewayRequest` / `GatewayResponse` |
| `normalized_fields._axivow_dlp` | `categories`、`detections`、`scrubbed`、`applied` |
| `normalized_fields._axivow_gateway` | `app_id`、`route_id`、`trace_id`、`model`、`decision` |

迁移与约束：

- `runtime_events` 增加 `source text NOT NULL DEFAULT 'agent'`。
- `endpoint_id` 改为可空，并加 CHECK：`source='agent'` 必须有 endpoint，`source='gateway'` 可以没有。
- 幂等键：`(organization_id, source, event_id)`；网关 `event_id = trace_id + ":" + direction`。
- 列表 API 增加 `source` 过滤；「敏感数据事件」页面增加来源筛选。
- 网关行显示应用、模型、trace 链接，不显示主机；Agent 行保持现状。
- 安全审计仍不记录正文；敏感事件只保存脱敏片段与掩码证据。

---

## 14. Go 与 Higress 技术路线对比

### 14.1 路线 A：基于 Higress 二次开发

**已确认的事实**（源码/官方文档）：

1. Higress 数据面是 Envoy，控制面基于 Istio CRD，插件体系是 Wasm（Go/Rust/C++）。
2. `wasm-go` 插件封装提供 `ProcessStreamingRequestBodyBy` / `ProcessStreamingResponseBodyBy`，可以逐 chunk 读取和改写请求/响应（已核对 `plugins/wasm-go/extensions/streaming-body-example/main.go`）。
3. `ai-proxy` 插件已经实现了流式响应的逐 chunk 处理，以及 SSE 事件级处理（`StreamingEventHandler` / `ExtractStreamingEvents`），并支持转 Claude 协议（已核对 `ai-proxy/main.go`）。
4. Envoy 官方文档明确：Wasm 模块**在 worker 线程内联执行**（"executed inline in the worker threads"），异步/阻塞操作委托给 Envoy 并在完成时回调。
5. Higress 采用 Apache-2.0。

> 来源：<https://github.com/higress-group/higress>（`plugins/wasm-go/extensions/streaming-body-example/main.go`、`plugins/wasm-go/extensions/ai-proxy/main.go`）；Envoy WebAssembly 架构文档 <https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/advanced/wasm>（原文："the Wasm modules are executed inline in the worker threads"）。

**可行性判断**：

| 能力 | 能否用 Wasm 插件实现 | 备注 |
| --- | --- | --- |
| 路径/协议识别 | ✅ | 简单 |
| 请求体解析与检测 | ✅ | 但受 buffering 上限与 Wasm 内存限制 |
| 请求体改写 | ✅ | 需移除 Content-Length 或重算 |
| 流式响应逐 chunk 检测 | ✅ | 接口存在 |
| 流式响应改写 | ✅ | 接口存在，但复杂度高 |
| 外部 DLP 服务调用 | ✅（异步 DispatchHttpCall） | 每请求一次 RPC，延迟与可用性风险 |
| 本地规则引擎（千级/万级正则，规模待定） | ⚠️ | Wasm 沙箱内性能与内存受限 |
| 会话级 token 映射 | ❌（需外部存储） | Wasm 无持久化 |
| 审计异步投递 | ✅ | 需外部接收端 |
| 控制面策略管理 | ⚠️ | 需要额外开发 Console/CRD 管理 |

**主要成本**：

- **运行时分裂**：Axivow 的技术栈是 Go 单 module；引入 Higress 意味着引入 Envoy + Istio CRD + Wasm 构建链 + Console（或自研 CRD 管理）。
- **故障域**：Wasm 在 worker 线程内联执行，一次慢检测会阻塞该 worker 上的所有连接；需要非常小心地控制单次执行时间。
- **能力边界**：Wasm 沙箱无法访问文件系统、无法持有会话密钥、无法直接写 PostgreSQL；这些都要通过外部服务补。
- **升级耦合**：Higress/Envoy/Wasm SDK 三者版本联动，升级成本高。
- **许可**：Apache-2.0 无商业限制，这点没有障碍。

### 14.2 路线 B：Go 自研轻量代理

**优势**：

- 与现有 Backend 同进程模型、同配置体系、同发布流程。
- 检测、脱敏、会话映射、审计在同一进程内，无跨进程 RPC。
- SSE 行为完全可控（`FlushInterval`、`ResponseController`、自定义 Reader）。
- 可复用 `backend/internal/dlp`、`assessment/secrets`、`identity`、`audit`。
- 故障隔离靠 goroutine + context + recover，语义清晰。

**劣势**：

- TLS 卸载、连接管理、L7 路由要自己写（但 `net/http` 已覆盖大部分）。
- 缺少 Envoy 的成熟熔断、限流、可观测性生态（需自行实现或引入库）。
- 极端高并发下的性能上限需要实测。

**Go 是否够用**：LLM 请求的端到端延迟由模型生成主导（数百 ms 到数秒），代理层开销相对模型生成很小（工程推断，需实测验证）。真正需要关注的是 p99 抖动、内存与连接管理，这些在 Go 中可控。

### 14.3 路线 C：混合架构

**形态一**：Envoy 在前面做 TLS/路由/限流，Go 进程做检测（ext_proc 或 ext_authz）。

- 问题：Envoy `ext_proc` 默认每条消息 200ms 超时，超时返回 504/500；需要 `failure_mode_allow` 才 fail-open。每次请求至少一次跨进程 RPC。
- 收益：复用 Envoy 的连接管理与可观测性。
- 判断：只有在客户已有 Envoy 运维体系、且需要统一入口时才值得。

**形态二**：Higress 做代理，Go 做检测服务（Wasm 调外部服务）。

- 问题：每请求 RPC + Wasm 阻塞 worker + 两套部署。
- 判断：不推荐。这是"复杂度最高、收益最小"的组合。

**形态三**：Go 网关 + 独立控制面。

- 这实际上就是本方案：控制面复用 Backend，数据面独立进程。不需要额外组件。

### 14.4 对比表

| 对比维度 | Higress 二次开发 | Go 自研 | 混合架构 |
| --- | --- | --- | --- |
| 基础代理能力 | ★★★★★（Envoy） | ★★★★（net/http） | ★★★★★ |
| 开发复杂度 | 中（Wasm + CRD + Console） | 低（单 module） | 高（两套运行时） |
| 性能潜力 | 高（C++ 数据面） | 高（足够） | 高 |
| Streaming | ★★★★（有接口，改写复杂） | ★★★★★（完全可控） | ★★★★ |
| API 兼容性 | 中（插件需逐协议适配） | 高（透传为主） | 中 |
| DLP 集成 | 低（Wasm 限制） | 高（同进程） | 中（RPC） |
| 插件扩展 | 高（Wasm 生态） | 中（编译期接口） | 高 |
| 故障隔离 | 中（worker 内联） | 高（goroutine/context） | 中 |
| 可维护性 | 中 | 高 | 低 |
| 部署复杂度 | 高（多组件） | 低（单二进制） | 高 |
| 长期升级成本 | 高（三版本联动） | 低 | 高 |

### 14.5 结论

**推荐路线 B：Go 自研数据面**，理由：

1. 与仓库既有的"单一 Go module、同镜像不同入口、YAML 配置、PostgreSQL 控制面"完全一致。
2. 安全检测需要与转发共享上下文（会话密钥、策略版本、审计），同进程是最简单的正确解。
3. Streaming 的行为必须完全可控；依赖 Envoy/Wasm 的缓冲语义会引入不可控变量。
4. 性能瓶颈不在代理层；Go 足以满足 LLM 场景。
5. 首阶段不需要 Wasm 插件生态。

**保留的演进路径**：如果未来需要边缘多租户路由、L4 防护或统一入口，可以在 Go 网关前加 Envoy，检测仍在 Go 进程；这不会推翻现有设计。

---
## 15. 最终技术选型

### 15.1 选型总表

| 领域 | 选择 | 理由 | 不选什么 |
| --- | --- | --- | --- |
| 数据面语言 | Go（标准库为主） | 与仓库一致、单 module、SSE 可控 | Rust（成本高）、Node（CPU 密集检测阻塞） |
| 代理实现 | `httputil.ReverseProxy` + 自定义 Transport/ModifyResponse | 标准库语义正确，改动面小 | 自研 HTTP 栈、Envoy 二次开发 |
| 安全检测 | L0 解析 + L1 RE2/AC/校验器 + L2 可选模型 | 成本可控、可解释 | 同步 LLM 检测 |
| 正则引擎 | Go `regexp`（RE2） | 线性时间、无 ReDoS | PCRE2（回溯风险）、Hyperscan（CGO/许可） |
| 多模式匹配 | Aho-Corasick 预过滤 | 万级规则下的关键优化 | 逐条 `MatchString` |
| 密钥识别 | 复用 `assessment/secrets` 规则 | 现有 secrets 约 20 条规则、`dlp` 约 20 个检测器（以仓库为准），含熵检测 | 重新收集规则 |
| PII 检测 | 复用 `backend/internal/dlp` Detector | 已有校验器与目录 | 新造规则格式 |
| 策略格式 | YAML，`apiVersion: axivow/v1`，严格校验 | 与现有策略一致 | JSON、数据库热表 |
| 控制面 | 复用 Backend API + PostgreSQL | 不新增服务 | 独立控制面微服务 |
| 配置分发 | 拉模式 + 不可变 Bundle + ed25519 签名 | 简单、可缓存、可离线 | xDS、消息队列 |
| 审计写入 | 有界队列 + 批量写 PostgreSQL | 不阻塞请求 | Kafka（不需要） |
| Trace/聚合存储 | PostgreSQL 日分区 + 小时汇总表 | 单库、运维简单 | ClickHouse/OLAP（暂不引入，需 POC 数据证明） |
| 限流/配额 | 进程内令牌桶；多副本按实例分摊 | 单实例足够，多副本近似全局 | Redis（不默认引入） |
| 加密 | AES-256-GCM 信封加密 + HKDF 会话密钥 | 标准原语 | 自研加密 |
| 可观测性 | `runtime/metrics` + Prometheus + 结构化日志 | 标准、轻量 | 首阶段全量 OTel |

### 15.2 明确不引入的组件

| 组件 | 不引入的理由 | 何时重新评估 |
| --- | --- | --- |
| Redis | 不默认引入；多副本按实例分摊配额 | 必须严格全局 RPM/TPM，且接受新增组件时另行评审 |
| Kafka | 审计量远未到需要独立消息总线 | 持续 >5k EPS 或多消费方 |
| ClickHouse / OLAP | PostgreSQL 分区 + 预聚合**是否**覆盖有界查询需 POC 确认；不预先引入第二套存储 | POC 证明 3.5 亿行下 p95 不达标，且分区/索引/只读副本/归档都无法解决 |
| 服务网格 | 网关自身就是入口 | 客户强制要求 Istio |
| Envoy / Higress | 见第 14 章 | 需要边缘统一入口或 L4 防护 |
| 向量数据库 | 语义缓存不是首阶段目标 | 需要跨请求语义缓存 |
| 外部 DLP 服务 | 同步 RPC 增加延迟与故障点 | 需要复杂 NLP 且可接受延迟 |

### 15.3 依赖策略

首阶段新增的 Go 依赖控制在最小集合：

| 依赖 | 用途 | 许可 |
| --- | --- | --- |
| 标准库 `net/http`、`httputil`、`crypto/*`、`encoding/json` | 代理、加密、解析 | BSD-3 |
| `go.yaml.in/yaml/v3` | 配置/策略 | Apache-2.0/MIT（已在用） |
| Aho-Corasick 实现 | 预过滤 | 需选型（BSD/MIT） |
| `golang.org/x/text` | NFKC 归一化 | BSD-3（已在用） |
| `golang.org/x/net` | `netip`/HTTP2 | BSD-3（已在用） |

不引入：Web 框架、ORM、日志框架（标准库 `log/slog` 足够）、配置框架。

---

## 16. 整体架构设计

### 16.1 整体技术架构图

```mermaid
flowchart TB
    subgraph Clients[AI 应用]
        A1[官方 SDK]
        A2[OpenAI 兼容客户端]
        A3[Agent / 内部服务]
    end

    subgraph DP[Gateway 数据面]
        direction TB
        L1[TLS / HTTP 监听]
        L2[认证: 虚拟 Key（必选）/ JWT、mTLS（可选）]
        L3[路由: Host + Path + protocol]
        L4[协议适配层: OpenAI / Anthropic / Gemini]
        L5[检测引擎: L0 解析 + L1 规则 + L2 模型]
        L6[脱敏与改写]
        L7[转发: 连接池 / 超时 / 熔断]
        L8[审计与指标]
        L1 --> L2 --> L3 --> L4 --> L5 --> L6 --> L7
        L4 --> L8
        L5 --> L8
    end

    subgraph CP[控制面 Backend]
        C1[身份 / RBAC]
        C2[应用与虚拟 Key]
        C3[Provider 与凭证]
        C4[策略与规则]
        C5[Bundle 编译与签名]
        C6[审计 / 用量]
        C7[(PostgreSQL)]
        C1 --> C7
        C2 --> C7
        C3 --> C7
        C4 --> C7
        C5 --> C7
        C6 --> C7
    end

    subgraph UP[模型供应商]
        U1[OpenAI]
        U2[Anthropic]
        U3[Google]
        U4[兼容厂商]
    end

    A1 & A2 & A3 --> L1
    L7 --> U1 & U2 & U3 & U4
    CP -- 拉取 Bundle --> DP
    DP -- 审计事件批量写 --> CP
```

### 16.2 请求转发时序图

```mermaid
sequenceDiagram
    participant C as 客户端
    participant G as Gateway
    participant P as 策略/检测
    participant U as 上游模型
    participant A as 审计

    C->>G: POST /v1/messages + API Key
    G->>G: 认证 + 租户/应用解析
    G->>G: 路由匹配 → provider/protocol
    G->>P: 请求检测（L0+L1）
    P-->>G: allow / redact / block
    alt block
        G->>A: 记录 decision=block
        G-->>C: 403
    else redact
        G->>G: 改写请求体 + 重算长度
        G->>U: 转发脱敏后的请求
    else allow
        G->>U: 原样转发
    end
    U-->>G: 响应头
    G-->>C: 响应头（立即）
    loop 流式响应
        U-->>G: SSE 事件
        G->>P: 增量检测
        P-->>G: 继续 / 改写 / 阻断
        G-->>C: 事件
    end
    G->>A: 异步记录审计
```

### 16.3 请求侧安全检测流程图

```mermaid
flowchart TD
    S[接收请求] --> A{认证通过?}
    A -- 否 --> E401[401]
    A -- 是 --> R[路由匹配]
    R --> P{协议识别成功?}
    P -- 否 --> PASS[透传 + coverage_gap]
    P -- 是 --> B{Body 大小 ≤ 上限?}
    B -- 否 --> TEE[流式旁路检测 + truncated]
    B -- 是 --> PARSE[解析 JSON]
    PARSE --> EX[提取文本字段]
    EX --> PF[Aho-Corasick 预过滤]
    PF --> RE[RE2 + 校验器]
    RE --> MODE{策略模式}
    MODE -- observe --> W[记录 would_*] --> FWD[转发]
    MODE -- block --> BLK[403 + 审计]
    MODE -- redact --> RW[替换 + 重编码] --> FWD
    TEE --> FWD
```

### 16.4 响应侧安全检测流程图

```mermaid
flowchart TD
    S[收到响应头] --> T{Content-Type}
    T -- text/event-stream --> SSE[流式处理]
    T -- application/json 且 ≤4MB --> JB[全量缓冲]
    T -- 其他/过大 --> PASS[流式透传 + not_inspected]

    SSE --> EV[逐事件解析]
    EV --> TXT[提取 delta 文本]
    TXT --> WIN[拼接到滑动窗口]
    WIN --> HIT{命中?}
    HIT -- 否 --> OUT[转发事件]
    HIT -- 是 --> ACT{动作}
    ACT -- redact --> REW[替换 + 重新序列化] --> OUT
    ACT -- block --> TERM[finish_reason=content_filter + DONE]
    ACT -- alert --> OUT

    JB --> DET[检测]
    DET --> JACT{动作}
    JACT -- redact --> JRW[改写 + 重算 Content-Length] --> SEND[返回]
    JACT -- block --> ERR[返回 403 或错误体]
    JACT -- allow --> SEND
```

### 16.5 Streaming 数据处理流程图

```mermaid
flowchart LR
    A[上游 chunk] --> B[SSE Framer]
    B --> C{完整事件?}
    C -- 否 --> B
    C -- 是 --> D[解析 JSON]
    D --> E[提取 delta 文本]
    E --> F[StreamDetector.Feed]
    F --> G{确认命中?}
    G -- 否 --> H[保留尾部 hold]
    G -- 是 --> I[替换 / 决定动作]
    I --> J[重新序列化事件]
    H --> J
    J --> K[写 data: ... 空行]
    K --> L[Flush]
    L --> A
```

### 16.6 高可用部署架构图

```mermaid
flowchart TB
    LB[外部 LB / NGINX]
    subgraph GW1[Gateway 副本 1]
        G1[axivow-gateway]
    end
    subgraph GW2[Gateway 副本 2]
        G2[axivow-gateway]
    end
    subgraph CP[Backend]
        API[API Server]
        WK[Worker]
        PG[(PostgreSQL)]
        API --> PG
        WK --> PG
    end
    U[模型供应商]
    LB --> G1 & G2
    G1 & G2 -- 拉取 Bundle --> API
    G1 & G2 -- 审计 --> API
    G1 & G2 --> U
```

说明：

- Gateway 无状态，可水平扩展。
- 不要求会话亲和；WebSocket 由客户端重连恢复。
- Compose 单机部署时 N=1，升级仍有维护窗口（`deployment.md` 已声明）。

---

## 17. 核心模块设计

### 17.1 目录结构

```text
backend/
├── cmd/axivow-gateway/           # 入口：加载配置、启动监听、优雅退出
└── internal/gateway/
    ├── config/                   # YAML 配置类型、严格解析、校验
    ├── server/                   # HTTP server、路由、middleware、优雅关闭
    ├── auth/                     # 虚拟 Key（必选）/ JWT、mTLS（可选）、租户解析
    ├── routing/                  # Host/Path 匹配、Provider 选择
    ├── protocol/                 # 协议识别
    │   ├── openai/
    │   ├── anthropic/
    │   └── gemini/
    ├── inspect/                  # 检测流水线、Finding、决策
    ├── redact/                   # 脱敏算子、token 映射、会话密钥
    ├── stream/                   # SSE framer、事件改写器
    ├── proxy/                    # ReverseProxy、Transport、超时、熔断
    ├── policy/                   # GatewayPolicyBundle 解析、编译、热更新
    ├── audit/                    # 审计事件、有界队列、批量写
    ├── metrics/                  # 指标注册
    └── upstream/                 # Provider 客户端、凭证加载
```

约束（与 `backend/CLAUDE.md` 一致）：

- 单文件通常 ≤500 行；类型定义、领域逻辑、传输适配、测试分文件。
- `transport → app/use cases → domain → ports` 的依赖方向。
- 不在 handler 中写检测逻辑；检测在 `inspect`，handler 只做协议适配。

### 17.2 模块职责

| 模块 | 职责 | 依赖 |
| --- | --- | --- |
| `config` | 解析 YAML（`--config`），严格校验，提供默认值 | 无 |
| `server` | 生命周期、监听、TLS、middleware 链、`/livez` `/readyz` | config |
| `auth` | 认证与租户解析；Key 校验逻辑 | policy bundle、identity 的哈希约定 |
| `routing` | 路由表匹配、Provider 解析 | policy bundle |
| `protocol` | 识别协议、提取文本字段、重建 JSON | 无（纯函数） |
| `inspect` | 规则编译、预过滤、正则匹配、校验器、决策 | dlp 检测器、secrets 规则 |
| `redact` | 替换、token 生成、会话映射访问 | inspect |
| `stream` | SSE 解析、holdback、事件重写 | inspect、redact |
| `proxy` | 转发、连接池、超时、熔断、错误处理 | routing |
| `policy` | Bundle 生命周期、签名校验、原子热更新 | config |
| `audit` | 事件组装、队列、批量写、丢弃计数 | 无 |
| `metrics` | 指标定义与采集 | 无 |
| `upstream` | 凭证解密、Provider 头注入、URL 构造 | config、policy |

### 17.3 关键数据结构

```go
// 只读请求视图；检测器不得修改
type RequestView struct {
    Method   string
    Path     string
    Host     string
    Header   http.Header
    Protocol string
    Model    string
    Text     []TextField // 从 JSON 提取的文本叶子
    Raw      []byte      // 仅在有界缓冲时存在
}

type TextField struct {
    Path  string // $.messages[2].content[0].text
    Value string
    Start int // 在 Raw 中的字节偏移（可定位时）
}

type Verdict struct {
    Action   Action // allow | alert | redact | block
    Findings []Finding
    NewBody  []byte // redact 时非空
}
```

### 17.4 并发模型

- 每连接一个 goroutine（`net/http` 默认）。
- 请求内检测：同步；多检测器可并行（有上限）。
- 审计：单一有界队列 + N 个 consumer。
- 配置：单 goroutine 轮询 + 原子指针切换。
- 熔断/配额：per-provider/per-key 的 `sync.Map` + 原子计数。

---

## 18. API 与内部接口设计

### 18.1 控制面 REST API

遵循仓库约定：OpenAPI 3.1 是契约来源；服务端重新鉴权。管理接口挂在 `/api/v1/gateway/...`：

| 方法 | 路径 | 说明 | 权限 |
| --- | --- | --- | --- |
| GET | `/api/v1/gateway/providers` | 列出 Provider | `gateway:read` |
| POST | `/api/v1/gateway/providers` | 新建 Provider（含 `credentialRef`） | `gateway:write` |
| PUT | `/api/v1/gateway/providers/{id}` | 修改 | `gateway:write` |
| POST | `/api/v1/gateway/providers/{id}/rotate-credential` | 轮换凭证 | `gateway:admin` |
| GET | `/api/v1/gateway/routes` | 列出路由 | `gateway:read` |
| PUT | `/api/v1/gateway/routes` | 全量替换路由 | `gateway:write` |
| GET | `/api/v1/gateway/keys` | 列出虚拟 Key（不返回 secret） | `gateway:read` |
| POST | `/api/v1/gateway/keys` | 创建 Key（仅在响应中返回一次 secret） | `gateway:write` |
| POST | `/api/v1/gateway/keys/{id}/disable` | 禁用 | `gateway:write` |
| GET | `/api/v1/gateway/policy` | 读取当前策略 | `gateway:read` |
| PUT | `/api/v1/gateway/policy` | 保存草稿 | `gateway:write` |
| POST | `/api/v1/gateway/policy/publish` | 发布新 revision | `gateway:publish` |
| POST | `/api/v1/gateway/policy/rollback` | 回滚到指定 revision | `gateway:publish` |
| GET | `/api/v1/gateway/bundles` | 数据面拉取 Bundle（含 `If-None-Match`） | Gateway 服务身份 |
| GET | `/api/v1/gateway/audit` | 查询请求审计 | `gateway:audit:read` |
| GET | `/api/v1/gateway/usage` | 用量聚合 | `gateway:read` |

> **实现对照（2026-12-05）：** 当前落地权限只有 `gateway:read`（只读元数据）、`gateway:write`（所有变更，含 Key 创建/禁用、策略发布/回滚）与 `gateway:body_read`（读取捕获的请求/响应正文，默认仅 platform_admin），见 `backend/internal/identity/rbac.go` 与 `backend/internal/transport/http/router.go`。上表中的 `gateway:admin`、`gateway:publish`、`gateway:audit:read`、`gateway:trace:read`、`gateway:trace:content` 是设计阶段拟定的细分权限，未按该粒度实现；实际路径与权限以 `api/openapi/axivow.yaml` 和 `docs/operations/gateway-runbook.md` 为准。

约定：

- 所有写操作记录管理审计。
- Key secret 只在创建时返回一次；之后只能轮换。
- 策略发布生成不可变 revision；回滚是"发布旧 revision 的副本"，不是删除。
- Bundle 接口使用独立的服务身份（mTLS 或短期 token），不复用浏览器会话。

### 18.2 数据面配置（YAML）

```yaml
apiVersion: axivow/v1
kind: GatewayConfig
metadata:
  name: gateway
spec:
  listen:
    address: "0.0.0.0:8443"
    tls:
      certFile: /etc/axivow/tls/gateway.crt
      keyFile: /etc/axivow/tls/gateway.key
  controlPlane:
    baseURL: https://backend.internal:8443
    tokenFile: /etc/axivow/secrets/gateway-control-token
    pollInterval: 15s        # 占位默认值，待部署评审
    maxStaleness: 10m
  limits:
    maxRequestBodyBytes: 33554432   # 32MiB
    maxInspectBodyBytes: 2097152    # 2MiB
    maxResponseBufferBytes: 4194304 # 4MiB
    maxStrictBufferBytes: 8388608   # 8MiB，仅 strict 路由
    maxConcurrentStrict: 32         # strict 路由独立并发上限
    maxSSEEventBytes: 1048576       # 1MiB
    maxConcurrentRequests: 2000  # 占位默认值，待压测校准
  timeouts:
    upstreamDial: 3s
    upstreamTLSHandshake: 5s
    upstreamResponseHeader: 120s
    upstreamIdle: 120s
    inspection: 80ms         # 假设值，待 POC 标定
  failureMode:
    request: open
    response: open
  audit:
    queueSize: 10000
    batchSize: 500
    flushInterval: 2s
```

- 只通过 `--config` 指定文件路径。
- 未知字段、缺失必填项、非法范围均启动失败。
- 不读取环境变量，不做插值。
- 密钥只通过 `tokenFile`/Secret 文件引用。

### 18.3 内部接口（Go）

```go
// 协议适配器：把协议差异封装在各自包内
type Protocol interface {
    Name() string
    Match(r *http.Request) bool
    ExtractRequest(body []byte) ([]TextField, error)
    RewriteRequest(body []byte, edits []Edit) ([]byte, error)
    NewStreamRewriter(resp *http.Response, d *StreamDetector) EventRewriter
}

// 检测器
type Detector interface {
    ID() string
    Scan(text []byte) []Hit
}

// 策略提供者
type PolicySource interface {
    Current() *CompiledPolicy
    // 阻塞直到版本变化或 ctx 取消
    Watch(ctx context.Context) <-chan *CompiledPolicy
}

// 审计出口
type AuditSink interface {
    Emit(ctx context.Context, ev AuditEvent) // 非阻塞；满则丢弃并计数
}
```

### 18.4 错误模型

统一错误响应（与 OpenAI 错误形状兼容，避免 SDK 解析失败）：

```json
{
  "error": {
    "message": "blocked_by_policy",
    "type": "axivow_policy_violation",
    "code": "blocked_by_policy",
    "param": null
  }
}
```

| 场景 | HTTP | code |
| --- | --- | --- |
| 认证失败 | 401 | `invalid_api_key` |
| 无权限 | 403 | `forbidden` |
| 策略阻断 | 403 | `blocked_by_policy` |
| 请求体过大 | 413 | `request_too_large` |
| 并发超限 | 429 | `rate_limited` |
| 策略过期且 fail-closed | 503 | `policy_unavailable` |
| 上游超时 | 504 | `upstream_timeout` |
| 严格模式响应超限 | 502 或 SSE `error` 事件 | `response_too_large_for_strict` |
| 上游错误 | 透传上游状态 | 透传上游 body（可选脱敏） |

响应头：

- `X-Axivow-Request-Id`
- `X-Axivow-Policy-Version`
- `X-Axivow-Config-Version`
- `X-Axivow-Decision`（`allow|redact|block`）

### 18.5 控制台页面与现有信息架构

仓库已有 AI Gateway 一级菜单与四个 `planned` 页面骨架（`frontend/config/routes.ts`）；本方案替换这四个页面并新增可观测页，不新建菜单：

| 路径 | 页面 | 数据来源 |
| --- | --- | --- |
| `/gateway/apps` | 应用与接入 | 虚拟 Key、应用、接入地址、部署状态 |
| `/gateway/routes` | 模型与路由 | Provider、路由、`streamingProfile`、限流 |
| `/gateway/requests` | 请求记录 | 安全决策审计：请求元数据、决策、命中规则、掩码证据 |
| `/gateway/observability` | 可观测 | 调用链追踪：trace / span / generation、输入输出、Token、延迟、评分 |
| `/gateway/usage` | 用量与健康 | 用量、Token/成本、延迟分解、检测覆盖、流水线健康、配置新鲜度 |

约束：

- Gateway 未部署时显示"未接入/无流量"，不得展示伪造数据。
- 只展示**实际经过网关**的流量，不混入端点 Agent 的观测。
- 原 `/runtime/observability` 迁移到 `/gateway/observability` 并完全重构；端点 Agent 的采集覆盖（权限不足、产品不支持等）仍留在终端详情的「发现覆盖」，不合并成"已覆盖全部 AI 使用"。
- 策略编辑仍在「安全防护」；Gateway 页面只提供跳转。
- 四个已有路由 + 新增可观测路由使用 `access: 'canGateway'`（对应 `gateway:read`）；写操作需 `gateway:write`。当前实现中发布/回滚也归入 `gateway:write`，设计阶段的 `gateway:publish` 未单独实现（见 18.1 实现对照）。
- `/protection/model-access`（模型访问控制）是端点出口控制，与 Gateway 是不同执行面。
- 前端框架为 Umi Max v4 + antd v6 + ProComponents v3，使用 npm；不是 Vite/pnpm 多包结构。

### 18.6 Trace 可观测 API

Langfuse 式可观测需要独立的 trace 存储与查询接口，不能复用安全审计接口：

| 方法 | 路径 | 说明 | 权限 |
| --- | --- | --- | --- |
| GET | `/api/v1/gateway/traces` | 按时间/应用/模型/状态/会话查询，游标分页 | `gateway:trace:read` |
| GET | `/api/v1/gateway/traces/{id}` | trace 详情（span、generation、Token、延迟、评分） | `gateway:trace:read` |
| GET | `/api/v1/gateway/traces/{id}/content` | 输入输出正文（脱敏后） | `gateway:trace:content` |
| GET | `/api/v1/gateway/sessions/{id}/traces` | 会话下的 trace 列表 | `gateway:trace:read` |

> **实现对照（2026-12-05）：** 当前仅实现 `GET /api/v1/gateway/traces`（权限 `gateway:read`）与 `GET /api/v1/gateway/traces/{id}/content`（权限 `gateway:body_read`），见 `backend/internal/gateway/admin/http.go` 与 `api/openapi/axivow.yaml`。上表的 `gateway:trace:read` / `gateway:trace:content` 细分权限，以及 trace 详情、会话 trace 列表接口未按该设计实现；不要按上表权限码或未实现路径对接。

约束：

- 正文捕获按租户/路由配置，默认关闭；开启后只保存脱敏内容，原文不落库。
- 采集策略：采样比例可配（10% / 20% / 50% / 100% / 仅高风险，默认 20%），阻断/脱敏/告警请求 100% 捕获。
- 正文使用 gzip + AES-GCM 加密后写入 `gateway_trace_content` 日分区表，按 trace id 寻址，TTL 默认 7 天（建议值，可配）。
- 读取正文本身写入审计（谁、何时、看了哪条 trace），并受独立 permission 控制。
- 原始 trace 查询最多 7 天；更长时间只提供聚合。单页上限 200，总数近似。
- 分页使用游标；UI 最多翻 200 页（10,000 条），更深查询必须缩小时间范围或按 trace id 定位。
- 关闭正文捕获不影响 trace 元数据、Token 与检测结果。

---
## 19. 性能及压力测试方案

### 19.1 测试拓扑

```text
压测器 ──► Gateway(:8443) ──► Mock 上游(:9080)
```

- 三方分机或绑核（如 0-3 / 4-7 / 8-11），避免相互干扰。
- Mock 上游必须是**可控的**：首字节延迟、每 token 间隔、大 body、错误注入、断连注入。
- 先跑"直连 Mock"基线，再跑"经网关"，用同分位、同轮次的差值 `Δ` 表示网关开销。禁止跨机比较绝对时间。
- Mock 自身 CPU 需 <70%，否则测的是 Mock 不是网关。

Mock 上游要点：

```go
fl := w.(http.Flusher)
w.Header().Set("Content-Type", "text/event-stream")
w.WriteHeader(200)
fl.Flush()                       // 立即回响应头
time.Sleep(cfg.Delay)            // 模拟 TTFT
for i := 0; i < cfg.Tokens; i++ {
    fmt.Fprintf(w, "id: %d\ndata: {\"t\":%d}\n\n", i, time.Now().UnixNano())
    fl.Flush()
    time.Sleep(cfg.Interval)
}
fmt.Fprint(w, "data: [DONE]\n\n")
fl.Flush()
```

### 19.2 压测工具选型

| 工具 | SSE 支持 | 速率模型 | 结论 |
| --- | --- | --- | --- |
| wrk / wrk2 | ❌（按完整响应计时） | 闭循环 / 恒定速率 | 非流式基线用 wrk2 |
| hey | ❌ | 闭循环 | 不推荐 |
| vegeta | ❌ | 恒定速率 | 不适合 SSE |
| k6 | 需扩展（xk6-sse） | VU / arrival-rate | 端到端混合场景可选 |
| ghz | gRPC streaming | 并发+RPS | Agent gRPC 场景 |
| **自研 Go 压测器** | ✅ | 开放模型 | SSE 唯一可靠选择 |

自研压测器要求：

- 开放模型（ticker + 令牌桶），避免闭循环掩盖排队。
- 每 goroutine 独立 keep-alive 连接。
- `httptrace` 记录 `GotConn(Reused)`、`GotFirstResponseByte`。
- 逐行读到 `data: [DONE]`，记录发送、首字节、每事件间隔、完成时间。
- HdrHistogram 输出 p50/p95/p99/p99.9。
- 支持慢客户端模式（每 N 字节 sleep）。

### 19.3 指标定义

| 指标 | 定义 | 采集 |
| --- | --- | --- |
| QPS | 完成请求数/秒 | 压测器 + 网关 counter |
| 并发连接 | 活跃 TCP/流 | `ConnState`、`ss -s` |
| 额外延迟 Δ | 经网关 − 直连（同分位） | 压测器 |
| 网关内部开销 | 收首字节→转发、上游首包→写回 | 网关埋点（同进程时钟） |
| TTFT | 请求发出→首事件 | 压测器 |
| TTFB | 请求发出→首字节 | `httptrace` |
| 吞吐 | MB/s、tokens/s | 压测器 |
| 连接复用率 | `Reused=true` 比例 | `httptrace` + `DialContext` 计数 |
| CPU / RSS | 进程指标 | `runtime/metrics`、`/proc/self/status` |
| GC | 次数、停顿 | `GODEBUG=gctrace=1`、`/sched/pauses/total/gc:seconds` |
| Error Rate | 非 2xx + 读错 + 超时 | 压测器 |
| 检测耗时 | 每阶段耗时 | 网关直方图 |

**必须区分**：网关额外延迟 ≠ 模型响应延迟。报告里只写 `Δ`，不写"总延迟"。

### 19.4 测试矩阵

**基线（无检测）**

| 用例 | 测什么 | 设计目标 |
| --- | --- | --- |
| 非流式 <1KB × 短连接 | 建连开销 | Δp99 ≤ 5ms |
| 非流式 1MB/10MB × 长连接 | 内存峰值、拷贝 | RSS 在预算内 |
| SSE 100 token × 长连接 | ΔTTFT、事件间隔抖动 | ΔTTFT p99 ≤ 5ms |
| SSE × 慢客户端 | 背压、连接释放 | 无 OOM |
| 多模态 base64 10MB | 缓冲策略 | RSS 在预算内 |
| 10k conn/s 短连接 | accept、fd | 无泄漏 |
| 1k/5k 并发流 | 调度公平性 | p99 波动 <20% |

**检测档位**

| 档位 | 测什么 | 设计目标 |
| --- | --- | --- |
| 仅 JSON 解析 | 解析+序列化 | Δp99 ≤ 8ms |
| 10 条正则 | 匹配 | Δp99 ≤ 10ms |
| 1000 条正则 | 预过滤效果 | 10KB Δp99 ≤ 50ms |
| 10000 条规则 | AC + 分组 | 10KB Δp99 ≤ 100ms（需实测） |
| DLP 全量 | 全规则 | 10KB Δp99 ≤ 100ms |
| 请求脱敏 | 重编码 | 内容正确 + 预算内 |
| 响应流式脱敏 | holdback | ΔTTFT 不受影响 |
| 严格模式（C） | 全缓冲 + 全量检测 | 内容正确、无前缀泄露；TTFT 等于上游总时长 |
| 组合 | 叠加 | 无重复扫描 |

**故障注入**

| 场景 | 验证 |
| --- | --- |
| 检测引擎超时 | deadline 内返回确定状态码 |
| 上游超时 | 504/502 按时返回，上游连接取消 |
| 上游 5xx | 状态透传、熔断生效、可恢复 |
| 客户端断开 | 上游立即收到取消，goroutine 回落 |
| 控制面不可用 | 继续用 LKG，`/readyz` 降级 |

### 19.5 开销目标

以下均为**设计目标，未实测**，必须在 POC 中校准：

- 纯转发：8 vCPU 单实例，1KB 非流式 keep-alive，p99 额外延迟 ≤5ms。
- 10 条规则：p99 ≤10ms。
- 1000 条规则、10KB body：p99 ≤50ms。
- SSE：ΔTTFT p99 ≤5ms；吞吐 ≥ 直连的 95%。
- 1k 并发流：RSS <512MB。
- Trace 写入：目标值由 POC 压测确定（不在本文写死 EPS）；7 天约 3.5 亿条下按时间 + 模型过滤的首屏延迟目标由 POC 标定。
- 24h soak：goroutine 与 RSS 无单调增长。

公开数据仅作量级参照（环境不同，不可直接比较）：Envoy 官方 FAQ 明确不存在单一 QPS/延迟数字，要求测曲线拐点；第三方 gateway-api-bench v2 在 16 核上给出 Envoy 系网关约 17 万 QPS、p50 0.085ms（512 连接；第三方环境，非本方案实测）。这些不是本方案的目标值。

### 19.6 判定标准

通过：

- 全部用例达预算；错误率 <0.1%；
- 无泄漏（goroutine、fd、内存）；
- 优雅关闭窗口内流 100% 完整；
- 故障注入全部在 deadline 内返回。

失败：

- 任一 p99 超预算 20%；
- 错误率 >1%；
- soak 后 goroutine 增长 10% 不回落；
- OOM 或崩溃。

### 19.7 CI 回归

- 单元基准：`go test -bench=. -benchmem -count=10`，`benchstat` 对比；>10% 回归且 p<0.05 阻断。
- 集成基准：nightly 固定规格 runner，wrk2 + 自研 SSE 压测器，结果归档。
- 泄漏：每 PR `goleak` + 5 分钟短 soak。
- 噪声控制：绑核、关闭节能/超线程抖动、多轮取中位。

---

## 20. 高可用与故障处理

### 20.1 故障模式矩阵

| 故障 | 影响 | 处理 | 对客户端 |
| --- | --- | --- | --- |
| 检测器 panic | 单请求 | recover + 按 fail 策略 | 200 或 503 |
| 检测超时 | 单请求 | ctx deadline | 按策略放行/拒绝 |
| 检测持续失败 | 全部请求 | 熔断 30s，标记 degraded | 继续服务 |
| 上游 5xx | 单上游 | 透传 + 熔断 | 上游状态码 |
| 上游超时 | 单请求 | 504 | 504 |
| 控制面不可用 | 无（用 LKG） | 继续服务 | 无感 |
| Bundle 过期 | 策略失效 | fail-open/closed | 视配置 |
| 内存超限 | 进程 | 拒绝新请求 | 503 |
| 进程崩溃 | 实例 | LB 摘除 + 重启 | 重试 |
| 磁盘满 | 审计/LKG | 丢弃审计并告警 | 无感 |

### 20.2 超时与看门狗

见 6.4。补充：

- SSE 必须有**空闲看门狗**，不能用绝对超时。
- 客户端断开必须传播到上游（`context` 取消）。
- 检测超时必须独立于上游超时。

### 20.3 熔断

- 按上游 Provider 熔断：连续错误率 >50% 且样本 ≥20 → 打开 30s → 半开探测。
- 按检测器熔断：连续超时/失败 → 跳过该检测器并标记 `degraded`。
- 熔断状态暴露为指标，不静默。

### 20.4 降级阶梯

```text
正常
 └─ 检测变慢 → 采样检测（标记 sampled）
     └─ 检测熔断 → 跳过检测（标记 degraded）
         └─ 控制面 stale → 用 LKG（标记 policy_stale）
             └─ bundle 过期 + fail-closed → 拒绝（503 policy_unavailable）
```

每一级都必须在响应头/审计中体现，不能"静默降级"。

### 20.5 避免成为单点

- 网关自身多副本 + LB 健康检查。
- 控制面故障不影响数据面。
- 上游故障按 Provider 隔离，不拖垮其他 Provider。
- 提供"旁路开关"：极端情况下可以把 DNS/配置切回直连（与 egress-control 的四层设计一致）。

### 20.6 优雅关闭

```text
SIGTERM
 → /readyz 置 false（LB 摘流）
 → 停止接受新连接
 → 等待在途请求完成（≤60s）
 → 对未完成 SSE 发送终止事件
 → 关闭审计队列并 flush
 → 退出
```

---

## 21. 安全测试与兼容性测试

### 21.1 网关自身的安全

网关是新的攻击面，必须按"不可信输入"设计：

| 风险 | 测试 |
| --- | --- |
| SSRF | 路由目标只能来自 Bundle；禁止客户端控制上游 URL；DNS 重绑定测试 |
| 请求走私 | `Content-Length` + `Transfer-Encoding` 冲突、双 CL；与上游保持同一 HTTP 版本 |
| Header 注入 | 换行、超长 header、重复 header |
| 路径穿越 | 规范化路径、`..`、编码绕过 |
| 解压炸弹 | gzip/br/zstd 解压上限、压缩比上限 |
| JSON 炸弹 | 深度限制、键数量限制、字符串长度限制 |
| 正则 DoS | RE2 免疫回溯；但需测 AC 状态内存与超长输入 |
| 密钥泄露 | 错误响应、日志、审计中不得出现 Key |
| 租户越权 | 跨租户 Key、Bundle 混用、审计查询越权 |
| 日志注入 | 用户内容中的换行/控制字符必须转义 |
| 时序攻击 | Key 比较常数时间 |

### 21.2 兼容性测试

**必须用官方 SDK 做 golden test**：

| 客户端 | 测试内容 |
| --- | --- |
| openai-python / openai-node | chat、responses、stream、tool calls |
| anthropic-sdk-python / typescript | messages、stream、tool use、thinking |
| google-genai | generateContent、streamGenerateContent |
| Vercel AI SDK | 流式 UI 拼接 |
| curl | 原始字节对照 |

测试方法：

1. 录制真实上游响应（脱敏后）作为 fixture。
2. 让 fixture 经过网关（直连/Mock），客户端解析结果必须与直连一致。
3. 对比字段：文本拼接、tool call 参数、finish_reason、usage。
4. 对改写场景单独验证：脱敏后的文本、事件数量变化、SDK 不报错。

### 21.3 协议回放

- 用真实请求样本（脱敏）做回归：路径、header、body 结构。
- 未知字段透传测试：注入随机未知字段，验证上游收到相同字节。
- 压缩响应测试：gzip/br/zstd。
- 错误响应测试：各厂商错误形状透传。

### 21.4 Fuzz

| 目标 | 输入 |
| --- | --- |
| SSE framer | 随机字节、裸 CR、超长行、截断事件 |
| JSON 提取器 | 深层嵌套、重复键、超长字符串、非法 UTF-8 |
| 脱敏替换 | 偏移边界、多字节字符、转义序列 |
| 策略解析 | 未知字段、非法 YAML、超大文档 |
| 路径匹配 | 编码、大小写、尾斜杠 |

### 21.5 安全测试的判定

- 任何导致网关崩溃、挂起、内存无界增长的输入 → 失败。
- 任何导致审计中出现明文密钥/PII 的路径 → 失败。
- 任何跨租户数据可见 → 失败。
- 兼容性测试中 SDK 抛错或内容不一致 → 失败。

---

## 22. 部署架构

> 本节为历史部署示例，当前以 [`docs/architecture/deployment.md`](deployment.md) 和 [`deployments/docker/`](../../deployments/docker/) 为准。下文表格与网络描述中的镜像名（`axivow/postgres` 并不存在，PostgreSQL 使用官方镜像）、API 端口 `8000`（现为容器 8080，Agent gRPC 宿主机发布 9443）、Gateway→Backend 的 HTTPS/mTLS（本地 Compose 为内网 HTTP，生产由部署边界终止 TLS）等细节仅作设计记录，不再逐行修订。

### 22.1 部署形态

沿用 `docs/architecture/deployment.md`：

| 组件 | 镜像 | 入口 | 端口 |
| --- | --- | --- | --- |
| `gateway` | 与 Backend 同一 OCI 镜像 | `axivow-gateway` | 8443（模型流量） |
| `api` | 同上 | `axivow-backend` | 8000/9443 |
| `worker` | 同上 | `axivow-worker` | 无入站 |
| `web` | `axivow/web` | NGINX | 8080 |
| `postgres` | `axivow/postgres` | — | 仅内网 |

Compose 中以 profile 启用：

```yaml
services:
  gateway:
    profiles: ["gateway"]
    image: axivow/backend:${VERSION}
    command: ["/usr/local/bin/axivow-gateway", "--config", "/etc/axivow/gateway.yaml"]
    ports:
      - "8443:8443"
    volumes:
      - ./configs:/etc/axivow:ro
      - ./secrets:/etc/axivow/secrets:ro
    read_only: true
    security_opt: ["no-new-privileges:true"]
    cap_drop: ["ALL"]
```

注意：`${VERSION}` 是 Compose 自身的变量，不属于 Axivow 服务配置；Axivow 配置本身仍只来自 YAML 文件。

### 22.2 网络

- 客户端 → Gateway：HTTPS（8443）。
- Gateway → 上游：HTTPS，出站 allowlist（按 Provider 域名）。
- Gateway → Backend：HTTPS/mTLS，只用于拉 Bundle 与写审计。
- 不向公网暴露 Backend 内部端口。

### 22.3 资源建议（设计值，需实测）

| 场景 | CPU | 内存 |
| --- | --- | --- |
| 小型（<50 QPS，单副本） | 1–2 vCPU | 512MB |
| 中型（200 QPS，双副本） | 2–4 vCPU/副本 | 1GB/副本 |
| 大型（>1000 QPS） | 4–8 vCPU/副本 | 2GB/副本 |

### 22.4 升级

- 顺序：API（启动时执行 goose 迁移）→ Worker → Gateway。当前没有独立 migrator 服务，迁移由 API/Worker 启动时应用；本节其余升级细节仍为设计目标。
- 网关升级前先让 LB 摘流，等待排空。
- Bundle schema 带 `min_gateway_version`，旧网关拒绝新 schema 并告警。
- 不承诺零停机（Compose 单机）。

### 22.5 离线部署（可选能力，是否要求待确认）

- 镜像、证书、Secret 文件、LKG Bundle 全部可离线携带。
- 首次启动无控制面时按 `failureMode` 行为，不静默失败。

---
## 23. 分阶段开发计划

### 23.1 阶段划分

| 阶段 | 周期（估） | 目标 | 退出标准 |
| --- | --- | --- | --- |
| **P0 代理骨架** | 3–4 周 | 透明转发 + SSE + 配置 + Bundle + 审计骨架 | 官方 SDK 直连网关可用；SSE 不中断；`go test ./backend/internal/gateway/...` 通过 |
| **P1 请求侧防护** | 4–5 周 | 协议识别 + L1 检测 + 请求脱敏 + observe/block | OpenAI/Anthropic 请求检测可用；误报可解释；控制台可配置 |
| **P2 响应侧与治理** | 6–8 周 | 流式响应检测/脱敏、阻断、会话映射、Key/配额 | 流式脱敏通过 SDK 兼容测试；阻断语义正确 |
| **P3 交付收尾** | 2–3 周 | 压测/soak、部署与运维 | 基准与 soak 达标；部署演练通过 |

总计约 **15–20 周**（不含 POC、评审与客户环境验证；按 3–4 名工程师并行估算，不是承诺）。

> 每个阶段的任务分解、文件清单、接口与验收命令见 [AI Security Gateway P0–P3 实施计划](../superpowers/plans/2026-11-03-ai-security-gateway-implementation-plan.md)。

### 23.2 P0：代理骨架

交付：

- `cmd/axivow-gateway` 入口、YAML 配置、严格校验。
- `httputil.ReverseProxy` 透传，连接池、超时、SSE flush。
- 协议识别（仅路由，不解析 body）。
- Bundle 拉取、签名校验、原子加载、LKG。
- 审计事件结构 + 有界队列 + 批量写（可先写日志）。
- `/livez`、`/readyz`、基础指标。
- 优雅关闭。

不做：任何内容检测、脱敏、Key 管理。

验证：

- curl + openai-python + anthropic-sdk 直连网关，行为与直连一致。
- SSE 首 token 延迟 Δp99 ≤5ms（Mock）。
- 控制面停机后继续服务。

### 23.3 P1：请求侧防护

交付：

- OpenAI Chat/Responses、Anthropic Messages 的请求解析与文本提取。
- 复用 `backend/internal/dlp` 检测器 + `assessment/secrets` 规则。
- Aho-Corasick 预过滤 + RE2 + 校验器。
- observe / block / redact（请求侧）。
- 策略 CRUD + 发布 + 回滚。
- 审计记录命中与决策。

不做：响应侧改写、流式脱敏。

验证：

- 检测能力矩阵中"请求侧"项全部有测试。
- 误报样本可解释；observe 模式不改变流量。
- 改写后上游收到的 JSON 合法、`Content-Length` 正确。

### 23.4 P2：响应侧与治理

交付：

- SSE 流式检测 + holdback + 逐事件重编码。
- 路由级严格模式（C）：全缓冲、上限、fail-closed、SSE 保活。
- 响应侧 redact/block（`content_filter`）。
- 会话 token 映射（确定性 token + 映射表）。
- 虚拟 Key、Provider 凭证、配额。
- 例外机制。

验证：

- 流式脱敏在 openai-python/anthropic SDK 下内容正确、无异常。
- 阻断后客户端能识别 `content_filter`。
- 跨轮对话占位符一致。

### 23.5 P3：交付收尾

- **压测与 soak**：按 M0b 基线确定的阈值，覆盖纯转发、规则、脱敏、流式与故障注入。
- **部署与运维**：Compose profile、runbook、PostgreSQL 分区/保留期演练、证书轮换。
- **候选能力**（L2 NER、Gemini/Azure、WebSocket、多副本、灰度、例外、控制台增强）不在 P3 承诺范围，见实施计划附录；确认后单独立项。

验收：

- 基准与 soak 达到由基线确定的目标。
- Compose profile 与 runbook 在测试 VM 上走通。

## 24. 技术风险与待验证事项

### 24.1 高风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 流式改写导致 SDK 异常 | 客户端不可用 | P0 阶段就用官方 SDK 做 golden test；改写默认关闭 |
| holdback 导致 TTFT 明显变差 | 体验下降 | 按 `Lmax` 分级；长模式不参与流式改写 |
| 中文 PII/NER 准确率不足 | 漏报/误报 | 首阶段只承诺规则类；NER 标为实验 |
| Prompt Injection 误报阻断正常业务 | 可用性事故 | 默认告警；阻断需显式开启 |
| 会话标识拿不到 | 多轮占位符不一致 | 降级策略 + 明确告知限制 |
| 协议演进（Responses、Gemini Interactions） | 解析失效 | 未知字段透传；解析失败降级为透传 |
| 网关成为单点 | 全公司不可用 | 多副本 + LKG + 旁路开关 |

### 24.2 待验证（POC 清单）

1. Go 反向代理在 1KB/100KB/1MB、500/2000 并发下的 p50/p99 与 RSS。
2. SSE ΔTTFT 与 flush 行为（含 HTTP/2）。
3. 千级/万级规则（规模待定）下 AC + RE2 的 p99（对比 Vectorscan）。
4. 流式脱敏后各 SDK 的行为（内容、usage、UI）。
5. `event: error` 在非官方 SDK 下的表现。
6. 中文 PII/NER 在真实语料上的 P/R。
7. 占位符对模型任务成功率、复述率的影响。
8. 会话标识在各类客户端中的可得性。
9. 解压炸弹/JSON 炸弹的实际上限。
10. 控制面停机 + Bundle 过期的行为矩阵。
11. A/C 两种流式策略在真实上游节奏下的 TTFT、内存与安全窗口对比；C 模式的大响应上限、`response_too_large_for_strict` 行为与保活机制需实测。

### 24.3 已知限制（必须写进产品文档）

- 看不到端到端加密（TLS 透传）的流量。
- 无法检测图片/音频/视频内的敏感信息。
- 无法保证 Prompt Injection 零漏报。
- 无法撤回已发送的流式内容。
- 无法覆盖不经过网关的 AI 使用。
- Go `regexp` 不支持 lookaround/backreference，规则表达力有边界。

---

## 25. 最终结论

### 25.1 十二个问题的直接回答

**1. AI Security Gateway 最合理的整体架构是什么？**

Go 自研的数据面进程（透明反向代理 + 同进程检测/脱敏/审计）+ 复用 Backend 作为控制面（策略、Key、Provider、审计）+ 不可变、签名、拉取式的配置 Bundle。不引入 Envoy/Higress、不拆微服务、不引入 ClickHouse/Kafka/Redis；规模问题用 PostgreSQL 分区、预聚合和有界查询解决。

**2. 是否应该自己实现代理层？**

是。代理层是安全能力的载体，需要与检测、会话密钥、审计共享上下文；外部代理引擎（Envoy/Wasm）的阻塞语义和沙箱限制会把简单问题复杂化。

**3. 推荐 Go、Rust 还是基于 Higress？**

Go。Rust 的尾延迟优势在 LLM 场景不构成瓶颈，工程成本更高（定性判断）；Higress 适合做通用 AI 流量入口，不适合做需要深度内容改写与本地 DLP 的安全网关。

**4. 安全检测应该如何嵌入转发链路？**

默认透传；按路径/Content-Type 识别协议后做**只读旁路检测**；只有策略命中且协议结构确认时才改写。检测分 L0–L3，同步只做 L0–L1（必要时 L2），L3 永远异步。

**5. 如何实现低延迟的数据脱敏？**

请求侧有界缓冲 + 结构定位 + 只改文本叶子；响应侧有状态匹配 + `H = Lmax-1` 的 holdback + 逐事件重编码。按模式长度给规则分级，长模式不参与流式改写。

**6. 如何在 Streaming 模式下实现检测？**

SSE 按空行分帧；文本拼接到有状态自动机；尾部滞后 `Lmax-1`；命中后重新序列化事件。可流式、只能缓冲、固有窗口三类能力必须显式区分（见 8.8）。默认采用策略 A（holdback），敏感路由启用策略 C（全缓冲，见 8.8.1）。

**7. 哪些能力可以同步执行，哪些必须异步？**

同步：协议解析、L1 规则、校验器、短模式脱敏、策略匹配、配额计数。
异步：审计写入、L3 语义复核、用量聚合、告警。
禁止同步：任何大模型调用。

**8. 如何兼容主流模型供应商？**

透明代理优先：按 Host/Path/Content-Type 路由，不转换协议；只读提取文本用于检测；未知字段与未知路径原样透传。协议转换只作为显式配置的路由级能力。

**9. 如何达到生产环境的高并发和高可用要求？**

无状态多副本 + 连接池 + 分层超时 + 熔断 + 并发闸门 + 有界缓冲 + 优雅关闭；控制面故障时使用 LKG；策略过期按 fail-open/closed 配置。

**10. 第一阶段应该开发哪些功能？**

P0–P2 是承诺交付：P0 代理骨架（透传、SSE、配置、Bundle、审计、指标），P1 请求侧规则检测与脱敏（OpenAI/Anthropic）+ 虚拟 Key + 应用接入页，P2 响应侧流式防护、配额、trace 与四个页面。P3 只做压测与部署。L2 NER、Gemini/Azure、WebSocket、多副本、灰度、例外与控制台增强属于候选能力，未确认前不排期。总计约 15–20 周（不含 POC 与评审）。

**11. 哪些开源组件值得直接复用？**

Go 标准库（HTTP/加密/JSON）、`go.yaml.in/yaml/v3`、`golang.org/x/text`（NFKC）、`golang.org/x/net`（netip/HTTP2）、Aho-Corasick 实现、仓库内的 `backend/internal/dlp` 与 `assessment/secrets`。规则集可参考 gitleaks（MIT）与 Presidio（MIT），但首阶段不引入 Python 运行时。

**12. 哪些部分必须自己开发？**

代理与流式链路、协议文本提取、流式检测与改写、策略引擎与 Bundle、会话 token 映射、审计与配额、控制面 API 与 UI。

### 25.2 一句话结论

> 这不是一个"模型 API 中转站"，而是一个**以透明代理为载体、以规则检测为主体、以流式安全为核心约束**的企业级 AI Security Gateway。它的技术难点不在转发，而在"如何在不让用户感知的前提下，把安全检测嵌入流式链路，并诚实标注做不到的部分"。

### 25.3 立即行动建议

1. 先做 P0 的性能 POC（Go ReverseProxy + SSE + Mock 上游），确认 ΔTTFT 与 p99。
2. 同时做 SDK 兼容性 golden test 框架（OpenAI/Anthropic）。
3. 用真实（脱敏）流量评估规则误报，再决定默认动作。
4. 不要在 POC 通过前写大规模检测代码。

---
## 附录 A：20 个关键工程问题

### A.1 是否应该直接透传原始 HTTP 请求？

- **分析**：透传兼容性最好，但无法检测内容。
- **推荐**：默认透传；仅在需要检测时读取 body（`io.TeeReader` 或有限缓冲），不改写就转发原始字节。
- **实现**：`ReverseProxy` 负责透传；检测器通过 `TeeReader` 旁路读取；改写时替换 `r.Body` 并重算 `Content-Length`。
- **限制**：旁路读取需要缓冲前缀，超限部分只能采样。
- **验证**：未知字段/未知路径测试，确认上游收到字节一致。

### A.2 是否需要解析每一种模型协议？

- **分析**：全部解析成本高且容易随厂商演进失效。
- **推荐**：只为"需要检测的协议"实现**只读文本提取**；其余透传。
- **实现**：`protocol` 包按 Host/Path/Content-Type 分派；提取失败返回空文本 + `coverage_gap`，不阻断。
- **限制**：新协议需要新增提取器；未知结构无法检测。
- **验证**：每种协议用官方文档样例做 fixture。

### A.3 如何避免协议转换造成兼容性问题？

- **分析**：转换必然丢失厂商私有字段（`reasoning_content`、`thinking`、`safetySettings`、`cache_control`）。
- **推荐**：不做默认转换；转换只作为路由级显式配置。
- **实现**：透传路径禁用 struct 反序列化；改写时只替换目标文本叶子。
- **限制**：跨协议统一体验无法实现。
- **验证**：SDK golden test；对比转换前后字段。

### A.4 如何在请求发出前实现敏感数据脱敏？

- **分析**：需要完整 JSON 才能安全重编码。
- **推荐**：有界缓冲（默认 2MB）→ 解析 → 定位文本叶子 → 替换 → 重编码。
- **实现**：`json.Decoder` 遍历 + `UseNumber()`；整体重编码用 `SetEscapeHTML(false)`。
- **限制**：超过上限只能流式旁路（不可改写）；重编码可能让 prompt cache 失效。
- **验证**：改写后 JSON 合法、长度正确、上游接受。

### A.5 如何处理大型 JSON 请求？

- **分析**：全量读入会推高内存与 TTFT。
- **推荐**：≤2MB 全量；>2MB 流式旁路 + 采样检测；二进制/多模态跳过。
- **实现**：`io.LimitReader` 判大小；`MaxBytesReader` 兜底；标记 `truncated`。
- **限制**：大请求的漏检必须在审计中体现。
- **验证**：1MB/10MB/32MB 请求的内存曲线。

### A.6 如何对 Streaming 请求进行安全检测？

- **分析**：请求侧通常不是 SSE；响应侧才是。
- **推荐**：请求体完整缓冲后检测；响应体按事件流式检测。
- **实现**：见第 8 章。
- **限制**：chunked 上传的请求需要 holdback 重分块。
- **验证**：Mock 上游逐 token 发送。

### A.7 如何在不缓存完整响应的情况下实现增量检测？

- **分析**：需要跨块状态。
- **推荐**：有状态自动机（AC / Hyperscan streaming），只保留 `Lmax-1` 尾部。
- **实现**：`StreamDetector.Feed`，见 8.3。
- **限制**：无界正则无法保证有限滞后。
- **验证**：单元测试覆盖跨块匹配。

### A.8 如何识别跨 Chunk 的敏感数据？

- **分析**：实体可能被拆成多段。
- **推荐**：滞后 `H = Lmax-1` 后再输出；或窗口重叠 `Lmax-1`。
- **实现**：AC 状态机 + holdback。
- **限制**：长模式滞后大，影响 TTFT。
- **验证**：把手机号拆成 3 段注入测试。

### A.9 如何实现请求与响应的双向检测？

- **分析**：两侧的协议结构、可改写性、动作语义不同。
- **推荐**：共享检测器，独立规则与动作。
- **实现**：`direction` 字段 + 两套 `CompiledRule`。
- **限制**：响应侧阻断不可撤回。
- **验证**：两侧命中矩阵测试。

### A.10 如何处理 Tool Calls？

- **分析**：参数是增量 JSON 字符串，单片不合法。
- **推荐**：按 index 缓冲完整 arguments，结束后统一检测/脱敏，再完整下发。
- **实现**：`toolCallBuffer[index]`；`content_block_stop`/`finish_reason=tool_calls` 触发。
- **限制**：参数输出期间无法流式检测。
- **验证**：OpenAI/Anthropic 工具调用流式样例。

### A.11 如何处理多轮对话中的脱敏状态？

- **分析**：同一实体必须映射到同一占位符。
- **推荐**：会话级确定性 token（HMAC）；映射表存 PostgreSQL。
- **实现**：`session_id` 优先显式 header，其次网关注入，最后降级。
- **限制**：无会话标识时只能做无状态替换。
- **验证**：三轮对话同一手机号。

### A.12 如何避免检测引擎拖慢模型请求？

- **分析**：同步检测直接加在关键路径。
- **推荐**：预过滤 + 分级 + 超时 + 采样；L3 异步。
- **实现**：AC 预过滤；每规则 `Lmax` 分类；`context.WithTimeout`。
- **限制**：万级规则仍有成本，需要实测。
- **验证**：不同规则数的 p99 曲线。

### A.13 如何实现检测引擎超时和故障隔离？

- **分析**：检测器可能 panic/卡死。
- **推荐**：每请求 recover + 独立 ctx 超时 + 熔断。
- **实现**：`defer recover()`；`context.WithTimeout`；连续失败熔断。
- **限制**：超时后无法得知检测结果。
- **验证**：注入 sleep/panic 的测试检测器。

### A.14 如何处理客户端断开连接？

- **分析**：不处理会泄漏上游连接。
- **推荐**：`r.Context().Done()` 传播取消；停止检测与写入。
- **实现**：`ReverseProxy` 自动传递 ctx；审计记录 `client_disconnect`。
- **限制**：部分 SDK 重试会造成重复请求。
- **验证**：压测器主动断开，检查上游取消。

### A.15 如何实现连接复用？

- **分析**：默认 `MaxIdleConnsPerHost=2` 不够。
- **推荐**：按 Provider 调大 idle/总连接数；保持 keep-alive。
- **实现**：`http.Transport` 参数，见 6.3。
- **限制**：上游可能主动关闭连接。
- **验证**：`httptrace` 复用率指标。

### A.16 如何避免网关记录原始敏感数据？

- **分析**：日志、审计、错误响应都可能泄漏。
- **推荐**：默认不记录正文；证据只存掩码值。
- **实现**：审计结构只含元数据；`Evidence` 经 `mask`；错误响应不回显 body。
- **限制**：排障时需要正文，需单独开关。
- **验证**：grep 审计/日志找明文测试。

### A.17 如何实现高性能异步审计？

- **分析**：同步写库会拖慢请求。
- **推荐**：有界队列 + 批量写；满则丢弃并计数。
- **实现**：`AuditSink.Emit` 非阻塞；500 条或 1–5s 批量。
- **限制**：队列满会丢审计。
- **验证**：高 QPS 下队列深度与丢弃数。

### A.18 如何实现策略动态更新？

- **分析**：重启不可接受。
- **推荐**：拉取不可变 Bundle + 原子替换 + LKG。
- **实现**：`policy` 模块轮询、校验、编译、`atomic.Pointer` 切换。
- **限制**：生效有轮询间隔。
- **验证**：发布后各节点版本收敛时间。

### A.19 如何防止网关成为新的单点故障？

- **分析**：网关在关键路径上。
- **推荐**：多副本 + LB + LKG + 旁路开关。
- **实现**：无状态部署；`/readyz` 不依赖控制面；提供直连回退方案。
- **限制**：LB 本身也是单点，需要客户侧保障。
- **验证**：杀副本/杀控制面演练。

### A.20 如何保证网关升级不影响现有 AI 应用？

- **分析**：升级可能改变行为。
- **推荐**：灰度 + 版本化 Bundle + SDK 回归 + 优雅关闭。
- **实现**：先摘流再升级；Bundle 带 `min_gateway_version`；兼容性测试进 CI。
- **限制**：Compose 单机仍有维护窗口。
- **验证**：升级演练 + 回滚演练。

---

## 附录 B：参考来源

> 链接核查日期：2026-11-03。部分厂商站点对自动化访问返回 403，但 URL 本身为官方地址。

### B.1 规范与协议

| 主题 | 来源 |
| --- | --- |
| Server-Sent Events | <https://html.spec.whatwg.org/multipage/server-sent-events.html> |
| HTTP/1.1 Chunked | <https://www.rfc-editor.org/rfc/rfc9112> |
| W3C Trace Context | <https://www.w3.org/TR/trace-context/> |
| RE2 语法（Go regexp 支持范围） | <https://pkg.go.dev/regexp> |

### B.2 Go 标准库

| 主题 | 来源 |
| --- | --- |
| `net/http/httputil.ReverseProxy` | <https://pkg.go.dev/net/http/httputil> |
| `net/http`（ResponseController、Transport） | <https://pkg.go.dev/net/http> |
| `runtime/metrics` | <https://pkg.go.dev/runtime/metrics> |

### B.3 开源网关与代理

| 项目 | 仓库 |
| --- | --- |
| Higress | <https://github.com/higress-group/higress> |
| LiteLLM | <https://github.com/BerriAI/litellm> |
| Bifrost | <https://github.com/maximhq/bifrost> |
| Envoy AI Gateway（现 Agent Router） | <https://github.com/envoyproxy/ai-gateway> |
| Agent Gateway | <https://github.com/agentgateway/agentgateway> |
| Apache APISIX | <https://github.com/apache/apisix> |
| Kong | <https://github.com/Kong/kong> |
| Portkey Gateway | <https://portkey.ai/docs> |
| MLX Toolkit（非网关） | <https://github.com/unixsec/mlx-toolkit> |

### B.4 Envoy 与 Wasm

| 主题 | 来源 |
| --- | --- |
| Envoy Wasm 架构（worker 线程内联执行） | <https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/advanced/wasm> |
| Envoy ext_proc 过滤器 | <https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/ext_proc_filter> |

### B.5 安全检测与 DLP

| 组件 | 来源 |
| --- | --- |
| Microsoft Presidio（MIT） | <https://github.com/microsoft/presidio> |
| gitleaks 规则集（MIT） | <https://github.com/gitleaks/gitleaks> |
| Vectorscan（Hyperscan BSD fork） | <https://github.com/VectorCamp/vectorscan> |
| Hyperscan streaming 运行时 | <https://intel.github.io/hyperscan/dev-reference/runtime.html> |

### B.6 厂商 API 文档

| 厂商 | 来源 |
| --- | --- |
| OpenAI Responses | <https://platform.openai.com/docs/api-reference/responses> |
| Anthropic Messages | <https://docs.anthropic.com/en/api/messages> |
| Google Gemini | <https://ai.google.dev/gemini-api/docs/text-generation> |
| Azure OpenAI | <https://learn.microsoft.com/en-us/azure/ai-foundry/openai/reference> |
| 阿里云百炼（OpenAI 兼容） | <https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope> |
| DeepSeek | <https://api-docs.deepseek.com/> |
| Moonshot / Kimi | <https://platform.moonshot.cn/docs/api/chat> |
| 智谱 GLM | <https://docs.bigmodel.cn/cn/guide/develop/http/introduction> |

### B.7 产品参考

| 产品 | 来源 |
| --- | --- |
| Cloudflare AI Gateway | <https://developers.cloudflare.com/ai-gateway/> |
| Kong AI Gateway | <https://developer.konghq.com/ai-gateway/> |
| LiteLLM Proxy | <https://docs.litellm.ai/docs/proxy/quick_start> |

### B.8 仓库内相关文档

| 文档 | 说明 |
| --- | --- |
| `docs/architecture/deployment.md` | Gateway 部署定位与镜像基线 |
| `docs/architecture/backend-stack.md` | Backend 技术栈与模块边界 |
| `backend/CLAUDE.md` | Backend 配置与依赖方向（实现状态见 `backend/README.md`） |
| `docs/design/security/2026-11-03-model-endpoint-egress-control.md` | 网关收口与四层执行面 |

---

> 本文为 2026-11-03 设计提案，部分设计已落地；当前实现状态见 [`docs/operations/gateway-runbook.md`](../operations/gateway-runbook.md)。所有性能数字除标注来源外均为设计目标，必须通过 POC 校准。

