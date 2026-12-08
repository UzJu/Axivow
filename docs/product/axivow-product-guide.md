# Axivow 产品功能展示

> 版本：2026-12-06 ｜ 适用：Axivow 自托管控制台、端点 Agent 与 AI 安全网关

## 1. 产品定位

Axivow 是面向 AI Agent 生态的统一安全平台，保护 Agent、Skill、MCP 集成与 Prompt。平台把**资产发现、运行时防护、安全检测、访问控制、AI 网关与审计治理**放在同一套 Control Plane 中，覆盖从开发、评估到部署运行的完整生命周期。

首批交付适配 Claude Code，同时支持 Codex、Cursor、Cline、Kilo Code、OpenClaw、Qoder、WorkBuddy、Hermes 与 DeepSeek Harness。资产、会话、事件、策略与审计保持 Agent 无关，产品专属的 Hook/插件接入封装在各自 adapter 中。

本文截图全部来自本地开发环境的真实控制台（1600×1000，JPEG），使用开发库中的测试数据；逐项实现状态以各模块 README 与代码为准。需要按任务操作时，见[管理员操作手册](axivow-admin-guide.md)。

## 2. 能力总览

| 能力 | 控制台入口 | 作用 |
| --- | --- | --- |
| 安全概览 | `/overview` | 汇总资产、风险、会话、评估与待处理事项 |
| AI BOM | `/inventory` | 终端、AI Agent、Skill、MCP、AI 模型资产发现与治理 |
| 运行时安全 | `/runtime` | 会话回放、告警、敏感数据事件、可观测性与响应动作 |
| 安全检测 | `/detection` | Skill 与 MCP 检测、沙箱运行时 |
| 安全防护 | `/protection` | 敏感信息识别、运行时 AI 研判、模型访问控制 |
| AI Gateway | `/gateway` | 模型流量接入、路由、请求记录、可观测与用量 |
| 系统管理 | `/system` | 用户与角色、OpenAPI 密钥、系统配置、审计日志 |

## 3. 登录与首次使用

控制台使用本地账号认证。空库首次启动会创建初始管理员账号，首次登录要求修改密码；之后由平台管理员创建用户并分配角色。

![登录页](screenshots/2026-12/01-login.jpg)

登录后进入安全概览。端点 Agent 采用原生安装包（macOS LaunchDaemon、Windows 服务、Linux systemd），不运行在控制面容器内。

## 4. 安全概览

首页按“AI Agent 资产、风险与运行态势”组织，顶部六张统计卡分别对应终端、AI 资产、高风险发现、运行中会话、评估任务与待处理响应，并给出在线率、审批状态和处理进度。

中部展示风险分布、资产构成与终端健康；底部汇总模型地址、待处理事项、最近检测发现与最近响应操作。所有卡片都可下钻到对应页面。

![安全概览](screenshots/2026-12/02-overview.jpg)

## 5. AI BOM（资产发现与治理）

AI BOM 从六个视角管理资产：终端、Agent 发布、AI Agent、Skill、MCP 与 AI 模型。终端视角回答“哪台电脑装了什么”，AI Agent 以产品为中心聚合实例与组件，Skill/MCP 支持反查使用方，AI 模型从地址视角汇总访问情况。

### 5.1 终端资产

终端页展示终端数、AI 产品数、组件数与模型端点，并列出每台终端的系统、用户名、部门、采集覆盖、AI Agent、资产总览与风险。支持搜索、筛选、未归属终端指派、刷新资产与“注册并安装 Agent”。

![终端资产](screenshots/2026-12/03-endpoints.jpg)

点击终端名打开详情抽屉，可查看归属信息、AI 产品、组件、观测范围与逐项证据。

![终端详情抽屉](screenshots/2026-12/03b-endpoint-detail.jpg)

### 5.2 AI Agent 资产

