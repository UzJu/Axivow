# Linux nftables egress 真实验证

本目录配合 `scripts/linux-egress-verify.sh`，在 **privileged Linux 容器**内验证 Axivow Agent 的 nftables 出口规则是否真实生效。它不修改生产 Go 代码，只构建并运行一个直接调用 Agent 导出包的探针程序。

## 验证范围

- 覆盖：Linux `agent/internal/platform/egress`（`Compile` / `Apply` / `Restore`）与 `agent/internal/platform/linux/egress.go` 的真实 nftables 行为。
- 覆盖：`GOOS=linux GOARCH=amd64` 的 Agent 二进制可构建。
- 覆盖：单次 nft 事务替换 `inet axivow_egress`、拒绝规则阻断目标 `IP:port`、loopback 保护、`default_action=deny` 兜底、重复 apply 幂等、Restore 清理。
- 覆盖：非 root 与 root 但无 `NET_ADMIN` 时返回 `platform.ErrPermissionDenied`，不伪报成功。
- **未覆盖**：Windows `netsh` 实现未验证；macOS `pf` 实现不在本次范围。真实内核/发行版差异（Debian、RHEL、systemd 环境等）仍需在目标 Linux 上单独确认。
- 验证结论只代表“容器 network namespace 内 nftables 行为”，不代表 Agent 在真实端点上的安装、服务注册与策略下发链路。

## 前置条件

- 宿主机可运行 Docker，且允许 `--privileged` 容器（Docker Desktop、Linux Docker Engine 均可）。
- 宿主机安装 Go（用于交叉编译）与 `jq`（用于报告生成）。
- 容器内能用 `apt-get` 或 `apk` 安装 `nftables`、`curl`、`iproute2`（需要容器网络）。
- Docker Hub 不可达时，用 `--image` 指向可用镜像源，例如：

```bash
scripts/linux-egress-verify.sh \
  --image docker.m.daocloud.io/library/ubuntu:24.04 \
  --output-dir /tmp/axivow-egress-report
```

## 用法

```bash
scripts/linux-egress-verify.sh [--image IMAGE] [--output-dir DIR] [--keep]

# 默认镜像 ubuntu:24.04，报告写到 /tmp/axivow-linux-egress-report-<时间>
scripts/linux-egress-verify.sh

# 保留容器、临时镜像与工作目录便于排查
scripts/linux-egress-verify.sh --keep --output-dir /tmp/egress-report
```

| 参数 | 说明 |
| --- | --- |
| `--image IMAGE` | 容器镜像，默认 `ubuntu:24.04`；镜像内需有 `apt-get` 或 `apk`。 |
| `--output-dir DIR` | JSON 报告、nft 列表快照和构建日志输出目录。 |
| `--keep` | 保留容器、临时镜像与 `mktemp` 工作目录；默认全部清理。 |

退出码：`0` 全部通过；`1` 存在验证失败；`2` 环境 blocker（Docker/nft/NET_ADMIN 不可用）；`3` 参数错误。

## 执行流程

1. Docker 预检，记录 Docker/kernel/arch。
2. `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./agent/cmd/axivow-agent`。
3. 用 `go build -overlay` 把 `egress-probe.go.tmpl` 虚拟注入为 `agent/axivow-egress-probe` 并交叉编译。**不会向仓库落盘 Go 代码**（overlay 仅对本次构建可见）。
4. 启动 `--privileged` 容器，安装 `nftables/curl/iproute2`，检查 `CapEff` 是否包含 `NET_ADMIN`（bit 12），并做 `nft add table`/`delete table` 冒烟。
5. 在容器内启动探针的 mock HTTP 服务（`0.0.0.0:8080`），分别确认 `127.0.0.1:8080` 与容器 `eth0:<ip>:8080` 可达。
6. **场景 A**：`default_action=allow` + 拒绝 `eth0:<ip>:8080/tcp`。断言：
   - `nft list table inet axivow_egress` 含拒绝规则与 loopback accept；
   - `curl` 到 `eth0:<ip>:8080` 超时（drop），`curl` 到 `127.0.0.1:8080` 仍 200；
   - 重复 apply 后表内仍只有一个 `output` 链；
   - `Restore` 后表不存在，`eth0` 连通性恢复。
