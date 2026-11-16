# Axivow 端点探针稳定性与性能修复计划（主计划）

> **给执行者：** 本计划是协调层。每个工作流的详细任务、测试代码与命令在对应子方案中；执行任一任务前必须先读该子方案。推荐使用 `superpowers:subagent-driven-development` 逐任务执行并在任务间评审。

**Goal:** 把 `agent/` 探针从"演示可用"修到"可安装在生产服务器上 7x24 运行"：消除静默数据丢失与误拒，把 Hook 延迟、DLP 吞吐、spool 持久化与资源上界压到可验收的量化门槛内。

**Architecture:** 七个工作流按"契约先行、文件所有权隔离、阶段串行/并行混合"组织。Phase 0 冻结 spool Queue、DLP 扫描结果、Hook 预算模型、健康快照、testkit 与配置字段；Phase 1 修 4 组 P0；Phase 2 做 P1 硬化；Phase 3 在专用 VM 上用 24h soak 与安装/升级/卸载闭环做投产判定。协议（`api/`）不变，唯一可能的跨进程变化是 Backend 侧 keepalive 与安装参数，必须由契约任务先确认。

**Tech Stack:** Go 1.26（单一 module）、gRPC/Protobuf、AES-GCM 分段日志、标准库 `regexp`/`regexp/syntax`、systemd/launchd、nftables/pf。前端不涉及。

**Spec:** 本文件 §1–§2 + 七份子方案（§3 工作流索引）。子方案是实现细节的唯一事实来源。

## Global Constraints

- Go 语言版本 `go 1.26.0`，工具链 `go1.26.10`；`gofmt`；`go vet ./agent/...` 必须通过。
- Agent 配置只从 YAML 读取，禁止 `os.Getenv`/环境变量覆盖/dotenv/`${VAR}`；新增字段必须同时更新 Go 类型、严格校验、`configs/agent.yaml` 与 `agent/CLAUDE.md`。
- 优先标准库；不新增第三方依赖。确需新增必须在任务中说明用途、许可证与三平台支持。
- **禁止 git worktree**；所有工作在当前工作目录完成。
- Agent 安装/运行/Hook 实机测试只能在专用 VM（`10.211.55.9`）；开发机只做单元测试、`-race`、benchmark、交叉编译。
- 不可信内容（Skill/Prompt/工具参数/事件正文）不得写入普通日志或测试快照。
- 代码分析优先 `codegraph_explore`；不得用 `sed` 修改文件。
- 每个任务独立提交，提交信息用 `fix(agent): ...` / `test(agent): ...` / `docs(agent): ...`；执行者不跨任务顺手改无关代码。

---

## 1. 背景与当前基线

上轮 6 路只读审查（生命周期、并发、性能、资源、Hook 延迟、部署）的结论：

- **P0-1 FileSpool 静默丢数据**：残尾错位、写失败无 error、损坏短记录 panic、meta 损坏导致崩溃循环（已用临时测试复现）。
- **P0-2 Hook 误拒**：CLI 200ms vs helper 授权 500ms；DLP 100KB 需 82ms 且每事件扫 2–4 遍；helper 离线无条件 deny，忽略 observe/offline/fail_closed（已实测）。
- **P0-3 DLP 吞吐 1.25MB/s**、内存放大 21–31×，Mods 单 worker 被 1MB 事件拖住（已基准实测）。
- **P0-4 gRPC 默认明文**承载 Bearer 令牌，安装脚本不写 `grpc_tls`（代码事实）。
- P1：ACK 全量重写（逐条 ACK 597× 写放大）、append 每条写 meta（82% 耗时）、同一流并发 Send、recvLoop 同步做升级/策略、无 keepalive、purge 不完整、egress 两套共用 nft 表、事件文件仅读者截断等。

当前基线事实（必须在 Phase 0 记录）：

- `TestE2EHermesCLIHooksTest` 在当前工作树**稳定失败**（fail-closed block vs 期望无决策），已独立复跑确认。
- `agent/` 下 **0 个 benchmark**；`FileSpool` 无落盘测试；`test/load` 只覆盖 Gateway。
- 工作树有 80+ 项未提交改动，其中 `agent/internal/egress/`、`app/model_egress.go` 是尚未提交的新子系统；任何涉及它们的改动必须先与该功能作者确认所有权。

## 2. 修复总览

| 序号 | 工作流 | 子方案 | 任务数 | 主要风险 |
|---|---|---|---:|---|
| W1 | spool 持久性、分段日志、ACK 游标、批量读 | [w1-spool](2026-11-13-agent-fix-w1-spool.md) | 13 | 崩溃一致性、v1 迁移 |
| W2 | Hook 预算模型、失败语义、审计、大输入 | [w2-hook-decision](2026-11-13-agent-fix-w2-hook-decision.md) | 11 | 安全姿态变化、客户端差异 |
| W3 | DLP 预过滤、扫描预算、去重 | [w3-dlp](2026-11-13-agent-fix-w3-dlp.md) | 10 | 漏检回归 |
| W4 | 单发送器、接收解耦、keepalive、退避 | [w4-transport](2026-11-13-agent-fix-w4-transport.md) | 10 | Backend 契约、命令时序 |
| W5 | TLS、systemd、purge、egress 协调 | [w5-deploy-egress](2026-11-13-agent-fix-w5-deploy-egress.md) | 12 | 改坏主机网络、卸载误删 |
| W6 | 事件文件轮转、内存上界、TTL、发现增量 | [w6-capacity](2026-11-13-agent-fix-w6-capacity.md) | 10 | 写者/读者竞争 |
| W7 | testkit、故障注入、基准、soak、CI 门槛 | [w7-verification](2026-11-13-agent-fix-w7-verification.md) | 12 | 基准抖动、VM 成本 |

合计 78 个可独立提交的任务。主计划另有 4 个 Phase 0 协调任务，不重复计入。

## 3. 阶段与依赖

```text
Phase 0  契约冻结 + 基线转绿（串行，单一 owner）
  0.1 Hermes E2E 定性 ──► 0.2 配置字段整合 ──► 0.3 接口契约冻结 ──► 0.4 Backend 契约确认
                                                    │
Phase 1  P0 修复（按文件所有权并行）                    ▼
  W1 Task 1–13（spool）        ◄────── 0.3
  W3 Task 1–6（DLP 核心 API）   ◄────── 0.3
  W2 Task 1–6（Hook 预算/语义） ◄── W3 Task 5–6 的 API（可先用 stub 起步，合并前必须替换）
  W5 Task 1–3（TLS）           ◄────── 0.2
  W7 Task 5–7（回归测试，随各流落地）
                     │
Phase 2  P1 硬化（W1 合入后） ▼
  W4 Task 1–10（传输）         ◄── W1 Task 8/9（ReadBatch/Stats/handleAck）
  W3 Task 7–9（调用点去重）     ◄── W2 Task 1–6 完成（同文件顺序）
  W2 Task 7–10（冷启动/缓存/Kilo）
  W6 Task 1–10（容量）         ◄── W1 Task 8、W2 Task 5、W5 Task 7
  W5 Task 4–12（systemd/purge/egress）
                     │
Phase 3  投产判定             ▼
  W7 Task 8–12 + VM 安装/升级/卸载 + 24h soak + Gate C
```

