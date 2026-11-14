# Agent 本地事件队列（FileSpool）可靠性修复方案

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 重写端点探针的加密上传队列 `agent/internal/spool`，消除“入队成功但永远读不出”“写失败静默”“损坏记录 panic”“每次 append 全量写 meta”“每次 ACK 全量重写日志”五类缺陷，使队列满足：**单条事件要么可被 Backend 收到，要么被计数上报为覆盖缺口；任何磁盘故障都只导致可控降级 + 可观测，不 panic、不崩溃循环、不静默**。

**Architecture:** 把单文件 `queue.log` 重构为**追加式分段日志**（`seg-<firstSeq>.log`，段不可变，滚段后只读）。ACK 只推进持久化游标并删除已全覆盖的旧段，不重写数据；append 不再写 meta；启动时扫描分段并截断残尾、重建索引与 meta；所有覆盖缺口（容量淘汰、损坏、写失败、掉电丢失、越界 ACK）分别计数，由 `app/events.go` 汇总为 `AxivowCoverageGap` 事件上报。记录帧格式与加密算法保持兼容（AES-256-GCM），新增头部 AAD 校验并对旧记录保留无 AAD 回退。

**Tech Stack:** Go 1.26（`go.mod` 声明 `go 1.26.0`、`toolchain go1.26.10`），只使用标准库（`os`、`crypto/aes`、`crypto/cipher`、`encoding/binary`、`encoding/json`、`hash/crc32`、`sync`、`syscall`），不新增依赖。

**Global Constraints:**

- 配置只来自显式 YAML；禁止环境变量、dotenv、`${VAR}` 插值。新增配置必须同时更新 Go 类型、`configs/agent.yaml`、严格字段/范围校验和 `agent/CLAUDE.md`。
- 只使用标准库；如确需第三方依赖，必须在同一任务中说明用途、许可证与 macOS/Windows/Linux 支持矩阵（本方案不需要）。
- Go 代码使用 `gofmt`；验证命令为 `go test ./agent/...`、`go vet ./agent/...` 和目标平台构建。
- 禁止使用 `git worktree`；禁止用 `sed` 修改文件。
- 不修改 `api/proto/`、`api/gen/`、`api/openapi/`、`backend/` 任何文件。Wire protocol 与 Backend 行为不变（ACK 语义按第 3 节契约在 Agent 侧适配）。
- 面向用户的文档与说明默认中文；协议字段、代码标识符保留原文。
- 用户态 DLP/加密边界不变：队列内容继续使用目录内 0600 的随机 AES-256-GCM 密钥加密，密钥不进入日志。
- 工作区存在其他工作流的未提交修改（`client.go`、`app.go` 等当前均为 `M`）。本计划只改第 4 节“文件结构”列出的文件与行段，应用补丁前先 `git status` 确认，不 reformat 未分配文件。
- FileSpool 的单元测试与代码同包（`package spool`），不依赖 VM；涉及掉电/只读/系统服务行为的验证按第 8 节在专用 VM 执行，不得在开发机以系统服务方式测试。

---

## 0. 已核实的现状（以当前磁盘为准）

| # | 结论 | 位置 | 复核 |
| --- | --- | --- | --- |
| 1 | `AppendFunc` 用索引推导 offset，但以 `O_APPEND` 写；写后只 `Close`，不校验短写 | `agent/internal/spool/file.go:190-206` | 确认。偏移动画推导（190-194）与真实 EOF 分离 |
| 2 | `rebuildIndex` 遇残尾只 `break`，不截断、不计数，且末尾无条件 `saveMeta` | `file.go:146-167` | 确认。残尾被永久保留，索引偏移从此错位 |
| 3 | `Pending` 解密失败静默 `continue`，不计数 | `file.go:218-221` | 确认 |
| 4 | `readRecord` 无条件下 `body[:NonceSize()]`；索引长度 1–11 时 panic | `file.go:230-243` | 确认。`rebuildIndex` 只校验 `0 < length ≤ 16MiB`（155 行） |
| 5 | open/write/rand 失败只 `return Event{Sequence: seq}`：序号已消耗、无 error、无计数 | `file.go:171-207` | 确认 |
| 6 | `Enqueue` 忽略 `AppendFunc` 返回值；marshal 失败时 build 返回 nil，仍被封成“空明文记录” | `agent/internal/transport/client.go:124-135` | 确认。`AppendFunc` 不校验 nil payload |
| 7 | 覆盖缺口只按 `Dropped()` 上报 | `agent/internal/app/events.go:87-100` | 确认 |
| 8 | 每次 append 都 `saveMeta`（临时文件 + rename），且无 fsync | `file.go:121-132, 204-205` | 确认 |
| 9 | meta 损坏直接令 `OpenFileSpool` 失败、daemon 启动失败 | `file.go:73-75`；`agent/internal/app/app.go:202-206` | 确认 |
| 10 | `Pending` 每条记录单独 open/ReadAt/close | `file.go:210-243` | 确认 |
| 11 | 每次 ACK 全量重写未确认日志（`compactLocked`） | `file.go:246-306` | 确认 |
| 12 | `enforceLimitLocked` 把淘汰写进 `lastAcked`，虚报送达 | `file.go:309-335` | 确认（332 行 `s.lastAcked = dropThrough`） |
| 13 | 无跨进程文件锁；tmp 名固定 `xxx.tmp` | `file.go:127, 268` | 确认 |
| 14 | Backend 按批次内 `max(sequence)` 回 ACK | `backend/internal/transport/agentgrpc/events.go:57-68` | 确认；proto 注释称“highest contiguous”，实现为 max |
| 15 | ACK 超过 `nextSeq-1` 会让后续事件永久不可发：`Ack` 直接置 `lastAcked`，之后 `Pending/flush` 从 `max(lastAcked, after)` 起扫 | `file.go:249-252`；`client.go:395-398` | 确认 |
| 16 | `spool_test.go` 只覆盖内存 `Spool`，FileSpool 无任何落盘测试 | `agent/internal/spool/spool_test.go` | 确认 |

---

## 1. 设计决策

每个决策给出备选与推荐理由；实现必须按“推荐”执行，偏离需在 PR 中说明。

### D1 存储布局：追加式分段日志（推荐）

**备选：**
- A. 保留单文件 `queue.log`，只补截断/校验/批量读。
- B. 单文件 + 逻辑压缩位图。
- C. **分段日志 `seg-<firstSeq>.log`，段内追加、滚段后只读**。

**推荐 C。** 理由：ACK 删除旧数据从“重写剩余全部记录”变为“unlink 已全覆盖的段”，固定 O(1) I/O；append 只触碰活动段，不随积压变慢；恢复时每段可独立校验、损坏可局部定位。A 无法消除 ACK 写放大；B 仍需就地改文件，崩溃后位图与数据不一致。

规则：
- 段文件名 `seg-%020d.log`（十进制、补零、按 `firstSeq` 排序）。段内记录 `seq` 连续递增（分配即占位，允许因写失败出现空洞，但 `seq` 单调）。
- 单段目标大小 `segment_bytes`（默认 8 MiB）。写满即滚新段；单条记录上限 16 MiB（沿用现有上限），允许单记录段。
- 记录帧保持与 v1 相同：`seq uint64(8) | bodyLen uint32(4) | nonce(12) | ciphertext`，`bodyLen = nonce + ct`，`ct = plaintext + GCM tag(16)`。
- 新记录用 `AAD = header[12]`（seq+len）封装；读取时先用 AAD 解，失败再以 `AAD=nil` 解（兼容 v1 记录）。任何成功解出的记录必须满足 `header.seq == 索引 seq`，否则视为损坏。
- 段只追加；只有两种改写：启动时截断残尾、写失败时回滚到写前长度。其余情况绝不重写段。

### D2 头指针：运行期内存 + 懒写 meta v2（推荐）

**备选：**
- A. 每次 append 写 meta（现状，203–285µs/条）。
- B. 每段末尾写 footer/index。
- C. **`queue.meta` v2 只在 ACK、滚段、周期刷写（默认 200ms）和关闭时原子写；`nextSequence` 运行期完全在内存**。

**推荐 C。** 理由：append 热路径只剩 AES + `write(2)`；`nextSequence` 可从“最大已分配 seq 或被删段的历史”恢复——meta 记录 `next_sequence`，启动时取 `max(meta.next_sequence, maxRecoveredSeq+1, ackThrough+1)`，因此不会因段被删而回退，也不会被陈旧 meta 拉低。B 需要额外 footer 且滚段时仍要一次写。

meta v2 格式（`crc32` 前缀 + JSON，避免半写 JSON 被误解析）：

```go
type metaV2 struct {
	Version         int      `json:"version"` // 固定 2
	NextSequence    uint64   `json:"next_sequence"`
	AckThrough      uint64   `json:"ack_through"`
	CapacityDropped uint64   `json:"capacity_dropped"`
	CorruptRetired  uint64   `json:"corrupt_retired"`
	LostTail        uint64   `json:"lost_tail"`
	WriteFailed     uint64   `json:"write_failed"`
	AckRejected     uint64   `json:"ack_rejected"`
	CorruptSeqs     []uint64 `json:"corrupt_seqs,omitempty"` // 上限 256，超过后整段退休
	Clean           bool     `json:"clean"`
}
```

