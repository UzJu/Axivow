# Sandbox Runtime 运维手册

## 组件与边界

| 组件 | 部署位置 | 职责 |
| --- | --- | --- |
| `axivow-backend` / `axivow-worker` | Control Plane | 通过 mTLS 调用 Manager；不再本地执行不可信内容 |
| `axivow-sandbox-manager` | 独立节点或控制面旁路 | `sandbox` schema 唯一写者、调度、生命周期、对账、Egress 策略 |
| `axivow-sandbox-worker` | 专用 Linux Docker 节点 | 创建/执行/销毁容器，持有该节点 Docker 控制权 |
| `axivow-egress-gateway` | 沙箱内部网络 | 默认拒绝的出站 HTTP/CONNECT 代理，按沙箱策略放行 |

不可信内容只在 Sandbox Worker 节点执行。API、Worker、Manager、Gateway 均不得挂载 `/var/run/docker.sock`。

## 运行时与默认值

- 默认 `runtime=runc`：普通 Docker 容器，与宿主共享内核。界面、证据和审计必须标注“共享内核”。
- 可选 `runtime=kata`：需要 Kata Containers、QEMU 与 `/dev/kvm`；Provider 需支持嵌套虚拟化或使用裸金属。
- 请求的 runtime 没有匹配节点时直接失败，不自动降级。
- Backend `sandbox.runc_enabled` 默认 `true`；设为 `false` 可强制 Kata，但必须确保存在 Kata Worker。

## 配置与证书

严格 YAML，未知字段启动失败；不从环境变量读取配置。

- Manager：`configs/sandbox-manager.yaml`
- Worker：`configs/sandbox-worker.yaml`
- Gateway：`configs/egress-gateway.yaml`
- Backend：`configs/backend.yaml` 的 `sandbox` 段

内部链路全部使用 TLS 1.3 mTLS：
1. Backend → Manager（客户端证书）
2. Manager → Worker（Manager 客户端证书 + Worker 服务端证书）
3. Gateway → Manager（Gateway 客户端证书，用于按沙箱查询出站策略）

证书私钥不得写入 YAML；配置只能引用受控文件路径。

## 部署顺序

1. 启动 Backend API/Worker 应用数据库迁移，创建 `sandbox` schema。
2. 在节点执行 `sudo bash deployments/sandbox-node/preflight.sh --profile runc`（Kata 节点先按 [节点 README](../../deployments/sandbox-node/README.md) 安装 Kata，再用 `--profile all`）。
3. 部署 Manager，确认 `/healthz` 可用。
4. 部署 Worker；Worker 校验 runtime 与节点容量后注册并心跳。
5. 需要出站时部署 Egress Gateway（`axivow-egress-gateway.service`），并在 Worker 配置 `egress_network`、`egress_proxy`。
6. 控制台 `/sandbox` 创建 Session/Persistent，`/sandbox/workers` 查看节点，`/sandbox/egress` 管理策略。

节点资产：Manager、Worker、Gateway 各有 systemd 单元；Kata 节点使用 `install-kata.sh` 安装并注册 runtime `kata`，runc 节点只需预装 Docker。详细清单见 [节点部署 README](../../deployments/sandbox-node/README.md)。

Manager 必须在 Backend 迁移完成后启动，否则因 `sandbox.sandboxes` 不存在而拒绝启动。

## 出站网络

### 默认拒绝

未绑定策略的沙箱使用 `--network=none`。绑定策略后：

1. Worker 将容器接入仅包含 Egress Gateway 的内部网络，并注入 `HTTP_PROXY`/`HTTPS_PROXY`。
2. Worker 在容器网络命名空间内用 nftables 建立 `output policy drop`，只放行回环、Docker DNS（127.0.0.11:53）和 Gateway 的 `IP:port`。
3. Gateway 从 `Proxy-Authorization`（用户名）或 URL userinfo 读取沙箱 ID，向 Manager 查询该沙箱绑定的策略。
4. Gateway 先做域名/端口白名单匹配，再解析 DNS 并拒绝 loopback、私网、链路本地、CGNAT 与云元数据地址；实际拨号使用已校验的 IP，降低 DNS rebinding 风险。
5. 策略查询失败、策略被删除或沙箱 ID 缺失时一律拒绝，不回退到全局放行。