按 Agent 产品聚合全组织的终端数量、组件构成、模型地址、覆盖缺口与风险；展开产品可查看每台终端的资产、版本、来源与路径证据。产品列表只包含检测到 Agent 安装证据的产品（安装证据不可读的产品会保留并提示）；仅有接入/配置文件、未检测到安装的产品不计入 AI Agent 产品，其组件仍可在终端资产中查看。

![AI Agent 资产](screenshots/2026-12/04-assets.jpg)

### 5.3 Skill 资产

按 Skill 汇总版本、来源产品、观测终端、风险与检测状态、审批状态和最近观测时间，并支持按名称、AI 产品、风险与检测状态筛选及重新检测。

![Skill 资产](screenshots/2026-12/05-skills.jpg)

点击 Skill 名打开详情抽屉，展示风险、内容与终端观测，以及带文件位置的检测发现。

![Skill 详情抽屉](screenshots/2026-12/05b-skill-detail.jpg)

### 5.4 MCP 资产

按 MCP Server 汇总使用终端、AI 产品、工具数量与配置风险，提供“使用明细”查看每台终端的配置与观测证据。

![MCP 资产](screenshots/2026-12/06-mcp.jpg)

“使用明细”抽屉展示使用规模、审批状态、使用终端、来源、路径与配置版本。

![MCP 使用明细抽屉](screenshots/2026-12/06b-mcp-usage.jpg)

### 5.5 AI 模型

从模型地址视角汇总使用它的终端数量、Agent 分布与访问控制状态；详情列出使用终端、来源、地址类型、访问控制与证据。模型访问控制在“安全防护 → 模型访问控制”中配置。

![AI 模型](screenshots/2026-12/07-models.jpg)

点击模型打开详情抽屉，展示端点配置、使用终端、访问控制状态与逐终端证据。

![AI 模型详情抽屉](screenshots/2026-12/07b-model-detail.jpg)

## 6. 运行时安全

运行时安全采集 Agent 会话、Prompt、工具调用与策略判定，区分“观察”“阻断”“未实际阻断”，并保留覆盖缺口。所有结论都可以回到会话与原始事件核对。

### 6.1 Agent 会话

会话页支持按时间、终端、Agent、用户和关键词筛选，左侧为会话列表，右侧回放当前会话。详情包含会话回放、执行链路、安全研判、采集详情四个视图，并展示来源 Agent、风险分、原始事件数、会话摘要和终端信息。

![Agent 会话](screenshots/2026-12/08-runtime-sessions.jpg)

### 6.2 运行时告警

告警队列按 AI 研判、策略与执行、终端 / Agent、最近命中与处置状态组织，支持按状态、严重度、终端、Agent 与关键词筛选。统计卡区分“当前查询”“待处理”“AI 判定恶意”“执行结果待核查”，避免把未读工具返回误报为已执行。

点击任一告警打开详情抽屉，包含告警概览、AI 研判（判定、风险分、置信度、影子标记）、策略决策、实际结果、事件链与处置记录，并可跳转到对应 Agent 会话。

![运行时告警](screenshots/2026-12/09-runtime-alerts.jpg)

![告警详情](screenshots/2026-12/09b-alert-detail.jpg)

### 6.3 敏感数据事件

敏感数据事件页汇总事件数、涉及终端数与敏感分类数，支持按时间、终端、Agent、事件类型和分类过滤。列表展示命中时间、敏感分类、事件与命中位置、终端 / Agent、风险与证据入口；原文片段按采集与脱敏策略展示。

![敏感数据事件](screenshots/2026-12/10-runtime-data-events.jpg)

“查看证据”抽屉展示事件归属、命中字段与脱敏片段、采集来源、策略动作与执行结果；原文查看受权限、留存策略与审计约束。

![敏感数据事件证据抽屉](screenshots/2026-12/10b-data-event-evidence.jpg)

### 6.4 可观测性

可观测性按终端汇总会话总数、活跃会话、风险会话与覆盖缺口，并显示每个终端的在线状态、AI Agent、最近心跳。未上报的字段明确显示为未知，不据此判定安全。

![可观测性](screenshots/2026-12/11-runtime-observability.jpg)