写路径：`CreateTemp(dir, ".meta-*.tmp")` → `Write` → `Sync` → `Close` → `Rename` → `SyncDir`。**meta 损坏、CRC 不符或字段越界一律不阻止启动**：记录日志、按段重建，`Clean=false`（按非正常关闭上报）。

### D3 ACK 模型：游标推进 + 整段删除（推荐）

**备选：**
- A. 逐条 ACK 就地重写（现状）。
- B. 死记录阈值压实（dead ratio > 50% 时重写段）。
- C. **ACK 游标 + 仅删除 `lastSeq ≤ ackThrough` 的整段；部分存活段不重写**。

**推荐 C。** 理由：任何时刻最多只有一个段含“已 ACK + 未 ACK”混合数据，浪费上界 = 单段大小（≤64 MiB，默认为容量的 1/64）；换来逐条 ACK 写放大 ≈ 0。B 的收益只是少浪费半个段，却重新引入重写与崩溃窗口。

Agent 侧 ACK 契约（与 Backend 现状 `max(batch.sequence)` 对齐，不改协议）：

1. `Ack(through)` 只有在 `ackThrough < through ≤ nextSeq-1` 时推进游标；`through ≤ ackThrough` 为 no-op；`through > nextSeq-1` 视为越界，**完全忽略**并 `AckRejected++` + 限频日志（修复 #15）。
2. Agent 从 `ackThrough+1` 起按序发送，`flush` 的 `sentThrough` 只允许越过“已放入批次的事件”或“已 `Retire` 的缺口”。由此保证：Backend 的 `max(seq)` ACK 对应的前缀要么已投递、要么已本地计为缺口。
3. 损坏/不可投递的单条记录通过新接口 `Retire(seq, reason)` 退休并计数，`Pending` 永不返回它；不再由 `flush` 静默跳过。
4. `Ack` 不负责 fsync 数据（数据在 ack 前已写入）；删除段后 best-effort `SyncDir`。

### D4 恢复语义：能读出全部完整记录，残缺部分截断并计数（推荐）

**备选：**
- A. 遇残尾即整体重建（清空队列）。
- B. 保留残尾并跳过（现状，永久错位）。
- C. **按段扫描；仅活动段截断残尾；非活动段中段损坏时保留损坏点之前的记录，剩余 seq 区间计为缺口，继续恢复其后各段**。

**推荐 C。** 理由：完整记录零丢失；每个缺失 seq 都有计数（`seq` 分配稠密，缺口数量 = 下一段 `firstSeq` − 期望 `seq`），满足“可收或计数”。

启动流程：

1. 取单实例锁（D7）。
2. 若存在 v1 `queue.log` 且无 `seg-*.log`：执行一次迁移（第 5 节）。
3. 读 meta v2；损坏则 `Clean=false`、计数清零、继续。
4. 按文件名排序扫描段：
   - 逐条按帧读：`io.ReadFull(header)`、校验 `28 ≤ bodyLen ≤ 16MiB`、`io.ReadFull(body)`、校验 `seq == expected`。
   - 活动段（文件名最大）末尾的短读/非法帧：`Truncate(lastGood)` + `Sync`，残尾不计缺口（它从未被 `Append` 确认）。
   - 非活动段中段非法帧：记 `truncateOffset`，把 `[expected, nextSeg.firstSeq-1]` 计为 `CorruptRetired`，截断该段到 `truncateOffset`，继续下一段。
   - 段级 `lastSeq ≤ ackThrough` 的残留文件（ACK 后崩溃于 unlink 前）直接删除，不计缺口。
5. 校验 `ackThrough ≤ nextSeq-1`；`nextSeq` 取三者最大值。
6. 计算掉电丢失：`meta.nextSequence` 大于 `max(ackThrough, maxRecoveredSeq)+1` 的部分计为 `LostTail`（仅当上轮非 clean 关闭时有意义，否则说明 meta 异常，同样计数并记录日志）。
7. 启动刷写任务；写 meta（`Clean=false`，表示“本次运行未正常关闭”）。

### D5 错误模型：返回 error + 分类计数（推荐）

**备选：** A. 只返回 error；B. 只计数；C. **两者**。

**推荐 C。** 理由：调用方需要知道“这次入队失败”（可用于自身降级），运维需要“累计丢了多少、什么原因”。接口：

```go
// spool.go
type Queue interface {
	AppendFunc(build func(seq uint64) []byte) (Event, error)
	Pending(after uint64, limit int) ([]Event, error)
	// ReadBatch 按序号升序返回 seq>after 的记录，直到达到 maxCount 条，
	// 或下一条会使累计 Data 字节超过 maxBytes；首条无论多大必返回，
	// 避免大事件饿死。maxCount<=0 不限条数，maxBytes<=0 不限字节。
	// nextAfter 为最后一条返回记录的序号（无返回时等于 after）。
	ReadBatch(after uint64, maxCount int, maxBytes int) (events []Event, nextAfter uint64, err error)
	Ack(through uint64) error
	Retire(seq uint64, reason string) error
	Depth() int
	LastAcked() uint64
	NextSequence() uint64
	Dropped() int
	Stats() Stats
	Close() error
}
```

- `AppendFunc`：build 返回 nil、加密失败、open 失败、短写/写错误、记录超 16 MiB → 返回 error；序号已消耗，计入 `WriteFailed`，并确保该 seq 永远不会出现在 `Pending`。调用方（`Client.Enqueue`）记录限频日志；统计由 `Stats()` 上报。
- `Pending`：段文件无法打开/读取（硬 I/O）→ 返回已读部分 + error；单条 AEAD 校验失败 → `Retire` 该 seq（计入 `CorruptRetired`）并继续，不返回 error、不静默。
- `Ack`：越界 → 不入 error 通道，`AckRejected++` 并返回 `ErrAckOutOfRange` 供调用方日志；unlink 失败返回 error 且游标仍推进（下次 `Ack` 重试删除）。
- `Retire`：幂等；用于 `flush` 遇到无法反序列化的 spool 数据（跨工作流契约，见 W4 边界）。
- `ReadBatch`：**字节预算批量读的唯一入口**。消费方是 W4 的 `transport.Client.flush` 和 W6 的容量验收；`Pending(after, limit)` 保留为 `ReadBatch(after, limit, 0)` 的薄包装，仅用于兼容现有测试与调用方，新代码不得再用“先取 N 条再截断”的模式。实现必须按段流式读取：达到预算即返回，不预先解密后续段；预算按已解密的 `len(Data)` 计算，**不允许为预算逐条 `Stat` 或读取记录头**。

### D6 崩溃一致性与 fsync 策略（推荐 batched + 显式不清窗口）

**备选：**
- A. 每条 `fsync`：强持久，但 SSD 上 ~0.1–1ms/条，HDD/Windows 更差，难以稳定 ≥5000 ops/s。
- B. 完全不 fsync。
- C. **群体 fsync**：append 只 `write(2)`；后台每 `sync_interval_ms`（默认 200ms）对活动段 `fsync`，并顺带刷 meta；滚段/`Ack` 删除/`Close` 时立即 fsync。另提供 `sync_mode: each` 严格模式。

**推荐 C。** 明确“Append 成功”的含义：

> `AppendFunc` 返回 nil error 表示记录已完整写入活动段（`write(2)` 无短写）。`sync_mode=each` 时同时完成 `fsync`。`sync_mode=batched`（默认）下，掉电可能丢失最近 ≤ `sync_interval_ms` 的已接受事件；该窗口由 meta 的 `Clean=false` 标记显式上报为 `spool_unclean_shutdown` 覆盖缺口，不允许静默。

不做无损承诺的原因：无 fsync 时无法区分“从未写”与“写了但掉电丢失”，任何声称能精确计数的实现都是伪精确。用“有界窗口 + 启动时显式声明”换取吞吐，是本队列唯一诚实的选择。

`Clean` 语义：正常 `Close()` 写 `Clean=true`；启动后立即写 `Clean=false`。启动时读到 `Clean=false` 或 meta 不可解析 → `Stats.Unclean=true`，`events.go` 每次启动最多上报一次 `possible_loss_window_ms = sync_interval_ms`。

### D7 跨进程单实例锁（推荐：Unix flock / Windows 独占句柄）

**备选：** A. 不加锁；B. pidfile + 存活探测；C. **OS 级独占**。

**推荐 C。**
- Unix（`//go:build unix`）：`syscall.Flock(fd, LOCK_EX|LOCK_NB)` 锁 `<dir>/queue.lock`；`EWOULDBLOCK` → 返回 `ErrQueueLocked`，daemon 启动失败并明确日志（说明可能有第二个 daemon）。
- Windows（`//go:build windows`）：`syscall.CreateFile(path, GENERIC_READ|GENERIC_WRITE, 0 /* 不共享 */, nil, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, 0)`，持有句柄到 `Close`；失败同样返回 `ErrQueueLocked`。均为标准库。
- pidfile（B）在崩溃后残留、PID 复用下会误判，且 Windows 上 `os.FindProcess`/`Signal(0)` 不可靠，故不采用。

### D8 容量淘汰与覆盖缺口（推荐：淘汰整段 + 独立计数）

**备选：** A. 沿用“10% 最旧记录 + 写 lastAcked”；B. 拒绝新写入；C. **超过 `spool_max_bytes` 时删除最旧的、非活动段，未 ACK 的 seq 计入 `CapacityDropped`**。

