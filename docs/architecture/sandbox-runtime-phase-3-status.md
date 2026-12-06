# Sandbox Runtime Phase 3 状态记录

- 日期：2026-12-06
- 结论：**控制台与指标代码完成；安全/性能/回滚验收未执行，最终门禁未通过**。
- 对应计划：[Phase 3 实施计划](../superpowers/plans/2026-12-05-sandbox-runtime-phase-3-console-acceptance.md)
- 前置状态：[Phase 1](sandbox-runtime-phase-1-status.md)、[Phase 2](sandbox-runtime-phase-2-status.md)

## 交付物逐项核对

| 交付物 | 证据 | 状态 |
| --- | --- | --- |
| 现状审计 | [sandbox-runtime-audit.md](sandbox-runtime-audit.md) | 已有 |
| 新架构设计 | [sandbox-runtime-architecture.md](sandbox-runtime-architecture.md) | 已有，入口/出口实现偏差见第 6.4 节说明 |
| 新旧差异 | 审计第 9 节、架构第 3/9/13 节 | 已有 |
| 完整代码 | 三个 Phase 的计划与当前工作区 | 已完成（未提交） |
| 节点部署脚本/配置 | `deployments/sandbox-node/`（preflight、acceptance、perf、systemd、Kata 安装） | 已有；未在真实节点执行 |
| Worker 部署文档 | [sandbox-runtime.md](../operations/sandbox-runtime.md) | 已有 |
| Egress 配置方案 | 架构第 6.4 节 + `configs/egress-gateway.yaml` | 已有 |
| API 文档 | `api/openapi/axivow.yaml` | 已有 |
| 前端管理页 | Sandbox 列表/详情、文件/网络、Worker、Egress | 已有 |
| 自动化测试 | 后端单元/集成；前端 Vitest | 本地通过 |
| 安全报告 | [sandbox-runtime-security-report.md](../security/sandbox-runtime-security-report.md) | 模板已建，**未执行** |
| 性能报告 | [sandbox-runtime-performance-report.md](../performance/sandbox-runtime-performance-report.md) | 模板已建，**无真实数据** |
| 迁移/回滚方案 | [sandbox-migration-rollback.md](../operations/sandbox-migration-rollback.md)、`scripts/sandbox-rollback-check.sh` | 已有；脚本仅语法与本地逻辑检查 |
| 回滚演练记录 | [sandbox-rollback-drill.md](../operations/sandbox-rollback-drill.md) | **未执行** |

## 控制台能力

1. Skill 检测页证据扩展：显示 `runtime`、隔离模式（`microvm`/`shared_kernel`）、Guest 内核（Kata）或宿主内核（runc）、Worker、资源使用与销毁状态；缺失字段显示“未上报”，不猜测。
2. Sandbox 详情：状态、运行时、内核、Worker、工作区、网络策略、执行记录、生命周期、网络访问、工作区文件、exec、stop/start/delete。
3. Worker 视图：节点状态、各 runtime、能力、容量、心跳；仅 runc 的节点显示“共享内核、无 microVM”。
4. Egress Policy 页面：域名/IPv4 + 端口白名单的增删改查；私网目标由 Gateway 在运行时拒绝，控制台不能自助放通。
5. 指标：Manager/Worker/Gateway 均提供 Prometheus 文本格式 `/metrics`，标签有界。

## 本地验证记录

| 命令 | 结果 |
| --- | --- |
| `go test ./backend/...` | 通过 |
| `go vet ./backend/...` | 无输出 |
| `go build ./backend/cmd/...` | 通过 |
| 前端 `npm run tsc`、`npm run lint`、`npx antd lint ./src` | 通过（antd lint 仅有既有 `requestErrorConfig.ts` 警告） |
| 前端 `npm run build` | 通过 |
| 前端 `npm run test` | 通过：75 个文件、575 项测试 |
| `bash -n scripts/sandbox-rollback-check.sh` | 通过（脚本检查，不等同实机回滚） |

## 未执行的真实节点项

| 项 | 阻塞原因 | 需要的环境 |
| --- | --- | --- |
| 安全验收矩阵 | 当前只有 macOS 开发机 | 专用 Linux runc 节点；Kata 需 KVM |
| 性能基线（create/exec/destroy） | 同上 | 专用 Linux 节点 + 真实镜像 digest |
| Kata 微虚拟机隔离与逃逸 | 同上 | KVM/裸金属节点 |
| 升级与回滚演练 | 同上 | 至少两个发布版本与测试数据库 |

## 最终门禁

Phase 3 完成定义要求安全矩阵、性能报告、回滚演练和线上迁移均完成并留证。当前这些项目均为“未执行”，因此：

- Phase 1：代码完成，可进入节点验收。
- Phase 2：阻塞，等待真实节点 Session/Persistent/文件/Egress 验收。
- Phase 3：阻塞，等待安全、性能、回滚与迁移证据。

不得把本文的状态描述为“三个 Phase 已全部验收”。