硬依赖（不能颠倒）：

1. `W1 Task 2` → `W7 Task 1`（testkit 适配 `fileOps`）。
2. `W1 Task 7/8/9` → `W4 Task 2/9`、`W6 Task 3`。
3. `W3 Task 5/6` → `W2 Task 3/4/8`（DLP 结果与 coverage）。
4. `W2 Task 1–6` → `W3 Task 7–9`（`helper/tool_authorize.go`、`helper/server.go` 顺序）。
5. `W2 Task 4/5` → `W6 Task 6`（judgment-risk 存储）。
6. `W5 Task 7` → `W6 Task 9`（egress 定时器取消）。
7. `W1` 全部 → `W6 Task 2`（`app/events.go` 先后顺序）。
8. `0.1` 未完成前，不得以“全量测试通过”作为任何 Gate 的依据。

## 4. Phase 0 冻结契约

以下契约一旦冻结，后续任务只能按签名消费；修改需主计划 owner 批准并同步所有消费方。

### 4.1 spool.Queue（W1 Task 7/8）

```go
type Queue interface {
	AppendFunc(build func(seq uint64) []byte) (Event, error)
	Pending(after uint64, limit int) ([]Event, error)          // = ReadBatch(after, limit, 0)
	ReadBatch(after uint64, maxCount int, maxBytes int) (events []Event, nextAfter uint64, err error)
	Ack(through uint64) error                                   // 越界返回 ErrAckOutOfRange，游标不推进、仅计数（Ruling：比夹取安全）
	Retire(seq uint64, reason string) error                     // flush 遇不可解析记录时调用
	Depth() int
	LastAcked() uint64
	NextSequence() uint64
	Dropped() int
	Stats() Stats
	Close() error
}
```

- `ReadBatch` 语义：seq 升序；达 `maxCount` 或下一条会使累计 `len(Data)` 超过 `maxBytes` 即停；首条必返回；`maxCount<=0`/`maxBytes<=0` 不限；`nextAfter` 为最后返回 seq（无返回时等于 `after`）。
- `Stats` 至少包含：`Depth/Bytes/Dropped/WriteFailed/CorruptRetired/AckRejected/Unclean`。
- `Pending` 保留为薄包装，现有调用与测试不改签名。
- 损坏记录：`Pending/ReadBatch` 内部 `Retire` 并计数，不返回 error、不静默。

### 4.2 DLP 扫描结果（W3 Task 5/6）

- 现有导出函数签名不变。
- `DLPResult` 新增 `Scan ScanStats`；`ScanStats` 至少包含：`BytesScanned/BytesSkipped/Truncated fields/NotCollected fields/ScanCount`。
- `Coverage` 只允许 `full | truncated | not_collected | unavailable | pending`；`truncated`/`not_collected` 必须带字段名与原因。
- 扫描上限是**安全不变量常量**，不是可部署配置：`maxScrubStringBytes=64KiB`、`maxScrubLargeStringBytes=128KiB`、`maxScrubTotalBytes=512KiB`（位于 `runtime/dlp_scan.go`）。

### 4.3 Hook 预算模型（W2 Task 1）

以产品客户端 Hook 超时为唯一根，推导三层：

```text
ClientMS    = decision_budget_ms > 0 ? decision_budget_ms : 产品写入的 hook timeout（Claude Code 默认；Kilo 1500ms；Codex/Cursor 10s）
WaitMS      = ClientMS - response_reserve_ms
AuthMS      = min(authorize_max_ms, WaitMS - 内部余量)
ObserveMS   = min(observe_budget_ms, WaitMS)
JudgeMS     = 仅在 sync 开启时分配，且 AuthMS + JudgeMS 严格 < WaitMS
```

- 配置（`runtime.hook`）：`decision_budget_ms`（0=推导，300–60000）、`observe_budget_ms`（200，50–5000）、`authorize_max_ms`（500，50–5000）、`response_reserve_ms`（100，20–2000）、`defer_pid_resolution`（true）。
- 不变量：`WaitMS` 严格小于客户端 timeout；policy 不得再抬升 CLI 等待；超时不伪造“helper 不可用 deny”。

### 4.4 健康快照（W7 Task 4）

`observe.Snapshot`（包 `agent/internal/runtime/observe`）为唯一健康数据源，Schema `axivow.agent_health/v1`：

```go
type Snapshot struct {
	Schema      string    `json:"schema"`
	CollectedAt time.Time `json:"collected_at"`
	PID         int       `json:"pid"`
	Counters    Counters  `json:"counters"`
	SpoolDepth  uint64    `json:"spool_depth"`
	SpoolBytes  uint64    `json:"spool_bytes"`
	Healthy     bool      `json:"healthy"`
	Reasons     []string  `json:"reasons,omitempty"`
}

type Counters struct {
	SpoolAppended, SpoolAcked, SpoolDropped, SpoolWriteErrors, SpoolCorruptRecords uint64
	EventsEnqueued, EventsSent, EventsAcked                                        uint64
	DLPScanned, DLPHits, DLPTruncated                                              uint64
	HookDecisions, HookFallbacks, HookTimeouts, HelperRestarts                     uint64
	TransportReconnects, UnauthenticatedRetry, CoverageGaps                        uint64
}
```

- 写入：`Write(path, Snapshot)`，0600，tmp+fsync+rename；每 30s 与心跳同周期写 `state.health_file` 并输出一条 `agent_health` 结构化日志。
- 计数归属：W1 `Spool*`；W2 `Hook*`/`HelperRestarts`；W3 `DLP*`；W4 `EventsSent`/`TransportReconnects`/`UnauthenticatedRetry`；W6 `SpoolDepth`/`SpoolBytes`/`CoverageGaps`。
- 字段冻结后不得另建同名或不同语义的 `dropped`。心跳 proto 的 `SpoolDepth`/`LastAckedSequence` 保持不变，W4 不得扩大 proto 范围。

### 4.5 testkit（W7 Task 1–3）

- `agent/internal/testkit` 是跨包唯一故障注入实现：`FaultFS`（torn write/ENOSPC/只读）、`FakeClock`、`FakeExec`、`FakeBackend`（ACK 模式 `MaxSeq | Contiguous | AckNone | AckReject | AckBeyondNext | MaxSeqWithGap`）、`eventgen`。
- `agent/internal/spool/fsops.go` 的 `fileOps` 由 W1 拥有；`fakefs_test.go` 是 `testkit.SpoolFS` 的薄适配器，禁止第二套短写模拟。
- 合并顺序：W1 Task 2 → W7 Task 1 → W1 替换 `fakefs_test.go`。

### 4.6 配置字段清单（Phase 0 一次性落地）