**推荐 C。** 理由：`ackThrough` 必须只表示“Backend 已确认”，淘汰是另一类事实；混用会让 `Hello.LastAckedSequence` 和覆盖率谎报（修复 #12）。淘汰粒度取整段：实现简单、可解释，浪费上界为单段。

覆盖缺口上报（`app/events.go` 每个 poll tick）：

```go
type coverageSnapshot struct {
	Dropped    uint64 // CapacityDropped
	Corrupt    uint64 // CorruptRetired
	LostTail   uint64
	WriteErr   uint64
	AckRejected uint64
}
```

任一 delta > 0 时上报一条 `AxivowCoverageGap`，字段：`events_dropped`（CapacityDropped delta，保持现有仪表盘兼容）、`events_corrupt`、`events_lost_tail`、`events_write_failed`、`ack_rejected`、`queue_depth`、`oldest_sequence`、`reason`（取首个非零类别）。启动时若 `Stats.Unclean` 追加一条 `reason=spool_unclean_shutdown`、`possible_loss_window_ms`。

### D9 配置项（YAML，禁止环境变量）

| 配置项 | 默认 | 范围/校验 | 说明 |
| --- | --- | --- | --- |
| `state.spool_max_bytes` | 512 MiB | 1 MiB – 4 GiB（已有） | 队列总容量上限 |
| `state.spool_segment_bytes` | 8 MiB（若 `max/2` 更小则取 `max/2`） | 1 MiB – 64 MiB，且 ≤ `spool_max_bytes/2` | 单段目标大小；显式越界启动失败 |
| `state.spool_sync_mode` | `batched` | `batched` \| `each` | fsync 策略 |
| `state.spool_sync_interval_ms` | 200 | 50 – 5000（`each` 模式忽略） | 群体 fsync 与 meta 刷写周期 |

不新增“压实阈值”配置：D3 选择整段删除后不再需要。同步更新 `configs/agent.yaml` 注释与 `agent/CLAUDE.md`。

---

## 2. 目标不变量（验收以此为准）

1. **可收或计数**：`allocated == delivered + capacityDropped + corruptRetired + lostTail + writeFailed`，在队列静默（无并发写）且 ACK 完全推进后成立；测试 `TestAccountingInvariant` 断言。
2. **不 panic**：任意 1–16MiB 的伪造长度、截断帧、错误 AAD、位翻转都只产生 error/计数，`go test -race` 下无 panic。
3. **不静默**：任何一次丢弃、损坏、写失败、越界 ACK、非正常关闭都会使至少一个统计计数增长，并由 `events.go` 转为覆盖缺口事件。
4. **I/O 与内存有界**：append 时长不随积压线性增长；ACK 不重写事件数据；`Pending`/`ReadBatch` 每段只 open 一次，跨段按字节预算流式返回，不预解密后续段、不逐条 `Stat`；单次批量读的内存分配约等于 `maxBytes`，不得出现 `maxCount × 单条大小` 的一次性物化。
5. **协议不变**：`Acknowledgement` 字段与 Backend 逻辑不变；Agent 侧只做范围校验与本地上报。

---

## 3. 文件结构与工作流边界

| 文件 | 职责 | 变更 | 所有权/边界 |
| --- | --- | --- | --- |
| `agent/internal/spool/spool.go` | `Queue` 接口、`Event`、`Stats`、内存 `Spool`（测试替身） | 修改 | W1 |
| `agent/internal/spool/file.go` | `FileSpool` 类型、`Options`、公共 API（AppendFunc/Pending/Ack/Retire/Stats/Close/Depth/…）、容量淘汰 | 重写 | W1 |
| `agent/internal/spool/segment.go` | 段命名、`segmentWriter`（append/短写回滚/roll/sync）、`segmentReader`（scan/ReadAt） | 新建 | W1 |
| `agent/internal/spool/batch.go` | `ReadBatch` 字节预算批量读：跨段流式、达预算即返回、不预解密后续段、不逐条 `Stat`；`Pending` 薄包装落在 `file.go` | 新建 | W1 |
| `agent/internal/spool/meta.go` | meta v2（CRC、原子写、重建、clean 标记） | 新建 | W1 |
| `agent/internal/spool/recover.go` | 启动扫描、残尾截断、中段损坏、缺口计算、陈旧段清理 | 新建 | W1 |
| `agent/internal/spool/fsops.go` | `fileOps`/`appendFile`/`readFile`/`tempFile` 抽象与真实实现 | 新建 | W1 |
| `agent/internal/spool/lock_unix.go` / `lock_windows.go` | 跨进程单实例锁 | 新建 | W1 |
| `agent/internal/spool/legacy.go` | v1 `queue.log`/`queue.meta` 迁移与备份 | 新建 | W1 |
| `agent/internal/spool/{spool_test.go,file_test.go,recover_test.go,record_test.go,meta_test.go,legacy_test.go,bench_test.go,fakefs_test.go}` | 测试与基准 | 修改/新建 | W1 |
| `agent/internal/transport/client.go` | **只改** `Enqueue` 函数体（124-135）与在 `Dropped()`（184）旁新增 `QueueStats()`；`recvLoop` 中仅把 291 行替换为 `c.handleAck(...)` | 修改 | W1 只拥有上述片段；`Run`/`sendLoop`/`recvLoop` 其余逻辑、`flush` 归 W4。`flush` 改用 `ReadBatch(after, maxEventBatchCount, maxEventBatchBytes)` 的调用点归 W4，W1 只提供接口与测试替身 |
| `agent/internal/transport/ack.go` | `handleAck`：越界/错误日志与计数转发 | 新建 | W1 |
| `agent/internal/transport/flush_test.go` | `staticQueue` 适配新接口签名（只改测试替身） | 修改 | W1 只改替身；flush 用例逻辑归 W4 |
| `agent/internal/app/events.go` | 只把 86-100 行的覆盖缺口块替换为基于 `QueueStats` 的增量上报 | 修改 | W1 只拥有该块 |
| `agent/internal/app/coverage.go` | `coverageDelta` 纯函数与缺口字段构造 | 新建 | W1 |
| `agent/internal/app/app.go` | 只改 202-206 行 `OpenFileSpool` 调用为 `OpenFileSpoolWithOptions` 并 `defer sp.Close()` | 修改（6 行） | W1 只拥有该行段；app.go 其余修改归其他工作流 |
| `agent/internal/config/config.go` / `config_test.go` | 新配置字段、默认值、校验 | 修改 | W1 |
| `configs/agent.yaml` | 新配置项与注释 | 修改 | W1 |
| `agent/CLAUDE.md` | 队列新行为与配置说明 | 修改 | W1（仅新增 spool 段说明，不动其他段） |

**跨工作流契约（必须遵守）：**

1. **W4（transport 生命周期）**：`flush` 必须改用 `ReadBatch(after, maxEventBatchCount, maxEventBatchBytes)` 取批次，不得再“`Pending` 取满 500 条再按字节截断”（该模式会一次性分配约 152MB）；`flush` 不得再把“反序列化失败”的事件静默推进 `sentThrough`，必须调用 `spool.Retire(seq, "unmarshal_failed")`。`ReadBatch` 已保证不返回 AEAD 损坏的数据。
2. **W4**：`recvLoop` 的 ACK 分支只保留 `c.handleAck(body.Ack.AcknowledgedThroughSequence)` 一行；不要绕过 `Ack` 直接修改 spool 字段。
3. **其他工作流**：不得在 `agent/internal/spool` 之外假设 `Ack` 表示“所有 ≤ seq 的记录必被投递”；淘汰与损坏是独立事实，消费方必须读 `Stats()`。
4. 所有修改 `client.go`/`app.go` 的工作流：合并时保留 W1 的上述小片段，不要整文件格式化或覆盖。

---

## 4. 任务清单

### Task 1：配置项、默认值、校验与文档

**Files:**
- 修改 `agent/internal/config/config.go`、`agent/internal/config/config_test.go`、`configs/agent.yaml`、`agent/CLAUDE.md`

**Interfaces:**
- Consumes：无
- Produces：

```go
// agent/internal/config/config.go
type StateConfig struct {
	// ...已有字段
	SpoolMaxBytes       int64  `yaml:"spool_max_bytes"`
	SpoolSegmentBytes   int64  `yaml:"spool_segment_bytes"`
	SpoolSyncMode       string `yaml:"spool_sync_mode"`        // "batched" | "each"
	SpoolSyncIntervalMS int    `yaml:"spool_sync_interval_ms"` // 50..5000
}
```

- [ ] Step 1：写失败测试：

```go
func TestStateSpoolConfigDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, `
backend:
  offline: true
state:
  identity_dir: "identity"
  policy_cache_file: "policy.json"
  event_spool_file: "events.jsonl"
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.State.SpoolMaxBytes != 512<<20 {
		t.Fatalf("spool_max_bytes=%d", cfg.State.SpoolMaxBytes)
	}
	if cfg.State.SpoolSegmentBytes != 8<<20 {
		t.Fatalf("spool_segment_bytes=%d", cfg.State.SpoolSegmentBytes)
	}
	if cfg.State.SpoolSyncMode != "batched" || cfg.State.SpoolSyncIntervalMS != 200 {
		t.Fatalf("sync 默认值错误: %q %d", cfg.State.SpoolSyncMode, cfg.State.SpoolSyncIntervalMS)
	}
}

