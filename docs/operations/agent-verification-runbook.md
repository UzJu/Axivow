# Agent 探针验证运行手册

本手册对应 W7 验证基础设施：分层测试矩阵、故障注入、基准门禁、健康快照与 CI。
目标是用可重复的 L0/L1 测试证明 W1–W6 修复，而不是依赖人工观察。

## 1. 环境前提

- Go 工具链由 `go.mod` 决定（`go 1.26.0` + `toolchain go1.26.10`）；`actions/setup-go@v5`
  使用 `go-version-file: go.mod`，不在 workflow 硬编码版本。
- L0/L1 单元与竞态测试可在开发机执行；**禁止**在开发机安装 Agent、注册 LaunchDaemon/systemd
  或修改系统级配置。涉及真实安装、服务注册、Hook/Mods 的验证全部在专用虚拟机执行。
- VM 地址、账号和排查命令维护在 `CLAUDE.local.md`（不入库）。凭据不得写入本手册、CI 文件或日志。
- 基准门禁只在固定 runner（标签 `self-hosted, linux, x64, axivow-bench`）执行；GitHub hosted
  runner 结果不可比，不做阻断。
- 不引入新的 Go module 依赖。`benchstat` 是可选外部工具：
  `go install golang.org/x/perf/cmd/benchstat@latest`，不写入 `go.mod`。

## 2. 常用命令

| 命令 | 作用 | 说明 |
| --- | --- | --- |
| `make test-agent` | Agent 单元测试 | `go test -short -count=1 -timeout 15m ./agent/...` |
| `make test-agent-race` | 竞态门禁 | `scripts/ci/agent-race.sh`，`CGO_ENABLED=1` |
| `make bench-agent` | 基准门禁 | `scripts/ci/agent-bench.sh`，`-count=10 -benchtime=200ms` |
| `make bench-agent-baseline` | 重取基线 | 仅在固定 runner 人工确认后提交基线 |
| `make soak-agent-short` | 短 soak + 混沌 | 默认 90s；`SOAK_ARGS=-soak-duration=60s` 覆盖时长，输出 `out/agent-soak/` |
| `go test -count=1 ./agent/internal/testkit/... ./agent/internal/runtime/observe/...` | 验证基础设施自测 | 无外部依赖 |

`make test` / `make check` 保持原样，避免改变其他模块的既有入口。

## 3. testkit 契约

`agent/internal/testkit` 只允许被 `*_test.go` 引用，生产路径分别使用 `OSFS`、
`SystemClock`、`OSExec`。

| 类型 | 用途 |
| --- | --- |
| `FS` / `File` / `OSFS` | 文件操作窄接口与生产实现 |
| `FaultFS` | 唯一故障引擎：torn write、ENOSPC、只读、rename/sync/truncate 失败 |
| `SpoolFS` | 适配 W1 `spool.fileOps` 的句柄集合（`AppendHandle`/`ReadHandle`/`TempHandle`） |
| `Clock` / `SystemClock` / `FakeClock` | 可推进的逻辑时钟，`Advance` 触发 timer/ticker |
| `Exec` / `OSExec` / `FakeExec` | 平台命令替换与命令序列断言 |
| `StartProcess` / `Kill9` / `WaitExit` | 跨进程与 kill -9 测试 |
| `backend.Start` / `Behavior` | bufconn 假 Backend，ACK 模式 `MaxSeq`/`Contiguous`/`AckNone`/`AckReject`/`AckBeyondNext`/`MaxSeqWithGap` |
| `eventgen.User` / `StreamN` | 确定性合成事件（唯一 `event_id`、user/session 归属、目标大小） |

### 3.1 与 W1 `spool.fileOps` 的唯一适配层

Go 不允许外部包实现返回未导出接口（`spool.appendFile`/`readFile`/`tempFile`）的方法，
因此 `testkit.SpoolFS` 返回具体句柄类型，**不能**直接满足 `spool.fileOps`。适配器必须由
`agent/internal/spool` 包内的测试持有，例如：

```go
// agent/internal/spool/fakefs_test.go —— W1 所有
type faultFS struct{ inner *testkit.SpoolFS }

func (f *faultFS) OpenAppend(path string) (appendFile, error) { return f.inner.OpenAppend(path) }
func (f *faultFS) OpenRead(path string) (readFile, error)     { return f.inner.OpenRead(path) }
func (f *faultFS) CreateTemp(dir, pattern string) (tempFile, error) {
	return f.inner.CreateTemp(dir, pattern)
}
// 其余 MkdirAll/Rename/Remove/ReadDir/Stat/SyncDir 直接转调。

var _ fileOps = (*faultFS)(nil)
```

