# Sandbox Runtime 性能报告

- 日期：2026-12-06
- 状态：**未执行，无真实数据**。本文不包含任何推测或填充的时延数字。
- 相关文档：[Phase 3 状态](../architecture/sandbox-runtime-phase-3-status.md)、[运维手册](../operations/sandbox-runtime.md)

## 1. 测试方法

`deployments/sandbox-node/perf.sh` 在专用 Linux 节点上按顺序执行 create → exec → destroy，输出每次迭代耗时与 p50/p95/max：

```bash
sudo bash deployments/sandbox-node/perf.sh --runtime runc \
  --image registry.example/axivow/sandbox-eval@sha256:<64hex> --iterations 20
```

Kata 节点将 `--runtime` 改为 `kata`。脚本要求固定 digest 镜像；结果只适用于该节点规格、内核与镜像，不作为容量承诺。

## 2. 环境记录

| 项 | 值 |
| --- | --- |
| 节点主机名 | 未执行 |
| CPU / 内存 | 未执行 |
| 存储类型 | 未执行 |
| 发行版 / 内核 | 未执行 |
| Docker Engine | 未执行 |
| runtime | 未执行 |
| Kata / QEMU 版本（Kata 节点） | 未执行 |
| 镜像 digest | 未执行 |
| 迭代次数 | 未执行 |
| 执行日期 / 执行人 | 未执行 |

## 3. 结果

| 指标 | create ms | exec ms | destroy ms |
| --- | --- | --- | --- |
| min | 未采集 | 未采集 | 未采集 |
| p50 | 未采集 | 未采集 | 未采集 |
| p95 | 未采集 | 未采集 | 未采集 |
| max | 未采集 | 未采集 | 未采集 |

## 4. 覆盖缺口

当前脚本只测顺序单沙箱路径，以下项目没有测试数据：

- 并发创建/执行下的时延与失败率
- 镜像首次拉取与本地缓存两种冷/热启动
- Session/Persistent 的工作区挂载与文件上传/下载吞吐
- Egress Gateway 代理吞吐与并发连接
- Kata 启动开销与 Guest 内存占用

需要容量承诺时，应在目标节点补齐上述场景并单独记录，不能把本报告的空表当作通过。

## 5. 结论

未执行。没有可用于容量规划的性能数据。