由 0.2 单一任务修改 `agent/internal/config/config.go`、`config_test.go`、`configs/agent.yaml`、`agent/CLAUDE.md`；后续工作流不得再改这些文件。

| 字段 | 默认 | 范围 | 来源 |
|---|---|---|---|
| `state.spool_sync_mode` | `batched` | `batched`/`each` | W1 |
| `state.spool_sync_interval_ms` | 200 | 20–5000 | W1 |
| `state.spool_segment_bytes` | 8 MiB | 1–64 MiB | W1 |
| `state.spool_max_bytes` | 512 MiB | 1 MiB–4 GiB（既有） | W1 |
| `runtime.hook.decision_budget_ms` | 0 | 0 或 300–60000 | W2 |
| `runtime.hook.observe_budget_ms` | 200 | 50–5000 | W2 |
| `runtime.hook.authorize_max_ms` | 500 | 50–5000 | W2 |
| `runtime.hook.response_reserve_ms` | 100 | 20–2000 | W2 |
| `runtime.hook.defer_pid_resolution` | true | bool | W2 |
| `state.event_file_max_bytes` | 8 MiB | 64 KiB–256 MiB（既有） | W6 |
| `state.event_read_window_bytes` | 8 MiB | 64 KiB–64 MiB | W6 |
| `state.session_record_ttl_hours` | 24 | 1–168 | W6 |
| `state.session_record_max_per_user` | 1024 | 64–8192 | W6 |
| `runtime.maintenance_interval_seconds` | 600 | 60–86400 | W6 |
| `runtime.run_map_max_entries` | 4096 | 256–65536 | W6 |
| `runtime.mods_queue_max_bytes` | 32 MiB | 1 MiB–256 MiB | W6 |
| `runtime.judgment_risk_ttl_hours` | 24 | 1–168 | W6 |
| `runtime.judgment_risk_max_sessions` | 512 | 32–4096 | W6 |
| `state.health_file` | `/var/lib/axivow/health.json`（按平台/安装目录推导，必须绝对路径） | string | W7 |
| `backend.grpc_tls.enabled` | 指针：回环默认 false，非回环默认 true | bool | W5 |
| `backend.grpc_tls.allow_insecure` | false | bool；非回环且 TLS 关闭时必须显式为 true 才放行，且与 `enabled: true` 互斥（校验错误） | W5 |

### 4.7 Backend 契约（0.4，owner：Backend/集成负责人）

必须书面确认后再开始 W4/W5 的相关任务：

1. Agent gRPC ACK 语义：批次 `max-seq` 与 agent `Ack()` 的夹取规则一致；是否引入 `AcceptedEventIds`。
2. keepalive：Backend 是否放宽 `EnforcementPolicy.MinTime`，允许 Agent 30s/10s；否则 W4 Task 6 需降级方案。
3. 命令确认：Kill Switch/升级结果的“已执行”语义与去重键（`JobId`/命令 ID）。
4. TLS：Backend gRPC TLS 终端方式、CA 下发（`agent_install.grpc_ca_file`）与 `allow_insecure_grpc` 的管理面开关。
5. 安装脚本参数：`install.sh` 生成的 YAML 必须包含 TLS 段；旧安装升级策略。

## 5. 文件所有权与合并顺序

| 文件/目录 | Owner | 允许他人改动的方式 | 合并顺序 |
|---|---|---|---|
| `agent/internal/spool/**` | W1 | 只消费接口 | — |
| `agent/internal/transport/client.go` | W1（Enqueue/handleAck/ack.go）→ W4（Run/send/recv/flush） | 逐段 diff，禁止整文件重写 | W1 Task 9 → W4 Task 1–9 |
| `agent/internal/app/events.go` | W1（缺口块）→ W6（截断） | 先 W1 后 W6 | W1 Task 10 → W6 Task 2 |
| `agent/internal/app/app.go` | W1（覆盖调用）→ W4（Run 重连）→ W5（egress 退出钩子） | 每段 <20 行；W4 提供 `Shutdown()` 调用点，W5 填实现 | W1 → W4 → W5 |
| `agent/internal/helper/server.go` | W3（DLP 调用）→ W2（预算/审计）→ W6（risk 存储） | 按 handler 分段 | W3 Task 5 → W2 Task 3–5 → W6 Task 6 |
| `agent/internal/helper/tool_authorize.go` | W2（预算/语义）→ W3 Task 8（去重） | 顺序合并 | W2 Task 3 → W3 Task 8 |
| `agent/internal/helper/{fallback,audit,budget,failure}.go` | W2 | 新建文件独占 | — |
| `agent/internal/adapter/claudecode/hook.go` | W3 Task 7 | W2 不改此文件 | — |
| `agent/internal/runtime/dlp*.go`、`detectors.go` | W3 | — | — |
| `agent/internal/runtime/sessionmap.go` | W2 Task 7（解析移出）→ W6 Task 5（TTL） | 顺序合并 | W2 → W6 |
| `agent/internal/runtime/eventlog.go` | W6 | — | — |
| `agent/internal/app/discovery.go` | W6 Task 8 | W4 只允许加计数钩子，不得重构 | W6 → W4 |
| `agent/internal/app/{upgrade,update/apply}.go` | W4（单飞/ctx）→ W6 Task 4（流式） | 顺序合并 | W4 Task 5 → W6 Task 4 |
| `agent/internal/app/model_egress.go`、`agent/internal/egress/**` | W5 | 未提交子系统，先与原作者确认 | — |
| `agent/internal/platform/{linux,darwin,windows}/**`、`platform/egress/**` | W5 | — | — |
| `agent/internal/config/config.go`、`configs/agent.yaml` | Phase 0 单一任务 | 后续只读 | — |
| `agent/cmd/axivow-agent/main.go` | W2（hook 段）→ W5（install/purge 段） | 按函数分段 | W2 Task 2 → W5 Task 9 |
| `agent/internal/testkit/**` | W7 | 只消费 | — |
| `backend/internal/transport/http/install_script_sh.go`、`assets/install.sh` | W5 | — | — |
| `backend/internal/transport/agentgrpc/**` | Backend owner（0.4 契约） | 不由 W4 直接改 | — |
| `Makefile`、`.github/workflows/agent-verification.yml`、`scripts/ci/**` | W7 | — | — |

规则：同一行/同一函数只能有一个 owner 在任一时刻修改；跨 owner 的顺序由主计划规定，执行到后一个任务前先 rebase 到前一个任务的提交。

## 6. 分阶段任务与门槛

### Phase 0（串行）

- [ ] **0.1 基线定性**：判定 `TestE2EHermesCLIHooksTest` 是测试过期还是行为回归（W7 Task 6 的 BASE-01 子步骤）；记录 `go test -race ./agent/...` 基线；在 `agent/CLAUDE.md` 记录"当前红测"。产出：结论 + 修复或调整测试的独立提交。
- [ ] **0.2 配置字段整合**：按 §4.6 一次性落地字段、校验、默认值、样例与文档；`go test ./agent/internal/config/...` 全绿。
- [ ] **0.3 接口契约冻结**：把 §4.1–4.5 的接口写入对应包（可先 stub），保证所有工作流能编译；`go build ./agent/...` 通过。
- [ ] **0.4 Backend 契约确认**：产出 §4.7 五项书面结论（记入 `docs/architecture/agent-distribution-and-hooks.md` 或相邻文档），未确认项列明阻塞的 W4/W5 任务。