### 6.5 响应动作

响应动作页管理扫描、升级、Kill Switch 等控制动作的状态、下发与 Agent 执行结果。列表区分已确认、已成功、失败与已过期，详情抽屉包含事件时间线与恢复操作。

![响应动作](screenshots/2026-12/12-runtime-actions.jpg)

“详情”抽屉展示动作类型、目标、发起人、原因、参数哈希与事件时间线。

![响应动作详情抽屉](screenshots/2026-12/12b-action-detail.jpg)

## 7. 安全检测

### 7.1 Skill 检测

Skill 检测对 Skill 归档执行静态规则与 AI 语义分析，覆盖危险命令、凭据泄露、敏感路径与指令覆盖；任务列表展示检测对象、来源终端、检测方式、状态、风险发现与创建时间，并支持按风险与检测状态筛选。

![Skill 检测](screenshots/2026-12/13-detection-skills.jpg)

任务详情包含检测报告、风险发现、结构与处置记录。报告给出风险总数与严重度分布、带文件与行号的主要风险、AI 分析使用的模型与 token，以及来源设备和受影响终端。

![检测任务详情](screenshots/2026-12/13b-detection-task-detail.jpg)

### 7.2 MCP 检测

MCP 检测按 MCP Server 展示使用规模、工具清单、风险核对与观测 / 审批状态。检测基于配置与清单做风险核对，不包含代码静态检测；未命中规则不代表安全。

![MCP 检测](screenshots/2026-12/14-detection-mcp.jpg)

### 7.3 沙箱运行时

沙箱由独立的 Sandbox Manager 与 Sandbox Worker 组成：Manager 负责生命周期、调度与心跳对账，Worker 在专用 Linux 节点创建普通 Docker 容器（runc）或 Kata 微虚拟机；出站流量默认拒绝，经 Egress Gateway 按白名单放行。

当前本地开发环境尚未接入 Sandbox Worker，因此沙箱、Worker 节点与出站策略页面显示空态；页面结构可在接入节点后直接使用。

![沙箱列表（当前环境未接入 Worker）](screenshots/2026-12/15-sandbox-list.jpg)

## 8. 安全防护

### 8.1 敏感信息防护

内置 33 类识别规则，覆盖云厂商凭据、代码托管令牌、数据库连接串、邮箱、密码等，支持新增自定义分类。顶部展示内置分类、自定义数量、参与匹配数量与运行规则数量，并按草稿执行模式（观察·仅记录 / 拦截·执行动作）发布。

“识别分类”列出每类规则的名称、分类 ID、所属分组、来源与参与匹配开关；“运行规则”用于组合分类、配置动作并下发。

![敏感信息防护](screenshots/2026-12/18-protection-sensitive-data.jpg)

### 8.2 运行时 AI 研判

运行时 AI 研判分为五个标签页：研判与执行、语义检测、模型与上下文、会话记忆、语义摘要。右侧“行为预览”随草稿实时解释配置含义，保存后由 Backend 处理后续事件，端点在下一次策略同步后执行。

研判与执行包含：

- **同步兜底研判**：检测无决策或仅放行时，在动作执行前调用模型；可配置超时、最低置信度与失败模式。
- **异步告警研判**：告警生成后由 Worker 异步分析，只提供建议，不改变已发生的运行时动作。
- **影子模式与灰度范围**：影子模式是执行语义开关，与同步 / 异步无关。开启后同步与异步研判都会照常记录结论，但任何结论都不会改变真实动作；灰度只决定哪些事件进入同步模型调用。
- **会话风险阻断阈值**：按整个会话的累计风险分决定是否阻断下一步，0 表示关闭。

![运行时 AI 研判](screenshots/2026-12/19-protection-runtime.jpg)

### 8.3 模型访问控制

模型访问控制展示端点上报的模型地址、分类、上报终端 / Agent、阻断规则、终端下发与执行结果。管理员可添加阻断规则并发布；列表区分“已配置阻断”“已下发”“仅观察”，终端实际执行结果以回报为准。