7. **场景 B**：`default_action=deny` + 无用户规则。断言兜底 `drop` 生效、loopback 仍可用，随后 Restore。
8. **非 root**：`docker exec -u 65534` 运行 apply，预期 exit 3 且 `permission_denied=true`，不创建表。
9. **无 NET_ADMIN**：`docker commit` 临时镜像后以 `--cap-drop=ALL --network=none` 运行 apply，预期 exit 3 且 `permission_denied=true`。
10. 最终确认无残留表，删除容器（`--keep` 时保留），写 JSON 报告。

所有 nftables 修改都在容器自己的 network namespace 内；脚本不使用 `--network=host`，不会触碰宿主防火墙。

## 报告

`--output-dir` 下主要文件：

| 文件 | 内容 |
| --- | --- |
| `report.json` | 汇总报告（schema `axivow.linux-egress-verify/v1`） |
| `steps.jsonl` | 逐步骤原始记录 |
| `nft-plan-a.txt` / `nft-default-deny.txt` | `nft list table inet axivow_egress` 快照 |
| `build-agent.log` / `build-probe.log` | 构建日志 |
| `container-install.log` / `nft-smoke.log` | 容器与 nft 预检日志 |
| `axivow-agent-linux-amd64` / `axivow-egress-probe-linux-amd64` | 构建产物 |

`report.json` 关键字段：

- `overall`：`pass` / `fail` / `blocked`。
- `steps[]`：`name`、`status`（pass/fail/blocked/skip）、`detail`、`output_excerpt`。
- `blockers[]`：环境 blocker 说明。
- `vm_fallback_commands[]`：Docker 环境无法验证时，在真实 Linux VM 上执行的等价命令。
- `scope`：明确写出 Windows 未验证。

## 探针程序

`egress-probe.go.tmpl` 由脚本复制到临时目录，并通过 Go overlay 映射为仓库内虚拟包后编译。它只调用 Agent 的导出 API：

- `apply`：stdin 读取 `{enabled, default_action, rules[], protected[]}`，调用 `egress.Compile` + `egress.Apply`，输出 JSON；
- `restore`：调用 `egress.Restore`；
- `serve`：提供 mock HTTP 服务用于连通性验证。

退出码：`0` 成功；`3` `errors.Is(err, platform.ErrPermissionDenied)`；`4` 其他失败。

## 环境 blocker 与真实 VM 回退

若脚本返回 `blocked`（Docker 不可用、容器无 `NET_ADMIN`、内核无 nf_tables 等），`report.json` 的 `vm_fallback_commands` 会给出真实 Linux VM 上执行的命令。核心步骤：

```bash
sudo apt-get update && sudo apt-get install -y nftables curl iproute2
sudo install -m 0755 axivow-egress-probe-linux-amd64 /opt/axivow/axivow-egress-probe
sudo /opt/axivow/axivow-egress-probe apply < /tmp/plan.json
sudo nft list table inet axivow_egress
sudo /opt/axivow/axivow-egress-probe restore
```

在真实 VM 上操作前确认：该表名 `axivow_egress` 归 Axivow 独占；不要在承载生产流量且未准备回滚的机器上直接测试 default-deny 场景。

## 安全与限制

- 容器以 `--privileged` 运行，仅用于隔离测试；不要在日常开发容器中复用该参数。
- 不使用宿主网络命名空间，不修改宿主防火墙，不写入真实用户配置。
- 不采集或打印任何凭据。
- 结果只证明本容器内核上的 nftables 行为；不同发行版、内核版本、容器运行时（containerd、Podman）与 SELinux/AppArmor 策略仍需单独验证。
