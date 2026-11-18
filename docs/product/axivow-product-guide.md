# Axivow 产品功能说明

> 版本：2026-11-18 ｜ 适用：Axivow 自托管控制台、端点 Agent 与 AI 安全网关

## 1. 产品定位

Axivow 是面向 AI Agent 生态的统一安全平台，保护 Agent、Skill、MCP 集成与 Prompt。它把**资产发现、运行时防护、安全检测、访问控制、AI 网关**放在同一套治理平面里，覆盖从开发到部署运行的完整生命周期。

首批交付适配 Claude Code，同时支持 Codex、Cursor、Cline、Hermes、OpenClaw、Qoder、WorkBuddy、Kilo Code、DeepSeek Harness 等 Agent 产品。资产、会话、事件、策略与审计保持 Agent 无关，产品专属的 Hook/插件接入封装在各自 adapter 中。

本文所有截图来自真实控制台（1920×1080，开发环境真实数据），覆盖全部 34 个页面与关键交互。

## 2. 解决的问题

- **看不见**：端点上有哪些 AI Agent、Skill、MCP Server、插件、Prompt、模型端点，分别装在哪些机器上。
- **管不住**：Agent 能访问哪些工具、数据与外部集成，敏感数据是否会被送出。
- **拦不下**：Prompt Injection、数据外泄、危险工具调用发生时，能否在同步控制点阻断。
- **说不清**：谁在什么时候做了什么、策略是否真的生效、失败时是否有覆盖缺口。

## 3. 快速开始

1. 启动 PostgreSQL 与 Backend、Web Console（见 `docs/architecture/deployment.md`）。
2. 浏览器打开控制台，使用初始管理员账号登录；首次登录会要求修改密码。

![登录](../ux/screenshots/login.jpg)

![首次登录改密](../ux/screenshots/force-change-password.jpg)

3. 在「AI BOM → 终端」页生成注册码，按页面提示用安装脚本在端点上安装 Agent 并注册。
4. Agent 上线后，在 AI BOM 中确认资产发现结果，在「安全防护」中配置规则并发布。
5. 在「运行时安全 → Agent 会话」与「响应动作」中查看实际执行与阻断结果。

## 4. 安全概览

登录后的首页汇总端点、AI 资产、高风险发现、运行会话、评估任务与待处理响应，并展示风险分布、资产构成和终端健康。

![安全概览](../ux/screenshots/overview.jpg)

## 5. AI BOM（资产发现与治理）

AI BOM 下设五个并列入口：终端、AI Agent、Skill、MCP、AI 模型。终端视角看电脑拥有哪些 Agent 与组件；AI Agent 以产品为中心查看实例、组件和所在电脑；Skill/MCP 是可反查使用方的组件目录；AI 模型从地址视角汇总模型端点与访问状态。

### 5.1 终端资产

按端点展示系统、Agent 产品、资产概览、风险、模型端点与在线状态，支持搜索、筛选、资产刷新与注册安装。点击主机名打开端点详情抽屉，可查看该端点的产品、组件、覆盖缺口与观测记录。

![终端资产](../ux/screenshots/endpoints.jpg)

![端点详情](../ux/screenshots/interaction-endpoint-drawer.jpg)

终端的「升级」操作从发布索引选择与端点 os/arch 匹配的版本；索引不可用时回退为手动输入。

![升级端点](../ux/screenshots/interaction-upgrade-options.jpg)

### 5.2 AI Agent 资产

按 Agent 产品聚合全组织的终端数量、组件构成、模型地址、覆盖缺口与风险；展开产品可查看每台终端的资产、版本、来源与路径证据。

![AI Agent 资产](../ux/screenshots/assets.jpg)

### 5.3 Skill 资产

按 Skill 汇总版本、来源终端与使用情况；点击详情查看观测证据与关联检测任务。

![Skill 资产](../ux/screenshots/skills.jpg)

![Skill 详情](../ux/screenshots/skills-detail.jpg)

### 5.4 MCP 资产

按 MCP Server 汇总使用终端与工具数量，提供「使用明细」抽屉。

![MCP 资产](../ux/screenshots/mcp.jpg)

![MCP 使用明细](../ux/screenshots/mcp-detail.jpg)

### 5.5 AI 模型

从模型地址视角汇总使用它的终端数量、Agent 分布与访问控制状态；详情列出使用终端、来源、地址类型、访问控制与证据。

![AI 模型](../ux/screenshots/models.jpg)

## 6. 运行时安全

运行时安全采集 Agent 会话、Prompt、工具调用与策略判定，区分「观察」「阻断」「未实际阻断」并保留覆盖缺口。

### 6.1 运行时告警

聚焦风险、执行证据与会话上下文，可按状态/严重度筛选；详情抽屉展示检测依据、AI 研判、执行结论与会话跳转。