![模型访问控制](screenshots/2026-12/20-protection-model-access.jpg)

“查看规则”抽屉展示规范地址、关联规则、终端下发与执行分布，并可继续添加阻断规则。

![模型访问规则抽屉](screenshots/2026-12/20b-model-access-rule.jpg)

## 9. AI Gateway

AI Gateway 是独立的模型流量数据面，只覆盖实际经过 Gateway 的请求；端点本地观测不会出现在这里。

### 9.1 应用与接入

管理应用与虚拟 Key，展示应用标识、分组、允许模型、有效期与启停状态；支持“虚拟 Key 接入”和“透传接入”两种模式，并提供接入示例与请求跳转。

![应用与接入](screenshots/2026-12/21-gateway-apps.jpg)

“接入示例”抽屉给出网关 Base URL、协议与请求路径、模型标识、路由匹配与 Anthropic SDK / cURL 示例。

![接入示例抽屉](screenshots/2026-12/21b-gateway-key-example.jpg)

### 9.2 模型与路由

按请求 Host / Path 配置入口匹配、转发上游、协议、接入方式与流式策略；保存只更新草稿，发布后网关按版本拉取。另有“上游服务”页签维护上游地址与凭证。

![模型与路由](screenshots/2026-12/22-gateway-routes.jpg)

“编辑”抽屉用于配置请求 Host / Path 匹配、上游服务、协议、上游 API 地址、接入方式与响应策略；保存只更新草稿，发布后才生效。

![编辑路由抽屉](screenshots/2026-12/22b-gateway-route-edit.jpg)

### 9.3 请求记录

记录实际经过 Gateway 的请求与安全决策，展示应用 / Key、模型 / 协议、HTTP 结果、安全决策（放行 / 告警 / 阻断 / 拒绝）、耗时与详情，支持时间范围、决策、状态与关键词过滤并导出筛选结果。

![请求记录](screenshots/2026-12/23-gateway-requests.jpg)

“详情”抽屉包含概览、安全检测、请求与响应、关联事件，展示路由、上游、HTTP 结果、安全决策与延迟。

![请求详情抽屉](screenshots/2026-12/23b-gateway-request-detail.jpg)

### 9.4 可观测

按请求追踪模型调用：左侧按会话分组，右侧展示调用链（inspect / upstream）、模型、输入输出 token、总延迟与 TTFT，并提供输入输出、检测与评分、元数据视图。正文捕获由网关的 trace 采样配置决定。

![可观测](screenshots/2026-12/24-gateway-observability.jpg)

### 9.5 用量与健康

按时间范围展示请求数、Token 用量、请求趋势、Token 趋势与按模型分布，并支持按应用、模型、调用 Key 与上游 Provider 筛选；“健康与覆盖”页签汇总延迟、检测覆盖与流水线状态。

![用量与健康](screenshots/2026-12/25-gateway-usage.jpg)

## 10. 系统管理

### 10.1 用户与角色

用户管理展示账号总数、启用状态与待改密数量；列表包含用户、角色、状态、最近登录、创建时间与操作。新建用户会生成一次性初始密码，首次登录必须修改。

![用户与角色](screenshots/2026-12/26-system-users.jpg)

编辑用户抽屉可调整显示名、角色与账号状态；用户名创建后不可修改。

![编辑用户抽屉](screenshots/2026-12/26b-user-edit.jpg)

### 10.2 角色管理

角色管理展示内置角色、自定义角色、权限代码与覆盖账号数量，并给出每个角色的权限数与成员数。内置角色包括端点管理员、平台管理员、安全管理员、安全分析师与只读查看者；后端对每个请求校验权限，菜单显隐只影响体验。

![角色管理](screenshots/2026-12/27-system-roles.jpg)

### 10.3 系统配置

系统配置包含“AI 模型”和“技能评估”两个页签。AI 模型页维护全局默认模型、供应商连接与连通性测试结果；模型连接测试与语义检测启用是两件独立的事。