`testkit` 不导入 `spool`，避免 import cycle；W1 的 `fakefs_test.go` 不应再保留第二套
短写/ENOSPC 模拟。`testkit/spoolfs_test.go` 用同形接口断言句柄方法集。

## 4. 健康快照 `axivow.agent_health/v1`

实现位于 `agent/internal/runtime/observe`。

- `Write(path, Snapshot)`：先 `Validate`，再 0600 临时文件 `tmp+fsync+rename` 原子替换；
  rename 失败保留旧文件，不产生半截 JSON。
- `Read(path)`：解析 JSON；不自动校验，便于诊断不完整快照。
- `Validate()`：拒绝 schema 不匹配、PID<=0、`collected_at` 零值。计数单调性不做断言。

字段归属（冻结后不得另建同名或不同语义计数器）：

| 字段 | 归属 | 含义 |
| --- | --- | --- |
| `spool_appended` / `spool_acked` / `spool_dropped` / `spool_write_errors` / `spool_corrupt_records` / `events_enqueued` | W1 | spool 写入与生命周期 |
| `events_sent` / `events_acked` / `transport_reconnects` / `unauthenticated_retry` | W4 | 传输层发送、ACK、重连与认证失败重试 |
| `dlp_scanned` / `dlp_hits` / `dlp_truncated` | W3 | 本地 DLP |
| `hook_decisions` / `hook_fallbacks` / `hook_timeouts` / `helper_restarts` | W2 | Hook 预算、fallback 与 helper 生命周期 |
| `coverage_gaps` | W6 | 覆盖缺口（淘汰/损坏/拒绝的不可投递事件） |
| `spool_depth` / `spool_bytes` | W6 | 即时队列深度与磁盘字节 |

生产路径：daemon 每 30 秒写 `state.health_file`，并输出一条同字段的 `agent_health`
结构化日志。心跳 proto 的 `SpoolDepth`/`LastAckedSequence` 不变。

- 路径：`state.health_file` 为空时推导为 `<policy_cache_file 所在目录>/health.json`；
  两者都为空时不写文件，只记一条 warn。
- 首次启动立即写一次，之后按 30 秒 ticker 写入；写入走
  `CreateTemp → fsync → rename`，失败只 warn，不影响事件、策略与控制流。
- `healthy=false` 时 `reasons` 至少给出：`spool_unclean_shutdown`、
  `spool_write_failed`、`spool_corrupt_records`、`spool_capacity_dropped`、
  `transport_degraded`（控制流断开/重连中）或 `config_missing`（配置文件已不可读）。

采集来源（不得另建同名计数器）：

| 字段 | 来源 |
| --- | --- |
| `spool_depth` / `spool_bytes` | `spool.Stats().Depth/Bytes` |
| `spool_appended` / `events_enqueued` | `spool.Stats().NextSequence - 1` |
| `spool_acked` / `events_acked` | `spool.Stats().LastAcked` |
| `spool_dropped` / `spool_write_errors` / `spool_corrupt_records` | `CapacityDropped` / `WriteFailed` / `CorruptRetired` |
| `coverage_gaps` | 上述缺口加上 `LostTail`、`AckRejected` 的合计 |
| `transport_reconnects` | daemon 包装控制流 runner，第 2 次及以后的 `Run` 计一次 |
| `hook_*` / `dlp_*` / `helper_restarts` | helper/CLI 进程本地计数，daemon 当前不可读，固定为 0 |

### 4.1 维护清理器

`runMaintenance` 在 `App.Run` 启动：先立即执行一次 `cleanupOnce`，之后按
`runtime.maintenance_interval_seconds`（默认 600，范围 60–86400）周期执行。清理对象包括
每用户 `sessions/` 记录（TTL 与每用户上限）、daemon run map、egress DNS 缓存和
Skill 上传缓存。失败通过覆盖缺口事件上报，不静默。

### 4.2 卸载（purge）顺序

本地 `axivow-agent purge` 与远程 uninstall 共用 `app.Purge`，固定顺序：

1. 停止并删除系统服务；
2. **恢复主机网络**（防火墙/DNS/代理/PAC/hosts/托管配置）；
3. 删除每用户 helper 单元/计划任务；
4. 撤销产品集成（Hook/Mods/插件）；
5. 删除白名单内的每用户 Axivow 文件；
6. 删除机器级状态（身份、policy cache、队列、事件 spool、`/run/axivow` handoff）；
7. 删除二进制与安装目录；
8. 校验残留。

远程 uninstall 由 daemon 自身执行：命令结果先回传，延迟 3 秒后再 purge。由于停服务会
终止正在执行 purge 的进程，远程路径把服务移除放到 purge 完成之后；网络恢复仍严格早于
任何文件删除。每一步失败只记录并继续，重复执行幂等。