func TestStateSpoolConfigRejectsInvalid(t *testing.T) {
	for name, body := range map[string]string{
		"segment 超过容量一半": `state: {identity_dir: id, policy_cache_file: p, event_spool_file: e, spool_max_bytes: 1048576, spool_segment_bytes: 1048576}`,
		"未知同步模式":       `state: {identity_dir: id, policy_cache_file: p, event_spool_file: e, spool_sync_mode: never}`,
		"间隔过小":          `state: {identity_dir: id, policy_cache_file: p, event_spool_file: e, spool_sync_interval_ms: 10}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, "backend: {offline: true}\n"+body)); err == nil {
				t.Fatal("期望校验失败")
			}
		})
	}
}
```

- [ ] Step 2：`go test ./agent/internal/config/ -run TestStateSpoolConfig -v` 确认失败。
- [ ] Step 3：实现字段、`applyDefaults`（注意先填 `SpoolMaxBytes` 再算 `SpoolSegmentBytes = min(8MiB, SpoolMaxBytes/2)`）、`Validate` 范围校验；更新 `configs/agent.yaml` 的 `state` 段注释与 `agent/CLAUDE.md` 的 spool 说明。
- [ ] Step 4：`go test ./agent/internal/config/` 通过。
- [ ] Step 5：提交 `feat(agent): spool 分段与同步参数配置`。

### Task 2：可注入文件操作抽象与故障注入假实现

**Files:**
- 新建 `agent/internal/spool/fsops.go`、`agent/internal/spool/fakefs_test.go`

**Interfaces:**
- Consumes：无
- Produces：

```go
type appendFile interface {
	Write(p []byte) (int, error)
	Sync() error
	Truncate(size int64) error
	Size() (int64, error)
	Close() error
}

type readFile interface {
	ReadAt(p []byte, off int64) (int, error)
	Close() error
}

type tempFile interface {
	appendFile
	Name() string
}

type fileOps interface {
	MkdirAll(path string, perm os.FileMode) error
	OpenAppend(path string) (appendFile, error)
	OpenRead(path string) (readFile, error)
	CreateTemp(dir, pattern string) (tempFile, error)
	Rename(oldPath, newPath string) error
	Remove(path string) error
	ReadDir(path string) ([]string, error) // 仅文件名，按字典序
	Stat(path string) (size int64, exists bool, err error)
	SyncDir(path string) error
}

func realFS() fileOps // os 实现；Windows 上 SyncDir 为 best-effort（打开目录失败返回 nil 并计数）
```

- [ ] Step 1：写假实现与失败测试（示例核心，其余方法按同一模式）：

```go
// fakefs_test.go
type faultFS struct {
	mu      sync.Mutex
	data    map[string][]byte
	dirs    map[string]bool
	faults  map[string][]fault
	written int64
}

type fault struct {
	afterBytes int
	err        error
}

func newFaultFS() *faultFS {
	return &faultFS{data: map[string][]byte{}, dirs: map[string]bool{}, faults: map[string][]fault{}}
}

func (f *faultFS) failNextWrite(path string, afterBytes int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults[path] = append(f.faults[path], fault{afterBytes: afterBytes, err: err})
}

func (f *faultFS) writtenBytes() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written
}

func (f *faultFS) MkdirAll(path string, _ os.FileMode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for p := path; p != "/" && p != "."; p = filepath.Dir(p) {
		f.dirs[p] = true
	}
	return nil
}

type faultAppend struct {
	fs   *faultFS
	path string
}

func (a *faultAppend) Write(p []byte) (int, error) {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	if q := a.fs.faults[a.path]; len(q) > 0 {
		ft := q[0]
		a.fs.faults[a.path] = q[1:]
		if ft.afterBytes > len(p) {
			ft.afterBytes = len(p)
		}
		a.fs.data[a.path] = append(a.fs.data[a.path], p[:ft.afterBytes]...)
		a.fs.written += int64(ft.afterBytes)
		return ft.afterBytes, ft.err
	}
	a.fs.data[a.path] = append(a.fs.data[a.path], p...)
	a.fs.written += int64(len(p))
	return len(p), nil
}

func (a *faultAppend) Sync() error { return nil }

func (a *faultAppend) Truncate(size int64) error {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	d := a.fs.data[a.path]
	if size < int64(len(d)) {
		a.fs.data[a.path] = d[:size]
	}
	return nil
}

func (a *faultAppend) Size() (int64, error) {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	return int64(len(a.fs.data[a.path])), nil
}

func (a *faultAppend) Close() error { return nil }

func (f *faultFS) OpenAppend(path string) (appendFile, error) {
	if !f.dirs[filepath.Dir(path)] {
		return nil, os.ErrNotExist
	}
	return &faultAppend{fs: f, path: path}, nil
}
```

其余 `OpenRead/CreateTemp/Rename/Remove/ReadDir/Stat/SyncDir` 同样基于 `map[string][]byte` 实现（`ReadAt` 在越界时返回 `io.EOF`，`CreateTemp` 返回带随机名的独立路径，`Rename` 搬移数据）。测试：

```go
func TestFaultFSInjectsShortWrite(t *testing.T) {
	fs := newFaultFS()
	if err := fs.MkdirAll("/q", 0o700); err != nil {
		t.Fatal(err)
	}
	fs.failNextWrite("/q/a.log", 5, syscall.ENOSPC)
	f, err := fs.OpenAppend("/q/a.log")
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.Write([]byte("0123456789"))
	if n != 5 || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if size, ok, _ := fs.Stat("/q/a.log"); !ok || size != 5 {
		t.Fatalf("部分写入应保留 5 字节，实际 %d", size)
	}
}
```

- [ ] Step 2：`go test ./agent/internal/spool/ -run TestFaultFS -v` 失败（未实现）。
- [ ] Step 3：实现 `fsops.go` 与假实现。
- [ ] Step 4：测试通过；`gofmt -l agent/internal/spool`。
- [ ] Step 5：提交 `test(agent/spool): 可注入文件操作与故障注入假实现`。

### Task 3：记录编解码与长度校验（修 panic）

**Files:**
- 新建 `agent/internal/spool/segment.go`（record 编解码部分）、`agent/internal/spool/record_test.go`

**Interfaces:**
- Consumes：`fileOps`（Task 2）
- Produces：

```go
const (
	recordHeaderSize = 12              // seq uint64 + bodyLen uint32
	maxRecordBody    = 16 << 20        // 与现状上限一致
	minRecordBody    = 12 + 16         // GCM nonce + tag
)

// encodeRecord 生成一条完整记录；payload 为 nil 或超限时返回 error。
func encodeRecord(aead cipher.AEAD, seq uint64, payload []byte) ([]byte, error)

// decodeRecord 校验长度/序号并用 AAD 解封；AAD 失败时回退 v1（AAD=nil）。
func decodeRecord(aead cipher.AEAD, header []byte, body []byte) ([]byte, error)

var (
	ErrRecordTooLarge = errors.New("spool 记录超过上限")
	ErrRecordCorrupt  = errors.New("spool 记录损坏")
)
```

- [ ] Step 1：写失败测试：

```go
func TestDecodeRecordShortBodyDoesNotPanic(t *testing.T) {
	aead := testAEAD(t)
	for length := 0; length < minRecordBody; length++ {
		header := make([]byte, recordHeaderSize)
		binary.BigEndian.PutUint64(header[0:8], 1)
		binary.BigEndian.PutUint32(header[8:12], uint32(length))
		if _, err := decodeRecord(aead, header, bytes.Repeat([]byte{0}, length)); err == nil {
			t.Fatalf("length=%d 应返回损坏错误", length)
		}
	}
}

func TestDecodeRecordRejectsTamperedHeader(t *testing.T) {
	aead := testAEAD(t)
	rec, err := encodeRecord(aead, 7, []byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	rec[7] ^= 0xff // 篡改 seq 低字节
	if _, err := decodeRecord(aead, rec[:recordHeaderSize], rec[recordHeaderSize:]); err == nil {
		t.Fatal("篡改头部必须被 AAD 拒绝")
	}
}

func TestDecodeRecordLegacyWithoutAAD(t *testing.T) {
	aead := testAEAD(t)
	nonce := bytes.Repeat([]byte{1}, aead.NonceSize())
	body := aead.Seal(nil, nonce, []byte("legacy"), nil)
	header := make([]byte, recordHeaderSize)
	binary.BigEndian.PutUint64(header[0:8], 3)
	binary.BigEndian.PutUint32(header[8:12], uint32(len(body)))
	got, err := decodeRecord(aead, header, body)
	if err != nil || string(got) != "legacy" {
		t.Fatalf("旧记录回退失败: %q %v", got, err)
	}
}
```

- [ ] Step 2：`go test ./agent/internal/spool/ -run TestDecodeRecord -v` 失败。
- [ ] Step 3：实现 `encodeRecord`（nil/超限拒绝、AAD=header）与 `decodeRecord`（先 AAD，再 nil；长度先于切片校验）。
- [ ] Step 4：测试通过。
- [ ] Step 5：提交 `fix(agent/spool): 记录帧长度校验与 AAD，消除短记录 panic`。

### Task 4：元数据 v2（CRC、原子写、损坏重建、clean 标记）

**Files:**
- 新建 `agent/internal/spool/meta.go`、`agent/internal/spool/meta_test.go`

**Interfaces:**
- Consumes：`fileOps`
- Produces：

```go
func loadMeta(fs fileOps, dir string) (metaV2, bool /*ok*/, error)
func saveMetaAtomic(fs fileOps, dir string, m metaV2) error // temp+sync+rename+syncdir
func metaPath(dir string) string
```

- [ ] Step 1：写失败测试：

```go
func TestMetaCorruptionDoesNotFailOpen(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	m := metaV2{Version: 2, NextSequence: 4, AckThrough: 2, Clean: true}
	if err := saveMetaAtomic(fs, "/q", m); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileForTest(metaPath("/q"), []byte("{not-json")); err != nil { // 假实现辅助方法
		t.Fatal(err)
	}
	got, ok, err := loadMeta(fs, "/q")
	if err != nil {
		t.Fatalf("损坏不得返回错误: %v", err)
	}
	if ok {
		t.Fatal("损坏 meta 应返回 ok=false 由调用方重建")
	}
	if got.Clean {
		t.Fatal("损坏 meta 必须视为非正常关闭")
	}
}

func TestMetaCRCDetectsBitFlip(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	if err := saveMetaAtomic(fs, "/q", metaV2{Version: 2, NextSequence: 9, Clean: true}); err != nil {
		t.Fatal(err)
	}
	raw := fs.RawForTest(metaPath("/q"))
	raw[len(raw)-1] ^= 0xff
	fs.WriteFileForTest(metaPath("/q"), raw)
	if _, ok, _ := loadMeta(fs, "/q"); ok {
		t.Fatal("CRC 不符应判定 meta 不可用")
	}
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现 CRC32（`crc32.ChecksumIEEE` 前缀 4 字节）+ JSON；损坏返回 `(metaV2{Clean:false}, false, nil)`；`saveMetaAtomic` 使用 `CreateTemp` 唯一名。
- [ ] Step 4：测试通过。
- [ ] Step 5：提交 `feat(agent/spool): meta v2 原子写与损坏重建`。

### Task 5：分段读写器（append/短写回滚/roll/scan）

**Files:**
- `agent/internal/spool/segment.go`（读写在 record 编解码之上）、`agent/internal/spool/record_test.go` 追加用例

**Interfaces:**
- Produces：

```go
type segment struct {
	firstSeq uint64
	lastSeq  uint64
	path     string
	bytes    int64
	records  []recordMeta // Seq/Offset/Length
}

type segmentWriter struct {
	fs   fileOps
	path string
	f    appendFile
	size int64
}

func newSegmentWriter(fs fileOps, path string) (*segmentWriter, error)
func (w *segmentWriter) append(rec []byte) error // 短写 → Truncate(before) → ErrSegmentPoisoned
func (w *segmentWriter) sync() error
func (w *segmentWriter) close() error

var ErrSegmentPoisoned = errors.New("spool 活动段已损坏，已切换新段")

func segmentPath(dir string, firstSeq uint64) string
func parseSegmentName(name string) (firstSeq uint64, ok bool)
func scanSegment(fs fileOps, path string, expected uint64, repairTail bool) (segment, int64 /*bytes*/, error)
```

- [ ] Step 1：写失败测试：

```go
func TestSegmentAppendShortWriteRollsBack(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	path := segmentPath("/q", 1)
	w, err := newSegmentWriter(fs, path)
	if err != nil {
		t.Fatal(err)
	}
	fs.failNextWrite(path, 9, syscall.ENOSPC)
	if err := w.append(bytes.Repeat([]byte("a"), 100)); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err=%v", err)
	}
	if size, _, _ := fs.Stat(path); size != 0 {
		t.Fatalf("短写必须回滚到 0，实际 %d", size)
	}
	if err := w.append(bytes.Repeat([]byte("b"), 100)); err != nil {
		t.Fatalf("恢复后 append: %v", err)
	}
	if size, _, _ := fs.Stat(path); size != 100 {
		t.Fatalf("size=%d", size)
	}
}

func TestScanSegmentStopsAtTornTail(t *testing.T) {
	// 写入 3 条合法帧后在末尾追加 7 字节残片；repairTail 应截断并返回 3 条。
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现写入器与扫描器；短写回滚失败时返回 `ErrSegmentPoisoned`（活动段移出索引，剩余 seq 计为损坏缺口）。
- [ ] Step 4：测试通过。
- [ ] Step 5：提交 `feat(agent/spool): 分段写入器与扫描器`。

### Task 6：启动恢复与单实例锁

**Files:**
- 新建 `agent/internal/spool/recover.go`、`agent/internal/spool/lock_unix.go`、`agent/internal/spool/lock_windows.go`、`agent/internal/spool/recover_test.go`

**Interfaces:**
- Produces：

```go
var ErrQueueLocked = errors.New("本地事件队列已被其他进程占用")

func lockQueue(fs fileOps, dir string) (release func() error, err error)
func recoverSegments(fs fileOps, dir string, m *metaV2) (segs []segment, reclaimed uint64, err error)
```

- [ ] Step 1：写残尾恢复测试（真实 FS）：

```go
func TestRecoverTruncatesTornTailAndKeepsAllCompleteRecords(t *testing.T) {
	dir := t.TempDir()
	s := openTestFileSpool(t, dir)
	const n = 10
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	seg := singleSegmentPath(t, dir)
	before, err := os.Stat(seg)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟掉电：只落盘 8 字节 seq，缺 4 字节长度与正文。
	f, err := os.OpenFile(seg, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	recovered, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	defer recovered.Close()

	if got := recovered.Depth(); got != n {
		t.Fatalf("恢复后 Depth=%d，期望 %d", got, n)
	}
	after, err := os.Stat(seg)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() {
		t.Fatalf("残尾未截断：%d → %d", before.Size(), after.Size())
	}
	pending, err := recovered.Pending(0, 0)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != n {
		t.Fatalf("Pending=%d，期望 %d", len(pending), n)
	}
	for i, ev := range pending {
		if ev.Sequence != uint64(i+1) || string(ev.Data) != "payload" {
			t.Fatalf("第 %d 条错位: seq=%d data=%q", i, ev.Sequence, ev.Data)
		}
	}
	if st := recovered.Stats(); st.CorruptRetired != 0 || st.CapacityDropped != 0 {
		t.Fatalf("残尾不得计为缺口: %+v", st)
	}
}

func TestRecoverMidSegmentCorruptionCountsGapAndKeepsLaterSegments(t *testing.T) {
	// 段1: seq1 合法 + seq2 头部 length=1 + seq3 合法；段2: seq4/seq5 合法。
	// 期望：seq1 可读；seq2/seq3 计为 CorruptRetired；seq4/seq5 仍可读；不 panic。
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现 `recoverSegments`（第 1 节 D4 流程）、`lockQueue`（Unix `syscall.Flock`；Windows `syscall.CreateFile` 不共享）。
- [ ] Step 4：测试通过；`GOOS=windows go build ./agent/internal/spool` 通过。
- [ ] Step 5：提交 `feat(agent/spool): 启动恢复、残尾截断与单实例锁`。

### Task 7：FileSpool 公共 API、ACK 越界与容量淘汰

**Files:**
- 重写 `agent/internal/spool/file.go`、修改 `agent/internal/spool/spool.go`、新建 `agent/internal/spool/file_test.go`

**Interfaces:**
- Produces：

```go
type Options struct {
	MaxBytes     int64
	SegmentBytes int64
	SyncMode     SyncMode
	SyncInterval time.Duration
}

type SyncMode int

const (
	SyncBatched SyncMode = iota
	SyncEach
)

func OpenFileSpool(dir string, maxBytes int64) (*FileSpool, error)
func OpenFileSpoolWithOptions(dir string, opts Options) (*FileSpool, error)
func openFileSpool(fs fileOps, dir string, opts Options) (*FileSpool, error) // 同包测试入口

func (s *FileSpool) AppendFunc(build func(seq uint64) []byte) (Event, error)
func (s *FileSpool) Pending(after uint64, limit int) ([]Event, error)
func (s *FileSpool) Ack(through uint64) error
func (s *FileSpool) Retire(seq uint64, reason string) error
func (s *FileSpool) Stats() Stats
func (s *FileSpool) Close() error

var ErrAckOutOfRange = errors.New("spool ACK 超出已分配序号")
```

- [ ] Step 1：写失败测试：

```go
func TestAppendOnENOSPCReturnsErrorAndKeepsOffsetsAligned(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	seg := activeSegmentPath(t, s)
	fs.failNextWrite(seg, 7, syscall.ENOSPC)

	payload := bytes.Repeat([]byte("x"), 64)
	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("应返回 ENOSPC，实际 %v", err)
	}
	st := s.Stats()
	if st.WriteFailed != 1 || st.NextSequence != 2 {
		t.Fatalf("统计错误: %+v", st)
	}
	if size, ok, _ := fs.Stat(seg); !ok || size != 0 {
		t.Fatalf("部分写入未回滚: size=%d", size)
	}

	if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
		t.Fatalf("恢复写失败: %v", err)
	}
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Sequence != 2 || !bytes.Equal(pending[0].Data, payload) {
		t.Fatalf("offset 错位: %+v", pending)
	}
}