**Phase 0 出口**：基线红测有结论；配置/接口 stub 编译通过；Backend 五项有明确 yes/no。

### Phase 1（P0）

- [ ] W1 Task 1–13（spool 重构、迁移、基准、验收）
- [ ] W3 Task 1–6（DLP 基线、预过滤、预算、ScanMemo 核心）
- [ ] W2 Task 1–6（预算模型、CLI、helper、失败语义、审计、大输入）
- [ ] W5 Task 1–3（TLS 配置、dial、安装脚本）
- [ ] W7 Task 5–7（随 W1/W2/W3 落地的回归与基准）

**Gate A（可离开 Phase 1 的条件）**：

1. `go test -race ./agent/...` 全绿且 0 `DATA RACE`；`TestE2EHermesCLIHooksTest` 有明确结论。
2. spool：残尾、ENOSPC、短写、meta 损坏、损坏记录、ACK 越界测试全绿；故障注入下"入队成功事件数 = 可读 + 计数缺口"；append ≥5000 ops/s、逐条 ACK 写放大 ≤2×、`ReadBatch` alloc ≤2× 预算。
3. Hook：300ms 慢授权 → allow；observe + helper 离线 → 不改变行为；显式 fail_closed → deny 且写决策；>1MiB → 显式未检查；端到端 p95 ≤150ms（小 payload）。
4. DLP：100KB ≤10ms、1MB ≤60ms；corpus 差分 0 漏检回归；截断有 `Coverage`。
5. TLS：非回环 + 未启用 TLS → 启动失败；`install.sh` 生成含 TLS 的配置；回环/显式 `allow_insecure` 例外有测试。

### Phase 2（P1）

- [ ] W4 Task 1–10（单发送器、解耦、keepalive、退避、身份、能力）
- [ ] W2 Task 7–11（PID 解析、策略缓存、hook-context、Kilo、配置交接与验收）
- [ ] W3 Task 7–10（Hook/helper/Mods 去重、全量验收与语义回归）
- [ ] W5 Task 4–12（systemd、bridge 状态、egress 协调、purge、文档）
- [ ] W6 Task 1–10（事件文件、升级流式、TTL、队列、发现）
- [ ] W7 Task 8–12（传输/部署/容量测试、soak 编排、CI）

**Gate B**：P1 回归清单全绿；两套 egress 同存/分别 Revert 测试通过；`purge` 在模拟 home/unit 上幂等且全部清理；事件文件与所有映射有硬上限；半开连接 ≤3 心跳周期重连；退避稳定后复位。

### Phase 3（投产判定）

- [ ] VM 安装 → 注册 → 心跳 → 事件 ACK → 断线续传 → 策略同步 → Observe/Block → 升级回滚 → `purge` 无残留。
- [ ] 24h / 100 用户合成 soak，注入 kill -9、断网、磁盘满；RSS/FD/goroutine/spool 深度无单调增长；无未解释丢失。
- [ ] 网络恢复检查：卸载后 DNS/hosts/代理/nft/pf 与安装前一致。
- [ ] Gate C 签字。

**Gate C**：Gate A/B 全绿 + VM 清单全绿 + soak 判据全绿 + 回滚演练成功。

## 7. 需要拍板的决策（已定稿）

| # | 决策 | 结论 | 落地工作流 |
|---|---|---|---|
| D1 | helper 离线默认语义 | **C**：按 policy 模式——observe 放行+缺口，已下发 enforce 且控制点已验证才 deny | W2 Task 4 |
| D2 | 非回环 gRPC TLS | **B**：默认强制；非回环明文必须显式 `allow_insecure: true`，回环默认明文 | Phase 0 配置 + W5 Task 1–3 |
| D3 | egress 编排 | **B**：单表多链 + 单一协调器，`yaml_out`/`model_out` 两链，只有 yaml 链允许 default-deny | W5 Task 6–8 |
| D4 | per-user bridge 状态写入 | **B**：helper 经 `/run/axivow` peercred socket 自写，放行 systemd 对 hosts/resolved 的必要路径 | W5 Task 4–5 |

已定稿日期：2026-11-13。执行时不得再改动这四条语义；如实现中发现冲突，按主计划记录 ruling 后继续。

## 8. 执行方式

- 逐任务执行：每个任务由独立 subagent 完成，任务间由主计划 owner 评审 diff 与测试输出；一次只合一个 owner 的文件段。
- 每任务必须贴出实际命令与输出；"应该通过"不算证据。
- 禁止为了通过测试放宽断言或跳过用例；允许新增更严格的测试。
- 冲突处理：若发现两份子方案对同一行为给出不同契约，以本文件 §4 为准；§4 未覆盖的，停工并在主计划登记后再继续。
- 里程碑提交：Phase 1 与 Phase 2 各打一个 tag（`agent-stability-p0` / `agent-stability-p1`），便于 VM 验证与回滚。

## 9. 工作量与风险

**估算（按任务数与人日，含评审，非承诺）：**

| 阶段 | 任务数 | 人日 |
|---|---:|---:|
| Phase 0 | 4 协调 + 4（W7 Task 1–4） | 3–5 |
| Phase 1 | 28（W1/W2/W3/W5）+ 3（W7 Task 5–7） | 15–25 |
| Phase 2 | 38（W4/W2/W3/W5/W6 全部剩余） | 18–28 |
| Phase 3 | 5（W7 Task 8–12）+ VM 验证/soak | 5–8 + 24h 墙钟 |
| 合计 | 78 工作流任务 + 4 协调任务 | 41–66 人日 |

3 条并行轨道（W1 / W2+W3 / W5）约 4–6 周；串行执行约 9–12 周。

**主要风险：**

1. **Backend 契约未确认**：max-ack、keepalive、命令确认任何一项不成立，W4 需重设计；已前置为 0.4。
2. **安全姿态变化**：D1 选错会导致生产端点被锁死或默认放行；必须显式配置并上报控制台。
3. **egress 改坏网络**：nft/DNS/hosts 错误会让生产服务器失联；必须在 VM 上做"断网演练 + 带外恢复"。
4. **DLP 预过滤漏检**：以差分 + fuzz + corpus 兜底；任何规则无法提取必要条件的必须回退全量扫描。
5. **Windows/macOS 覆盖不足**：W5 以 Linux 为生产首目标；Windows 的目录 fsync、独占锁、rename 语义列为 VM 验证项。
6. **未提交的 egress 子系统**：与原作者并行修改会冲突；Phase 0 必须先确认所有权与落盘顺序。
7. **基准抖动**：Gate A 用绝对阈值，之后用 benchstat 中位数相对 15% 回归，固定 runner。

## 10. 未决与需 VM 验证

