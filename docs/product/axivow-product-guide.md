# Axivow 产品说明

> 版本：2026-11-17 ｜ 适用于 Axivow 自托管控制台与端点 Agent

## 1. 产品定位

Axivow 是面向 AI Agent 生态的统一安全平台，保护 Agent、Skill、MCP 集成与 Prompt。它把「资产发现、运行时防护、安全检测、访问控制、AI 网关」放在同一套治理平面里，从开发阶段一直覆盖到部署运行。

首批交付适配 Claude Code，同时支持 Codex、Cursor、Cline、Hermes、OpenClaw、Qoder、WorkBuddy、Kilo Code、DeepSeek Harness 等 Agent 产品；资产、会话、事件、策略与审计保持 Agent 无关，产品专属的 Hook/插件接入封装在各自 adapter 中。

## 2. 解决的问题

- **看不见**：端点上有哪些 AI Agent、Skill、MCP Server、插件、Prompt、模型端点，分别装在哪些机器上。
- **管不住**：Agent 能访问哪些工具、数据与外部集成，敏感数据是否会被送出。
- **拦不下**：Prompt Injection、数据外泄、危险工具调用发生时，能否在同步控制点阻断。
- **说不清**：谁在什么时候做了什么、策略是否真的生效、失败时是否有覆盖缺口。

## 3. 核心能力

### 3.1 资产发现与 AI BOM

端点 Agent 只读扫描 AI Agent 安装、Skill、MCP Server、插件、Prompt 与模型端点，控制台按产品、端点、组件三个视角聚合。资产观察带来源路径、权限状态与覆盖缺口，未检查的字段明确标记，不当作安全通过。

![终端资产](screenshots/02-endpoints.png)

### 3.2 运行时防护

通过产品原生 Hook（Claude Code Settings Hooks / Mods、Codex hooks、Cline 文件式 Hook 等）采集会话、Prompt、工具调用事件，在已验证的同步控制点做 allow / observe / block。同步决策只走本机认证 IPC，不等待网络；观察数据走有界异步缓冲。策略下发、Agent 决策、实际执行结果分开记录。

![Agent 会话](screenshots/06-sessions.png)

### 3.3 安全检测

对 Skill 内容做静态扫描（规则、AST、Shell 管线、跨文件关联）与 AI 语义复核，输出带证据的 findings；不可信代码的实际执行交给独立沙箱。检测结论、覆盖缺口、人工处置状态都可在控制台追溯。

![安全检测](screenshots/07-detection.png)

### 3.4 敏感信息防护与访问控制

内置密钥、云厂商凭据、数据库连接串等分类；运行时按「识别规则 + 执行模式」决定记录或阻断。工具与数据授权、Agent 委派、模型访问控制分别管理，授权判定始终在服务端重新校验。

![敏感信息防护](screenshots/08-dlp.png)

### 3.5 AI 安全网关

应用通过虚拟 Key 接入网关，模型与上游路由集中配置；请求/响应可做 DLP 检测、审计与用量统计。网关只对实际经过它的流量负责，不声称覆盖未经过网关的调用。

![应用与接入](screenshots/09-gateway.png)

### 3.6 治理与审计

策略生命周期（草稿 / 观察发布 / 阻断发布 / 回滚）、部署与例外、审批中心、响应动作、审计日志与数据保留策略在同一控制台维护。

![策略](screenshots/10-policies.png)

## 4. 控制台导览

登录后进入安全概览，可以看到端点、AI 资产、高风险发现、运行会话、评估任务与待处理响应的总体状态，以及风险分布、资产构成和终端在线率。

![安全概览](screenshots/01-overview.png)

AI BOM 视图按产品聚合全组织的组件、安装表面、模型地址、覆盖缺口与风险。列表页使用服务端批量汇总接口，不会对每个端点逐个拉取完整清单。

![AI Agent 资产](screenshots/03-assets.png)

Skill、MCP、模型端点等视图结构相同，可下钻到单个资产与受影响端点。

![Skill 资产](screenshots/04-skills.png)

![MCP 资产](screenshots/05-mcp.png)

系统配置页维护模型供应商、可用模型与默认模型；模型的连接测试与语义检测是两件事，测试通过不等于检测已启用。

![系统配置](screenshots/11-settings.png)

## 5. 架构与部署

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

## 6. 快速开始

1. 启动 PostgreSQL 与 Backend、Web Console（见 `docs/architecture/deployment.md`）。
2. 浏览器打开控制台，使用初始管理员账号登录并按提示处理首次改密。
3. 在「终端」页生成注册码，按页面提示用安装脚本在端点上安装 Agent 并注册。
4. Agent 上线后，在 AI BOM 中确认资产发现结果，在「敏感信息防护」「运行时安全」「策略」中配置规则并发布。
5. 在「Agent 会话」与「响应动作」中查看实际执行与阻断结果。

## 7. 支持矩阵与能力边界

| 产品 | 接入方式 | 已验证范围 |
|---|---|---|
| Claude Code | Settings Hooks + Mods 插件 | Hook 全事件（52–87ms）、真实 deny 生效、Mods 加载 |
| Codex | hooks.json（12 事件） | 安装、信任流程、PreToolUse deny（0.166 exec / 0.169 TUI） |
| Cursor | hooks.json | 安装与能力上报；真实 IDE 会话待账号验证 |
| Cline | 文件式 Hook 脚本 | 按扩展版本逐事件能力上报，控制点等级见 agent 文档 |
| Hermes / OpenClaw / Qoder / WorkBuddy / Kilo / DeepSeek Harness | 各自 adapter | 按 adapter 文档与 VM 结果逐项标注 |

明确不支持或不在范围内的：

- Agent/Probe 不可见的字段不声称已检查；无法读取时标记覆盖缺口。
- Codex 未信任的 Hook 不会执行，能力上报保持 `unknown`；信任由用户在 Codex 内完成。
- Windows 防火墙语义不支持全局 `default_action=deny`（block 优先会锁死 Agent），只支持显式 deny 规则。
- Linux hardened systemd unit 下配置准入（config admission）不支持。
- Windows `C:\ProgramData\Axivow` 下的运行时事件文件按本机用户可读设计；多用户生产端点需组织自行收紧 ACL。
- 网关只覆盖经过它的模型流量；端点本地 DLP 覆盖范围受产品可见事件限制。

## 8. 运维要点

- 健康快照（health.json）与覆盖缺口可判断 Agent 是否真的在工作；`healthy=false` 时同时给出原因。
- 事件先写本地有界加密队列，按 ACK 续传；队列满时淘汰并计数，不静默丢事件。
- 远程升级支持 offer 签名、SHA-256 校验、自检、备份与失败回滚；升级结果在后端有终态记录。
- 卸载提供 purge 流程，按平台清理服务、配置、状态、规则与接入组件，不删除无关用户数据。
- 「观察」与「阻断」分开记录；策略下发成功不等于端点已执行。