func TestAckBeyondNextSequenceIsIgnored(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Ack(100); !errors.Is(err, ErrAckOutOfRange) {
		t.Fatalf("err=%v", err)
	}
	if s.LastAcked() != 0 || s.Stats().AckRejected != 1 {
		t.Fatalf("越界 ACK 不得推进游标: last=%d st=%+v", s.LastAcked(), s.Stats())
	}
	// 后续事件仍可发送。
	if _, err := s.AppendFunc(func(uint64) []byte { return []byte("f") }); err != nil {
		t.Fatal(err)
	}
	pending, _ := s.Pending(0, 0)
	if len(pending) != 4 || pending[3].Sequence != 4 {
		t.Fatalf("越界 ACK 卡死后续事件: %+v", pending)
	}
}

func TestCapacityEvictionKeepsAckHonestAndCountsDropped(t *testing.T) {
	s := openTestFileSpoolWith(t, t.TempDir(), Options{MaxBytes: 128 << 10, SegmentBytes: 32 << 10})
	const n = 400
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("z"), 1024) }); err != nil {
			t.Fatal(err)
		}
	}
	st := s.Stats()
	if st.CapacityDropped == 0 {
		t.Fatal("应发生容量淘汰")
	}
	if st.LastAcked != 0 {
		t.Fatalf("淘汰不得写入 LastAcked: %d", st.LastAcked)
	}
	if st.Bytes > 128<<10 {
		t.Fatalf("容量越界: %d", st.Bytes)
	}
	pending, err := s.Pending(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) == 0 || pending[0].Sequence != st.OldestSequence {
		t.Fatalf("Pending 起点错误: oldest=%d first=%d", st.OldestSequence, pending[0].Sequence)
	}
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现公共 API：build 在锁内调用（保持 seq 与落盘顺序一致）、nil payload 拒绝、每次段只 `OpenRead` 一次、`Ack` 只删整段、`Close` 刷 meta + fsync + 释放锁 + 写 `Clean=true`；同步更新内存 `Spool` 实现新接口（`Retire` 记入 `CapacityDropped` 之外的新计数 `CorruptRetired` 或单独 `Retired`）。`Pending` 先按现有语义实现，Task 8 再收敛为 `ReadBatch` 的薄包装。本任务暂不把 `ReadBatch` 加入 `Queue` 接口（否则中间步骤无法编译），由 Task 8 在实现完成后加入。
- [ ] Step 4：测试通过。
- [ ] Step 5：提交 `feat(agent/spool): 分段 FileSpool API、ACK 越界防护与诚实淘汰`。