静态 `policies` 仍保留为未配置 Manager 时的兜底；生产建议配置 `manager`，让策略以控制台/数据库为准。

### 限制

- 容器内应用必须遵守代理环境变量；不遵守代理的进程受 nftables 限制，只能访问 Gateway。
- nftables 规则依赖节点安装 `nft` 与 `nsenter`；缺失时 Worker 创建沙箱失败，不会带病运行。
- 策略主机只支持域名与 IPv4，通配符仅允许 `*.` 前缀。
- Gateway 通过 mTLS 向 Manager 上报每次 allow/deny 决策，写入 `sandbox_network_events`；上报失败只影响审计完整性，不改变已做出的放行/拒绝决定。

## 指标

三个进程都暴露 Prometheus 文本格式：

| 端点 | 指标 |
| --- | --- |
| Manager `GET /metrics` | `axivow_sandbox_manager_sandboxes{type,state}`、`..._workers{state}`、`..._worker_active`、`..._worker_capacity` |
| Worker `GET /metrics` | `axivow_sandbox_worker_active`、`..._exec_total{result}`、`..._runtime_verify_total{result}`、`..._runtime_info`、`..._last_heartbeat_seconds` |
| Gateway `GET /metrics` | `axivow_sandbox_egress_requests_total{decision}`、`..._policies` |

Manager 与 Worker 的指标走既有 mTLS 监听，抓取端必须提供客户端证书；Gateway 的监听位于沙箱内部网络，应通过网络策略限制抓取来源。查询失败返回 503，不输出全 0 伪装成功。

## 验收与性能

在专用 Linux 节点执行，均要求真实镜像 digest：

```bash
sudo bash deployments/sandbox-node/acceptance.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex>
sudo bash deployments/sandbox-node/perf.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex> --iterations 20
```

验收检查：runtime 注册、实际 runtime、只读根、非 root、cap-drop、无 Docker Socket、只读写入拒绝。Kata 额外检查 `/dev/kvm`。性能脚本输出 create/exec/destroy 的 p50/p95/max，仅作为节点基线，不是容量承诺。

## 升级、回滚与保留

- 升级与回滚流程、数据兼容和排空检查见 [sandbox-migration-rollback.md](sandbox-migration-rollback.md)；演练记录见 [sandbox-rollback-drill.md](sandbox-rollback-drill.md)（当前未执行）。
- 升级顺序：Manager → Worker → Gateway → Backend；Schema 迁移只前进。
- 二进制与配置按版本归档；回滚使用上一版本二进制和同一份已迁移数据库，禁止回滚到已删除的 `axivow-sandbox-runner`。
- Session 空闲后停止；Persistent 停止/启动保留节点本地工作区，必须回到原 Worker。`workspace_mb` 记录在沙箱与配额统计中；实际磁盘上限由节点存储策略（如 XFS project quota）保证，Worker 的 bind mount 本身不做硬配额。
- 执行记录、网络事件、生命周期事件按 Manager `retention` 配置清理；Persistent 工作区删除需显式销毁沙箱。

## 未在本仓库验证的内容

- 本环境没有专用 Linux/KVM 节点，验收脚本与性能脚本未在真实节点执行；安全与性能报告保持“未执行”，见 [安全报告](../security/sandbox-runtime-security-report.md)、[性能报告](../performance/sandbox-runtime-performance-report.md)。
- `runc` 逃逸、内核兼容性与 Kata 微虚拟机隔离强度需在目标发行版/内核上单独验证。
- 出站策略查询与逐连接 allow/deny 上报已接通；上报失败不会回滚代理决策，审计缺口需通过 Gateway/Manager 日志排查。
- 各 Phase 的逐项状态见 [Phase 1](../architecture/sandbox-runtime-phase-1-status.md)、[Phase 2](../architecture/sandbox-runtime-phase-2-status.md)、[Phase 3](../architecture/sandbox-runtime-phase-3-status.md) 状态记录。
