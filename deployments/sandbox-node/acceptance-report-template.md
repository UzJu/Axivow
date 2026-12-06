# Sandbox 节点验收报告（模板）

## 节点信息

| 项 | 值 |
| --- | --- |
| 节点主机名 | |
| 发行版 / 内核 | |
| 架构 | |
| Docker Engine | |
| runtime | `runc` / `kata` |
| Kata / QEMU（Kata 节点） | |
| 测试镜像 digest | |
| 执行日期 / 执行人 | |

## 安全验收

运行：

```bash
sudo bash deployments/sandbox-node/acceptance.sh --runtime <runtime> --image <image>@sha256:<digest>
```

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| runtime 注册 | | |
| 实际 runtime 与请求一致 | | |
| 只读根文件系统 | | |
| 非 root（uid=1000） | | |
| cap-drop=ALL | | |
| 未挂载 Docker Socket | | |
| 只读根写入被拒绝 | | |
| 出站策略（如启用） | | |

脚本退出码：____；失败项说明：____

## 性能基线

运行：

```bash
sudo bash deployments/sandbox-node/perf.sh --runtime <runtime> --image <image>@sha256:<digest> --iterations 20
```

| 指标 | create ms | exec ms | destroy ms |
| --- | --- | --- | --- |
| min | | | |
| p50 | | | |
| p95 | | | |
| max | | | |

结论仅适用于该节点规格与镜像，不作为容量承诺。

## 结论

- [ ] 通过，可投入该 runtime 的沙箱任务
- [ ] 有条件通过（列明限制）
- [ ] 不通过（列明原因）

限制与后续项：____
