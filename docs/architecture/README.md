# 架构文档

架构决策记录放在本目录。建议每份记录说明背景、决定、备选方案和影响。当前目录与依赖约定见根目录 [CLAUDE.md](../../CLAUDE.md)。

- [前端技术栈决策](frontend-stack.md)：React、TypeScript、Vite、Ant Design 及控制台部署边界。
- [Backend 与 Agent 技术栈](backend-stack.md)：Go Endpoint Agent、Go Control Plane、通信协议、存储与目录边界。
- [Agent 分发与 Claude Code 首批 adapter 设计](agent-distribution-and-hooks.md)：通用 Agent adapter 边界、OS/Go 最大兼容基线、安装升级卸载、Skill 内容数据边界和首批 Claude Code Settings Hooks/Mods 设计。
- [开发与协作约定](development-workflow.md)：模块文件所有权、多人/多 Agent 协作、接口先行与 YAML 配置强制规则。
- [自托管容器部署架构](deployment.md)：Docker Compose 服务拓扑、镜像、网络/Secret 边界、升级、备份和 Skill 沙箱部署。
- [首阶段功能实现细节索引](phase-1-implementation-details.md)：跨任务数据路径、共用约束及 Task 1–8 详细设计导航；每项计划各有独立实现文档。
- [OpenClaw Adapter Hooks 契约](openclaw-adapter-hooks.md)：事件目录、桥接信封、决策输出、权限门控、安装机制与实机验证结论。
- [DeepSeek Harness Adapter 接入契约](deepseek-harness-adapter-hooks.md)：Cordis bundle 接入、事件目录、单调 guard、fail-open/fail_closed、bundle 安装与未验证边界。
- [运行时 AI 语义全链路检测架构](runtime-detection-architecture.md)：事实层、会话图、语义状态、多家族 finding、完整性格、语义污点、metadata-only critic 与业内算法取舍。
- [运行时 AI 语义全链路检测实施状态](runtime-detection-implementation-status.md)：D0/D1/D2 落地组件、配置、真实模型回放和专用 VM 证据，以及仍未验证的边界。
- 当前各进程和前端处于基础脚手架阶段；实际实现状态以模块 README 与对应 `CLAUDE.md` 为准，不将规划中的能力当作已交付能力。