![运行时告警](../ux/screenshots/runtime-alerts.jpg)

![告警详情](../ux/screenshots/interaction-alert-detail.jpg)

### 6.2 Agent 会话

按终端查看会话数、进行中会话、风险与覆盖缺口，支持搜索与进入会话。

![Agent 会话](../ux/screenshots/runtime-sessions.jpg)

会话详情包含对话、执行图、瀑布、时间线、事件、策略、覆盖七个视图；终端会话页在同一结构下按终端聚合。

![会话详情](../ux/screenshots/session-detail.jpg)

![终端会话](../ux/screenshots/terminal-detail.jpg)

### 6.3 敏感数据事件

展示 DLP 命中事件与原文采集情况，可按时间、决策、应用过滤并分页。

![敏感数据事件](../ux/screenshots/runtime-data-events.jpg)

### 6.4 可观测性

按终端汇总会话总数、活跃会话、风险会话与覆盖缺口，未上报的字段明确显示为未知。

![可观测性](../ux/screenshots/runtime-observability.jpg)

### 6.5 审批中心

高风险动作的审批收件箱：展示待审批、最老等待时长与审批延迟；详情展示动作、目标、申请人、所需审批、过期时间与 grant。

已过期但后端仍为 pending 的请求会按实际状态显示「已过期」，不再提供审批入口；状态筛选支持「已过期」。

![审批中心](../ux/screenshots/runtime-approvals.jpg)

![过期审批详情](../ux/screenshots/interaction-approval-expired.jpg)

![已过期筛选](../ux/screenshots/interaction-approvals-filter-expired.jpg)

### 6.6 响应动作

控制动作的状态、审批关联与 Agent 执行结果；详情抽屉包含事件时间线与「发起恢复」。

![响应动作](../ux/screenshots/runtime-actions.jpg)

## 7. 安全检测

### 7.1 Skill 检测

对 Skill 归档执行静态规则、AST 与 AI 语义分析，覆盖危险命令、凭据泄露、敏感路径与指令覆盖；每条结论带文件与行级证据。

![Skill 检测](../ux/screenshots/detection-skills.jpg)

检测任务详情包含检测报告、风险发现、结构与处置记录，并展示来源、受影响终端、覆盖缺口与沙箱证据（未执行沙箱时明确显示空态）。

![检测任务详情](../ux/screenshots/detection-task-detail.jpg)

### 7.2 MCP 检测

按 MCP Server 展示检测结论、风险与覆盖情况。

![MCP 检测](../ux/screenshots/detection-mcp.jpg)

## 8. 安全防护

### 8.1 敏感信息防护

内置 33 类识别规则（密钥、云厂商凭据、数据库连接串等），统一管理识别规则与执行模式（Observe / Block）；支持新增自定义类别。

![敏感信息防护](../ux/screenshots/protection-sensitive-data.jpg)

![新增自定义类别](../ux/screenshots/interaction-dlp-category.jpg)

### 8.2 运行时安全

配置同步兜底研判、异步告警研判、语义检测、会话记忆与语义摘要；明确区分「同步兜底」与「异步建议」，并展示影子模式。

![运行时安全](../ux/screenshots/protection-runtime.jpg)

### 8.3 工具与数据授权

按 Principal、产品、工具/MCP 与资源范围管理 allow/deny；deny 优先，列表展示有效授权、即将过期与覆盖产品。

![工具与数据授权](../ux/screenshots/protection-tool-grants.jpg)

### 8.4 Agent 委派

管理父 Agent 向子 Agent 的权限子集与有效期；撤销父委派时下游同时失效。

![Agent 委派](../ux/screenshots/protection-delegations.jpg)

### 8.5 模型访问控制

查看已采集的模型地址、分类、访问状态与阻断规则，并把不允许的地址加入阻断规则；策略经签名文档下发、由端点本地执行层拦截。

![模型访问控制](../ux/screenshots/protection-model-access.jpg)

![配置策略](../ux/screenshots/model-access-policy.jpg)

## 9. AI Gateway

### 9.1 应用与接入

管理应用与虚拟 Key，展示接入信息与 SDK 示例；支持「虚拟 Key 接入」与「透传接入」两种模式。

![应用与接入](../ux/screenshots/gateway-apps.jpg)

### 9.2 模型与路由

配置模型、上游与路由；支持编辑路由。

![模型与路由](../ux/screenshots/gateway-routes.jpg)

![编辑路由](../ux/screenshots/gateway-route-edit.jpg)

### 9.3 请求记录

只记录实际经过 Gateway 的请求与安全决策，支持时间范围、决策、搜索与导出。

![请求记录](../ux/screenshots/gateway-requests.jpg)

### 9.4 可观测

展示 Gateway 的请求、延迟、DLP 与流式健康观测。

![可观测](../ux/screenshots/gateway-observability.jpg)

### 9.5 用量与健康

