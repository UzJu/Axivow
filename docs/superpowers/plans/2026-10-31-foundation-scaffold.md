# Axivow Foundation Scaffold Implementation Plan

这是基础开发脚手架的历史实施计划，不是后续产品/部署范围的规范；容器化基线现由[自托管容器部署架构](../../architecture/deployment.md)定义。当前 Frontend 因执行环境无法访问 npm registry，依赖 lockfile 和生产构建仍待网络可用后完成。

## 已确认设计基线

- 保持根目录单一 Go module；Agent 与 Backend 独立入口、独立职责，通过 `api/` 契约通信。
- Agent 提供产品无关 adapter 契约，首批 Claude Code adapter 与 Mods 资源单独放置；不实现业务采集/阻断。
- Backend 是模块化单体，API Server 与 Worker 分进程；通用 Agent 字段不绑定 Claude Code。
- Frontend 是 pnpm workspace：Console、API Client、共享 UI；页面不得把 Claude Code 事件字段当通用模型。
- 本任务建立可编译/构建的最小骨架和开发指引，不落地资产、策略、存储、gRPC、DLP 等业务实现。

## 实施任务

1. Agent：建立入口、生命周期装配、通用 adapter/types/registry、Claude Code adapter 占位、平台与 Mods 资源目录；更新 Agent README/CLAUDE 指引。
2. Backend：建立 API 与 Worker 入口、模块边界、标准库 HTTP health handler、YAML 配置装配和 `CLAUDE.md` 一致性约定。
3. Frontend：建立 pnpm workspace、Vite/React Console、API Client 与共享 UI 包的最小可运行入口；新增 lockfile（如依赖可解析）。
4. 全仓：同步根级目录图、Makefile 和 README；核对通用 Agent 约束没有被 Claude Code 首批实现覆盖。

## 验收

- `go build` 能构建 Agent、Backend API、Backend Worker。
- 前端生产构建可运行；若本机依赖或网络无法提供，报告具体阻塞，不伪称构建通过。
- 所有四个作用域 `CLAUDE.md` 与实际目录和边界一致。
- 不运行自动化测试；不新增占位业务测试。
