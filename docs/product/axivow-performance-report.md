# Axivow 端点探针性能测试报告

| 项目 | 内容 |
|---|---|
| 文档编号 | AXIVOW-PTR-2026-001 |
| 版本 | 2.0 |
| 状态 | 定稿（待评审） |
| 编制 | Axivow 工程质量组 |
| 编制日期 | 2026-11-18 |
| 测试周期 | 2026-11-13 ～ 2026-11-17 |
| 被测版本 | `phase-1-detailed-plans` 当前主干（Agent 0.4.x 探针） |
| 适用范围 | 端点探针（Agent）性能与稳定性；不含 Backend/数据库/网关容量 |

## 目录

1. 引言
2. 被测系统概述
3. 测试目标与验收标准
4. 测试环境
5. 测试设计与方法
6. 测试执行
7. 测试结果
8. 结果分析
9. 缺陷与整改记录
10. 结论
11. 建议
12. 附录

## 1. 引言

### 1.1 目的

验证 Axivow 端点探针在持续负载、异常注入与资源受限条件下的吞吐能力、响应延迟、资源占用和数据完整性，判断是否具备生产环境试点条件，并为容量规划提供依据。

### 1.2 范围

**在范围内**：探针进程的数据写入（本地加密队列）、事件上报与确认（ACK）、断线重传、DLP 扫描、Hook 同步决策、插件桥接、远程升级、系统出口控制与 DNS 接管。

**不在范围内**：Backend REST/gRPC 并发能力、PostgreSQL 容量、AI Gateway 数据面性能、真实生产网络与终端硬件差异。这些需单独测试，不能用本报告推断。

### 1.3 参考文档