按时间范围展示请求量、Token、延迟分解与模型分布；没有请求时给出明确空态。

![用量与健康](../ux/screenshots/gateway-usage.jpg)

## 10. 系统管理

### 10.1 用户与角色

管理平台账号、角色与登录状态；创建用户会生成一次性初始密码，用户首次登录必须修改。

![用户与角色](../ux/screenshots/system-users.jpg)

![新建用户](../ux/screenshots/interaction-user-create.jpg)

### 10.2 角色管理

查看五个内置角色的权限覆盖与能力矩阵；权限由服务端逐请求校验，菜单显隐只影响体验。

![角色管理](../ux/screenshots/system-roles.jpg)

### 10.3 系统配置

管理模型供应商、可用模型与默认模型；模型连接测试与语义检测启用是两件事。

![系统配置](../ux/screenshots/system-settings.jpg)

### 10.4 数据与留存

事件、Skill 内容与审计数据的保留、导出和删除策略仍在规划中，页面显式标注「规划中」，审计日志已可查询。

![数据与留存](../ux/screenshots/system-retention.jpg)

### 10.5 审计日志

记录身份、策略、动作与数据访问审计，支持搜索与详情查看。

![审计日志](../ux/screenshots/system-audit.jpg)

## 11. 架构与部署

```
端点 Agent（macOS/Windows/Linux 原生服务）
  ├─ 每用户 helper（本机回环 HTTP，Hook 同步决策）
  ├─ 产品 adapter（Claude Code / Codex / Cursor / …）
  ├─ 本地状态（加密事件队列、身份、健康快照）
  └─ gRPC 控制流（事件上报、ACK、策略/命令下发）
        │
Backend Control Plane（Go）
  ├─ REST API（浏览器控制台）
  ├─ Agent gRPC（注册、事件流、策略分发、升级）
  ├─ Worker（异步评估/扫描）
  ├─ Gateway（模型请求/响应安全代理，可选）
  └─ PostgreSQL（元数据、事件、策略、审计）
        │
Web Console（React + Ant Design Pro）
```

- Agent 与 Backend 是独立运行、构建和发布的程序，只通过 `api/` 中版本化协议协作。
- 所有 Axivow 运行时配置使用 YAML 文件，不从环境变量读取或覆盖；密钥只以受控 Secret 文件引用。
- Agent 以原生安装包分发（macOS LaunchDaemon、Windows 服务+计划任务、Linux systemd），不放入控制面容器。
- 自托管部署目标为 Docker Engine + Compose v2（API / Worker / 可选 Gateway / PostgreSQL 分容器）；不可信 Skill 评估使用独立沙箱 Runner。

## 12. 支持矩阵与能力边界

| 产品 | 接入方式 | 已验证范围 |
|---|---|---|
| Claude Code | Settings Hooks + Mods 插件 | Hook 全事件（52–87ms）、真实 deny 生效、Mods 加载 107 事件 |
| Codex | hooks.json（12 事件） | 安装、TUI 信任流程、PreToolUse deny（0.166 exec / 0.169 TUI） |
| Cursor | hooks.json | 安装与能力上报；真实 IDE 会话待账号验证 |
| Cline | 文件式 Hook 脚本 | 按扩展版本逐事件能力上报 |
| Hermes / OpenClaw / Qoder / WorkBuddy / Kilo / DeepSeek Harness | 各自 adapter | 按 adapter 文档与 VM 结果逐项标注 |

明确不支持或不在范围内的：

- Agent/Probe 不可见的字段不声称已检查；无法读取时标记覆盖缺口。
- Codex 未信任的 Hook 不会执行，能力上报保持 `unknown`；信任由用户在 Codex 内完成。
- Windows 防火墙语义不支持全局 `default_action=deny`，只支持显式 deny 规则。
- Linux hardened systemd unit 下配置准入（config admission）不支持。
- Windows `C:\ProgramData\Axivow` 下的运行时事件文件按本机用户可读设计；多用户生产端点需组织自行收紧 ACL。
- 网关只覆盖经过它的模型流量；端点本地 DLP 覆盖范围受产品可见事件限制。

## 13. 运维要点

- 健康快照（health.json）与覆盖缺口可判断 Agent 是否真的在工作；`healthy=false` 时同时给出原因。
- 事件先写本地有界加密队列，按 ACK 续传；队列满时淘汰并计数，不静默丢事件。
- 远程升级支持 offer 签名、SHA-256 校验、自检、备份与失败回滚；升级结果在后端有终态记录。
- 卸载提供 purge 流程，按平台清理服务、配置、状态、规则与接入组件，不删除无关用户数据。
- 「观察」与「阻断」分开记录；策略下发成功不等于端点已执行。
- 异步检测依赖 `axivow-worker`；只启动 Backend 时检测任务会停留在排队状态，这是部署配置问题，不是页面缺陷。