![系统配置](screenshots/2026-12/28-system-settings.jpg)

### 10.4 OpenAPI 密钥

OpenAPI 密钥页管理用于程序化访问 Backend 管理 API 的密钥，展示密钥状态、权限范围与最近使用情况。

![OpenAPI 密钥](screenshots/2026-12/30-system-openapi-keys.jpg)

### 10.5 审计日志

审计日志记录身份、策略、动作与数据访问操作，展示时间、操作人、操作与结果，支持搜索和详情查看。

![审计日志](screenshots/2026-12/29-system-audit.jpg)

“操作详情”抽屉展示操作人、动作、结果、目标、请求 ID 与变更摘要；审计链健康检查会显示链状态、链头序号与最近校验结果。

![审计操作详情抽屉](screenshots/2026-12/29b-audit-detail.jpg)

## 11. 架构与部署

```text
端点 Agent（macOS / Windows / Linux 原生服务）
  ├─ 每用户 helper（本机回环 HTTP，Hook 同步决策）
  ├─ 产品 adapter（Claude Code / Codex / Cursor / …）
  ├─ 本地状态（加密事件队列、身份、健康快照）
  └─ gRPC 控制流（事件上报、ACK、策略/命令下发）
        │
Backend Control Plane（Go）
  ├─ REST API（浏览器控制台）
  ├─ Agent gRPC（注册、事件流、策略分发、升级、同步研判）
  ├─ Worker（异步评估、研判、清理等任务）
  ├─ Gateway（模型请求/响应安全代理，可选）
  └─ PostgreSQL（元数据、事件、策略、审计）
        │
Sandbox Manager / Worker（独立隔离节点）
  ├─ Manager：生命周期、调度、心跳对账
  └─ Worker：runc 容器或 Kata 微虚拟机；默认无网络
        │
Web Console（React + Ant Design Pro）
```

- Agent 与 Backend 独立运行、构建和发布，只通过 `api/` 中的版本化协议协作。
- Axivow 自有服务只读取严格校验的 YAML 配置，不从环境变量读取或覆盖；密钥以受控 Secret 文件引用。
- 不可信 Skill / Agent 内容只在独立沙箱执行边界中运行，不在 API Server 或普通 Worker 进程中执行。
- 自托管部署使用 Docker Engine + Compose v2；控制面 Compose 包含 web、api、worker、postgres，Gateway 使用独立 Compose 叠加启动。

## 12. 接入范围与能力边界

| Agent 产品 | 接入方式 |
| --- | --- |
| Claude Code | Settings Hooks + Mods 插件 |
| Codex | hooks.json |
| Cursor | hooks.json |
| Cline | 文件式 Hook 脚本 |
| Kilo Code | 插件 / Hook 接入 |
| OpenClaw | 插件与版本能力协商 |
| Qoder | 产品 adapter |
| WorkBuddy | 产品 adapter |
| Hermes | 产品 adapter |
| DeepSeek Harness | 产品 adapter |

边界说明：

- Agent/Probe 不可见的字段标记为未知或覆盖缺口，不声称已检查。
- 策略下发成功不等于端点已执行；观察结果不得表述为阻断成功。
- 影子模式只记录结论，不改变真实动作，与同步 / 异步链路均正交。
- AI Gateway 只覆盖经过它的模型流量；端点本地 DLP 受产品可见事件限制。
- 沙箱默认 runc（共享宿主内核），需要更强隔离时显式选择 Kata，界面与证据必须如实标注 runtime。
- 各 adapter 的逐事件能力与验证范围以 `agent/README.md` 和相关 adapter 文档为准。

## 13. 截图说明

- 截图时间：2026-12-06；来源：本地开发环境真实控制台。
- 分辨率：1600×1000；格式：JPEG（质量 85）。
- 数据为开发库中的合成测试记录，可能包含本机用户名、测试终端名与本地路径，不代表生产数据。
- 沙箱相关页面因当前环境未注册 Worker 而显示空态；其余页面均展示实际测试数据。
