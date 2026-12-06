# Axivow 文档索引

> 这里是 `docs/` 的总入口。当前实现状态以代码、各模块 README 和根 [README](../README.md) 的当前状态段为准；标注为历史、规划或实施记录的材料，不作为已交付能力的依据。

## 快速入口

| 想做什么 | 先看 |
| --- | --- |
| 了解产品是什么、有哪些能力 | [产品功能展示](product/axivow-product-guide.md)、[整体产品规划](product/product-roadmap.md) |
| 按步骤操作控制台 | [管理员操作手册](product/axivow-admin-guide.md) |
| 部署 Control Plane | [自托管容器部署架构](architecture/deployment.md)、[Docker 部署操作](../deployments/docker/README.md) |
| 安装、升级、卸载端点 Agent | [Agent 人工验收](operations/agent-manual-test.md)、[Agent 升级计划运维](operations/agent-rollout.md) |
| 运维 Gateway / Sandbox | [Gateway Runbook](operations/gateway-runbook.md)、[Sandbox Runtime 运维](operations/sandbox-runtime.md) |
| 参与开发或多人协作 | [开发与协作约定](architecture/development-workflow.md)、[根 CLAUDE.md](../CLAUDE.md) |
| 看性能与安全证据 | [性能报告](product/axivow-performance-report.md)、[Sandbox 安全验收](security/sandbox-runtime-security-report.md) |

## 产品（`product/`）

- [产品文档索引](product/README.md)
- [Axivow 整体产品规划](product/product-roadmap.md)：阶段目标、范围和优先级。
- [Axivow 产品功能展示](product/axivow-product-guide.md)：带 2026-12 真实控制台截图的功能导览。
- [Axivow 管理员操作手册](product/axivow-admin-guide.md)：按任务组织的控制台操作、端点接入、检测处置、Gateway 与排障。
- [首阶段开发范围设计](product/phase-1-development-design.md)：首阶段目标与边界。
- [AI Agent 安全产品调研与差距分析](product/market-research-agent-security.md)：市场与竞品调研。
- [端点探针与 AI 网关性能报告](product/axivow-performance-report.md)（含 [HTML 版](product/axivow-performance-report.html)与 [2026-11 证据归档](product/evidence/2026-11-performance/README.md)）。

## 架构（`architecture/`）

完整列表见[架构文档索引](architecture/README.md)。按主题：

**总览与协作**

- [自托管容器部署架构](architecture/deployment.md)：服务拓扑、镜像、网络/TLS、Secret、升级与备份。
- [开发与协作约定](architecture/development-workflow.md)：文件所有权、接口先行、多人/多 Agent 协作。
- [首阶段功能实现细节索引](architecture/phase-1-implementation-details.md)：Task 1–8 详细设计入口。
- [首阶段实现状态](architecture/phase-1-implementation-status.md)：2026-10-31 历史快照，仅作参考。

**Agent 分发与接入**

- [Agent 分发与 Claude Code 首批 adapter 设计](architecture/agent-distribution-and-hooks.md)：通用 adapter 边界、安装/升级/卸载、Hooks/Mods。
- [Agent 认证：每 Agent 随机令牌](architecture/agent-auth-token.md)。
- [Agent 注册与安装密钥设计](architecture/agent-enrollment.md)。
- [AI Agent 多版本 / 多 OS 自动化测试调研](architecture/agent-multi-version-testing-research.md)。

**产品 Adapter 契约**

- [Codex CLI Hook Adapter](architecture/codex-adapter-hooks.md)
- [Codex Hooks 托管信任与一次性授权](architecture/codex-hooks-managed-trust.md)
- [Cursor Hook Adapter](architecture/cursor-adapter-hooks.md)
- [Cline Hook Adapter](architecture/cline-adapter-hooks.md)
- [Kilo Code Hook Adapter](architecture/kilocode-adapter-hooks.md)
- [OpenClaw Adapter Hooks](architecture/openclaw-adapter-hooks.md)
- [Hermes Agent Shell Hook Adapter](architecture/hermes-adapter-hooks.md)
- [Qoder CLI Hook Adapter](architecture/qoder-adapter-hooks.md)
- [WorkBuddy Hook Adapter](architecture/workbuddy-adapter-hooks.md)
- [DeepSeek Harness Adapter 接入契约](architecture/deepseek-harness-adapter-hooks.md)
- [DeepSeek Harness 会话可观测性修复设计](architecture/deepseek-harness-session-observability.md)

**资产、运行时与检测**

- [AI BOM 资产风险视图](architecture/asset-risk-view.md)
- [模型端点的本机代理归属](architecture/model-endpoint-local-proxy.md)
- [运行时检测架构提案](architecture/runtime-detection-architecture.md)
- [运行时 AI 语义检测实施状态](architecture/runtime-detection-implementation-status.md)
- [运行时检测灰度与回滚 Runbook](architecture/runtime-rollout-runbook.md)
- [运行时安全能力证据（2026-11-05）](architecture/runtime-security-evidence.md)
- [运行时防护与敏感信息防护策略拆分](architecture/runtime-sensitive-policy-split.md)
- [运行时规则说明元数据](architecture/runtime-rule-guidance.md)
- [Skill 静态检测语料与指标基线](architecture/skill-detection-metrics.md)
- [AI Security Gateway 技术架构](architecture/AI-Security-Gateway-Technical-Architecture.md)

**Sandbox Runtime**