- 掉电窗口：`sync_mode=batched` 下最近 ≤200ms 的已接受事件可能丢失，以 `Unclean` 覆盖缺口上报，不承诺精确计数。
- Windows 独占句柄锁、元数据原子替换与崩溃恢复已在 VM 验证（2026-11-15，spoolharness）；目录 fsync 的窗口行为仍未单独验证。ACL（identity/queue）、userstate capability 的按用户 ACL 与 helper 计划任务单实例重启已在前述 VM 验证，v1 大队列迁移已改为跳过已确认记录、窗口缓冲扫描、ctx 可取消并在 VM 复验（5.8GB/1s）。
- systemd-resolved/NetworkManager 对 `/etc/resolv.conf` 的处理已完成 VM 验证（2026-11-14）：resolved 活跃时 drop-in 接管、resolved 停止且 resolv.conf 为符号链接时拒绝改写、普通文件时备份/改写/恢复，NetworkManager 未改写测试窗口内的 resolv.conf；hosts 托管块写入与撤销已在 macOS VM 验证为逐字节还原（2026-11-15），缓存刷新命令（`dscacheutil -flushcache`、`killall -HUP mDNSResponder`）已确认被调用（2026-11-16），解析器缓存的实际失效效果仍未单独测量。
- 真实 Claude Code 的 Hook 超时与退出码语义已验证；Codex 已在 VM 完成信任与 PreToolUse deny 验证（2026-11-16，0.169 TUI 信任 + 0.166 exec 执行）；Cursor 真实会话仍缺账号/登录，未验证。
- 后端 gRPC TLS 终端与 CA 轮换已在 VM 验证（2026-11-15）；keepalive `EnforcementPolicy` 已用原始 HTTP/2 PING 实测（2026-11-16，`too_many_pings`）。
- 24h soak 的 100 用户合成事件率与资源占用目标已在开发机实测并固化（2026-11-17 通过，见 §11）；生产规模容量参考见 Ubuntu VM 的 500 用户 × 20 ev/s 基线。

## 11. 实施结果（2026-11-14）

Phase 0–2 与 W7 已实施完成，改动保留在当前工作树（未提交）。主要结果：

| 区域 | 状态 | 验证 |
|---|---|---|
| spool 持久性/性能 | 完成 | 分段日志、残尾截断、错误冒泡、meta 恢复、ReadBatch/Retire/Stats；append 36k/s（有积压）、逐条 ACK 写放大 1.074× |
| Hook 语义 | 完成 | D1=C 失败矩阵、预算根、审计、大输入；Hermes E2E 转绿 |
| DLP | 完成 | 必然条件门 + 扫描预算 + ScanMemo；100KB 5.35ms、密集命中 20.3ms；property/fuzz 防漏检 |
| 传输 | 完成 | 单发送器、接收解耦、keepalive/看门狗、退避复位、身份读锁；Backend keepalive 已接线 |
| 部署/卸载 | 完成 | 非回环强制 TLS、egress 单表多链、`/var/run/axivow` handoff、统一 Purge、dry-run 无副作用、root 安装后用户文件归属修复 |
| 容量 | 完成 | 事件文件轮转/尾窗读、Mods 字节上限、TTL/清理器、升级流式、发现增量 |
| 验证基建 | 完成 | testkit、健康快照、Makefile/CI、90s soak（0 未解释丢失） |

全量验证：`go build ./...`、`go vet ./agent/...`、`go test ./agent/...`（45 包）通过；`go test -race ./agent/...` 0 DATA RACE。VM 实测：新版本启动、含 `egress` 字段策略解析、v1 queue 迁移、健康快照、`/var/run/axivow` handoff、TLS 强制、`kill -9` 3 秒重启、`install --all` exit 0、`purge --dry-run` 无副作用。

仍待验证：Linux VM 的 systemd/nft/systemd-resolved、真实 Claude Code/Codex 客户端、24h/100 用户 soak、Windows ACL 与 ProgramData handoff。健康快照中 Hook/DLP 计数在 daemon 内不可读，当前为 0（未伪造）。

### 对抗审查与二次修复（2026-11-14）

首轮实现后做了三组独立对抗审查（spool/传输、Hook/DLP、部署/egress），共发现 30+ 项问题并全部修复：

- **spool**：corruptSeq 不裁剪导致整段连坐删除；恢复信任未认证 seq 导致 nextSeq 毒化与静默截断；ACK unlink 失败不重试；Retire 持久化顺序；迁移 fsync；>7MiB 事件拒绝。
- **Hook/DLP**：URL userinfo 后密钥未脱敏（已复现）；helper 内 ToolGrant/judge 绕过 D1=C；分类忽略截断/预算；插件预算 header；审计 event_id 不一致；ctx 晚于 handler。
- **部署/egress**：macOS 多链 anchor 不评估却报 applied（VM pf 计数确认）；层降级不回退；YAML Apply 抹掉 model 链；process 作用域全局生效；Windows fail-open 与 dry-run 真删；自定义 state-dir 卸载漏恢复；macOS DNS/代理先改后备份；符号链接越界 chown；安装脚本 TLS 与后端明文冲突、IPv6 Host；SIGTERM 被 Skill 上传阻塞。
- 另修复：策略过期不可取消 goroutine、健康 `events_sent` 恒 0、事件读取坏行不计缺口。

VM 复验：pf 父 anchor 现在包含 `anchor "yaml_out"`/`model_out` 两条引用；带 egress 的临时 daemon 收到 SIGTERM 后 **559ms** 退出并自动恢复出口规则；系统服务健康。

仍待：Linux VM（systemd/nft/resolved）、Windows（ACL/防火墙/计划任务）、真实 Claude Code/Codex 客户端、24h/100 用户 soak。健康快照中 Hook/DLP 计数仍为 0（helper 进程内不可读，未伪造）；Linux 发行版 systemd 单元下 config 准入层预期不可用，需在控制台按 unsupported 展示。

### VM 补充验证（2026-11-14 11:00）

- 非正常关停恢复：VM 重启后从 16MB 积压恢复，`spool_corrupt_records=0`，单实例锁阻止了重复 daemon。
- **真实 ENOSPC**：20MB 卷写满（19.2MB）后，健康快照记录 `spool_write_errors=281`、`coverage_gaps=281`、`healthy=false`、`reasons=["spool_write_failed","transport_degraded"]`，不再静默丢事件。
- SIGTERM：带 egress 的 daemon 559ms 退出并恢复出口规则（前一轮已验证）。
- 测试期间 VM 自行重启一次（原因未确认，疑似满卷 DMG/系统行为），服务与 helper 已恢复；后端当前不可达，Hook 按 D1=C 返回放行。

### Linux VM 验证（Ubuntu 24.04.3 ARM64，2026-11-14）

