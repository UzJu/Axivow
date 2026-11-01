# 首阶段功能实现细节索引

- 状态：按 Task 拆分的实现基线，待技术评审
- 日期：2026-10-31
- 总体计划：[Axivow 首阶段产品闭环实施计划](../superpowers/plans/2026-10-31-axivow-phase-1-implementation-plan.md)
- 范围：[首阶段开发设计](../product/phase-1-development-design.md)

本文是首阶段实现设计入口。具体功能的流程、接口字段、数据状态、失败处理和开发步骤分别放在对应 Task 文档；开发前先读本索引及总体计划，再读当前负责 Task 的详细设计。每份 Task 详细设计与其总体任务一一对应，避免一篇长文承载所有功能细节。

## 跨任务共同架构

### 1. 运行架构与数据路径

```mermaid
flowchart LR
  UI[React Console] -->|HTTPS + Session Cookie| WEB[NGINX Web]
  WEB --> API[Go Backend API]
  API --> DB[(PostgreSQL)]
  W[Go Worker] --> DB
  subgraph Endpoint[macOS / Windows / Linux]
    H[Claude Code Settings Hooks]
    M[Claude Code Mods JS/TS]
    U[Per-user Go Helper]
    P[Machine Go Service + OS Probe]
    S[本地有界加密事件队列]
    H -->|用户 IPC：同步决策| U
    M -->|用户 IPC：事件/决策| U
    U -->|受限本机 IPC| P
    P --> S
  end
  P -->|gRPC（每 Agent Bearer 令牌）：资产、心跳、事件、策略、响应| API
  P -->|独立 HTTPS（每 Agent Bearer 令牌）：Skill 完整归档| API
  API -->|事务入队| DB
  W -->|规则/AI 评估| DB
  W -->|短期任务凭证 + 只读归档| R[独立 gVisor Sandbox Runner]
```

数据分三条路，不能混用：

1. **资产路**：Agent 做完整扫描后发送有版本的资产快照/差异。Backend 按来源与幂等键 upsert，完成的扫描才允许标记旧资产移除。
2. **运行时路**：Hook/Mods/OS Probe 产生小型事件；Hook 的同步调用只用于本地策略决定。事件先进入本地 spool，再经 Agent gRPC 送达 Backend，服务端持久化并 ACK。
3. **Skill 内容路**：Agent 对每个已授权 Skill 生成确定性 tar.gz，单独 HTTPS 上传；服务端验证大小和 SHA-256 后保存不可变版本。运行时 DLP 不修改此内容。

首阶段为每个自托管 Axivow 部署初始化一个企业 Organization；所有数据库行仍带 `organization_id`，服务端查询必须显式使用当前组织。首阶段不提供跨组织 SaaS 管理界面或跨租户后台操作。


## 按任务查阅详细实现

| Task | 详细设计文档 | 主要内容 |
| --- | --- | --- |
| 1 | [共享契约、API 与领域状态](../superpowers/plans/details/2026-10-31-task-01-contracts-api-domain-states.md) | 服务/数据路径、REST/gRPC、数据库实体、事件 ACK、状态机与兼容性 |
| 2 | [Backend 身份、RBAC 与管理控制面](../superpowers/plans/details/2026-10-31-task-02-backend-auth-rbac-control-plane.md) | 初始化登录、密码与会话、角色权限、审计和组织隔离 |
| 3 | [Endpoint Agent 生命周期](../superpowers/plans/details/2026-10-31-task-03-agent-install-enroll-upgrade-uninstall.md) | 安装包、enrollment/设备令牌、心跳、升级回滚、远程/本地卸载 |
| 4 | [Claude Code 资产发现与 Skill 上传](../superpowers/plans/details/2026-10-31-task-04-claude-code-inventory-skill-upload.md) | 资产发现来源、增量扫描、AI BOM、完整 Skill 归档上传 |
| 5 | [Runtime、Session、策略与 DLP](../superpowers/plans/details/2026-10-31-task-05-runtime-session-policy-dlp.md) | Hooks/Mods、IPC、并发 Session、Trace、策略执行、DLP 与 OS Probe |
| 6 | [Skill 检测与 Agent 沙箱](../superpowers/plans/details/2026-10-31-task-06-skill-ai-assessment-sandbox.md) | 静态规则、AI 语义分析、真实 Claude Code CLI、gVisor 运行和证据 |
| 7 | [Frontend 控制台工作流](../superpowers/plans/details/2026-10-31-task-07-frontend-console-workflows.md) | 登录/用户、端点、资产、Skill、Trace、策略、响应、审计页面 |
| 8 | [Docker 部署与集成验收](../superpowers/plans/details/2026-10-31-task-08-docker-deployment-integration-acceptance.md) | Compose 服务、YAML/Secret、启动升级备份、故障语义与闭环验收 |

## 共用权威约束

- Axivow Go 服务严格使用 YAML；禁止环境变量、dotenv 和 Compose 环境注入。详见根目录 `CLAUDE.md` 与[部署架构](deployment.md)。
- 首阶段 adapter 基线为 Claude Code、Codex 与 Cline；Cline 文件式 Hook 为 `preview`，JetBrains/Desktop 表面未实机确认并标 `unknown`。OpenClaw 通过独立 adapter 接入（契约见 [`openclaw-adapter-hooks.md`](openclaw-adapter-hooks.md)），不改变通用核心。平台 Agent 无关模型保持可扩展。首阶段不部署 Gateway；它是后续阶段。
- 首批管理员 `admin / 123456` 首次登录强制改密；Skill 完整内容授权上传并保存在 PostgreSQL。
- 阻断由平台策略配置；Observe 不改变行为。DLP 只处理 Agent Hook/Mods/Probe 实际可见且支持修改的字段，并标出未观测范围。
- 安装、升级、卸载必须只管理 Axivow 自有文件和带所有权标记的集成，不改动无关用户配置；未收到 Agent 确认不能显示远程操作完成。
- 端点支持 macOS、Windows、Linux；按客户端版本、表面和 OS 权限明确报告能力，不承诺超出实现边界的覆盖。
- Sandbox Runner 独立 Linux 主机执行 gVisor `runsc` 工作负载；不得把 Docker Socket 交给 API/普通 Worker。
- 所有默认时间、限额及重试参数由严格 YAML 提供有界配置，不散落硬编码。全局架构规则冲突时遵循根目录 `CLAUDE.md`。
- 配置值、会话期限、事件队列/spool 上限、资产扫描周期、上传限制及重试均由各服务 YAML 明确提供范围校验。

## 外部技术参考

- Claude Code: [Settings](https://code.claude.com/docs/en/settings)、[Hooks](https://code.claude.com/docs/en/hooks)、[MCP](https://code.claude.com/docs/en/mcp)、[Skills](https://code.claude.com/docs/en/skills)、[Plugins](https://code.claude.com/docs/en/plugins)、[Mods](https://code.claude.com/docs/en/plugins/mods/overview)。
- macOS: [Apple File System Events API](https://developer.apple.com/documentation/coreservices/file_system_events)。
- Windows: [Microsoft GetExtendedTcpTable](https://learn.microsoft.com/en-us/windows/desktop/api/iphlpapi/nf-iphlpapi-getextendedtcptable)。
- Linux: [inotify(7)](https://www.man7.org/linux/man-pages/man7/inotify.7.html)。
