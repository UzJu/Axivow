# Sandbox Runtime Phase 2 状态记录

- 日期：2026-12-06
- 结论：**代码完成、真实验收阻塞**。Session/Persistent、文件 API、Egress 的策略与执行链路已接通，但未在真实 Linux 节点验证，Phase 2 不能标记完成。
- 对应计划：[Phase 2 实施计划](../superpowers/plans/2026-12-05-sandbox-runtime-phase-2-session-egress.md)
- 前置状态：[Phase 1 状态](sandbox-runtime-phase-1-status.md)

## 已实现

| 能力 | 位置 |
| --- | --- |
| Session/Persistent 类型与状态迁移 | `backend/internal/sandbox/protocol/`、`backend/internal/sandbox/manager/state.go` |
| Session 空闲回收（停止容器并保留工作区） | `backend/internal/sandbox/manager/lifecycle.go`、`backend/internal/storage/postgres/sandbox_runtime.go` |
| Persistent 停止/启动，固定回原 Worker | `backend/internal/sandbox/manager/lifecycle.go` |
| 工作区、文件列表/读写、原子写与哈希 | `backend/internal/sandbox/worker/workspace.go`、`backend/internal/sandbox/worker/executor.go` |
| 路径逃逸与符号链接拒绝 | 同上，测试见 `workspace_test.go` |
| 每沙箱独立 netns + nftables 默认拒绝 | `backend/internal/sandbox/netd/netd.go` |
| Egress Gateway 白名单、SSRF/私网拒绝、DNS Rebinding 防护 | `backend/internal/sandbox/egress/egress.go` |
| Gateway → Manager 动态策略查询与 allow/deny 上报 | `backend/internal/sandbox/egress/source.go`、`backend/internal/sandbox/manager/egress.go` |
| 出口策略 CRUD（Backend → Manager → 前端） | `backend/internal/transport/http/sandbox_egress.go`、`frontend/src/pages/sandbox/egress.tsx` |
| 控制台文件、网络事件、stop/start/exec | `frontend/src/pages/sandbox/detail.tsx` |

## 验收矩阵

| 项 | 本地证据 | 结论 |
| --- | --- | --- |
| Session 多次 exec | Manager/Worker 单元测试 | 本地通过；真实节点未执行 |
| Session 空闲回收 | 存储层 `ReapIdleSessions` 与 Manager 对账逻辑 | 本地通过；真实节点未执行。当前行为是“停止容器、状态置 stopped、保留工作区”，不做自动销毁与磁盘清理 |
| Persistent 停止/启动与工作区保留 | Manager 生命周期测试 | 本地通过；真实节点未执行 |
| Kata/runc 创建与调度 | 调度与 runtime 能力单元测试 | 本地通过；真实节点未执行；runc 必须标注共享内核 |
| 文件 API 路径逃逸/符号链接/超限 | `workspace_test.go` | 本地通过；真实节点未执行 |
| 元数据、RFC1918、回环访问 | Egress 单元测试 | 本地通过；真实节点未执行 |
| DNS Rebinding/SSRF | Egress 单元测试 | 本地通过；真实节点未执行 |
| IPv6 默认拒绝 | nftables 规则包含默认 drop | 规则已实现；真实节点未执行 |
| 磁盘/并发配额 | Worker 并发参数、Manager 组织配额 | 磁盘硬配额未由 Worker 强制，依赖部署侧 XFS project quota |
| 网络与文件事件审计 | `sandbox_network_events`、Gateway 上报 | 部分覆盖：只记录经过 Gateway 的 allow/deny；nftables 直接丢包不产生事件 |
| Agent 会话自动映射 | 不在本阶段范围 | 未接入（范围外） |

## 真实节点验收命令

```bash
sudo bash deployments/sandbox-node/acceptance.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex>
sudo bash deployments/sandbox-node/perf.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex> --iterations 20
```

Session/Persistent、文件与 Egress 的端到端用例需要在装有 Worker 的节点上，通过控制台 API 或 Manager API 手工执行并留证；本仓库暂未提供计划中的 `test/sandbox/` Go 套件，这是与计划的偏差。

## 已知限制

1. Egress Gateway 以沙箱 UUID 识别调用方（`Proxy-Authorization` 用户名或 URL userinfo），没有每沙箱令牌；同一沙箱网络内的进程可冒用该 UUID。
2. Session 空闲后只停止容器并保留工作区，没有自动删除；长期运行会累积节点磁盘。
3. Persistent 工作区磁盘硬配额由部署侧存储策略保证，Worker 本身不强制块级上限。
4. nftables 拒绝没有日志事件，网络审计只覆盖经过 Gateway 的请求。

## 结论

Phase 2 代码链路完成，本地单元测试通过；计划要求的真实节点 Session/Persistent/文件/Egress 验收未执行。按计划完成定义，Phase 2 状态为“阻塞”，不得标记通过。