- 发行版 systemd unit 首版因 `ReadWritePaths` 含不存在的 `/etc/systemd/resolved.conf.d` 触发 `226/NAMESPACE`；可选路径加 `-` 前缀后 unit 正常 `active (running)`。
- YAML egress 在 Linux 真实生效：`nft list table inet axivow_egress` 显示 `yaml_out` 链挂在 `output` hook，含 loopback 放行与 `203.0.113.0/24:443 drop`。
- `systemctl restart` 正常；`kill -9` 后 8 秒内自动拉起并重新应用规则；`/run/axivow/1000.json` handoff 0600。
- 停止后 nft 整表删除（不再残留空表）。
- 真实 `purge`：exit 0，unit、`/etc/axivow`、`/var/lib/axivow`（含离线 `assets-snapshot-*.json` 与 lock）、二进制、nft 表、`/run/axivow` 全部清除，无残留进程。

仍未验证：Windows VM（防火墙/ACL/计划任务）、真实客户端、24h soak。

### Windows VM 验证（Windows 11 ARM64，2026-11-14）

- 新二进制（arm64）在 VM 上运行正常；`purge --dry-run` 对现有安装 **exit 0 且非破坏性**（服务仍 Running、安装目录与二进制仍在）。
- 临时服务 `AxivowAgentTest` 以 SYSTEM 运行离线配置 + egress：Windows 防火墙规则真实创建（`AxivowEgressYaml_out-1`，Outbound/Block/TCP/RemotePort 443）。
- `Stop-Service` 优雅停止后规则组被删除（`rules_after=0`）。
- 修复了 Windows 专属缺陷：`Get-NetFirewallRule -Group '<不存在>'` 会让 PowerShell `$?` 为 false、进程以 1 退出，导致 Apply 误报失败；删除/List 脚本改为“先查询、有才删、`exit 0`”，真实错误仍非 0。
- `TestWindowsApplyMissingGroupSucceeds`（`-tags integration`）在 VM 上 PASS。
- 现有 `AxivowAgent` 服务已恢复 Running；测试服务与测试目录已清理。

三平台验证汇总：macOS（LaunchDaemon/pf/helper/purge）、Linux（systemd/nft/purge）、Windows（服务/防火墙/purge dry-run）均完成关键路径实机验证。仍未做：真实客户端、24h/100 用户 soak；macOS 后端当前不可达。

### 真实客户端验证（Claude Code 2.1.316，macOS VM，2026-11-14）

- Go Settings Hook 端到端：UserPromptSubmit、PreToolUse:Bash、PostToolUse:Bash、PostToolBatch、MessageDisplay、Stop、SessionEnd 全部触发，status 0，单次 **52–87ms**；工具正常执行。
- 真实 **deny**：写入持久阻断后，Claude Code 显示 `UserPromptSubmit operation blocked by hook: Axivow Security blocked: persistent_block ...`；spool 记录 `AxivowPolicyDecision action=denied, execution_status=enforced, failure_trigger=persistent_block`，`target_event_id` 与事件一致。
- **Mods 插件兼容性修复**：2.1.316 runtime 禁止把裸 `$` 用于逻辑表达式；`register.js` 的 `!($ && typeof $.env...)` 守卫导致插件加载失败。改为直接在 try/catch 中调用 `$.env.get` / `$.process.run` 后，插件成功加载 **107 个事件**，`$.http.fetch` 到当前 bridge 返回 **202**（0–2ms）。
- 注意：测试中手工启动第二个 helper 会覆盖 `helper.json` 端口，导致 Hook 误判 helper 不可达；这是测试操作问题，不是产品缺陷。生产由 launchd/systemd 单实例管理。

### Linux DNS 接管验证与修复（Ubuntu 24.04.3 ARM64，2026-11-14 晚）

在 VM 上用 `agent/test/egressdnsharness`（真实调用 `egress.SetSystemDNS`/`RestoreSystemDNS`，自带 UDP 应答器把任意 A 记录答为 192.0.2.7）验证了三种场景：

- **systemd-resolved 活跃且 drop-in 可读**：写入 `DNS=127.0.0.1`/`FallbackDNS=`，重启 resolved 后 `resolvectl dns` 显示 `Global: 127.0.0.1`，`getent hosts example.com` 返回 192.0.2.7，说明解析确实切到本地监听；撤销后 drop-in 删除、全局 DNS 清空、解析回到链路 DNS。
- **resolved 停止且 `/etc/resolv.conf` 为符号链接**：返回 `platform.ErrUnsupported`，不改写任何文件、不留下状态文件（原有行为符合预期）。
- **resolved 停止且 `/etc/resolv.conf` 为普通文件**：备份原文（base64 写入状态 JSON）、改写为 `nameserver 127.0.0.1`，`getent` 命中 192.0.2.7；恢复后原文完整还原。期间 NetworkManager 未改写该文件。
- **发现的真实缺陷**：resolved 以 `systemd-resolve` 用户读取 drop-in；当目录被创建为 0700（调用方 umask 0077 时 `MkdirAll(0755)` 会被 umask 截断）时，resolved 静默忽略 drop-in，而 `SetSystemDNS` 仍返回成功，DNS 实际未被接管——属于"伪报已生效"。
- **修复**：新建 drop-in 目录后显式 `chmod 0755`；重启 resolved 后用 `resolvectl dns` 校验全局 DNS 确实包含 127.0.0.1，不满足则回滚 drop-in、重启 resolved、删除状态文件并返回错误（上层将该层标记为 partial/failed）。新增 `globalDNSIncludes` 解析函数与对应单测、目录权限单测、校验失败回滚单测。
- VM 回归：目录 0700 时新二进制明确报错"systemd-resolved 未采用全局 DNS 127.0.0.1（已回滚）"；删除目录后以 umask 077 运行，新建目录为 0755、接管生效、撤销后完全恢复。

### 真实 Codex 客户端验证（Codex CLI 0.166.0，macOS VM，2026-11-14 晚）

- `install --all` 已把 Axivow handler 写入 `~/.codex/hooks.json`（12 个事件：SessionStart、UserPromptSubmit、PreToolUse、PermissionRequest、PostToolUse、PostCompact、PreCompact、Stop、SessionEnd、Interrupt、SubagentStart、SubagentStop），`.axivow-hook-state.json` 记录 `trust_required: true`。
- 真实 `codex exec` 会话正常完成（模型回 OK），但 **Axivow Hook 未执行**：Codex 对未信任的 Hook 静默跳过，本地事件文件与后端均无 codex 事件；配置中没有 `[hooks.state]` 信任条目，adapter 按设计不写 `trusted_hash`。
- 非交互模式没有信任审查 UI；`codex exec --dangerously-bypass-hook-trust` 是给已审核 Hook 来源的自动化测试开关，本次未使用（宿主机权限策略拦截了带该 flag 的命令）。
- 结论：Codex 接入的"安装/状态记录"已验证；"真实 Hook 执行"需在 Codex 中由用户完成 Hook 信任后才能验证，能力上报应保持 `unknown`/`trust_required`，不能声称已生效。

### Windows ACL 与计划任务验证（Windows 11 ARM64，2026-11-14 晚）

用当前主干构建的 arm64 二进制替换 VM 上 2026-11-01 的旧安装（0.4.6）后验证：