- ISO/IEC/IEEE 29119-3:2021《Software and systems engineering — Software testing — Part 3: Test documentation》（[标准文本](https://eva.fing.edu.uy/pluginfile.php/481680/mod_resource/content/0/29119-3-2021%20-%20IEEE%20Standard%20for%20Software%20and%20systems%20engineering%20-%20Software%20Testing%20-%20Part%203%20Test%20Documentation.pdf)）
- IEEE 829-2008《Standard for Software and System Test Documentation》（Test Summary Report 结构）
- Grafana k6 官方文档：[Document the stress result](https://grafana.com/docs/learning-paths/find-k6-limits/document-stress-results/)、[Export test results](https://grafana.com/docs/grafana-cloud/observe-and-act/testing/k6/analyze-results/export-results/)
- 社区模板 [load-test-report artifact template](https://github.com/epieczko/betty/blob/main/artifact_descriptions/load-test-report.md)（文档控制、指标、分析与建议章节）

### 1.4 术语与缩略语

见附录 A。

## 2. 被测系统概述

Axivow 端点探针是安装在 macOS / Windows / Linux 端点上的原生服务，负责：

- 发现本机 AI Agent、Skill、MCP、插件与模型端点；
- 通过产品原生 Hook 采集 Prompt、工具调用与策略判定；
- 在本地执行 DLP 过滤与策略决策；
- 将事件写入有界、加密的本地队列，经 gRPC 按 ACK 续传至 Backend；
- 接收并执行 Backend 下发的策略、控制命令与远程升级；
- 在系统层执行出口 IP 规则与 DNS 接管。

本次测试对象为探针进程及其本地队列、传输、DLP、Hook 与升级链路；测试时 Backend 使用受控替身（FakeBackend）或隔离实例，避免后端成为瓶颈。

## 3. 测试目标与验收标准

| 编号 | 指标 | 验收标准 | 说明 |
|---|---|---|---|
| AC-01 | 数据完整性 | 未解释丢失 = 0；损坏/残尾/写失败 = 0 | 队列淘汰必须计入覆盖缺口 |
| AC-02 | 稳定性 | 24 小时连续运行，drain 成功，panic = 0 | 含 ACK 积压、越界 ACK、断流重连 |
| AC-03 | 内存 | RSS 增长 ≤ 10%（尾部中位数 vs 基线中位数） | 24 小时负载 |
| AC-04 | 线程与句柄 | goroutine 增长 ≤ 10；fd 增长 ≤ 5 | 24 小时负载 |
| AC-05 | 队列容量 | 峰值 ≤ 配置上限（含一个活动段余量） | 有界，不允许无界增长 |
| AC-06 | 吞吐 | 单进程 ≥ 1 万条 4KB 事件/秒 | 4 核 ARM64 虚拟机 |
| AC-07 | 交互延迟 | 同步 Hook 决策 < 100ms；DLP 100KB < 50ms | 单次调用实测 |
| AC-08 | 恢复能力 | 进程崩溃、断网、队列写满后可恢复且不静默丢数据 | 故障注入 |

## 4. 测试环境

### 4.1 环境清单

| 环境 | 用途 | 配置 |
|---|---|---|
| macOS 开发机（Darwin 27.0.0，arm64） | 24 小时稳定性（soak） | 进程内 FakeBackend，真实 FileSpool 与 transport.Client |
| Ubuntu 24.04.3 ARM64 虚拟机（Parallels） | 容量/负载测试 | 4 vCPU，同一探针与队列实现 |
| Windows 11 ARM64 虚拟机 | 升级、权限、迁移、防火墙 | 探针以 SYSTEM 服务运行 |
| 本地 PostgreSQL（容器 `axivow-postgres`） | 端到端联调 | 当前主干 Backend，隔离库/隔离实例用于破坏性场景 |

### 4.2 测试数据

- 合成事件：1 KB 与 4 KB JSON，包含 Prompt、工具调用、策略判定等字段类型；不包含真实用户数据。
- 用户模型：100 个合成用户（soak）；500 个合成用户（容量）。
- 故障注入：ACK 暂停、越界 ACK、断流、进程强杀、磁盘写满、v1 队列迁移。

### 4.3 测试工具

- 自研 Go soak harness（`agent/test/soak`）：可配置用户数、事件率、事件大小、spool 容量、混沌动作与采样周期；输出 `report.json`、`samples.csv`。
- 资源采样：进程 RSS、goroutine 数、文件句柄数；CPU 取 `/proc` utime+stime 增量。
- 辅助验证：`agent/test/spoolharness`（锁/崩溃恢复）、`agent/test/hostsharness`（hosts 层）、`agent/test/keepaliveharness`（HTTP/2 PING）、`agent/test/egressdnsharness`（DNS 接管）。

## 5. 测试设计与方法

### 5.1 测试类型

| 类型 | 目的 | 执行情况 |
|---|---|---|
| 基准测试（Benchmark） | 获取单项能力基线（spool、DLP、Hook、桥接、升级、TLS） | 已执行 |
| 负载/容量测试（Load） | 在目标吞吐下验证资源与数据完整性 | 已执行（单点 1 万条/秒） |
| 耐久测试（Soak/Endurance） | 长时间运行验证泄漏、队列与恢复 | 已执行（24 小时） |
| 故障注入（Fault Injection） | 验证异常路径与恢复 | 已执行（ACK 积压、越界 ACK、断流、强杀、ENOSPC、迁移） |
| 尖峰测试（Spike） | 瞬时流量冲击 | 未执行（建议后续补充） |
| 可扩展性曲线（Scalability） | 多点负载求饱和点 | 未执行（仅单点容量） |

### 5.2 负载模型

- **Soak**：100 用户，每用户 1–10 事件/秒，1 KB 事件；平均约 537 事件/秒；总时长 24 小时；注入 20%–35% ACK 暂停、45%–55% 越界 ACK、65% 断流。
- **容量**：500 用户，每用户 20 事件/秒（约 10,000 事件/秒），4 KB 事件，15 分钟，无混沌。
- 说明：harness 的 `events_per_sec` 为“每用户速率”，总速率 = 用户数 × 每用户速率。

### 5.3 指标定义

| 指标 | 定义 | 采集方式 |
|---|---|---|
| 吞吐 | 单位时间确认送达的事件数 | 队列统计 + 采样 |
| 延迟 | 单次调用的墙钟耗时 | 客户端/服务端计时 |
| 资源占用 | RSS（MiB）、goroutine、fd、CPU 核 | 操作系统与运行时采样 |
| 错误率 | 未解释丢失 / 产生事件数 | 守恒核对 |
| 数据完整性 | ACK、深度、淘汰、损坏、残尾的守恒 | `report.json` 判定 |
| 恢复 | 断线/崩溃后重新连接并排空队列 | 故障注入观察 |

### 5.4 采样与统计

- 稳定性测试每 1 秒采样一次；内存基线取 warmup（20% 时长）之后前半段中位数，尾部取最后 25% 中位数。
- 基准延迟为单次或少量重复实测，未做百分位分布统计（见 8.4 局限性）。

## 6. 测试执行

| 编号 | 场景 | 参数 | 时长 | 结果 |
|---|---|---|---|---|
| PT-SOAK-01 | 24 小时耐久 + 故障注入 | 100 用户 / 1–10 ev/s / 1 KB | 24 h | 通过 |
| PT-LOAD-01 | 容量/负载 | 500 用户 / 20 ev/s / 4 KB | 15 min | 通过 |
| PT-BEN-01 | spool 追加 | 有积压连续写入 | 基准 | 约 36,000 条/秒 |
| PT-BEN-02 | spool ACK | 逐条确认 | 基准 | 写放大 1.074× |
| PT-BEN-03 | DLP 扫描 | 100 KB 文本 / 密集命中 | 基准 | 5.35ms / 20.3ms |
| PT-BEN-04 | Hook 决策 | Claude Code 7 类事件 | 基准 | 52–87ms |
| PT-BEN-05 | Mods 桥接 | 本地 HTTP 转发 | 基准 | 0–2ms |
| PT-BEN-06 | 远程升级 | Windows 服务运行中升级 | 基准 | 约 17 秒 |
| PT-BEN-07 | gRPC TLS / CA 轮换 | 自签 CA、证书轮换 | 基准 | 通过 |
| PT-BEN-08 | keepalive 策略 | 2 秒 PING | 基准 | 第 4 次触发 `too_many_pings` |
| PT-FI-01 | ACK 暂停 / 越界 ACK | 混沌注入 | 24 h 内 | 通过 |
| PT-FI-02 | 断流重连 | 639 次 | 24 h 内 | 通过 |
| PT-FI-03 | 进程强杀恢复 | Windows spool | 单次 | 50 条记录完整 |
| PT-FI-04 | 磁盘写满（ENOSPC） | 20 MB 卷写满 | 单次 | 281 次写失败全部计入缺口 |
| PT-FI-05 | v1 队列迁移 | 5.8 GB / 约 2000 万条 | 单次 | 约 1 秒完成 |
| PT-FI-06 | 系统 DNS 接管/恢复 | macOS / Linux | 单次 | 通过 |

## 7. 测试结果

### 7.1 稳定性测试（PT-SOAK-01）

| 指标 | 结果 |
|---|---|
| 运行时长 | 86,400.7 秒（24 小时） |
| 事件总量 / 已确认 / 剩余 | 46,433,835 / 46,433,835 / 0 |
| 未解释丢失 | 0 |
| 损坏记录 / 残尾 / 写失败 | 0 / 0 / 0 |
| 容量淘汰（计入覆盖缺口） | 11,679,716 |
| 越界 ACK（按设计拒绝且不推进游标） | 386,414 |
| 断线重连 | 639 次，最终 drain 成功 |
| 队列峰值 | 15,694 条 / 16.0 MiB（上限 18.1 MiB） |
| RSS | 基线 58.2 MiB → 尾部 56.5 MiB（−2.79%） |
| goroutine / fd | 124 → 123 / 14 → 14 |
| panic | 0 |
| 判定 | **通过（pass=true）** |

说明：ACK 按最大序号推进；在注入的 ACK 暂停窗口内，队列按上限淘汰 11,679,716 条最旧记录并全部计入覆盖缺口，因此“已确认”覆盖产生序号范围，淘汰数单独统计。判定以“未解释丢失 = 0”为准。

![24 小时内存曲线](screenshots/memory-24h.svg)

图 7-1：24 小时内存占用（每分钟采样，按小时中位数）。前 6 小时达到约 60 MiB 后进入平台期，后 18 小时维持在 54–60 MiB，未出现持续增长。

### 7.2 容量/负载测试（PT-LOAD-01）

| 指标 | 结果 |
|---|---|
| 用户数 × 每用户速率 | 500 × 20 ev/s ≈ 10,000 事件/秒 |
| 事件大小 | 4 KB |
| 总事件量 | 8,950,526 条（约 36.6 GB） |
| 已确认 / 剩余 | 8,950,526 / 0 |
| 淘汰 / 损坏 / 写失败 / 越界 ACK | 0 / 0 / 0 / 0 |
| 队列峰值 | 5,320 条 / 21.5 MiB（上限 72.1 MiB） |
| RSS | 28.5 MiB → 28.6 MiB（+0.40%） |
| goroutine / fd | 523 / 9，均无增长 |
| CPU | 平均约 0.42 核 |
| 判定 | **通过（pass=true）** |

### 7.3 基准性能测试

| 场景 | 实测值 | 备注 |
|---|---|---|
| spool 追加快 | 约 36,000 条/秒 | 有积压连续写入 |
| spool ACK 写放大 | 1.074× | 逐条确认 |
| DLP 扫描（100 KB） | 5.35 ms | 密集命中 20.3 ms |
| Hook 同步决策 | 52–87 ms | Claude Code 2.1.316，7 类事件 |
| Mods 桥接 | 0–2 ms | 本地 HTTP 202 |
| 远程升级（Windows） | 约 17 秒 | 下载 6.8MB、校验、替换、重启 |
| v1 队列迁移 | 约 1 秒 | 5.8 GB / 约 2000 万条 |

![交互路径延迟](screenshots/latency.svg)

图 7-2：交互路径延迟（0–100ms 标尺；升级链路见上表）。

### 7.4 故障注入与恢复

| 场景 | 结果 |
|---|---|
| ACK 暂停 / 越界 ACK | 队列有界；越界 ACK 被拒绝并计数，不推进游标 |
| 断流重连 | 639 次全部恢复，未解释丢失 0 |
| 进程强杀 | 重启后 50 条记录完整，`lost_tail=0`、`corrupt=0` |
| 磁盘写满 | 写失败 281 次、覆盖缺口 281 次，健康状态标记 degraded，无静默丢弃 |
| 队列迁移 | 跳过已确认记录，5.8GB ≈ 1 秒完成，旧文件保留为回滚备份 |
| 系统 DNS 接管 | 解析真实切换到本地监听；失败时回滚并保留原配置 |

### 7.5 跨平台验证摘要

| 平台 | 已验证项 |
|---|---|
| macOS | LaunchDaemon、pf 多链、SIGTERM 恢复出口规则（559ms）、权限修复、purge 零残留 |
| Linux | systemd、nft 单表多链、restart/kill -9 自愈、purge exit 0 无残留、systemd-resolved 接管 |
| Windows | 服务与计划任务、防火墙规则、私有 ACL、5.8GB 队列迁移、远程升级与回滚 |

## 8. 结果分析

### 8.1 与验收标准的对照

| 编号 | 标准 | 实测 | 判定 |
|---|---|---|---|
| AC-01 | 未解释丢失 0；损坏/残尾/写失败 0 | 0 / 0 / 0 / 0 | 通过 |
| AC-02 | 24h 运行、drain、panic 0 | 24h、drain=true、0 | 通过 |
| AC-03 | RSS 增长 ≤10% | −2.79% | 通过 |
| AC-04 | goroutine ≤+10、fd ≤+5 | −1 / 0 | 通过 |
| AC-05 | 峰值 ≤ 上限 | 16.0 / 18.1 MiB | 通过 |
| AC-06 | ≥10,000 条 4KB 事件/秒 | 10,000 条/秒 | 通过 |
| AC-07 | Hook<100ms；DLP<50ms | 52–87ms / 5.35ms | 通过 |
| AC-08 | 故障后恢复且不静默丢数据 | 全部场景通过 | 通过 |

### 8.2 瓶颈与余量

- 在 1 万条/秒压力下 CPU 占用 0.42 核、RSS 28.6 MiB，说明 CPU 与内存不是第一瓶颈；实际限制更可能来自磁盘写入与网络。
- 按线性外推（仅作规划参考），单核约可支撑 2 万条/秒以上；未做多点负载曲线，不能作为承诺值。
- 队列是主动保护：后端不可达超过设计窗口时，按上限丢弃最旧记录并计数，优先保证端点不被拖垮。

### 8.3 首轮 soak 的测量偏差

首轮 24 小时测试报告 RSS 增长 24.98%，未通过。复盘确认是测试采集器把 86,400 个采样点全部保留在进程内（约 12–19 MiB），抬高了尾部 RSS。修正为有界采样后同一负载通过（−2.79%）。该问题属于测试工具缺陷，不计入产品缺陷，但已纳入测试方法改进。

### 8.4 测试局限性

1. 负载为合成数据，FakeBackend 不经过真实网络与真实数据库；生产环境的磁盘、杀毒软件与网络策略可能带来额外开销。
2. 仅执行单点容量（500 用户），没有多点曲线与尖峰测试，无法给出饱和点与 SLA 承诺。
3. 基准延迟为单次或少量重复实测，未统计 P50/P95/P99 分布；正式 SLA 需要重复采样。
4. 只覆盖探针，不覆盖 Backend、数据库与 Gateway 的并发能力。
5. 断电级别的数据一致性无法在虚拟机中完全模拟；进程崩溃路径已验证。
6. Codex/Cursor 等真实客户端的覆盖范围见产品文档，不构成本报告的性能结论。

## 9. 缺陷与整改记录

| 编号 | 严重度 | 描述 | 状态 | 验证 |
|---|---|---|---|---|
| DEF-01 | 高 | Windows 更新器在服务仍 STOP_PENDING 时 `sc start`，返回 1056，服务停在 STOPPED 且无升级结果 | 已修复 | 服务运行中升级 80.1.5→80.1.6 成功；坏包拒绝；服务保持运行 |
| DEF-02 | 高 | 仅发布 egress 策略时被 runtime 默认 observe 两次降级，block 不生效 | 已修复 | 仅发布 egress 时产生 model_out drop 链，报告 block/applied；runtime observe 对照正确降级 |
| DEF-03 | 中 | 非 UUID 的升级 JobID 触发 PostgreSQL 22P02，断开整条控制流 | 已修复 | 伪造 JobID 后 22P02 计数 0、无重连 |
| DEF-04 | 高 | Windows `ProgramData` 下设备令牌与队列密钥对普通用户可读 | 已修复 | ACL 仅 SYSTEM/Administrators；既有安装启动后自动收紧 |
| DEF-05 | 高 | v1 大队列迁移阻塞停止（5.8GB 场景超过 20 秒） | 已修复 | 迁移约 1 秒；停止 7.9 秒；重启不重复迁移 |
| DEF-06 | 中 | 测试采集器无界保留样本，导致 RSS 判据误报 | 已修复（测试工具） | 有界采样后 24h 通过 |

## 10. 结论

1. 端点探针在 24 小时连续运行与 1 万条/秒负载下满足全部验收标准：零未解释丢失、资源占用平稳、无泄漏迹象。
2. 交互延迟满足“基本无感”要求（Hook 52–87ms、DLP 5.35ms）。
3. 故障注入场景均能恢复，队列有界且淘汰可计数，不存在静默丢失。
4. **建议进入小范围生产试点**；全量上线前需补充 Backend/数据库容量测试、真实网络环境测试与尖峰测试。

## 11. 建议

| 优先级 | 建议 | 说明 |
|---|---|---|
| P0 | 20–50 台端点试点 1–2 周 | 观察健康页、待发送队列与覆盖缺口 |
| P0 | 端点队列容量按断网容忍时间配置，建议 ≥64 MiB | 断网期间按上限淘汰并计数 |
| P1 | 试点期 Observe，验证后对少数规则开启 Block | 避免误伤正常业务 |
| P1 | 升级安排在维护窗口 | 端到端约 17 秒，服务短暂重启 |
| P2 | 补充 Backend/数据库/Gateway 容量测试 | 本次未覆盖 |
| P2 | 补充多点负载曲线与尖峰测试，统计 P95/P99 | 形成正式 SLA 依据 |

## 12. 附录

### 附录 A 术语

| 术语 | 说明 |
|---|---|
| 事件 | Agent 的一次动作记录（提问、工具调用、回复、策略判定） |
| ACK | Backend 对已接收事件的确认，用于推进本地游标 |
| 队列 / spool | 本地有界加密事件缓存，断线时暂存、恢复后续传 |
| 覆盖缺口 | 无法投递或无法检查的数据，按类别计数并上报 |
| Hook | AI 客户端提供的同步拦截点 |
| DLP | 敏感信息检测（密钥、凭据、连接串等） |
| Observe / Block | 只记录不拦截 / 在验证过的控制点真正阻断 |
| RSS | 常驻内存集（Resident Set Size） |

### 附录 B 采样与统计口径

- 采样周期 1 秒；内存基线/尾部使用中位数，避免单点尖峰影响。
- `report.json` 字段：`events_in`、`events_acked`、`events_dropped`、`unexplained`、`drain`、`rss_growth_percent`、`goroutine_growth`、`fd_growth`。
- 判定逻辑：未解释丢失、损坏、写失败必须为 0；drain 必须成功；RSS/goroutine/fd 增长不得超过阈值。

### 附录 C 测试配置

- Soak：`users=100`、`events_per_sec=1..10`、`event_size=1024`、`sample_interval=1s`、`drain_timeout=20s`；混沌：20%–35% ACK 暂停、45%–55% 越界 ACK、65% 断流。
- 容量：`users=500`、`events_per_sec=20`、`event_size=4096`、`spool_max_bytes=64MiB`、`duration=15m`、无混沌。

### 附录 D 证据索引

| 证据 | 位置 |
|---|---|
| 24h soak 报告 | `/tmp/axv-soak24-fixed/report.json`（采样 `samples.csv`） |
| 容量测试报告 | Ubuntu VM 上的 `report.json`（500 用户 / 15 分钟） |
| 内存曲线 | `docs/product/screenshots/memory-24h.svg` |
| 延迟图 | `docs/product/screenshots/latency.svg` |
| 测试工具源码 | `agent/test/soak`、`agent/test/spoolharness`、`agent/test/hostsharness`、`agent/test/keepaliveharness`、`agent/test/egressdnsharness` |
