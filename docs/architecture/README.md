# 架构文档

架构决策记录放在本目录。建议每份记录说明背景、决定、备选方案和影响。当前目录与依赖约定见根目录 [CLAUDE.md](../../CLAUDE.md)。

- [前端技术栈决策](frontend-stack.md)：React、TypeScript、Vite、Ant Design 及控制台部署边界。其中 Vite 为历史选型（未落地）；当前控制台实现为 Umi Max v4 + antd 6 + npm，见 [`frontend/README.md`](../../frontend/README.md)；前端开发约定见 [`frontend/CLAUDE.md`](../../frontend/CLAUDE.md)。
- [Backend 与 Agent 技术栈](backend-stack.md)：Go Endpoint Agent、Go Control Plane、通信协议、存储与目录边界。该文档为历史选型 + 当前实现对照；当前后端事实以 [`backend/README.md`](../../backend/README.md) 的当前状态段和代码为准。
- [Agent 分发与 Claude Code 首批 adapter 设计](agent-distribution-and-hooks.md)：通用 Agent adapter 边界、OS/Go 最大兼容基线、安装升级卸载、Skill 内容数据边界和首批 Claude Code Settings Hooks/Mods 设计。
- [开发与协作约定](development-workflow.md)：模块文件所有权、多人/多 Agent 协作、接口先行与 YAML 配置强制规则。
- [自托管容器部署架构](deployment.md)：Docker Compose 服务拓扑、镜像、网络/Secret 边界、升级、备份和 Skill 沙箱部署。
- [Skill Sandbox 现状审计](sandbox-runtime-audit.md)：现有 gVisor Runner、Docker 调用点、队列/证据/API/前端/部署事实与能力缺口。
- [Sandbox Runtime 架构设计（Docker + Kata）](sandbox-runtime-architecture.md)：Manager/Worker/Egress Gateway、三种 Sandbox 模式、状态机、隔离/网络/配额/审计、API、数据模型、前端与迁移回滚。
- [Sandbox Runtime Phase 1 实施计划](../superpowers/plans/2026-12-05-sandbox-runtime-phase-1-foundation.md)：Manager/Worker、Task Sandbox、Kata 强制校验、执行后端切换、Sandbox 列表/详情。
- [Sandbox Runtime Phase 2 实施计划](../superpowers/plans/2026-12-05-sandbox-runtime-phase-2-session-egress.md)：Session/Persistent、文件 API、netd、Egress Gateway、控制台文件/网络页签。
- [Sandbox Runtime Phase 3 实施计划](../superpowers/plans/2026-12-05-sandbox-runtime-phase-3-console-acceptance.md)：Skill 检测页运行环境、Worker/Egress 页面、指标、安全/性能验收与回滚演练。
- [首阶段功能实现细节索引](phase-1-implementation-details.md)：跨任务数据路径、共用约束及 Task 1–8 详细设计导航；每项计划各有独立实现文档。
- [OpenClaw Adapter Hooks 契约](openclaw-adapter-hooks.md)：事件目录、桥接信封、决策输出、权限门控、安装机制与实机验证结论。
- [DeepSeek Harness Adapter 接入契约](deepseek-harness-adapter-hooks.md)：Cordis bundle 接入、事件目录、单调 guard、fail-open/fail_closed、bundle 安装与未验证边界。
- [运行时 AI 语义全链路检测架构](runtime-detection-architecture.md)：事实层、会话图、语义状态、多家族 finding、完整性格、语义污点、metadata-only critic 与业内算法取舍。
- [运行时 AI 语义全链路检测实施状态](runtime-detection-implementation-status.md)：D0/D1/D2 落地组件、配置、真实模型回放和专用 VM 证据，以及仍未验证的边界。
- 当前实现状态以各模块 README（[`agent/README.md`](../../agent/README.md) 与 [`backend/README.md`](../../backend/README.md) 的当前状态段、[`frontend/README.md`](../../frontend/README.md)）及代码为准；根目录与模块 `CLAUDE.md` 只承载通用和模块级约束。不将规划中的能力当作已交付能力。