- **发现的真实缺陷**：`C:\ProgramData\Axivow\identity\agent_token`、`queue.key` 等文件只继承 ProgramData 默认 ACL，`BUILTIN\Users` 可读（Go 的 0600 在 Windows 不生效）。任何本机普通用户都能读取设备令牌与队列密钥。
- **修复**：新增 `platform.SecurePrivateDir`（Windows 用 SDDL `D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)` 收紧 DACL 为 SYSTEM/Administrators 并启用继承；Unix 为 no-op）。`enrollment.StoreIdentity` 写入令牌前收紧身份目录；daemon 每次启动重新收紧身份目录与 `queue` 目录（覆盖既有安装），队列密钥随目录 ACL 继承。
- **VM 实测**：重启新二进制后 `icacls` 显示 `identity` 与 `queue` 仅 `SYSTEM`/`Administrators`，`queue.key` 继承为 `SYSTEM:(F)`/`Administrators:(F)`，`BUILTIN\Users` 项消失；旧安装无需重新注册即被修复。
- **计划任务**：`AxivowAgentHelper` 按 kye 用户登录运行；`schtasks /end` 后连续两次 `/run` 只产生 1 个 helper 进程，`helper.json` 更新为新端口，未出现重复实例。
- **两个新发现（已修复并复验）**：
  1. `userstate\<user>.json` 含 Mods bridge capability，原继承 `BUILTIN\Users` 读取权限。新增 `platform.SecureUserFile`（Windows 按 home 解析本机用户 SID，DACL 收紧为该用户 + SYSTEM + Administrators；非系统 Users 目录跳过），`bridgeipc.Write` 落盘后调用。VM 实测 `icacls` 只剩 `SYSTEM`、`Administrators`、`KYE8463\kye`。
  2. v1 单文件 `queue.log`（5.8GB、约 2000 万条）迁移在启动阶段重负载并阻塞停止，且 Windows 上重命名仍打开的源文件失败。修复：迁移只重写 `seq > last_acked` 的记录（已确认前缀只读帧头跳过记录体）；扫描改为 1MiB 窗口缓冲读，消除千万级 ReadAt 系统调用；`Options.Context` 贯穿迁移，取消时回滚并返回 `context.Canceled`；重命名前显式关闭源文件（Windows 必需）。VM 复验：同一 5.8GB 队列迁移 **1 秒**完成，`queue.log.v1`/`queue.meta.v1` 保留、新段只含未确认记录，RSS 21MB；停止耗时 7.9s（旧版本 20s 超时），重启后不再重复迁移。
- 说明：VM 上旧配置仍指向 192.168.1.253，后端不可达，不影响 ACL/计划任务结论。
- **已接受的残余风险（2026-11-16）**：`C:\ProgramData\Axivow` 根目录下的运行时事件文件（如 `agent-events.jsonl`）按 Windows 默认继承对 `BUILTIN\Users` 可读。产品决策为接受该行为：默认部署面向单用户/可信管理员端点；多用户生产端点需由组织自行收紧该目录 ACL 或改用受控目录。设备令牌与队列密钥已单独收紧，不受此项影响。

### 后端 gRPC TLS、Windows spool 锁与 hosts 层验证（2026-11-15 凌晨）

- **后端 gRPC TLS 与 CA 轮换**：用 openssl 生成测试 CA1/CA2 与含 IP SAN（192.168.1.254、127.0.0.1）的服务端证书，另起一个 `grpc_tls.enabled=true` 的后端实例（9543 端口）。VM 端 `openssl s_client -CAfile ca1.pem` 校验 `Verify return code: 0`；不提供 CA 时报 `unable to get local issuer certificate`；明文 HTTP/2 preface 被拒。轮换为 CA2 签发的证书后：旧 CA1 校验失败、CA2 通过。Agent 侧 `backend.grpc_tls.ca_file` 读入 `RootCAs` 的代码路径为配置校验 + 单元测试覆盖。
- **Windows spool 独占锁/崩溃恢复/原子替换**：新增 `agent/test/spoolharness`（Windows/arm64 实机运行）：写入 200 条并 ACK 120 后关闭重开，深度 80 正确、同进程二次打开被 `ErrQueueLocked` 拒绝；跨进程 hold 时第二个进程 `locked=true`；`crash` 模式不 Close 直接退出后重开，50 条记录完整、`lost_tail=0`、`corrupt=0`——NTFS 上的独占句柄锁、元数据原子替换与段恢复均正常。
- **hosts 层（macOS VM，root）**：新增 `agent/test/hostsharness` 调用 `egress.ApplyHosts`/`ReadHostsBlock`/`RevertHosts`：字面量域名写入 `/etc/hosts` 托管块并回读成功，撤销后 `/etc/hosts` 与操作前 **逐字节一致**（SHA-256 相同）。含通配符输入时层状态为 `partial`（通配需要本地 DNS），符合设计。
- **真实 Codex / Cursor 客户端仍受阻**：Codex TUI 启动即触发联网自更新（`codex-cli 0.166.0` 未变），无法进入 Hook 审查界面；`codex exec` 对未信任 Hook 静默跳过。Cursor CLI（2026.10.22）在 VM 上要求 `agent login` 或 `CURSOR_API_KEY`，没有可用凭据，真实会话未验证；`~/.cursor/hooks.json` 已安装 12 类事件。

### 24h soak RSS 定位（2026-11-15/16）

首轮 24h soak 结果：4639 万条事件全部 ACK、0 未解释丢失、0 损坏、深度有界、goroutine/fd 无增长、drain 成功；唯一失败是 RSS 从 58.5MB 基线涨到 73.2MB 尾部（+24.98% > 10%）。

定位过程与结论：

- **测量偏差（主要原因）**：soak 的 `sampleCollector` 把整段运行的 86,400 个 1s 样本全部留在被测进程内存里（样本结构约 144B，切片翻倍扩容后约 12–19MB），这段时间序列本身就计入 RSS，掩盖真实增长。已改为最多保留 20,000 个样本、超出后均匀抽稀（步长翻倍），`max_depth`/`max_bytes` 仍统计全部样本；新增 `heap_alloc/heap_inuse/heap_sys/stack_inuse/num_gc` 指标、`-memprofile` 周期 heap profile 与 `-freememory`（drain 后 GC+FreeOSMemory）用于以后判定。
- **对照实验（修复采集器后的短跑）**：90 分钟同款混沌 +0.73%（290 万事件、41 次重连、峰值深度 15.7k）；20 分钟高频断连（18 次注入断连）+2.9%；25 分钟持续积压（18.75 分钟 ack_none、64 万条容量淘汰）+0.43%，RSS 在积压期间稳定在 ~49MB，FreeOSMemory 前后无变化。三项均通过。
- **heap profile**：存活堆 10–17MB，主要是 Go 运行时、gRPC 缓冲池与 spool 段索引，没有随事件数增长的应用结构；goroutine/fd 全程不变。
- 结论：没有发现探针侧的持续泄漏；首轮判据失败以 harness 自身样本保留为主。修复后的 24h soak（2026-11-16 00:47 → 11-17 00:47）**通过**：46,433,835 条事件全部 ACK，未解释丢失 0、损坏/残尾/写失败 0，容量淘汰 11,679,716 条全部计入缺口，重连 639 次，峰值深度 15,694（16.8MB，上限 18.9MB），drain 成功；RSS 基线 59.6MB → 尾部 57.9MB（**-2.79%**），fd 14→14、goroutine 124→123、panic 0。与首轮 73.2MB 尾部对比，差异主要来自采样器自身保留的样本内存。判据阈值保持不变。