### Task 8：`ReadBatch` 字节预算批量读（W4/W6 消费）

**Files:**
- 新建 `agent/internal/spool/batch.go`、`agent/internal/spool/batch_test.go`；修改 `agent/internal/spool/file.go`（`Pending` 改为薄包装）、`agent/internal/spool/spool.go`（`Queue` 接口加入 `ReadBatch`，内存 `Spool` 同语义）、`agent/internal/spool/fakefs_test.go`（增加 `statCalls` 计数）

**Interfaces:**
- Consumes：`segment`/`segmentReader`（Task 5）、`Retire`（Task 7）
- Produces：

```go
// batch.go
func (s *FileSpool) ReadBatch(after uint64, maxCount int, maxBytes int) (events []Event, nextAfter uint64, err error)

// file.go：保持现有签名，语义等价于不限字节预算。
func (s *FileSpool) Pending(after uint64, limit int) ([]Event, error) // 内部 return s.ReadBatch(after, limit, 0)，丢弃 nextAfter

// spool.go：内存实现同语义，保证离线模式与测试不分叉。
func (s *Spool) ReadBatch(after uint64, maxCount int, maxBytes int) (events []Event, nextAfter uint64, err error)
```

- 消费方：`transport.Client.flush`（W4，替换现在的“`Pending` 取 500 条再按 1MiB 截断”）与 W6 容量验收（在 `maxEventBatchBytes` 预算内读取积压，验证峰值分配与吞吐）。W1 只提供接口与测试替身，不修改 `flush`。

- [ ] Step 1：写失败测试（预算截断、单条超预算、`maxBytes<=0`、空队列、损坏记录交互、不逐条 `Stat`）：

```go
func TestReadBatchRespectsByteBudget(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	const n = 100
	for i := 0; i < n; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("r"), 1024) }); err != nil {
			t.Fatal(err)
		}
	}
	events, next, err := s.ReadBatch(0, 500, 10<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 10 {
		t.Fatalf("len=%d，期望 10 条（10KiB 预算）", len(events))
	}
	for i, ev := range events {
		if ev.Sequence != uint64(i+1) || len(ev.Data) != 1024 {
			t.Fatalf("第 %d 条异常: seq=%d len=%d", i, ev.Sequence, len(ev.Data))
		}
	}
	if next != events[len(events)-1].Sequence {
		t.Fatalf("nextAfter=%d，期望 %d", next, events[len(events)-1].Sequence)
	}
	// 用 nextAfter 续读：不重复、不跳号。
	more, _, err := s.ReadBatch(next, 500, 10<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 10 || more[0].Sequence != next+1 {
		t.Fatalf("续读错误: len=%d first=%d", len(more), more[0].Sequence)
	}
}

func TestReadBatchReturnsSingleEventLargerThanBudget(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("b"), 64<<10) }); err != nil {
		t.Fatal(err)
	}
	events, next, err := s.ReadBatch(0, 500, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || len(events[0].Data) != 64<<10 || next != events[0].Sequence {
		t.Fatalf("超预算大事件必须单独返回: len=%d next=%d", len(events), next)
	}
}

func TestReadBatchNoByteLimitAndEmptyQueue(t *testing.T) {
	s := openTestFileSpool(t, t.TempDir())
	events, next, err := s.ReadBatch(0, 500, 0)
	if err != nil || len(events) != 0 || next != 0 {
		t.Fatalf("空队列: events=%v next=%d err=%v", events, next, err)
	}
	for i := 0; i < 5; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("e") }); err != nil {
			t.Fatal(err)
		}
	}
	events, next, err = s.ReadBatch(0, 0, 0) // maxCount<=0 且不限字节
	if err != nil || len(events) != 5 || next != 5 {
		t.Fatalf("不限预算: len=%d next=%d err=%v", len(events), next, err)
	}
}

func TestReadBatchRetiresCorruptRecordAndContinues(t *testing.T) {
	dir := t.TempDir()
	s := openTestFileSpool(t, dir)
	for i := 0; i < 3; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("payload") }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// 翻转 seq=2 记录的密文首字节：帧结构完好，仅 AEAD 校验失败。
	seg := singleSegmentPath(t, dir)
	scanned, _, err := scanSegment(realFS(), seg, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	target := scanned.records[1]
	f, err := os.OpenFile(seg, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], target.Offset+recordHeaderSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	b[0] ^= 0xff
	if _, err := f.WriteAt(b[:], target.Offset+recordHeaderSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, next, err := reopened.ReadBatch(0, 500, 0)
	if err != nil {
		t.Fatalf("损坏记录不得返回硬错误: %v", err)
	}
	if len(events) != 2 || events[0].Sequence != 1 || events[1].Sequence != 3 {
		t.Fatalf("应跳过 seq2: %+v", events)
	}
	if next != 3 || reopened.Stats().CorruptRetired != 1 {
		t.Fatalf("next=%d stats=%+v", next, reopened.Stats())
	}
	if _, _, err := reopened.ReadBatch(0, 500, 0); err != nil {
		t.Fatal(err)
	}
	if got := reopened.Stats().CorruptRetired; got != 1 {
		t.Fatalf("退休必须幂等，CorruptRetired=%d", got)
	}
}

func TestReadBatchDoesNotStatPerRecord(t *testing.T) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return []byte("s") }); err != nil {
			t.Fatal(err)
		}
	}
	before := fs.statCalls()
	if _, _, err := s.ReadBatch(0, 500, 0); err != nil {
		t.Fatal(err)
	}
	if got := fs.statCalls() - before; got > 2 {
		t.Fatalf("ReadBatch 触发了 %d 次 Stat，必须按段而不是按记录", got)
	}
}

func BenchmarkFileSpoolReadBatch(b *testing.B) {
	s, err := OpenFileSpoolWithOptions(b.TempDir(), Options{MaxBytes: 512 << 20, SegmentBytes: 8 << 20})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("q"), 4096)
	for i := 0; i < 10000; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := s.ReadBatch(0, 500, 1<<20); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "batches/s")
}
```

- [ ] Step 2：`go test ./agent/internal/spool/ -run TestReadBatch -v` 失败。
- [ ] Step 3：实现：按段顺序遍历，每个段文件只 open 一次；逐条解密后先判预算再追加（`maxBytes > 0 && len(out) > 0 && total+len(data) > maxBytes` 时立即返回，**不打开后续段**；`maxCount > 0 && len(out) >= maxCount` 同理）；损坏记录走 `Retire` 后继续；`nextAfter` 在无返回时等于 `after`。`Pending` 改为包装，内存 `Spool` 同步实现。
- [ ] Step 4：`go test ./agent/internal/spool/ -run TestReadBatch -v` 与 `go test -run '^$' -bench BenchmarkFileSpoolReadBatch -benchmem ./agent/internal/spool/` 通过；确认 alloc-bytes/op 约 1MiB（≤2×`maxBytes`），不是 152MB 量级。
- [ ] Step 5：提交 `feat(agent/spool): ReadBatch 字节预算流式批量读`。

### Task 9：transport 集成（Enqueue、handleAck、QueueStats）

