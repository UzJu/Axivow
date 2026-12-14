# Axivow 文档索引

> 这里是 `docs/` 的总入口。当前实现状态以代码、各模块 README 和根 [README](../README.md) 的当前状态段为准。

## 快速入口

| 想做什么 | 先看 |
| --- | --- |
| 了解产品是什么、有哪些能力 | [产品功能展示](product/axivow-product-guide.md) |
| 按步骤操作控制台 | [管理员操作手册](product/axivow-admin-guide.md) |
| 从零部署 Control Plane、更新维护与 Agent 签名 | [部署与维护手册](operations/production-deployment.md) |
| 了解 Control Plane 架构 | [自托管容器部署架构](architecture/deployment.md)、[Docker 部署操作](../deployments/docker/README.md) |
| 安装、升级、卸载端点 Agent | [Agent 人工验收](operations/agent-manual-test.md)、[Agent 升级计划操作与运维](operations/agent-rollout.md) |
| 运维 Gateway / Sandbox | [Gateway Runbook](operations/gateway-runbook.md)、[Sandbox Runtime 运维](operations/sandbox-runtime.md) |
| 参与开发或多人协作 | [开发与协作约定](architecture/development-workflow.md)、[根 CLAUDE.md](../CLAUDE.md) |
| 看性能证据 | [性能报告](product/axivow-performance-report.md) |

## 产品（`product/`）

- [产品文档索引](product/README.md)
- [Axivow 产品功能展示](product/axivow-product-guide.md)：带 2026-12 真实控制台截图的功能导览。
- [Axivow 管理员操作手册](product/axivow-admin-guide.md)：按任务组织的控制台操作、端点接入、检测处置、Gateway 与排障。
- [端点探针与 AI 网关性能报告](product/axivow-performance-report.md)（含 [HTML 版](product/axivow-performance-report.html)与 [2026-11 证据归档](product/evidence/2026-11-performance/README.md)）。

## 架构（`architecture/`）

- [自托管容器部署架构](architecture/deployment.md)：服务拓扑、镜像、网络/TLS、Secret、升级与备份。
- [开发与协作约定](architecture/development-workflow.md)：文件所有权、接口先行、多人/多 Agent 协作。

## 运维（`operations/`）

- [Endpoint Agent 手动验收指南](operations/agent-manual-test.md)：三平台安装、权限、升级/卸载与探针行为。
- [Agent 升级计划操作与运维手册](operations/agent-rollout.md)：控制台创建向导、批次推进、暂停中止、计划级回滚、状态/错误码与演练。
- [Agent 探针验证运行手册](operations/agent-verification-runbook.md)
- [DeepSeek Harness 三平台验收](operations/dsh-vm-acceptance.md)
- [AI Security Gateway Runbook](operations/gateway-runbook.md)：Bundle/LKG、凭证、KEK 与排障。
- [部署与维护手册](operations/production-deployment.md)：从零首次部署、日常更新/备份/恢复、Agent 签名场景（未签名、macOS 本机自签名、rcodesign）与 macOS FDA 授权。
- [Sandbox Runtime 运维手册](operations/sandbox-runtime.md)：节点准备、Worker、故障处理与扩容。
- [Sandbox Runtime 迁移、升级与回滚](operations/sandbox-migration-rollback.md)
- [Sandbox Runtime 回滚演练记录](operations/sandbox-rollback-drill.md)

## 维护约定

1. 新产品能力优先更新对应模块 README 和本索引。
2. 新增文档放在对应目录，并同步更新该目录的 README（如有）和本索引。
3. 规划中的字段、路由、状态和权限不得写成已实现；引用时注明版本或日期。
4. 涉及安全边界、数据保留、权限和部署的变更，同时更新 `docs/architecture/` 与相关运维手册。