### 4.3 systemd 单元与 `/run/axivow` handoff

Linux 单元位于 `/etc/systemd/system/axivow-agent.service`，关键限制：

```ini
[Service]
ProtectSystem=strict
ProtectHome=read-only
RuntimeDirectory=axivow
ReadWritePaths=/var/lib/axivow /opt/axivow /etc/axivow
```

`ProtectHome=read-only` 意味着 daemon **不能**写用户 home。daemon 只把两个 loopback
bridge 的 URL/capability 写入机器级 `/run/axivow/<uid>.json`（0600，属主为该用户）；
每用户 helper 以用户身份读取该 handoff，再原子写入自己的 `~/.axivow/mods-bridge.json`
与 `~/.axivow/judge-bridge.json`。per-uid 文件名来自 home 的稳定哈希，不包含明文路径。
daemon 启动 Mods/Judge bridge 后会各重写一次 handoff，确保两个 bridge 都在同一份状态中；
卸载时 `/run/axivow` 作为机器级状态整体清理。

## 5. 基准门禁

- 流程：warmup（100ms，丢弃）→ `-count=10 -benchtime=200ms` → 中位数比较。
- `GOMAXPROCS=4`，默认 `GOGC`，benchmark 内禁止 `b.Parallel`。
- 输出：`out/agent-bench/current.txt`（benchstat 可解析）；基线核验时另写
  `benchstat.txt`。CI 上传整个目录。
- 基线文件：`test/agent/bench/baseline/<goos>-<goarch>-<govern>.txt`。
- 无基线时 report-only（明确告警，不阻断）；有基线时 `ns/op`、`B/op`、`allocs/op`
  中位数回归 >15% 退出 1。
- 绝对目标（Gate A 必须满足）：

| Benchmark | 目标 |
| --- | --- |
| `BenchmarkFileSpoolAppend1KB` | ≤ 1.5ms/op，≤ 3 allocs/op，≤ 3KB/op |
| `BenchmarkFileSpoolPending500` | ≤ 20ms，heap ≤ 4MB |
| `BenchmarkFileSpoolAck1` | ≤ 2ms，写字节 ≤ 8KB |
| `BenchmarkDLP1KB` | ≤ 1.0ms，≤ 8 allocs |
| `BenchmarkDLP100KB` | ≤ 15ms，内存放大 ≤ 5× |
| `BenchmarkDLP1MB` | ≤ 120ms，heap ≤ 5MB，吞吐 ≥ 8MB/s |
| `BenchmarkModsBridge1MB` | ≤ 150ms |
| `BenchmarkFlushBatch500` | ≤ 10ms |
| `BenchmarkEventLoopDrain1000` | ≤ 2s，≥ 500 events/s |
| `BenchmarkHelperHookE2E` | p50 ≤ 25ms，p99 ≤ 60ms |
| `BenchmarkHelperNewSession` | p99 ≤ 20ms |
| `BenchmarkSessionMapSweep100` | ≤ 50ms |
| `BenchmarkDiscoveryCycle100Homes` | ≤ 2s CPU |
| `BenchmarkEventLogReadTail` | heap ≤ 32MB |
| soak `UpgradePeakRSS` | ≤ 256MB |

Go 工具链升级时重取基线，并在 PR 说明主机、CPU、Go 版本与命令。

## 6. CI 工作流

`.github/workflows/agent-verification.yml`：

| Job | Runner | 超时 | 触发 | 内容 |
| --- | --- | --- | --- | --- |
| `agent-unit` | ubuntu/macos/windows-latest | 20m | push/PR | `make test-agent`（无 make 时直接 `go test`） |
| `agent-race` | ubuntu-latest | 25m | push/PR | `make test-agent-race`，上传 `race.json` |
| `agent-bench` | 固定 `axivow-bench` | 45m | push/PR | `make bench-agent`，上传 `out/agent-bench/` |
| `agent-soak-short` | ubuntu-latest | 30m | nightly/manual | `make soak-agent-short`，上传 `out/agent-soak/` |
| `agent-vm-verify` | 自托管 macOS `axivow-vm` | 120m | nightly/manual | `scripts/vm-agent-verify.sh`（runner 需配置 VM 环境变量） |

禁止对断言失败自动重试；仅基础设施错误（runner 掉线、VM 获取失败）可重试一次并标记。

## 7. 失败取证与日志脱敏

- 收集：`out/agent-race/race.json`、`out/agent-bench/current.txt`、失败测试名与
  `go test` 输出尾部、soak 的 `samples.csv`/`report.json`、Agent 日志尾部 200 行。
- 先脱敏再上传或粘贴：删除用户名、home 路径、token、Cookie、API Key、Prompt/Skill 原文。
  只保留完成定位所需的字段与时间。