**Files:**
- 修改 `agent/internal/transport/client.go`（仅 Enqueue 与 Dropped 邻近区域、以及 recvLoop 291 行一处）、新建 `agent/internal/transport/ack.go`、`agent/internal/transport/ack_test.go`、修改 `agent/internal/transport/flush_test.go`（仅 `staticQueue` 签名）

**Interfaces:**
- Consumes：`spool.Queue` 新接口
- Produces：

```go
// ack.go
func (c *Client) handleAck(through uint64)
// client.go
func (c *Client) QueueStats() spool.Stats { return c.spool.Stats() }
```

- [ ] Step 1：写失败测试（使用新的假 Queue）：

```go
type fakeQueue struct {
	mu     sync.Mutex
	acked  []uint64
	retired []uint64
	failNext bool
}

func (q *fakeQueue) AppendFunc(build func(uint64) []byte) (spool.Event, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failNext {
		q.failNext = false
		return spool.Event{Sequence: 9}, syscall.ENOSPC
	}
	return spool.Event{Sequence: 1, Data: build(1)}, nil
}
// 其余方法最小实现：ReadBatch/Pending 返回空、Ack 追加记录、Stats 返回计数。

func TestHandleAckForwardsToQueue(t *testing.T) {
	q := &fakeQueue{}
	c := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, q, "inst", "v", "darwin", "arm64")
	c.handleAck(42)
	if len(q.acked) != 1 || q.acked[0] != 42 {
		t.Fatalf("acked=%v", q.acked)
	}
}

func TestEnqueueWriteFailureIsCountedNotDroppedSilently(t *testing.T) {
	q := &fakeQueue{failNext: true}
	c := NewClient(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, q, "inst", "v", "darwin", "arm64")
	c.Enqueue(&agentv1.RuntimeEvent{EventId: "e"})
	if st := c.QueueStats(); st.WriteFailed != 1 {
		t.Fatalf("WriteFailed=%d", st.WriteFailed)
	}
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现 `handleAck`（`Ack` 返回 `ErrAckOutOfRange` 时记日志并保留计数）与 `Enqueue` 错误处理（限频日志，例如每 30s 最多一条 Warn）；`staticQueue` 适配新签名。
- [ ] Step 4：`go test ./agent/internal/transport/` 通过。
- [ ] Step 5：提交 `feat(agent/transport): Enqueue 错误上报与 ACK 越界防护接入`。

### Task 10：App 覆盖缺口上报

**Files:**
- 新建 `agent/internal/app/coverage.go`、`agent/internal/app/coverage_test.go`；修改 `agent/internal/app/events.go`（仅 86-100 行块）、`agent/internal/app/app.go`（仅 202-206 行 + `defer sp.Close()`）

**Interfaces:**
- Consumes：`transport.Client.QueueStats()`、`spool.Stats`
- Produces：

```go
type coverageCounters struct {
	Dropped     uint64 // CapacityDropped
	Corrupt     uint64 // CorruptRetired
	LostTail    uint64
	WriteFailed uint64
	AckRejected uint64
}

func coverageDelta(prev, cur coverageCounters) (coverageCounters, bool)
func coverageGapEvent(delta coverageCounters, st spool.Stats, unclean bool, syncWindowMS int) *agentv1.RuntimeEvent
```

- [ ] Step 1：写失败测试：

```go
func TestCoverageDeltaReportsOnlyIncrements(t *testing.T) {
	prev := coverageCounters{Dropped: 3, Corrupt: 1}
	cur := coverageCounters{Dropped: 5, Corrupt: 1, WriteFailed: 2}
	delta, nonzero := coverageDelta(prev, cur)
	if !nonzero || delta.Dropped != 2 || delta.Corrupt != 0 || delta.WriteFailed != 2 {
		t.Fatalf("delta=%+v nonzero=%v", delta, nonzero)
	}
}

func TestCoverageGapEventCarriesReasonAndCounts(t *testing.T) {
	ev := coverageGapEvent(coverageCounters{Corrupt: 2}, spool.Stats{Depth: 7, OldestSequence: 11}, false, 200)
	if ev == nil || ev.NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("ev=%+v", ev)
	}
	fields := ev.NormalizedFields.AsMap()
	if fields["events_corrupt"] != float64(2) || fields["reason"] != "spool_corrupt" {
		t.Fatalf("fields=%v", fields)
	}
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现 `coverage.go`；`events.go` 的 tick 中把 `client.Dropped()` 逻辑替换为 `st := client.QueueStats()` + `coverageDelta`，保留 `events_dropped` 字段语义（=CapacityDropped delta）；启动首次 tick 若 `st.Unclean` 额外上报 `spool_unclean_shutdown`；`app.go` 构造 `Options` 并 `defer sp.Close()`。
- [ ] Step 4：`go test ./agent/internal/app/` 通过。
- [ ] Step 5：提交 `feat(agent): 覆盖缺口分类上报与队列关闭`。

### Task 11：v1 `queue` 目录迁移与回滚备份

**Files:**
- 新建 `agent/internal/spool/legacy.go`、`agent/internal/spool/legacy_test.go`

**Interfaces:**
- Produces：

```go
func migrateLegacy(fs fileOps, dir string) (migrated bool, err error)
```

- [ ] Step 1：写失败测试：

```go
func TestMigrateLegacyQueueLogKeepsRecordsAndArchivesOriginal(t *testing.T) {
	dir := t.TempDir()
	writeLegacyQueue(t, dir, 5) // 写 5 条 v1 帧 + v1 meta{last_acked:2,next_seq:6}
	s, err := OpenFileSpoolWithOptions(dir, testOptions())
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	defer s.Close()
	if s.LastAcked() != 2 || s.NextSequence() != 6 {
		t.Fatalf("游标未迁移: last=%d next=%d", s.LastAcked(), s.NextSequence())
	}
	pending, _ := s.Pending(2, 0)
	if len(pending) != 3 || pending[0].Sequence != 3 {
		t.Fatalf("迁移后 Pending=%+v", pending)
	}
	entries, _ := os.ReadDir(dir)
	if !contains(entries, "queue.log.v1") || !contains(entries, "queue.meta.v1") {
		t.Fatalf("必须保留回滚备份: %v", entries)
	}
}

func TestMigrateLegacyTruncatesTornTail(t *testing.T) {
	// v1 文件末尾半条记录：迁移后完整记录全在，残尾不计缺口，原文件仍备份。
}
```

- [ ] Step 2：测试失败。
- [ ] Step 3：实现：检测 `queue.log` 且无 `seg-*` → 扫描（复用 `scanSegment` 的帧逻辑）→ 按 `SegmentBytes` 切段复制**密文原样**（不重新加密，保留 v1 无 AAD 兼容）→ `rename queue.log → queue.log.v1`、`queue.meta → queue.meta.v1` → 写 meta v2（`ack_through = v1.last_acked`，`next_sequence = max(v1.next_seq, maxSeq+1, ack+1)`）→ `SyncDir`。任何失败保留原文件并返回 error（下次启动重试）。
- [ ] Step 4：测试通过。
- [ ] Step 5：提交 `feat(agent/spool): v1 队列迁移与回滚备份`。

### Task 12：基准测试与 -race 并发测试

**Files:**
- 新建 `agent/internal/spool/bench_test.go`、`agent/internal/spool/race_test.go`

- [ ] Step 1：写基准与并发测试：

```go
func BenchmarkFileSpoolAppendWithBacklog(b *testing.B) {
	s, err := OpenFileSpoolWithOptions(b.TempDir(), Options{MaxBytes: 512 << 20, SegmentBytes: 8 << 20})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("z"), 512)
	for i := 0; i < 50000; i++ { // 建立积压，验证 append 不随积压变慢
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return payload }); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "appends/s")
}

func BenchmarkFileSpoolAckPerRecord(b *testing.B) {
	fs := newFaultFS()
	s, err := openFileSpool(fs, "/queue", testOptions())
	if err != nil {
		b.Fatal(err)
	}
	const records = 1000
	for i := 0; i < records; i++ {
		if _, err := s.AppendFunc(func(uint64) []byte { return bytes.Repeat([]byte("y"), 128) }); err != nil {
			b.Fatal(err)
		}
	}
	s.syncInterval = 0 // 关闭周期刷写，只测 ACK 自身写入
	mark := fs.writtenBytes()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Ack(uint64(i%records + 1)); err != nil && !errors.Is(err, ErrAckOutOfRange) {
			b.Fatal(err)
		}
	}
	written := fs.writtenBytes() - mark
	b.ReportMetric(float64(written)/float64(records*148), "write-amplification")
}

func BenchmarkFileSpoolPendingBatch(b *testing.B) {
	// 写入 10000 条，按 256 条/页循环 Pending，报告 records/s。
}

func TestConcurrentAppendAckPending(t *testing.T) {
	s, err := OpenFileSpoolWithOptions(t.TempDir(), testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var published atomic.Uint64
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ev, err := s.AppendFunc(func(uint64) []byte { return []byte("e") })
				if err != nil {
					t.Errorf("append: %v", err)
					return
				}
				for {
					cur := published.Load()
					if ev.Sequence <= cur || published.CompareAndSwap(cur, ev.Sequence) {
						break
					}
				}
			}
		}()
	}
	wg.Add(1)
	go func() { // 只 ACK 已成功入队的最高序号
		defer wg.Done()
		for i := 0; i < 200; i++ {
			if p := published.Load(); p > 0 {
				if err := s.Ack(p); err != nil && !errors.Is(err, ErrAckOutOfRange) {
					t.Errorf("ack: %v", err)
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Add(2)
	for r := 0; r < 2; r++ {
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if _, err := s.Pending(0, 32); err != nil {
					t.Errorf("pending: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
```

