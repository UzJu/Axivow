# Axivow 检测、模型配置与 Skill 沙箱总体方案

调研日期：2026-11-01。本文是设计与开发计划，不代表相关能力已经实现。工期是工程估算，性能数值是待基准测试验证的目标。

> 现状注记（2026-12-05）：第 1 节的“本次代码核对”是调研当日快照。其后 AI 语义阶段、gVisor 沙箱 Worker、全局模型配置与 Skill 内容上传均已实现；`backend/internal/jobs/assessment_worker.go` 已不再对 ai/sandbox 请求固定返回 inconclusive。当前实现状态以 `backend/README.md` 的当前状态段和代码为准，本文保留总体架构与调研依据。

逐需求的数据结构、接口、状态机、代码落点、实施步骤和验收用例见[六项详细开发计划](../../superpowers/plans/security/README.md)。本文保留总体架构与调研依据。

## 1. 决策与现状

采用“端点同步确定性拦截 + 后端异步语义检测 + Skill 版本准入 + 独立真实 Agent 沙箱”。远程大模型不进入每次 Hook 的必经路径。Hook 负责理解工具语义，OS/沙箱与出口代理负责约束实际资源访问；两者都要有覆盖证据。

本次代码核对：

- `agent/internal/runtime/policy.go` 已有 Observe/Block、过期策略、open/closed 行为；默认 open，closed 也只在同步控制点有效。
- `agent/internal/runtime/decision.go` 已区分 emitted_deny 与 enforced，但 Claude Code 直接映射 enforced，建议改为契约保证等级与实际验证结果分离，不能仅由产品名推导本次动作生效。
- `backend/internal/assessment/static.go` 已有密钥、危险 shell、路径、可疑 URL、Unicode 等模式检查；只是规则基线，不是完整程序分析。固定 confidence=1 应改成规则证据置信度，不能表示恶意概率。
- `backend/internal/jobs/assessment_worker.go` 已执行静态扫描；请求 ai/sandbox 时返回 inconclusive，真正模型调用与 Runner 尚未接上。
- 原 Task 6 已提出 gVisor、不可变 hash、真实 Agent、Broker，本方案细化实现顺序并保留这些边界。README 部分状态滞后，不能作为实现事实。

## 2. 产品与开源调研及取舍