- 明确区分“检测/观察”“策略决定”“下发确认”“端点实际执行”；无法检查的状态记录为
  unknown，不得当作通过。

## 8. 短 soak（L3 入口）

- `make soak-agent-short` 默认运行 90s，`SOAK_ARGS=-soak-duration=60s` 可覆盖总时长；
  chaos 时间点按百分比折算。
- 实现位于 `agent/test/soak`（必须能导入 `agent/internal/*`）；`test/agent/soak` 是保持
  计划命令路径的入口转发器，配置 `soak-short.yaml` 与说明放在 `test/agent/soak/`。
- 输出：stdout 一行 JSON 摘要，完整 `out/agent-soak/report.json` 与 `samples.csv`。
- 判据：
  - 守恒：`Produced = Acked + Pending + 容量淘汰 + 损坏/残尾/写失败 + 未解释缺口`；
    未解释缺口超过 `Produced × conservation_tolerance`（默认 0.1%）失败；负值（max-seq
    ACK 覆盖已记录缺口）绝对值不得超过已记录缺口总和。
  - 队列字节不超过 `spool_max_bytes + spool_segment_bytes + 64KiB`。
  - 资源增长（总时长 ≥30s 才判定）：warmup 后基线对比，goroutine 增长 >10、
    RSS >10%、FD >5 分别失败；尾部取中位数，避免采样尖峰误判。
  - 进程内 panic、恢复后未在 `drain_timeout` 内排空均失败。
- 混沌：`AckNone` 积压、`AckBeyondNext` 越界 ACK、断流重放；结束恢复 `MaxSeq` 并排空。
- ENOSPC/torn write 由 W1 的 `FaultFS` L1 用例覆盖；soak 使用真实 OSFS，不重复注入。

## 9. VM 验证（L2）

1. 从 `CLAUDE.local.md` 读取 VM 地址与登录方式；凭据不写入任何可提交文件。
2. 执行安装/升级/卸载、LaunchDaemon/systemd 注册、Hook/Mods 接入、事件上报与策略执行。
3. 卸载后确认无 Axivow 自有服务、程序、配置、队列与日志残留；不删除无关用户配置。
4. 失败时如实报告；不得改用开发机本地安装作为替代验证。
5. 自动化入口 `scripts/vm-agent-verify.sh`（只检查，不安装）：
   - 主机/用户通过 `--host`/`--user` 或 `AXIVOW_VM_HOST`/`AXIVOW_VM_USER` 提供；
     密码只允许 `AXIVOW_VM_PASSWORD`（需 `sshpass`）或 ssh-agent/密钥，脚本不含明文。
   - 检查项：`version`、服务/进程、Hook 健康路径、helper 进程、`kill -9` 后
     `restart-timeout`（默认 60s）内重启、健康快照存在且 schema 正确；加 `--purge`
     时再检查 purge 后服务/单元移除与默认路由/DNS 恢复。
   - 输出 `report.json`；退出码 0 通过、1 有 fail、2 无 fail 但有 unknown、3 参数/环境错误。
   - 示例：`AXIVOW_VM_HOST=<vm> AXIVOW_VM_USER=<user> bash scripts/vm-agent-verify.sh
     --output-dir out/vm-verify`。

## 10. 当前局限与偏差

- Go 的 internal 规则不允许 `test/` 下的包导入 `agent/internal/*`。soak 实现因此位于
  `agent/test/soak`，`test/agent/soak` 仅作入口转发；不要在其他 `test/` 包直接 import
  `agent/internal`。
- `scripts/vm-agent-verify.sh` 只做检查与可选 purge，不安装/升级；安装场景仍需人工或
  后续脚本覆盖。
- `agent/internal/observe` 按 W7 任务约定落在 `agent/internal/runtime/observe`，包名仍为
  `observe`。
- `scripts/ci/agent-race.sh` 使用 `CGO_ENABLED=1`：Go 的 `-race` 依赖 cgo，
  计划中的 `CGO_ENABLED=0` 不可执行。
- `make check` 未追加 `test-agent`，避免拉长既有本地入口；CI 单独运行 Agent 门禁。
- 健康快照的 FS 注入通过 `observe` 内部接口 + 测试内薄适配器完成，生产代码不导入
  `testkit`。

## 11. 上线判定表

| Gate | 条件 | 判定依据 |
| --- | --- | --- |
| A | P0 修复 + 绝对基准目标 | P0 测试全绿、bench 绝对目标满足、无新增依赖 |
| B | P1 硬化 | P1 测试全绿、相对基线无 >15% 回归、race 干净 |
| C | 投产 | VM 安装/升级/卸载/egress、24h soak 守恒与无重复、RSS/FD/goroutine 有界 |
