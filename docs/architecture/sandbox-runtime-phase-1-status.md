# Sandbox Runtime Phase 1 状态记录

- 日期：2026-12-06
- 结论：**代码完成；真实节点验收未执行**。本文不把未运行的项目写成通过。
- 对应计划：[Phase 1 实施计划](../superpowers/plans/2026-12-05-sandbox-runtime-phase-1-foundation.md)
- 架构与运维：[sandbox-runtime-architecture.md](sandbox-runtime-architecture.md)、[sandbox-runtime.md](../operations/sandbox-runtime.md)

## 已实现

| 交付物 | 位置 |
| --- | --- |
| Backend Sandbox 配置（Manager 客户端、镜像 digest、runC 开关） | `backend/internal/config/sandbox_runtime.go`、`configs/backend.yaml` |
| 共享协议类型与校验 | `backend/internal/sandbox/protocol/` |
| `sandbox` schema、权限与角色 | `backend/migrations/00123_sandbox_runtime.sql`、`backend/internal/identity/rbac.go` |
| PostgreSQL 存储与状态机 | `backend/internal/storage/postgres/sandbox_runtime.go`、`backend/internal/sandbox/manager/` |
| Manager HTTP API（mTLS）与 Worker 客户端 | `backend/internal/sandbox/manager/http.go`、`backend/internal/sandbox/managerclient.go` |
| Worker Task 执行器、运行时校验、评估 Harness | `backend/internal/sandbox/worker/` |
| 三个二进制入口 | `backend/cmd/axivow-sandbox-manager/`、`backend/cmd/axivow-sandbox-worker/`、`backend/cmd/axivow-egress-gateway/` |
| Backend 控制台 API 与 OpenAPI | `backend/internal/transport/http/sandboxes.go`、`api/openapi/axivow.yaml` |
| 前端 Sandbox 列表与详情 | `frontend/src/pages/sandbox/`、`frontend/src/services/axivow/sandboxes.ts` |
| 节点 preflight、systemd 单元、部署说明 | `deployments/sandbox-node/` |
| 旧 Runner 删除 | `backend/internal/sandbox/runner.go`、`server.go`、`client.go`、`configs/sandbox-runner.yaml`、`deployments/sandbox-runner/` 已删除 |

## 与计划的偏差

1. 计划中“Task 固定 Kata、Kata 默认”的描述已被产品决定覆盖：当前默认 `runtime=runc`，`kata` 为显式可选项；`sandbox.runc_enabled=false` 只用于强制 Kata 的部署。
2. 计划中的独立 `axivow-sandbox-netd` 进程未实现。网络规则由 Worker 通过 `nsenter` 在容器 netns 内直接写入 nftables，见 `backend/internal/sandbox/netd/`。回滚检查因此只要求 Manager、Worker、Egress Gateway 三个二进制成套。
3. 验收与性能检查以 `deployments/sandbox-node/acceptance.sh`、`perf.sh` 落地，没有采用计划中的 `test/sandbox/` Go build-tag 套件。

## 本地验证记录

| 命令 | 结果 |
| --- | --- |
| `go build ./backend/cmd/...` | 通过（三个 Sandbox 二进制） |
| `go test ./backend/...` | 通过（含 sandbox manager/worker/egress/netd/metrics、transport/http、storage/postgres） |
| `go vet ./backend/...` | 无输出 |
| `go test ./backend/internal/sandbox/worker` | 通过 |
| 前端 `npm run tsc`、`npm run lint`、`npx antd lint ./src` | 通过（antd lint 仅有既有 `requestErrorConfig.ts` 警告） |
| 前端 `npm run build` | 通过 |
| 前端 `npm run test` | 通过：75 个测试文件、575 项测试 |

## 未验证项

以下项目需要专用 Linux 节点，当前环境（macOS）无法执行：

| 项目 | 所需条件 | 验收方式 |
| --- | --- | --- |
| runc 容器真实创建/执行/销毁 | 预装 Docker 的 Linux 节点 | `acceptance.sh --runtime runc` |
| Kata 微虚拟机创建与 Guest 内核 | Kata + QEMU + `/dev/kvm` | `acceptance.sh --runtime kata` |
| 非 root、只读根、cap-drop、无 Docker Socket | Linux 节点 | `acceptance.sh` 自动检查 |
| 隔离与逃逸测试 | 目标发行版/内核 | 需单独测试并记录 |
| 并发与性能基线 | Linux 节点 | `perf.sh` |
| preflight 与 systemd 单元 | 目标节点 | `preflight.sh` + 实际安装 |

## 节点验收命令

```bash
sudo bash deployments/sandbox-node/preflight.sh --profile runc
sudo bash deployments/sandbox-node/acceptance.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex>
```

Kata 节点将 `--profile` 改为 `all`，`--runtime` 改为 `kata`，并先按 [节点 README](../../deployments/sandbox-node/README.md) 安装 Kata。

## 结论

Phase 1 的代码、配置、API、前端与单元测试已完成；真实 Docker/Kata 执行面尚未验证。按计划“代码完成 ≠ 已验收”的要求，Phase 1 可以进入节点验收阶段，但不能标记为已验收。