### keepalive 与 hosts 缓存刷新实测（2026-11-16）

- **keepalive EnforcementPolicy**：新增 `agent/test/keepaliveharness`，用原始 HTTP/2 帧以 2 秒间隔发送 PING 连接后端 9443；第 4 个 PING 后收到 `GOAWAY`，DebugData 为 `too_many_pings`，证明 `KeepaliveMinTime=10s` 已真实生效（Agent 客户端 30s 心跳高于该值）。
- **hosts 缓存刷新**：在 macOS VM 用 PATH 垫片替换 `dscacheutil`/`killall` 后运行 hostsharness，apply 与 revert 各触发一次 `dscacheutil -flushcache` 和 `killall -HUP mDNSResponder`，说明刷新命令确实被执行；解析器缓存的实际失效效果未单独测量。

### macOS 系统 DNS 接管与真实 Codex 客户端（2026-11-16 晚）

- **macOS 系统 DNS（darwin/networksetup 路径）通过**：darwin 版 harness 启动 127.0.0.1:53 stub 后调用 `egress.SetSystemDNS`：`networksetup -getdnsservers Ethernet` 变为 127.0.0.1，`scutil --dns` resolver 指向 127.0.0.1，`dig @127.0.0.1`、`dscacheutil -q host`、`nslookup`、`host` 均返回 192.0.2.7（系统解析路径真实切换）。SIGTERM 恢复后 network service、scutil、resolv.conf 全部回到基线 10.25.1.1，状态文件删除。用 PATH shim 让 `networksetup -setdnsservers` 返回失败时，harness 退出码 1、错误含“已回滚已改服务”、DNS 与状态文件均未被修改。
- **真实 Codex Hook 信任与执行通过**：0.166.0 TUI 的联网自更新被 VM 网络阻断（chatgpt.com/GitHub 超时），改用 VM 自带的 0.169.0 二进制进入 TUI；出现 `Hooks need review / 12 hooks are new or changed` 对话框，选择 “Trust all and continue” 后 `config.toml` 写入 12 条 `[hooks.state."…:0:0"]` 信任条目。随后 `codex exec` 中 PreToolUse Hook 实际拒绝命令（`Axivow Security blocked: approval_required`），`~/.axivow/events.jsonl` 新增 SessionStart/UserPromptSubmit/PreToolUse/AxivowPolicyDecision(denied)/Stop/SessionEnd，Agent health `events_enqueued/sent` 增长、spool 清空。注意：能力上报的信任状态由 `trust_state.go` 实时读取 config.toml `[hooks.state]` 计算；`.axivow-hook-state.json` 里的 `trust_required` 只是安装期镜像，不随信任翻转，二者不要混用。
- **容量基线（Ubuntu 24.04 ARM64 VM，非开发机）**：500 用户 × 每用户 20 ev/s（约 1 万事件/秒）、4KB 事件、15 分钟无混沌：8,950,526 条事件（约 36.6GB）全部 ACK，0 淘汰/0 损坏/0 写失败/0 越界 ACK，峰值深度 5,320（22.5MB，上限 75.5MB），RSS 29.1→29.3MB（+0.4%），goroutine 523 无增长，fd 9 无增长，CPU 约 0.42 核，drain 成功。注意 harness 的 `events_per_sec` 是“每用户速率”。

### 后端 egress 策略下发与远程升级全链路（2026-11-16 晚）

- **egress 端到端（已通过，含一个已修复缺陷）**：隔离库 + 临时后端实例（18082/9544）+ Linux Agent 完成注册与策略绑定。发布 egress block 策略后，Agent 的 nft 表出现 `yaml_out` 与 `model_out` 两条链，model 链含按域名解析出的 `203.0.113.10:443 drop`，EgressReport 落库（delivery=delivered、expectation=block、ip_rules=applied）。**发现的缺陷**：仅发布 egress（无 runtime 策略）时 bundle runtime.mode 缺省为 observe，Agent 会两次降到 observe——先由 bundle 解析器用 runtime mode Clamp 规则，再由 apply 阶段用 runtime mode Clamp。已修复两处：egress section 携带发布模式（`EgressSection.Mode`），apply 用 `Policy.PublishMode` 优先采用，解析器同样改用 `PublishMode` 后再 Clamp，并加回归测试（egress.mode=block 保持 block、缺省回退 runtime observe）。修复后复验通过：仅发布 egress block 策略（无 runtime 策略）时，Agent 缓存为 `runtime.mode=observe / egress.mode=block / rule.action=block`，nft 出现 `model_out` 链及 `203.0.113.10:443 drop`，EgressReport 为 `expectation=block / ip_rules=applied`；发布 runtime observe 对照时 backend 把 `egress.mode` 写为 observe，规则降级、`model_out` 链撤销，报告降为 observe/off，互斥语义保持。另记录：`./bin/axivow-backend` 旧构建缺少 `rules[].endpoints` 字段，交付前需重建；EgressReport 仅在策略应用/到期时上报，无周期上报。
- **远程升级（Windows ARM64，全链路跑通，修复两个缺陷并复验通过）**：用隔离后端 + 两个版本二进制验证了 offer 投递、验签、下载 SHA-256 校验、自检、备份、`.pending`、重启版本确认与 UpgradeResult；坏包（SHA 不符 / zip 损坏）明确 failed 且服务不受影响。**发现的缺陷（已修复并复验）**：(1) updater 在 `sc stop` 后立即 `sc start`，服务仍 STOP_PENDING 时返回 1056，旧实现把服务留在 STOPPED 且不产生结果；改为 svc/mgr 轮询 STOPPED、启动重试、失败恢复旧二进制，并用 `.old` 暂存保留上一代回滚槽位。修复后服务运行中的真实升级 80.1.5→80.1.6 成功：action succeeded、服务 RUNNING、`.previous` 保留旧版本、无 `.pending`；坏包仍 failed 且二进制与回滚槽位不变。(2) 后端对非 UUID 的 JobID 直接查库触发 22P02 断开控制流；改为按 not-found 忽略。复数：伪造 `job_id=manual-test-job` 的 pending 后后端 22P02 计数为 0，控制流无重连、心跳与策略下发继续。
- 仍未闭环：Codex 自更新被 VM 网络阻断（版本保持 0.166.0）、Cursor 真实会话需要账号、升级回滚槽位的掉电窗口仍无法在 VM 模拟。
