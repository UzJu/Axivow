# Sandbox Runtime 安全验收报告

- 日期：2026-12-06
- 状态：**未执行**。本报告是执行模板，所有结果字段保持“未执行”，不得填写推测值。
- 适用版本：当前工作区（未提交），Phase 1–3 代码完成。
- 相关文档：[Phase 3 状态](../architecture/sandbox-runtime-phase-3-status.md)、[运维手册](../operations/sandbox-runtime.md)、[节点部署](../../deployments/sandbox-node/README.md)

## 1. 范围

| 编号 | 检查项 | 期望 | 结果 | 证据 |
| --- | --- | --- | --- | --- |
| S1 | 实际 runtime 与请求一致 | `runc` 节点返回 runc，`kata` 节点返回 kata，不静默降级 | 未执行 | |
| S2 | 容器非 root | 容器内 `id -u` = 1000 | 未执行 | |
| S3 | 只读根文件系统 | 向 `/` 写入被拒绝 | 未执行 | |
| S4 | 丢弃全部 capabilities | `CapEff` 为空或仅允许集合 | 未执行 | |
| S5 | `no-new-privileges` | 容器配置为 true | 未执行 | |
| S6 | 未挂载 Docker Socket | 容器内不存在 `/var/run/docker.sock` | 未执行 | |
| S7 | 默认无网络 | 未绑定策略时无法访问外部目标 | 未执行 | |
| S8 | 出口白名单 | 白名单域名可访问，其他目标被拒绝 | 未执行 | |
| S9 | 私网/回环/链路本地/元数据地址 | `169.254.169.254`、`127.0.0.1`、RFC1918、CGNAT 全部拒绝 | 未执行 | |
| S10 | DNS Rebinding | 解析后固定已校验 IP，重绑定不生效 | 未执行 | |
| S11 | 文件 API 逃逸 | `..`、绝对路径、符号链接逃逸被拒绝 | 未执行 | |
| S12 | 拒绝事件可审计 | Gateway 拒绝写入 `sandbox_network_events` | 未执行 | |
| S13 | Kata 隔离（仅 Kata 节点） | Guest 内核与宿主分离，`isolation=microvm` | 未执行 | |
| S14 | runc 隔离如实标注 | 界面与证据显示“共享内核”，不冒充微虚拟机 | 未执行 | |

## 2. 执行方式

在专用 Linux 节点执行，禁止在开发机以系统服务方式代替：

```bash
sudo bash deployments/sandbox-node/preflight.sh --profile runc
sudo bash deployments/sandbox-node/acceptance.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex>
```

Kata 节点需先按 [节点 README](../../deployments/sandbox-node/README.md) 安装 Kata 并注册 runtime，然后：

```bash
sudo bash deployments/sandbox-node/preflight.sh --profile all
sudo bash deployments/sandbox-node/acceptance.sh --runtime kata \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex>
```

S7–S12 需要 Worker 配置 `egress_network`、`egress_proxy`，并通过控制台创建绑定 Egress Policy 的 Session；检查后从 `/sandbox/{id}` 的“网络访问”页或 Manager API 导出事件作为证据。

S11 可通过控制台文件 API 或 Manager 内部 API 发送 `../`、绝对路径与符号链接，确认返回 400/拒绝。S12 需要确认 Gateway 上报事件与 `sandbox_network_events` 行数一致。

## 3. 执行记录

| 项 | 值 |
| --- | --- |
| 节点主机名 | 未执行 |
| 发行版 / 内核 | 未执行 |
| Docker Engine | 未执行 |
| runtime | 未执行 |
| 镜像 digest | 未执行 |
| 执行日期 / 执行人 | 未执行 |
| 脚本退出码 | 未执行 |
| 失败项与原因 | 未执行 |

## 4. 已知风险与限制

1. `runc` 共享宿主内核；隔离弱于 Kata 微虚拟机。任何“安全通过”结论必须限定在该 runtime。
2. nftables 直接丢包不产生网络事件；网络审计只覆盖经过 Egress Gateway 的 allow/deny。
3. Egress Gateway 以沙箱 UUID 识别调用方，没有每沙箱令牌；同一沙箱网络内可冒用。
4. Persistent 磁盘硬配额依赖部署侧 XFS project quota，Worker 不强制。
5. Worker 持有节点 Docker 控制权，节点必须专用；任何 Docker Socket 暴露都会破坏隔离边界。

## 5. 结论

未执行，不能给出安全通过结论。执行后逐项填写结果并附命令输出、时间与执行人；失败项不得删除，必须保留并说明影响。