- [Sandbox Runtime 架构设计](architecture/sandbox-runtime-architecture.md)：Docker 默认 / Kata 可选，Manager/Worker、状态机、网络与配额。
- [Skill Sandbox 现状审计](architecture/sandbox-runtime-audit.md)
- [Phase 1 状态](architecture/sandbox-runtime-phase-1-status.md)、[Phase 2 状态](architecture/sandbox-runtime-phase-2-status.md)、[Phase 3 状态](architecture/sandbox-runtime-phase-3-status.md)

**历史技术栈**

- [Backend 与 Agent 技术栈](architecture/backend-stack.md)：历史选型 + 当前实现对照。
- [前端技术栈决策](architecture/frontend-stack.md)：早期 Vite/pnpm 选型，未落地；当前实现见 [frontend/README](../frontend/README.md)。

## 设计与交互（`design/`、`ux/`、`frontend/`）

**设计主规范**

- [设计文档索引](design/README.md)
- [全产品交互与前后端逻辑规范](design/interaction-and-data-contracts.md)：对象、页面、API、状态、权限与迭代设计卡。
- [全产品交互图解](design/interaction-diagrams.md)：菜单总图、端到端闭环、页面流程与前后端时序。
- [Agent 会话工作台设计](design/agent-session-workspace.md)
- [Agent 会话页重构设计](design/agent-session-browser-redesign.md)
- [会话对话可观测重设计](design/session-conversation-observability.md)

**安全设计**

- [运行时告警调查与数据链路核验](design/security/2026-11-01-alert-investigation-data-audit.md)
- [检测、模型配置与 Skill 沙箱总体方案](design/security/2026-11-01-security-roadmap.md)
- [模型 URL 访问控制方案](design/security/2026-11-03-model-endpoint-egress-control.md)
- [模型地址访问控制接口设计](design/security/2026-11-12-model-egress-interface-design.md)
- [全局 AI 模型配置设计](design/security/global-model-settings.md)
- [敏感数据事件脱敏前后对照设计](design/security/sensitive-data-reveal.md)
- [敏感数据内置识别规则清单](design/security/sensitive-detector-catalog.md)

**UX 与前端方案**

- [体验与界面设计索引](ux/README.md)
- [前端全页面交互测试方案](ux/frontend-interaction-test-plan.md)
- [前端交互与 UX 审查报告](ux/frontend-ux-review-2026-11-17.md)
- [前端设计与技术方案](frontend/README.md)
- [AI BOM 的双向视图](frontend/ai-inventory-hierarchy.md)

## 运维（`operations/`）

- [Endpoint Agent 手动验收指南](operations/agent-manual-test.md)：三平台安装、权限、升级/卸载与探针行为。
- [Agent 升级计划运维手册](operations/agent-rollout.md)：灰度、暂停、回滚、错误码与演练。
- [Agent 探针验证运行手册](operations/agent-verification-runbook.md)
- [DeepSeek Harness 三平台验收](operations/dsh-vm-acceptance.md)
- [AI Security Gateway Runbook](operations/gateway-runbook.md)：Bundle/LKG、凭证、KEK 与排障。
- [Sandbox Runtime 运维手册](operations/sandbox-runtime.md)：节点准备、Worker、故障处理与扩容。
- [Sandbox Runtime 迁移、升级与回滚](operations/sandbox-migration-rollback.md)
- [Sandbox Runtime 回滚演练记录](operations/sandbox-rollback-drill.md)

## 开发、性能与安全

- [全局模型配置与 Skill 检测验收](development/model-and-skill-testing.md)
- [Skill 静态检测与全局 AI 模型配置](development/skill-static-model-configuration.md)
- [七项修复实施记录（2026-11-13）](development/seven-fixes-2026-11-13.md)
- [Sandbox Runtime 性能报告](performance/sandbox-runtime-performance-report.md)
- [Sandbox Runtime 安全验收报告](security/sandbox-runtime-security-report.md)

## 原型与发布材料

- [原型索引](prototypes/README.md)：[Agent 会话](prototypes/agent-sessions/README.md)、[终端部门归属](prototypes/endpoint-department/README.md)、[AI Gateway](prototypes/gateway/README.md)。
- [开源发布文章](marketing/wechat-launch-article.md)：对外产品介绍与发布稿。

## 计划与实施记录（`superpowers/`）

这里保存按日期归档的计划、规格和报告，用于追溯决策与实施过程，**不代表当前实现状态**：

- [计划目录说明](superpowers/plans/README.md)
- [安全能力开发计划](superpowers/plans/security/README.md)
- 规格：`superpowers/specs/`（按日期）
- 报告：`superpowers/reports/`（按日期）

判断某项能力是否已交付，请回到对应模块 README、代码、测试和实机记录。

## 文档状态说明

| 类型 | 判断方式 | 示例 |
| --- | --- | --- |
| 当前有效 | 描述现有代码/部署行为，且与模块 README 一致 | `deployment.md`、`operations/*`、管理员手册 |
| 历史快照 | 明确标注日期或“历史参考” | `phase-1-implementation-status.md`、`backend-stack.md`、`frontend-stack.md` |
| 规划/提案 | 描述未来能力或设计取舍，未必已实现 | `runtime-detection-architecture.md`、`design/security/*` |
| 实施记录 | 某个时间点的计划、报告或演练 | `superpowers/plans/*`、`superpowers/reports/*` |

## 维护约定

1. 新产品能力优先更新对应模块 README 和本索引；跨模块边界变化更新 `architecture/`。
2. 新增文档放在对应目录，并同步更新该目录的 README（如有）和本索引。
3. 不要删除历史文档来“保持整洁”；用状态标注区分当前、历史和规划。
4. 规划中的字段、路由、状态和权限不得写成已实现；引用时注明版本或日期。
5. 涉及安全边界、数据保留、权限和部署的变更，同时更新 `docs/architecture/` 与相关运维手册。