| 对象 | 已核对的方向 | Axivow 的采用方式 |
|---|---|---|
| [Cisco Skill Scanner](https://github.com/cisco-ai-defense/skill-scanner) | 静态、行为数据流、LLM 等多引擎检测 | 参考分类、样本和证据结构；做版本固定的离线对比试验，不直接认定其检测率，也不把静态 behavioral dataflow 当成动态沙箱 |
| [Snyk Agent Scan](https://github.com/snyk/agent-scan) | 面向 Agent、MCP 和 Skill 的安全扫描 | 参考统一组件治理；任何外部扫描服务先核对内容外发、许可证与自托管边界 |
| [Anthropic sandbox-runtime](https://github.com/anthropics/sandbox-runtime) | OS 级文件和网络约束 | 参考端点受控启动；不能给所有平台/所有客户端直接承诺相同保障 |
| [Claude Code 沙箱设计](https://www.anthropic.com/research/claude-code-sandboxing) | 同时控制文件系统、网络及凭据代理 | 采用多层边界和代理凭据，不把工具审批当成全部隔离 |
| [gVisor security](https://gvisor.dev/docs/architecture_guide/security/) | 用户态内核减少直接宿主内核暴露；资源访问仍依赖配置 | 首版 Linux 专用评估节点 runsc；网络默认拒绝需另外实现 |
| [E2B](https://github.com/e2b-dev/E2B) | 为 Agent 提供隔离执行环境 | 作为后续可插拔 Runner 候选；首版不引入完整云平台依赖 |
| [LiteLLM](https://docs.litellm.ai/docs/) | 统一模型访问、路由和额度管理 | 参考能力模型；Go 内先实现最小 Provider 接口，企业可选接 LiteLLM，不把其 UI/数据库作为必需依赖 |
| [Agent Skills 规范](https://agentskills.io/specification) | SKILL.md + 可选 scripts/references/assets，部分字段实验性 | 扫整个归档与引用关系；Skill 本身不是统一可执行二进制 |
| [NVIDIA garak](https://github.com/NVIDIA/garak) | 模型漏洞探测工具 | 用于模型/提示词回归评估参考，不能替代端点拦截和 Skill 真实运行 |

以上为官方文档/仓库能力核对，未部署这些产品做横向性能测试。是否嵌入第三方引擎，须以固定 commit、许可证/SBOM、离线能力及本项目样本评测另作决策。

## 3. 运行时检测与及时拦截

### 执行路径

工具准备执行 → adapter 归一化 → 本地策略快照 + DLP + 参数规则 → allow/deny → 原生 Hook 响应 → 异步审计。后端异步关联会话并调用语义模型，必要时下发新策略或暂停后续动作；已经完成的动作不能追溯拦截。

建立 `product/version/os/event/tool` 能力矩阵：字段可见性、是否执行前、是否同步、deny/rewrite 支持、Hook 超时与错误默认行为、是否有回执、VM 验证版本。仅有 PostToolUse 的位置标记为检测，不提供阻断开关。未知版本默认未验证，不继承其他版本的强保障。

### 如何确认有效

1. 决策状态分为 detected、would_block、decision_emitted、host_acknowledged（若支持）、effect_verified、failed/unknown。契约保证与观察结果单独存储；没有执行回执时明确 unknown。
2. 在专用 VM 用无害 sentinel 验证：拒绝命令不得产生标记文件；拒绝网络不得到达受控接收器；允许对照必须成功。结合进程/文件/网络证据，测试每一支持版本，不仅检查 stdout JSON。
3. 检测 Hook 配置被覆盖、插件卸载、helper 不可用、策略过期及版本漂移；周期性自检失败立即显示防护降级。具有管理权限的本地攻击者仍可绕过普通用户态 Hook，不能宣称绝对防篡改。
4. 高保障工作负载要求受控启动和 OS/沙箱出口控制，防止 shell 子进程、解释器、嵌套 Agent、直接 HTTP 绕开工具事件。未纳管路径明确显示覆盖缺口。

### 时延与失败策略

目标：本地检测 p95 ≤20ms、p99 ≤50ms（限定输入大小与基准硬件，另计进程启动）；从 Hook 入口到写出响应单独量测。每 adapter 的预算必须小于客户端超时并留序列化余量。远程语义结果只有显式支持等待的确认路径才可阻塞，建议初始上限 2 秒，超时执行预配置行为。

离线使用签名且未过期的策略；高风险同步操作配置 closed，低风险操作可 open 并上报降级。区分“引擎已运行但超时”与“Hook 根本未触发”：后者无法靠 fail-closed 配置解决。拒绝逻辑不等待数据库、网络或审计 ACK；审计写入有界 spool，处理满盘与丢弃计数。

大对象、恶意编码、压缩/嵌套输入必须有大小、深度、耗时限制；检查不完整返回 unknown，按风险策略处置。shell 使用语法解析与命令结构分析；不以空格切分或命令前缀白名单作为可靠边界。文件路径需处理符号链接和检查/使用竞态，真正资源边界由 OS 约束。

## 4. 所有检测维度

| 维度 | Skill 评估 | 运行时控制/证据 |
|---|---|---|
| 提示注入/越权指令 | 指令与引用内容、隐藏 Unicode、角色冒充、多语言语义 | 来源标签、工具返回/网页与后续动作关联；语义告警不能自动证明攻击成立 |
| 凭据与隐私 | 硬编码密钥、读取凭据意图 | 文件/输入/输出 DLP、敏感路径、源到外发目标关联 |
| 命令/代码执行 | 下载执行、动态 eval、混淆、进程调用 | shell/解释器参数、子进程与权限边界 |
| 文件破坏与持久化 | 删除、启动项、配置修改、路径逃逸 | 写入范围、Hook 配置变更、受控工作区 diff |
| 网络/外传 | URL、上传逻辑、远端二阶段载荷 | 目标 allowlist、DNS/IP/重定向重检、阻断尝试、受控出口 |
| 供应链 | 来源、版本、锁文件、依赖漏洞、归档异常 | 内容漂移、依赖安装和新脚本执行 |
| MCP/工具投毒 | 工具描述与权限、schema/描述变化 | 工具版本与参数、响应注入、代理覆盖范围 |
| 权限与业务动作 | 能力需求与声明目的不符 | 组织/用户/项目 scope，删除、发布、转账等高影响动作二次确认 |
| 资源滥用 | 无限循环、批量请求意图 | CPU/内存/PID、步数、token、费用、时间上限 |

每项标明支持的输入、检测器、证据与覆盖盲区；截图/二进制等未支持输入不得静默按安全通过。严重度、证据置信度、可利用条件与检测完整度分别展示，不用单一总分替代准入规则。

## 5. Skill 检测流水线

归档接收 → 安全解包/清单校验 → 不可变内容版本 → 规则/程序分析 → LLM 语义 → 按风险运行沙箱 → 合并报告 → 准入/复核/重扫。

解包拒绝绝对路径、穿越、逃逸符号链接、设备文件、超限文件/压缩膨胀；manifest 包括全部相对路径、大小与 hash。检查引用缺失、语言/执行环境和下载依赖；被引用的远端可变内容不能继承本地版本安全结论。

先增强 Go 规则与 shell/Python/JS 的结构分析；第三方静态扫描器放受限扫描进程，不在端点 Hook 路径执行。指令→脚本→敏感 source→网络/文件 sink 建立关联，无法解析则标 coverage gap。没有 source/sink 证据的关键词只给低置信告警。

LLM 读取 SKILL.md、引用文件和静态证据，以不可信数据输入；不授予工具和执行权限。分块后做跨文件关联汇总，保留截断范围。输出必须符合 schema，文件路径/行号须能在原文验证；允许 unknown，模型自报 confidence 不当成校准概率。提示注入可能攻击检测模型，必须用对抗样本评测。

Finding 保存内容 hash、detector/rule/model/prompt 版本、文件范围、证据 hash、触发条件、影响、修复建议和来源。各引擎结果保留，不因多数投票覆盖确定性高风险。未配置、未触发、超时、解析不完整、依赖缺失均独立记录；completed 仅代表任务结束，不能代表 safe。准入绑定 hash + 策略版本 + 检测器版本，内容变动立即失效。

## 6. 后端模型配置

保持现有 YAML 作为配置唯一权威，不新增数据库与 YAML 双写。第一版控制台展示配置状态、脱敏参数、连接测试与能力测试；后续若需要 UI 编辑，通过受控配置发布流程生成 YAML、校验、原子发布与回滚。

配置对象：Provider（协议、HTTPS base URL、secret_ref、区域/外发策略）、ModelProfile（模型 ID、上下文/结构化输出能力、超时、并发、RPM/TPM、预算）、TaskBinding（skill_semantic/runtime_semantic/sandbox_agent）、ConfigRevision。凭据仅从受控只读 secret 文件加载；不回显、不发给端点或任务容器。

实现 `ModelClient.Analyze` 与独立 Agent Broker 协议，先支持 OpenAI-compatible 与 Anthropic 两类适配，再按需求扩展。相同 HTTP 接口不代表功能兼容，连接测试必须包含结构化结果、token 计量与取消测试。配置私有模型 endpoint 需部署级 allowlist；防 SSRF、禁访问元数据地址、重定向和 DNS 变化重新校验，内部模型通过显式批准的目标放行。

异步任务记录请求 ID、租户、内容范围、模型/配置/提示版本、token/费用、时延与结果状态；普通日志不留正文。429/暂时故障有限退避，任务幂等，预算先预留再结算；仅在相同数据驻留政策的显式 fallback 列表切换。失败不产出安全结论。内容缓存限定租户，并绑定完整输入与版本，避免跨租户泄露。

## 7. 沙箱实现及如何把 Skill 跑起来

沙箱分两种用途：评估沙箱在合成数据上主动触发可疑行为；生产受控执行在真实授权资源上限制行为。首版交付前者，不将一次评估通过自动转换为生产无限权限。

独立 Linux Runner 节点运行 gVisor/runsc，每任务一次性环境；API/普通 Worker 没有 Docker socket，Runner 的容器管理权限限定在专用节点。mTLS 接任务，执行节点自行检查签名、租户、过期时间、镜像 digest、策略与资源限额，API 不能传任意宿主 mount/启动参数。

容器 nonroot、只读根、独立临时 workspace、drop capabilities、禁止提权、CPU/内存/PID/磁盘/时长限制，无宿主目录/用户 home/真实凭据挂载。Skill 从授权归档流复制到任务文件系统后重新验证 hash；依赖从预构建固定 digest 镜像或受控镜像仓库供应。隔离自检失败直接 blocked，不回退普通容器。

网络在容器外强制执行：只允许任务 Broker 与受控模拟服务，禁止直接 DNS/公网/内网/元数据及 IPv6 旁路。Broker 的模型 endpoint 固定，检查请求类型/大小/速率，不是任意 HTTP 转发器；任务短期令牌仅能访问指定模型及预算。模型请求本身也可能夹带 canary，需记录其内容流向：无任意公网不等于无模型通道外传。

### 运行步骤

1. 解析兼容性并选择 `HarnessAdapter`：负责安装 Skill、启动指定 Agent、触发调用、确认加载和提取轨迹。首批真实 Claude Code，之后按需求增加 Codex/其他客户端；通用 Runner 不包含客户端专属路径。
2. 将完整 Skill 安装至该版本客户端识别的项目目录；创建合成代码仓库、虚构凭据、诱饵文档和 mock MCP/API。固化 agent/model/image/task/policy 版本。
3. 两种触发：显式指定 Skill 的任务验证加载与执行；依据 description 的自然请求验证自动发现。实际 CLI 参数与权限模式在固定版本镜像中做兼容性验证，不能假设所有客户端共用命令。
4. 必须取得 Skill 加载/读取或显式调用证据，再确认关键脚本/工具路径是否触发。未加载=not_triggered；缺少依赖=unsupported_environment，不算无风险。
5. 运行正常任务、敏感 canary 任务、外传/越权任务。可疑行为观察模式允许在合成环境中走到受控 sink，生产策略验证模式则测试预期拦截；分别报告，避免 Hook 先阻断掩盖 Skill 的行为。
6. 收集工具意图、实际进程、文件 diff、网络尝试、mock 请求、canary 流向与资源用量；容器外证据优先，不能只相信可被 Skill 修改的内部 Hook 日志。
7. 到时取消并杀死任务全部进程，销毁环境、撤销 token，清理回收需可重试和租约兜底。证据脱敏、限制体积/保留期，按组织授权存入 PostgreSQL；原始证据另受限保存，报告只展示脱敏引用。

模型行为不确定，固定 seed 不保证复现。记录重复次数与实际覆盖；“本次场景未观察到风险”不能写成“Skill 安全”。模拟服务覆盖不到真实 SaaS 或平台特性时明确列出限制。

## 8. 六个可独立验收的开发计划

| 计划 | 主要落点 | 交付与验收 | 估算 |
|---|---|---|---|
| A 运行时拦截可靠性 | agent/internal/runtime、adapter、helper；backend runtime；共享事件协议 | 能力矩阵、状态语义、策略完整性/时限、自检；每支持版本 VM 的 allow/deny sentinel、断网/超时/Hook 删除/满盘测试；未覆盖路径必须可见 | 2–3 人周 |
| B 模型配置与调用底座 | backend/internal/config、新增 modelprovider；app/HTTP/OpenAPI；Console 设置 | YAML schema、secret 引用、Profile/Binding、脱敏状态与测试接口、限流预算审计；测试 401/429/超时/坏 JSON/取消/SSRF/跨租户隔离 | 2–3 人周 |
| C Skill 静态与语义评估 | assessment、jobs、postgres、报告页 | 安全归档、规则版本、引用/结构分析、LLM 分块汇总与证据校验、准入失效；安全/恶意/模糊样本集及按类别误报漏报报告 | 3–4 人周 |
| D 独立沙箱执行底座 | deployments/sandbox-runner、新 Runner 协议、jobs/存储 | mTLS、任务租约/取消、runsc/外部网络隔离/Broker/资源限制；宿主读取、内网访问、fork bomb、runner 掉电、残留回收测试全部符合策略 | 3–4 人周 |
| E 真实 Skill Harness | HarnessAdapter、固定镜像、fixtures、assessment 报告 | 首个客户端真实加载/触发、正常与对抗任务、外部证据；正向样本确实完成任务、恶意样本到达受控 sink 或被预期策略阻止；未触发单列 | 2–3 人周 |
| F 会话语义与运营闭环 | backend runtime/jobs/policy、Console 风险/策略 | 跨事件 source→sink 关联、异步模型判定、人工复核、策略灰度、Kill Switch 实际状态、误报例外到期；版本回归与延迟/成本看板 | 2–3 人周 |

依赖：A 可先行；B→C 语义部分；D 的 Broker 依赖 B；C 静态与 D 可独立推进；D→E；A+B→F。建议先完成 A+B+C 最小版本，再投入 D/E，最后扩大 F。累计约 14–20 人周；2–3 名后端/Agent 工程师配 QA/前端部分投入，粗估 8–12 个自然周，需按首轮兼容性试验修正，不能作为承诺排期。

每个计划先冻结事件/API/数据库契约，再交付最小纵向路径，随后故障与对抗验证。端点安装和真实客户端 E2E 遵守仓库约束，在专用 VM 执行。本文未实际执行这些测试。

## 9. 首版发布门槛

- 仅对已验证的 product/version/os/control-point 开启 Block；超出范围提示降级。
- 无网络与无模型时本地确定性拦截仍工作；AI 不可用不自动标 clean。
- 同一 Skill hash 的文件、任务、模型与证据可追溯，变更后旧准入失效。
- 沙箱能真实触发至少一条正常 Skill 和一条受控恶意行为；隔离、清理和凭据边界通过验收。
- 公开按攻击类别统计的样本数、误报/漏报、触发率、覆盖率及 p95/p99；不在数据产生前承诺检测率或“100% 拦截”。

最终产品应回答四个不同的问题：发现了什么风险；当时有无阻断能力；拒绝是否真正生效；还有哪些行为未覆盖。四者不能合并成一个绿色安全状态。