- [ ] Step 2：运行基准记录基线（当前实现 `BenchmarkFileSpoolAppend` 约 203–285µs/次；逐条 ACK 写放大 > 500×）。
- [ ] Step 3：实现缺失的测试钩子（`syncInterval` 字段、`activeSegmentPath` 辅助）并确保并发正确性。
- [ ] Step 4：`go test -race ./agent/internal/spool/` 通过；基准达标（见第 6 节）。
- [ ] Step 5：提交 `test(agent/spool): 基准与并发回归`。

### Task 13：全量验收与文档收尾

**Files:**
- 修改 `agent/CLAUDE.md`（若 Task 1 未覆盖完整 spool 行为说明）

- [ ] Step 1：运行并记录：

```bash
gofmt -l agent/internal/spool agent/internal/transport agent/internal/app agent/internal/config
go vet ./agent/...
go test ./agent/internal/spool/... ./agent/internal/transport/... ./agent/internal/app/... ./agent/internal/config/...
go test -race ./agent/internal/spool/... ./agent/internal/transport/...
GOOS=windows go build ./agent/cmd/axivow-agent
GOOS=linux go build ./agent/cmd/axivow-agent
go build ./agent/cmd/axivow-agent
```

- [ ] Step 2：`TestAccountingInvariant`（静默后 `allocated == delivered + dropped + corrupt + lostTail + writeFailed`）通过。
- [ ] Step 3：确认 `git status` 只包含本计划列出的文件（以及与其他工作流协调后的 `client.go`/`app.go` 片段）。
- [ ] Step 4：提交 `chore(agent): spool 修复验收与文档`。

---

## 5. 迁移与回滚

**升级（无人工步骤）：**
- 首次以新版本启动时，`OpenFileSpoolWithOptions` 检测 `queue.log` 且无 `seg-*`，自动迁移（Task 11）。迁移保留 `queue.log.v1` 与 `queue.meta.v1` 作为回滚备份，不删除。
- 已有积压（≤512 MiB）在迁移中按原顺序写入分段；密文原样复制，不重新加密、不丢弃。迁移耗时约等于一次顺序读写（开发机 SSD <2s/512MiB）；迁移期间 daemon 尚未开始上报，日志记录开始/结束与记录数。
- v1 `last_acked` 可能包含旧版淘汰造成的“虚报 ACK”：迁移后这些 seq 直接视为已确认（它们本就被淘汰且当时的 `Dropped()` 已上报过），不重复计数，文档中明确该历史口径。
- 迁移失败（磁盘满、只读）：保留原文件并令 daemon 启动失败（与现状一致），日志说明原因；修复磁盘后下次启动重试，不丢数据。

**回滚（降级到旧二进制）：**
1. 停止 Agent 服务。
2. 删除新格式文件：`queue/seg-*.log`、`queue/queue.meta`、`queue/queue.lock`。
3. 恢复：`mv queue/queue.log.v1 queue/queue.log`、`mv queue/queue.meta.v1 queue/queue.meta`。
4. 启动旧版本。旧二进制会从头扫描 v1 日志；若备份曾带残尾，旧版本会按旧行为在残尾处停止（这是被回滚到的既有缺陷，需接受）。
5. 若从未迁移（`queue.log.v1` 不存在），回滚无需操作。

**回滚后再次升级**：迁移会重新执行；由于 v1 备份未被修改，结果一致。注意回滚期间新格式中入队的事件只在 `seg-*` 中，删除前如需保留，可先停服务并人工导出（当前不提供导出工具，属可接受损失，需在发布说明中写明）。

---

## 6. 测试与验收门槛

**必跑命令：**

```bash
go test ./agent/internal/spool/...
go test -race ./agent/internal/spool/...
go test ./agent/internal/transport/... ./agent/internal/app/... ./agent/internal/config/...
go vet ./agent/...
gofmt -l agent/internal/spool agent/internal/transport agent/internal/app agent/internal/config
GOOS=windows go build ./agent/cmd/axivow-agent
GOOS=linux go build ./agent/cmd/axivow-agent
go test -run '^$' -bench 'FileSpool(AppendWithBacklog|AckPerRecord|PendingBatch|ReadBatch)$' -benchmem ./agent/internal/spool/
```

**定量门槛（开发机 macOS/Apple Silicon + SSD；VM 上按硬件放宽并以“不随积压增长”为准）：**

| 指标 | 目标 | 说明 |
| --- | --- | --- |
| append 吞吐（50k 积压后） | ≥ 5,000 ops/s（≤200µs/op） | 现状 203–285µs/op，其中 82% 为 meta 写 |
| append 随积压退化 | 10k 与 200k 积压的 ops/s 比值 ≥ 0.8 | 验证不随积压线性变慢 |
| 逐条 ACK 写放大 | ≤ 2×（`write-amplification` 指标） | 现状 >500×；新实现应接近 0（仅 meta 合并写） |
| `Pending` 批量读 | ≥ 30,000 records/s | 现状 13.7µs/条逐条 open |
| `ReadBatch` 预算读 | alloc-bytes/op ≈ 1 MiB（≤2×`maxBytes`），≥ 10,000 records/s | 替换“取 500 条再按 1MiB 截断”的一次性 152MB 物化；不逐条 `Stat`、不预解密后续段 |
| 恢复 512 MiB | ≤ 2s 且 0 条完整记录丢失 | 段扫描，不逐条解密 |
| 覆盖缺口守恒 | `TestAccountingInvariant` 精确相等 | 见第 2 节不变量 1 |
| 并发正确性 | `-race` 干净，无 panic | `TestConcurrentAppendAckPending` |
| 故障注入 | ENOSPC、短写、Truncate 失败、rename 失败、meta 损坏、中段损坏、越界 ACK 全部有测试 | 不得跳过 |

**需在专用 VM 验证（不得在开发机以系统服务方式执行）：**
- macOS（`10.211.55.9`，LaunchDaemon）与 Linux（systemd）：真实掉电/强制断电后残尾恢复、`Unclean` 上报、容量淘汰、升级迁移与回滚。
- Windows：独占句柄锁、NTFS 目录 fsync 行为、杀毒软件持有活动段句柄时 unlink 的失败路径（应计数重试，不影响 append）。
- 只读队列目录、`ENOSPC`、磁盘配额：daemon 不崩溃循环，日志明确，恢复写入后自动继续。

---

## 7. 风险与未决问题

1. **fsync 成本与掉电窗口（已决策）**：`batched` 模式掉电可丢失 ≤ `sync_interval_ms`（默认 200ms）的已接受事件，靠 `Unclean` 标记显式上报而非精确计数（无 fsync 时不可精确区分）。若安全要求更严，可切 `sync_mode: each`，代价是吞吐下降，需要在 VM 上实测目标平台的下限并写入发布说明。
2. **Windows 目录 fsync 不受支持**：`SyncDir` 在 Windows 为 best-effort（失败不阻断，仅 debug 日志）；meta 依赖 rename 的原子性而非目录 fsync。需 VM 验证异常断电下的 meta 完整性（预计表现为重建 + `Unclean`，可接受）。
3. **Windows `syscall.CreateFile` 独占句柄**：若系统策略或安全软件阻止独占打开，队列会启动失败。回退方案是 pidfile 锁，但可靠性更低；如 VM 验证失败，需在配置中增加 `spool_lock: none`（默认 `exclusive`）并记录覆盖缺口——**本方案暂不实现该开关，列入待决**。
4. **非活动段 unlink 失败**（Windows 打开句柄、只读挂载）：`Ack` 返回 error、计数 `UnlinkFailed`（需新增计数），下次 ACK/启动重试；段残留会在恢复时按 `lastSeq ≤ ackThrough` 删除，不会重复投递。
5. **迁移期间的启动延迟**：512 MiB 一次性迁移占用启动时间；若现场积压接近上限且磁盘慢（HDD），可能数十秒。缓解：迁移前日志打印预估记录数；不实现增量迁移（增加复杂度，收益有限）。
6. **Backend ACK 语义**：`acknowledged_through_sequence` 注释为“highest contiguous”，实现是批次 `max(seq)`。本方案按实现适配（Agent 保证发送前缀连续或已退休），不改 Backend。若后端未来改为严格连续语义，Agent 的退休缺口会导致 ACK 停在缺口前，需要在协议中增加 gap 声明——**列为跨团队未决项，不阻塞本次修复**。
7. **`Retire` 的新接口面**：`flush` 的反序列化失败路径必须调用 `Retire`（W4 负责）。若 W4 未同步，proto 层损坏数据仍会被跳过且不计入缺口——这是两个工作流合并顺序上的风险，验收时必须检查 `flush` 不再静默推进。
8. **append 全程持锁（含 proto marshal）**：单生产者（eventLoop）下无影响；多采集器并发时锁竞争可能成为上限。若基准显示竞争明显，可在后续任务中把 marshal 移出锁并引入有序写队列，但会破坏“seq 顺序 == 落盘顺序”的简单恢复假设，本次不做。
9. **内存 Spool 与 FileSpool 的 Stats 语义**：离线模式与测试使用内存 `Spool`，其 `Retire`/`Stats` 需保持同一语义以免消费方分叉；测试中必须覆盖两者。
