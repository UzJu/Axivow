# Sandbox 节点部署

Manager 与 Worker 是独立进程，不部署在 Control Plane Compose 主机。Manager 负责 `sandbox` schema、调度、心跳与对账；Worker 只在自己的 Docker 节点创建容器。

## 运行时选择

- 默认 `runc`：普通 Docker 容器，适用于普通 Linux ECS；与其他容器共享宿主内核，隔离弱于微虚拟机。
- 可选 `kata`：需要 Kata Containers、QEMU 与 `/dev/kvm`；Provider 需支持嵌套虚拟化或使用裸金属。
- 节点可以同时启用 `runtimes: ["runc", "kata"]`，但请求的 runtime 不可用时直接失败，不自动降级。

## 节点准备

```bash
sudo bash deployments/sandbox-node/preflight.sh --profile runc
```

Kata 节点先安装 Kata Containers，再注册 Docker runtime：

```bash
sudo bash deployments/sandbox-node/install-kata.sh --version 3.12.0 --sha256 <64hex>
# 若 /etc/docker/daemon.json 不存在，可追加 --write-daemon-json；
# 已存在时脚本只打印需要合并的 runtime 片段，不覆盖现有配置。
sudo systemctl restart docker
sudo bash deployments/sandbox-node/preflight.sh --profile all
```

runtime 名称必须是 `kata`，与 `configs/sandbox-worker.yaml` 的 `runtimes` 一致；示例见 [`daemon.json.example`](daemon.json.example)。`install-kata.sh` 需要显式提供安装包 SHA-256，不做无校验下载。该脚本尚未在真实节点验证，首次使用应在可重置的测试节点执行。

磁盘工作区建议挂载到 `/var/lib/axivow/sandboxes`，Session/Persistent 使用同一节点本地路径；Persistent 停止/启动必须回到原 Worker。节点必须专用，Worker 需要 Docker 控制权与工作区属主修改权限。

## 安装

1. 将 `axivow-sandbox-manager`、`axivow-sandbox-worker`、按需 `axivow-egress-gateway` 安装到 `/usr/local/bin/`。
2. 将配置放到 `/etc/axivow/`，证书和 Secret 引用放到受控目录；YAML 不写密钥原文。
3. 安装 systemd 单元并启动：

```bash
sudo cp deployments/sandbox-node/axivow-sandbox-worker.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now axivow-sandbox-worker
```

Manager 使用 `axivow-sandbox-manager.service`；需要出站代理时使用 `axivow-egress-gateway.service`。

Manager 首次启动前，先启动 Backend API/Worker 应用迁移，否则 Manager 会因 `sandbox` schema 不存在而拒绝启动。

## 横向扩容

新节点使用相同 Worker 版本、不同 `worker_id` 与 `advertise_url` 启动，即自动注册并心跳；Manager 不需静态节点清单，Backend 配置不变。容量为所有在线 Worker 的 `max_sandboxes` 之和。

## 出站网络

默认所有沙箱 `--network=none`。需要出站时，部署 `axivow-egress-gateway`，让 Worker 的 `egress_network` 指向仅能到达网关的内部网络，并配置 `egress_proxy`。Worker 还会在容器 netns 内用 nftables 建立默认拒绝规则，只放行回环、Docker DNS 与 Gateway。Egress Gateway 默认拒绝，按域名/端口白名单允许，并拒绝解析到 loopback、私网、链路本地或云元数据地址的目标。

Gateway 使用 `axivow-egress-gateway.service` 与 `configs/egress-gateway.yaml`；控制台 `/sandbox/egress` 管理策略。Gateway 配置 `manager` 后按沙箱 ID 向 Manager 查询策略，查询失败默认拒绝；未配置 `manager` 时使用 `policies` 静态白名单。

## 验收与性能

```bash
sudo bash deployments/sandbox-node/acceptance.sh --runtime runc --image <image>@sha256:<digest>
sudo bash deployments/sandbox-node/perf.sh --runtime runc --image <image>@sha256:<digest> --iterations 20
```

完整运维说明见 [`docs/operations/sandbox-runtime.md`](../../docs/operations/sandbox-runtime.md)；升级与回滚见 [`docs/operations/sandbox-migration-rollback.md`](../../docs/operations/sandbox-migration-rollback.md)。
