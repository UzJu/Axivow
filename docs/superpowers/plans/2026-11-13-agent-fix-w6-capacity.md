# Agent 资源泄漏与容量边界（W6）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 Axivow 探针的每个持久化结构、内存分配和按会话/用户/主机增长的映射加上硬上限、淘汰策略与可观测缺口，使 root daemon + 每用户 helper 在 7x24 与停机积压场景下 CPU/IO/内存有界。

**Architecture:** 写者侧把每用户事件文件切成「活动段 + 上一段」两段并在固定 8 MiB 处轮转，保证 daemon 停机期间写入也有硬上限；读者改为流式尾窗读取（重启只读固定窗口），轮转/截断与读取都通过独立锁文件串行化。所有 TTL/LRU 清理统一挂到 daemon 的 maintenance 循环（启动先跑一次），清理失败和丢弃字节以 `AxivowCoverageGap` 上报，不允许静默。升级改为流式下载 + 流式解包，Mods 队列改为按字节限流，发现循环用本地目录指纹缓存跳过未变化 Skill 的归档上传。

**Tech Stack:** Go 1.26（标准库：`os`、`bufio`、`encoding/json`、`compress/gzip`、`archive/tar`、`crypto/sha256`、`time`、`sync/atomic`）、YAML 配置（现有 `internal/config`）、`golang.org/x/sys`（已在用，仅 Windows 服务与 inotify）、表驱动 Go 测试与 benchmark。

**Spec:** 本计划的「设计决策」与「目标不变量」章节即为 spec；边界依据根 `CLAUDE.md` 安全约定、`agent/CLAUDE.md` 与 `docs/architecture/phase-1-implementation-details.md`。没有独立 spec 文件。

## Global Constraints

- Go 基线 1.26.10：根 `go.mod` 保持 `go 1.26.0` + `toolchain go1.26.10`。
- 只从显式 YAML 配置文件读取配置；禁止 `os.Getenv`/`os.LookupEnv`/dotenv/`${VAR}` 插值；CLI flag 只用于指定配置路径或一次性操作。
- 标准库优先；本计划不新增第三方依赖。`golang.org/x/sys` 仅用于既有的 Windows service 与 Linux inotify 代码。
- 禁止 git worktree；所有改动在当前工作目录完成。
- 所有 Go 代码经 `gofmt`；单文件保持单一职责，新增逻辑优先放入新文件，已超长文件（`helper/server.go`、`app/discovery.go`）不再追加新职责。
- 面向用户日志与文档中文；协议字段、代码标识符保留原文。
- 不可信 Skill/事件内容不得进入日志；清理与丢弃只记录计数、字节数和哈希路径。
- 单元测试与代码包同目录；平台专属测试加 `//go:build` 约束并注明平台；真实端点行为（服务重启、Windows 文件共享、inotify）必须在测试 VM 验证，不得用开发机替代。

---

## 目标不变量（验收基准）

| 结构 | 硬上限 | 淘汰/可见性 |
| --- | --- | --- |
| 每用户事件文件 | 活动段 8 MiB + 上一段 8 MiB（各允许 1 条超长记录，≤2 MiB） | 写者轮转；截断回退写 `AxivowCoverageGap`（`bytes_discarded`） |
| 重启读取 | 单次 ≤ 8 MiB 尾窗 | 跳过字节数计入 `AxivowCoverageGap` |
| 单事件处理峰值 | ≤ 4×事件大小 | 批次字节预算 1 MiB + 单事件放行 |
| 升级 | 磁盘 ≤ 256 MiB artifact，内存 ≤ 2 MiB | 流式下载/解包，临时文件失败清理 |
| 会话 PID 文件 | 每用户 ≤ 1024 个、TTL 24h | 启动 + 周期清理，删除计数与失败上报 |
| judgment-risk.json | ≤ 512 条、≤ 256 KiB、TTL 24h | 按分数/时间淘汰，文件超限继续削减 |
| Mods 队列 | ≤ 32 MiB | 超限 503 + `RejectedQueueBytes` 计数 |
| runByID / DNS 缓存 | 4096 / 256 条 | 最旧淘汰、过期清除 |
| Windows 日志 | 32 MiB × (1+3 备份) | 写者轮转 |
| inotify 新目录 | ≤ 4096 watch | 失败/达上限记覆盖缺口（路径哈希） |
| Skill 上传 | 未变化不重传 | 目录指纹缓存 ≤ 4096 条、30 天 |

---

## 设计决策

### a) 每用户事件文件（`runtime/eventlog.go`、`app/events.go`）

备选：

1. **写者侧滚动（推荐）**：活动文件 `events.jsonl` + 上一段 `events.jsonl.1`。每次 append 在**独立锁文件** `events.jsonl.lock` 上加排他锁；持锁期间若活动段 > 8 MiB，先 `os.Remove(.1)`、再 `os.Rename(active, .1)`，随后向新活动段写入。读者按 `.1` → `active` 顺序读，`.1` 完全消费后删除。
2. 读者侧尾读：只解决重启 OOM，daemon 停机期间文件仍无界增长，不满足不变量。
3. 分段多文件（N 段）：顺序与 offset 管理复杂，收益不高于两段方案。

推荐 1，理由：上限由**写者**保证（daemon 不在线也成立）；两段即自然保留一段停机积压；读者消费顺序确定。锁必须从数据文件迁到独立锁文件：`rename` 会让两个写者分别锁住新旧 inode。写者每次只 `write()` 一条完整 JSONL（锁内），因此段边界落在记录边界；崩溃留下的半行由读者「不消费尾部半行」规则处理，且 `.1` 中半行超过 60s（按文件 mtime）视为死行：跳过并上报，允许该段被删除，避免一段永久钉住。

轮转失败（Windows 下读者以不共享删除方式打开、或 rename 被占用）时退化为**锁内截断 + 立即写入一条覆盖缺口**，`detail` 只含 `bytes_discarded` 与 `reason`，保证上限仍然成立且丢弃可观测。

截断阈值：`state.event_file_max_bytes` 保留为**读者侧快速回收阈值**（默认 8 MiB，校验上限从 256 MiB 收紧到 8 MiB），写者硬上限是不经配置的常量 `EventSegmentHardMaxBytes = 8 << 20`，因为 hook 进程调用 `AppendEventRecord` 时不携带配置对象。

### b) 内存上限（`transport/client.go`、`app/upgrade.go`、`update/apply.go`、`runtime/eventlog.go`）

- `Pending` 字节预算**依赖 W1 契约、由 W1 在 spool 层实现**，W6 不修改 `agent/internal/spool/`。W1 已定稿为「分段日志 + 游标 ACK、整段删除」，因此 W6 要求 W1 在 `Queue`/`FileSpool` 上提供按字节预算的批次读取（精确目标签名见下方「W1 契约依赖」）。W1 的实现必须在解密前按记录长度累加预算，避免「先解 500 条再按 1 MiB 截断」。W6 **只改消费者** `transport/client.go:394-434` 的 `flush`，通过窄接口调用；W1 未落地前回退 `Pending(after, 64)`（最坏 64 MiB，仍远小于实测 152 MB）。
- W1 已负责的 spool 内部事项（append meta 落盘去抖、损坏记录长度校验、跨进程单实例锁、ACK 写放大、`Retire/Stats/Close`）**不在本计划重复**，W6 任务中不得出现这些改动。
- 事件读者改为 `bufio.Reader` 流式逐行，不再 `io.ReadAll`；重启首读使用 `ReadEventRecordsWindow`：`offset==0 && size>window` 时 seek 到 `size-window`，丢弃到第一个 `\n`，跳过字节数上报；单行上限沿用 2 MiB。
- 升级改为 `ApplyStream(o Offer, src io.Reader, size int64)`：边下载边 SHA-256 到 `<ExePath>.artifact`（≤256 MiB），再从该文件流式解 tar.gz 到 `<ExePath>.new`（压缩炸弹上限沿用解包上限）。内存只有 64 KiB copy buffer + 原始头。
- JSON 编解码：事件行继续 `json.Unmarshal`（每行已限长）；写路径复用同一个 `[]byte` 组装函数，不使用全局池（避免并发误用）。

### c) TTL/清理

统一 `App.runMaintenance(ctx)`：启动先 `cleanupOnce`，之后每 `runtime.maintenance_interval_seconds`（默认 600）执行。清理对象：会话 PID 文件（daemon 自身 spool 目录 + 每个发现 home 的 `.axivow/sessions`）、runByID、DNS 缓存、Skill 上传缓存。每次清理返回 `{Removed, Failed}`；`Failed>0` 或错误时写 `AxivowCoverageGap`（`reason=maintenance_cleanup_failed`，`detail=<cleaner,removed,failed>`），并 `logger.Warn`。`probe_session` 的 5s 全量重扫改为「先 `stat` 按 mtime 过滤 + 最多读 1024 个最新文件」，不再逐文件 read+JSON。

### d) 队列与发现循环

- Mods 桥接：`queueBytes atomic.Int64`，入队前 `Add(len)`，超过 `maxQueueBytes` 立即回退并返回 503；worker 出队后 `Add(-len)`。新增 `Stats.RejectedQueueBytes`。
- 发现循环：新增本地 `skill-upload-cache.json`，键为 `AssetID`，值含目录指纹（`sha256(rel path|size|mtime)`，不读文件内容）、上次归档 SHA-256、状态、时间。指纹一致且状态为 `uploaded`/`too_large` 时跳过归档与上传，并从缓存回填 `ContentHash`/`Version`，保证快照稳定。不做额外 home 全量遍历：home 级「增量」由各 Skill 目录指纹聚合而成，避免新增 IO。

### e) 配置字段（交给配置整合任务按本表落地）

| 字段 | 默认 | 校验 |
| --- | --- | --- |
| `state.event_file_max_bytes`（既有） | 8 MiB | 64 KiB–8 MiB（上限收紧） |
| `state.event_read_window_bytes` | 8 MiB | 64 KiB–64 MiB |
| `state.session_record_ttl_hours` | 24 | 1–168 |
| `state.session_record_max_per_user` | 1024 | 64–8192 |
| `runtime.maintenance_interval_seconds` | 600 | 60–86400 |
| `runtime.judgment_risk_max_sessions` | 512 | 32–4096 |
| `runtime.judgment_risk_ttl_hours` | 24 | 1–168 |
| `runtime.mods_queue_max_bytes` | 32 MiB | 1 MiB–256 MiB |
| `runtime.run_map_max_entries` | 4096 | 256–65536 |
| `discovery.incremental_upload`（`*bool`，nil=开） | true | — |
| `discovery.upload_cache_max_entries` | 4096 | 64–65536 |

`judgment_risk_*` 经 `helper.Options` 传给每用户 helper；其余在 daemon 内消费。

---

## 文件结构与所有权边界

| 文件 | 职责 | 协作边界 |
| --- | --- | --- |
| `agent/internal/config/config.go` | 上表字段、默认值、范围校验 | 只追加字段，不改既有字段语义（`event_file_max_bytes` 上限收紧是本计划唯一语义变化） |
| `agent/internal/runtime/eventlog.go` | `AppendEventRecord` 改走锁文件 + 轮转；`ReadEventRecords` 流式化 | **W1 先改**：W1 在 `app/events.go` 增加缺口上报与 spool 缺口语义；本计划在 W1 合并后再改截断/轮转调用点 |
| `agent/internal/runtime/eventlog_rotate.go`（新建） | 段路径、锁文件、轮转、`.1` 删除、尾窗读取 | 新建文件，不与 W1 冲突 |
| `agent/internal/app/events.go` | `eventSpoolPaths` 加入 `.1` 并按 `.1` 优先排序；使用窗口读取；截断/删除调用 | 与 W1 共享：**只允许 W1 先改缺口上报，本计划后改截断与段遍历** |
| `agent/internal/transport/client.go` | `flush` 消费 W1 `ReadBatch` 字节预算；回退上限 64 | **W4 拥有 transport**：W4 的发送/重连改动先合并，本计划只替换 `flush` 中的批次读取与 `more` 计算 |
| `agent/internal/spool/spool.go` | `ReadBatch` 契约（仅声明/消费） | **不改实现**；由 W1 在 `Queue` 接口与 `FileSpool` 实现，含分段日志、游标 ACK、`Retire/Stats/Close`、meta 去抖、损坏长度校验、单实例锁、ACK 写放大 |
| `agent/internal/app/upgrade.go` | 流式下载到临时 artifact | 无其他负责人共享 |
| `agent/internal/update/apply.go`、`extract.go` | `ApplyStream`、`ExtractAgentBinaryFile` | 保留旧 `Apply` 供测试，仅内部改流式 |
| `agent/internal/runtime/sessionmap.go` | `CleanupSessionRecords`、`ListSessionPIDsWindow` | 与 W2 无交集 |
| `agent/internal/app/probe_session.go` | 重载改用窗口/上限读取 | 与 W2 无交集 |
| `agent/internal/app/maintenance.go`（新建） | 统一清理循环与缺口上报 | 新增；`app/app.go` 只加一行启动 |
| `agent/internal/helper/server.go` | **仅删除** 655–702 的 risk 存储块 | **W2 拥有 risk 决策语义**：W2 先合并其 judge 流程改动；本计划只把存储搬入新文件并加容量/TTL |
| `agent/internal/helper/judgment_risk.go`（新建） | risk 表存储、兼容旧格式、容量/TTL | 同上 |
| `agent/internal/modsbridge/server.go` | 字节预算与 503 计数 | DLP 语义归 W3，不触碰 |
| `agent/internal/app/discovery.go` | 上传前查缓存、回填哈希 | 与 W1/W2 无交集 |
| `agent/internal/app/skill_upload_cache.go`（新建） | 指纹缓存与原子持久化 | 新建 |
| `agent/internal/app/session_runs.go` | runByID 加 lastSeen/LRU | 新建字段在 `app/app.go`（W5 若不改 app.go 则由本计划改） |
| `agent/internal/egress/resolver.go` | 缓存条目上限 + `PurgeExpired` | 新建方法，不改变解析语义 |
| `agent/internal/app/model_egress.go` | 过期定时器改为可取消 `time.Timer` | **W5 拥有 egress 生命周期**：本计划只改 `scheduleEgressExpiry` 的等待机制；W5 若重写生命周期则本任务交给 W5 一并改，保留 generation 语义 |
| `agent/internal/logging/rotate.go`（新建） | 通用大小轮转 writer | 无共享 |
| `agent/cmd/axivow-agent/service_windows.go` | 日志改用轮转 writer | 与 W5 部署任务无冲突 |
| `agent/internal/platform/linux/file.go` | 新目录监听失败/达上限上报覆盖缺口 | 无共享 |

**执行顺序约束：** W1（spool 与 `events.go` 缺口）→ 本计划 Task 2/3；W4（transport）→ Task 3；W2（helper judge 流程）→ Task 6；W5（egress 生命周期）→ Task 9 的 egress 部分。若上游未合并，执行者在任务开始时先确认文件未被他方修改（`git status -- <file>`），冲突则暂停并上报。

### W1 契约依赖（spool 分段日志 + 游标 ACK）

W1 已将 spool 改为分段日志 + 游标 ACK、整段删除，并新增 `Retire/Stats/Close`。W6 对 W1 的**唯一**新增要求是批次读取的字节预算；目标签名（W1 实现，W6 消费）：

```go
// 由 W1 在 spool 包内定义并实现；W6 不修改 spool 源码。
// ReadBatch 返回序号 > after 的连续记录。它在解密前按记录长度累加预算：
//   - 首条记录即使单独超过 maxBytes 也必须返回（否则该事件永远阻塞后续事件）；
//   - 后续记录在 total+len(record) > maxBytes 时停止；
//   - maxCount<=0 表示不限制条数；more 表示 after 之后仍有未返回记录。
func (s *FileSpool) ReadBatch(after uint64, maxCount int, maxBytes int64) (events []Event, more bool)

// Queue 接口同步新增，内存版 Spool 也必须实现（语义一致，便于测试）。
ReadBatch(after uint64, maxCount int, maxBytes int64) ([]Event, bool)
```

若 W1 最终采用 `ReadBatch(after, budget)` 或返回 `Batch{Events, Next, More}` 的变体，W6 Task 3 只调整 `batchReader` 适配函数与测试假实现，其余调用点不变。W6 不触碰：段文件命名/轮转、`queue.meta` 落盘去抖、损坏记录长度校验、跨进程单实例锁、ACK 写放大、`Retire/Stats/Close`。

**`app/events.go` 合并顺序：** W1 先改缺口上报块（`Dropped`/spool 容量缺口），并在其 PR 中保持 `TruncateEventFileFullyRead` 调用点不变；W1 合并后 W6 才改 `eventSpoolPaths` 的段遍历与截断/删除调用（Task 2 Step 3）。不得在 W1 未合并时先行改写同一函数。

---

## Task 1: 容量配置字段

**Files:**
- Modify: `agent/internal/config/config.go`（`RuntimeConfig`、`StateConfig`、`DiscoveryConfig`、`applyDefaults`、`Validate`）
- Modify: `configs/agent.yaml`（示例值）
- Test: `agent/internal/config/config_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `Config.Runtime.{MaintenanceIntervalSeconds, JudgmentRiskMaxSessions, JudgmentRiskTTLHours, ModsQueueMaxBytes, RunMapMaxEntries}`、`Config.State.{EventReadWindowBytes, SessionRecordTTLHours, SessionRecordMaxPerUser}`、`Config.Discovery.{IncrementalUpload *bool, UploadCacheMaxEntries}`，后续任务直接读取。

- [ ] **Step 1: 写失败测试**

```go
func TestCapacityDefaults(t *testing.T) {
	cfg := validConfig(t) // 既有 helper：Load(minimalYAML)，已应用默认值
	if cfg.Runtime.MaintenanceIntervalSeconds != 600 ||
		cfg.Runtime.JudgmentRiskMaxSessions != 512 ||
		cfg.Runtime.JudgmentRiskTTLHours != 24 ||
		cfg.Runtime.ModsQueueMaxBytes != 32<<20 ||
		cfg.Runtime.RunMapMaxEntries != 4096 {
		t.Fatalf("runtime 容量默认值不正确: %+v", cfg.Runtime)
	}
	if cfg.State.EventReadWindowBytes != 8<<20 ||
		cfg.State.SessionRecordTTLHours != 24 ||
		cfg.State.SessionRecordMaxPerUser != 1024 ||
		cfg.Discovery.UploadCacheMaxEntries != 4096 {
		t.Fatalf("state/discovery 容量默认值不正确: %+v %+v", cfg.State, cfg.Discovery)
	}
	if cfg.Discovery.IncrementalUpload != nil {
		t.Fatalf("incremental_upload 未显式配置时应保持 nil（缺省开启）")
	}
}

func TestCapacityValidationRejectsOutOfRange(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"event_file_max_bytes", func(c *Config) { c.State.EventFileMaxBytes = 256 << 20 }},
		{"event_read_window_bytes", func(c *Config) { c.State.EventReadWindowBytes = 1 << 10 }},
		{"session_record_ttl_hours", func(c *Config) { c.State.SessionRecordTTLHours = 0 }},
		{"session_record_max_per_user", func(c *Config) { c.State.SessionRecordMaxPerUser = 10 }},
		{"maintenance_interval_seconds", func(c *Config) { c.Runtime.MaintenanceIntervalSeconds = 10 }},
		{"judgment_risk_max_sessions", func(c *Config) { c.Runtime.JudgmentRiskMaxSessions = 8 }},
		{"mods_queue_max_bytes", func(c *Config) { c.Runtime.ModsQueueMaxBytes = 64 }},
		{"run_map_max_entries", func(c *Config) { c.Runtime.RunMapMaxEntries = 8 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig(t)
			tc.mut(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("越界值 %s 应校验失败", tc.name)
			}
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /Users/kye/Desktop/code/Axivow && go test ./agent/internal/config -run 'TestCapacity' -v`
Expected: FAIL（字段不存在）。

- [ ] **Step 3: 实现字段、默认值与校验**

```go
// RuntimeConfig 追加
MaintenanceIntervalSeconds int   `yaml:"maintenance_interval_seconds"`
JudgmentRiskMaxSessions    int   `yaml:"judgment_risk_max_sessions"`
JudgmentRiskTTLHours       int   `yaml:"judgment_risk_ttl_hours"`
ModsQueueMaxBytes          int64 `yaml:"mods_queue_max_bytes"`
RunMapMaxEntries           int   `yaml:"run_map_max_entries"`

// StateConfig 追加
EventReadWindowBytes     int64 `yaml:"event_read_window_bytes"`
SessionRecordTTLHours    int   `yaml:"session_record_ttl_hours"`
SessionRecordMaxPerUser  int   `yaml:"session_record_max_per_user"`

// DiscoveryConfig 追加
IncrementalUpload    *bool `yaml:"incremental_upload"`
UploadCacheMaxEntries int  `yaml:"upload_cache_max_entries"`
```

```go
func (c *Config) applyDefaults() {
	// 既有默认值保持不变，追加：
	if c.Runtime.MaintenanceIntervalSeconds == 0 {
		c.Runtime.MaintenanceIntervalSeconds = 600
	}
	if c.Runtime.JudgmentRiskMaxSessions == 0 {
		c.Runtime.JudgmentRiskMaxSessions = 512
	}
	if c.Runtime.JudgmentRiskTTLHours == 0 {
		c.Runtime.JudgmentRiskTTLHours = 24
	}
	if c.Runtime.ModsQueueMaxBytes == 0 {
		c.Runtime.ModsQueueMaxBytes = 32 << 20
	}
	if c.Runtime.RunMapMaxEntries == 0 {
		c.Runtime.RunMapMaxEntries = 4096
	}
	if c.State.EventReadWindowBytes == 0 {
		c.State.EventReadWindowBytes = 8 << 20
	}
	if c.State.SessionRecordTTLHours == 0 {
		c.State.SessionRecordTTLHours = 24
	}
	if c.State.SessionRecordMaxPerUser == 0 {
		c.State.SessionRecordMaxPerUser = 1024
	}
	if c.Discovery.UploadCacheMaxEntries == 0 {
		c.Discovery.UploadCacheMaxEntries = 4096
	}
}
```

```go
func (c Config) Validate() error {
	// ...既有校验保持不变，替换 event_file_max_bytes 一行并追加：
	if c.State.EventFileMaxBytes < 64<<10 || c.State.EventFileMaxBytes > 8<<20 {
		return fmt.Errorf("state.event_file_max_bytes 必须在 64 KiB 到 8 MiB 之间（写者硬上限 8 MiB）")
	}
	for _, check := range []struct {
		name string
		val, min, max int64
	}{
		{"state.event_read_window_bytes", c.State.EventReadWindowBytes, 64 << 10, 64 << 20},
		{"state.session_record_ttl_hours", int64(c.State.SessionRecordTTLHours), 1, 168},
		{"state.session_record_max_per_user", int64(c.State.SessionRecordMaxPerUser), 64, 8192},
		{"runtime.maintenance_interval_seconds", int64(c.Runtime.MaintenanceIntervalSeconds), 60, 86400},
		{"runtime.judgment_risk_max_sessions", int64(c.Runtime.JudgmentRiskMaxSessions), 32, 4096},
		{"runtime.judgment_risk_ttl_hours", int64(c.Runtime.JudgmentRiskTTLHours), 1, 168},
		{"runtime.mods_queue_max_bytes", c.Runtime.ModsQueueMaxBytes, 1 << 20, 256 << 20},
		{"runtime.run_map_max_entries", int64(c.Runtime.RunMapMaxEntries), 256, 65536},
		{"discovery.upload_cache_max_entries", int64(c.Discovery.UploadCacheMaxEntries), 64, 65536},
	} {
		if check.val < check.min || check.val > check.max {
			return fmt.Errorf("%s 必须在 %d 到 %d 之间，实际 %d", check.name, check.min, check.max, check.val)
		}
	}
	return nil
}
```

`configs/agent.yaml` 增加上述字段并写注释说明上限语义。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/config -v && go test ./agent/internal/config -run TestConfig -count=1`
Expected: PASS（既有配置测试全部通过）。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/config/config.go agent/internal/config/config_test.go configs/agent.yaml
git commit -m "feat(agent-config): add bounded capacity fields for W6"
```

---

## Task 2: 事件文件写者轮转与读者尾窗

**Files:**
- Modify: `agent/internal/runtime/eventlog.go`
- Create: `agent/internal/runtime/eventlog_rotate.go`
- Modify: `agent/internal/app/events.go`（W1 合并后）
- Test: `agent/internal/runtime/eventlog_rotate_test.go`、`agent/internal/app/events_test.go`

**Interfaces:**
- Consumes: `lockFile`/`unlockFile`（`filelock_unix.go` / Windows 对应实现）。
- Produces:
  - `const EventSegmentHardMaxBytes int64 = 8 << 20`
  - `func EventSegmentPaths(path string) []string`（返回 `[path+".1", path]`）
  - `func ReadEventRecordsWindow(path string, offset, windowBytes int64) (records []EventRecord, next int64, skipped int64, err error)`
  - `func DeleteEventSegmentIfFullyRead(segment string, readOffset int64) (bool, error)`
  - `func TruncateEventFileFullyRead(path string, maxBytes, readOffset int64) (bool, error)`（签名不变，锁改到锁文件）

- [ ] **Step 1: 写失败测试**

```go
func TestAppendEventRecordRotatesAtSegmentLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	const segmentMax = int64(64 << 10)
	rec := EventRecord{EventID: strings.Repeat("a", 128), NativeEventName: "x", ObservedAt: time.Now().UTC()}
	for i := 0; i < 2000; i++ {
		if err := appendEventRecord(path, rec, segmentMax); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	for _, p := range EventSegmentPaths(path) {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.Size() > 2*segmentMax {
			t.Fatalf("%s 大小 %d 超过 2×段上限 %d", p, info.Size(), segmentMax)
		}
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("应至少轮转过一次: %v", err)
	}
}

func TestReadEventRecordsWindowSkipsOldBytesAndKeepsOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	rec := EventRecord{EventID: "e", NativeEventName: "x", ObservedAt: time.Now().UTC()}
	for i := 0; i < 4000; i++ {
		rec.EventID = fmt.Sprintf("e-%04d", i)
		if err := appendEventRecord(path, rec, 1<<30); err != nil {
			t.Fatal(err)
		}
	}
	recs, next, skipped, err := ReadEventRecordsWindow(path, 0, 16<<10)
	if err != nil {
		t.Fatal(err)
	}
	if skipped <= 0 || len(recs) == 0 || next <= skipped {
		t.Fatalf("skipped=%d records=%d next=%d", skipped, len(recs), next)
	}
	for i := 1; i < len(recs); i++ {
		if recs[i-1].EventID >= recs[i].EventID {
			t.Fatalf("记录顺序错乱: %s >= %s", recs[i-1].EventID, recs[i].EventID)
		}
	}
}

func TestReadEventRecordsDoesNotConsumeTrailingPartialLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, []byte("{}\n{\"event_id\":\"half"), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, next, _, err := ReadEventRecordsWindow(path, 0, 0)
	if err != nil || len(recs) != 1 {
		t.Fatalf("recs=%d err=%v", len(recs), err)
	}
	if next != 3 {
		t.Fatalf("next=%d，应停在完整行末尾（3）", next)
	}
}

func TestStalePartialLineIsSkippedForOldSegment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, []byte("{}\n{\"event_id\":\"half"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	recs, next, skipped, err := ReadEventRecordsWindow(path, 0, 0)
	if err != nil || len(recs) != 1 || skipped < int64(len("{\"event_id\":\"half")) {
		t.Fatalf("stale partial 应被跳过并上报: recs=%d next=%d skipped=%d err=%v", len(recs), next, skipped, err)
	}
}

func TestTruncateEventFileFullyReadUsesLockFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	ok, err := TruncateEventFileFullyRead(path, 1024, 4096)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if info, _ := os.Stat(path); info.Size() != 0 {
		t.Fatalf("size=%d", info.Size())
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/runtime -run 'TestAppendEventRecordRotates|TestReadEventRecordsWindow|TestStalePartial|TestTruncateEventFileFullyReadUsesLock' -v`
Expected: FAIL（`appendEventRecord`、`ReadEventRecordsWindow` 未定义）。

- [ ] **Step 3: 实现 `eventlog_rotate.go` 与改写 `AppendEventRecord`/`ReadEventRecords`**

```go
package runtime

const (
	// EventSegmentHardMaxBytes 是写者侧活动段硬上限。hook 进程没有配置对象，
	// 因此该上限不来自 YAML；state.event_file_max_bytes 只控制读者侧回收阈值，
	// 校验时不得大于此值。
	EventSegmentHardMaxBytes int64 = 8 << 20
	eventSegmentSuffix             = ".1"
	// stalePartialGrace 之后仍无换行的尾部字节视为崩溃残留，跳过并上报。
	stalePartialGrace = 60 * time.Second
)

func EventSegmentPaths(path string) []string { return []string{path + eventSegmentSuffix, path} }

func eventLockPath(path string) string { return path + ".lock" }

func lockEvent(path string) (*os.File, error) {
	f, err := os.OpenFile(eventLockPath(path), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// newGapID 生成本地覆盖缺口事件 ID；runtime 包内不能调用 app 包的 helper。
func newGapID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "gap-" + hex.EncodeToString(b)
}

func rotateIfNeededLocked(path string, segmentMaxBytes int64) error {	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() <= segmentMaxBytes {
		return nil
	}
	if err := os.Rename(path, path+eventSegmentSuffix); err == nil {
		return nil
	} else if truncated := os.Truncate(path, 0); truncated != nil {
		return fmt.Errorf("轮转失败且截断失败: rename=%v truncate=%w", err, truncated)
	}
	// 截断回退：在锁内立即写一条缺口记录，让丢弃可观测。
	gap := EventRecord{
		EventID:         newGapID(),
		NativeEventName: CoverageGapEventName,
		AgentProduct:    "axivow",
		AdapterVersion:  "core",
		Fields: map[string]any{
			"reason":          "event_file_rotation_truncated",
			"bytes_discarded": info.Size(),
		},
		ObservedAt: time.Now().UTC(),
	}
	data, _ := json.Marshal(gap)
	f, openErr := openEventLogForAppend(path)
	if openErr != nil {
		return openErr
	}
	defer f.Close()
	_, _ = f.Write(append(data, '\n'))
	return nil
}

func appendEventRecord(path string, rec EventRecord, segmentMaxBytes int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := lockEvent(path)
	if err != nil {
		return fmt.Errorf("锁定事件 spool: %w", err)
	}
	defer func() { _ = unlockFile(lock); _ = lock.Close() }()
	if err := rotateIfNeededLocked(path, segmentMaxBytes); err != nil {
		return fmt.Errorf("轮转事件 spool: %w", err)
	}
	f, err := openEventLogForAppend(path)
	if err != nil {
		return fmt.Errorf("打开事件 spool: %w", err)
	}
	defer f.Close()
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("写入事件 spool: %w", err)
	}
	return nil
}

// AppendEventRecord 保持签名不变，使用写者硬上限。
func AppendEventRecord(path string, rec EventRecord) error {
	return appendEventRecord(path, rec, EventSegmentHardMaxBytes)
}
```

`ReadEventRecordsWindow` 主体：

```go
func ReadEventRecordsWindow(path string, offset, windowBytes int64) ([]EventRecord, int64, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, offset, 0, nil
		}
		return nil, offset, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, offset, 0, err
	}
	if info.Size() < offset {
		offset = 0 // 文件被轮转/截断
	}
	var skipped int64
	if offset == 0 && windowBytes > 0 && info.Size() > windowBytes {
		skipped = info.Size() - windowBytes
		offset = skipped
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, skipped, err
	}
	br := bufio.NewReaderSize(f, 64<<10)
	consumed := offset
	var records []EventRecord
	var line []byte
	var partial int64
	oversize := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			consumed += int64(len(chunk))
			partial += int64(len(chunk))
			if oversize || len(line)+len(chunk) > maxEventLineBytes+1 {
				oversize = true
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			// 尾部半行：超过宽限期视为崩溃残留，跳过并计入 skipped；否则
			// 回退到行首，等待下一次追加补齐。
			if partial > 0 && time.Since(info.ModTime()) > stalePartialGrace {
				return records, consumed, skipped + partial, nil
			}
			return records, consumed - partial, skipped, nil
		}
		partial = 0
		if !oversize && len(bytes.TrimSpace(line)) > 0 {
			var rec EventRecord
			if json.Unmarshal(bytes.TrimSpace(line), &rec) == nil {
				records = append(records, rec)
			}
		}
		line = line[:0]
		oversize = false
	}
}
```

`ReadEventRecords(path, offset)` 改为 `recs, next, _, err := ReadEventRecordsWindow(path, offset, 0)`（保持旧签名与语义；不消费尾部半行）。`TruncateEventFileFullyRead` 打开锁文件加锁，再 `os.Truncate(path, 0)`。`DeleteEventSegmentIfFullyRead` 同样在锁内 `Stat`、`size==readOffset` 时 `os.Remove`。

`app/events.go`：

```go
func (a *App) eventSpoolPaths() []string {
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	addBase := func(p string) {
		// 先旧段后活动段，保证上报顺序。
		add(p + ".1")
		add(p)
	}
	addBase(a.config.EventSpoolPath())
	if glob := a.config.State.EventSpoolGlob; glob != "" {
		if matches, err := filepath.Glob(glob); err == nil {
			for _, m := range matches {
				addBase(m)
			}
		}
	}
	return paths // 保持插入顺序，不再 sort
}
```

事件循环改为：

```go
records, newOffset, skipped, err := agentruntime.ReadEventRecordsWindow(
	path, offsets[path], a.config.State.EventReadWindowBytes)
if err != nil {
	a.logger.Warn("读取事件缓冲失败", "path", path, "error", err)
	continue
}
offsets[path] = newOffset
if skipped > 0 {
	client.Enqueue(coverageGapEvent("event_file_read_window_skipped", map[string]any{
		"bytes_skipped": skipped, "path_hash": platform.HashPath(path),
	}))
}
// ...原有 records → Enqueue 循环...
if path == basePath+".1" {
	if removed, err := agentruntime.DeleteEventSegmentIfFullyRead(path, newOffset); err != nil {
		a.logger.Warn("删除已读完事件段失败", "path", path, "error", err)
	} else if removed {
		delete(offsets, path)
	}
	continue // 旧段不做截断
}
if truncated, err := agentruntime.TruncateEventFileFullyRead(path, a.config.State.EventFileMaxBytes, newOffset); err != nil {
	a.logger.Warn("截断事件缓冲失败", "path", path, "error", err)
} else if truncated {
	offsets[path] = 0
}
```

`coverageGapEvent` 为 `app/events.go` 内小助手，复用 `newCoverageEventID()` 与 `structpb.NewStruct`，`NativeEventName="AxivowCoverageGap"`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/runtime -run 'TestAppendEventRecord|TestReadEventRecords|TestTruncate' -v && go test ./agent/internal/app -run 'TestEvent|TestMods' -v`
Expected: PASS；`TestTruncateEventFileFullyReadSkipsWhenNewDataAppended` 等既有测试仍通过。

- [ ] **Step 5: 停机积压测试**

```go
func TestAppendOnlyWriterStaysBoundedWhileDaemonDown(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	const segmentMax = int64(128 << 10)
	rec := EventRecord{EventID: "e", NativeEventName: "x", ObservedAt: time.Now().UTC()}
	for i := 0; i < 5000; i++ {
		if err := appendEventRecord(path, rec, segmentMax); err != nil {
			t.Fatal(err)
		}
	}
	var total int64
	for _, p := range EventSegmentPaths(path) {
		if info, err := os.Stat(p); err == nil {
			total += info.Size()
		}
	}
	if total > 2*segmentMax+2*maxEventLineBytes {
		t.Fatalf("daemon 停机期间总字节 %d 超过上限", total)
	}
}
```

Run: `go test ./agent/internal/runtime -run TestAppendOnlyWriterStaysBounded -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add agent/internal/runtime/eventlog.go agent/internal/runtime/eventlog_rotate.go agent/internal/runtime/eventlog_rotate_test.go agent/internal/app/events.go agent/internal/app/events_test.go
git commit -m "feat(agent-runtime): bound per-user event files with writer rotation and tail-window reads"
```

---

## Task 3: 发送批次字节预算（消费 W1 `ReadBatch`，不改 spool）

**Files:**
- Modify: `agent/internal/transport/client.go`（仅 `flush`：394–434 行区域）
- Test: `agent/internal/transport/flush_test.go`

**Interfaces:**
- Consumes: W1 实现的 `spool.Queue.ReadBatch(after uint64, maxCount int, maxBytes int64) ([]Event, bool)`（见「W1 契约依赖」）；未合入时回退 `Pending(after, 64)`。
- Produces: `type batchReader interface { ReadBatch(after uint64, maxCount int, maxBytes int64) ([]spool.Event, bool) }`、`func pendingWithBudget(q spool.Queue, after uint64, limit int, maxBytes int64) ([]spool.Event, bool)`、常量 `fallbackPendingWithoutBudget = 64`。

- [ ] **Step 1: 写失败测试**

```go
type budgetQueue struct {
	events []spool.Event
	calls  int
}

func (q *budgetQueue) AppendFunc(func(uint64) []byte) spool.Event { panic("unused") }
func (q *budgetQueue) Pending(uint64, int) []spool.Event          { panic("W1 ReadBatch 存在时不应走 Pending") }
func (q *budgetQueue) Ack(uint64)                                 {}
func (q *budgetQueue) Depth() int                                 { return len(q.events) }
func (q *budgetQueue) LastAcked() uint64                          { return 0 }
func (q *budgetQueue) NextSequence() uint64                       { return uint64(len(q.events) + 1) }
func (q *budgetQueue) Dropped() int                               { return 0 }
func (q *budgetQueue) ReadBatch(after uint64, maxCount int, maxBytes int64) ([]spool.Event, bool) {
	q.calls++
	var out []spool.Event
	var total int64
	for _, ev := range q.events {
		if ev.Sequence <= after {
			continue
		}
		if len(out) > 0 && total+int64(len(ev.Data)) > maxBytes {
			break
		}
		out = append(out, ev)
		total += int64(len(ev.Data))
		if maxCount > 0 && len(out) >= maxCount {
			break
		}
	}
	return out, after+uint64(len(out)) < q.NextSequence()
}

// legacyQueue 只实现 Pending，用于验证 W1 未合入时的回退路径。
type legacyQueue struct{ events []spool.Event }

func (q *legacyQueue) AppendFunc(func(uint64) []byte) spool.Event { panic("unused") }
func (q *legacyQueue) Pending(after uint64, limit int) []spool.Event {
	var out []spool.Event
	for _, ev := range q.events {
		if ev.Sequence > after && (limit <= 0 || len(out) < limit) {
			out = append(out, ev)
		}
	}
	return out
}
func (q *legacyQueue) Ack(uint64)              {}
func (q *legacyQueue) Depth() int              { return len(q.events) }
func (q *legacyQueue) LastAcked() uint64       { return 0 }
func (q *legacyQueue) NextSequence() uint64    { return uint64(len(q.events) + 1) }
func (q *legacyQueue) Dropped() int            { return 0 }

func TestPendingBatchUsesByteBudget(t *testing.T) {
	q := &budgetQueue{}
	for i := 0; i < 300; i++ {
		q.events = append(q.events, spool.Event{Sequence: uint64(i + 1), Data: make([]byte, 256<<10)})
	}
	got, more := pendingWithBudget(q, 0, maxEventBatchCount, maxEventBatchBytes)
	if len(got) != 4 { // 1 MiB / 256 KiB
		t.Fatalf("批次 %d 条，期望 4 条（1 MiB 预算）", len(got))
	}
	if !more {
		t.Fatal("仍有积压时 more 必须为 true")
	}
	if q.calls != 1 {
		t.Fatalf("应只调用一次 ReadBatch，实际 %d", q.calls)
	}
}

func TestPendingBatchFallsBackWithoutReadBatch(t *testing.T) {
	q := &legacyQueue{}
	for i := 0; i < 500; i++ {
		q.events = append(q.events, spool.Event{Sequence: uint64(i + 1), Data: make([]byte, 1<<10)})
	}
	got, _ := pendingWithBudget(q, 0, maxEventBatchCount, maxEventBatchBytes)
	if len(got) != fallbackPendingWithoutBudget {
		t.Fatalf("回退条数 %d，期望 %d", len(got), fallbackPendingWithoutBudget)
	}
}

func TestFlushBatchAllocStaysBounded(t *testing.T) {
	q := &budgetQueue{}
	for i := 0; i < 300; i++ {
		q.events = append(q.events, spool.Event{Sequence: uint64(i + 1), Data: make([]byte, 256<<10)})
	}
	res := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if got, _ := pendingWithBudget(q, 0, maxEventBatchCount, maxEventBatchBytes); len(got) == 0 {
				b.Fatal("empty batch")
			}
		}
	})
	if got := res.AllocedBytesPerOp(); got > 8<<20 {
		t.Fatalf("一次批次分配 %d 字节，超过 8 MiB 上限", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/transport -run 'TestPendingBatch|TestFlushBatchAlloc' -v`
Expected: FAIL（`pendingWithBudget`/`batchReader` 未定义）。

- [ ] **Step 3: 实现消费者预算（W1 已提供 `ReadBatch`）**

```go
// fallbackPendingWithoutBudget 在 W1 的 ReadBatch 未落地时限制一次预解密条数。
// 64 × 1 MiB 的最坏情况仍远小于旧实现一次预解密 500 条的 152 MB。
const fallbackPendingWithoutBudget = 64

// batchReader 是 W1 在 spool.Queue 上提供的按字节预算批次读取（见「W1 契约依赖」）。
// W6 只消费该接口，不实现、不修改 spool。
type batchReader interface {
	ReadBatch(after uint64, maxCount int, maxBytes int64) ([]spool.Event, bool)
}

func pendingWithBudget(q spool.Queue, after uint64, limit int, maxBytes int64) ([]spool.Event, bool) {
	if br, ok := q.(batchReader); ok {
		return br.ReadBatch(after, limit, maxBytes)
	}
	if limit > fallbackPendingWithoutBudget {
		limit = fallbackPendingWithoutBudget
	}
	events := q.Pending(after, limit)
	return events, len(events) == limit
}
```

`flush` 中：

```go
pending, pendingMore := pendingWithBudget(c.spool, after, maxEventBatchCount, maxEventBatchBytes)
if len(pending) == 0 {
	return after, false, nil
}
// ...原有逐条 Unmarshal / 预算截断循环保持不变...
more := pendingMore || len(batch.Events) < len(pending)
```

**禁止改动：** `agent/internal/spool/` 下任何文件；不得在本任务重做 W1 的分段日志、游标 ACK、`Retire/Stats/Close`、meta 去抖、损坏长度校验、单实例锁或 ACK 写放大。若 W1 的方法名/返回值与目标签名不同，只改本文件的 `batchReader` 适配层与测试假实现。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/transport -v`
Expected: PASS（既有 `flush_test.go` 全部通过；W1 合入后 `budgetQueue` 路径生效，未合入时 `legacyQueue` 回退路径通过）。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/transport/client.go agent/internal/transport/flush_test.go
git commit -m "feat(agent-transport): consume W1 byte-budgeted ReadBatch in flush"
```

---

## Task 4: 升级流式下载与解包

**Files:**
- Modify: `agent/internal/app/upgrade.go`
- Modify: `agent/internal/update/apply.go`、`agent/internal/update/extract.go`
- Test: `agent/internal/update/apply_stream_test.go`

**Interfaces:**
- Consumes: `MaxArtifactBytes`（256 MiB）。
- Produces: `func (i *Installer) ApplyStream(o Offer, src io.Reader, size int64) (Result, error)`、`func ExtractAgentBinaryFile(archivePath, dstPath, goos string) error`、常量 `MaxBinaryBytes int64 = 256 << 20`。

- [ ] **Step 1: 写失败测试**

```go
func TestApplyStreamVerifiesDigestAndWritesBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := buildTarGz(t, "axivow-agent", []byte("new-binary"))
	sum := sha256.Sum256(archive)
	inst := NewInstaller(exe)
	inst.versionArgs = []string{"--version"} // 测试注入：版本探测直接成功
	res, err := inst.ApplyStream(Offer{
		Version: "9.9.9", OS: runtime.GOOS, Arch: runtime.GOARCH,
		ArtifactSHA256: hex.EncodeToString(sum[:]),
	}, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatalf("ApplyStream: %v (stage=%s)", err, res.Stage)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "new-binary" {
		t.Fatalf("可执行文件内容=%q err=%v", got, err)
	}
	if _, err := os.Stat(exe + ".artifact"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("artifact 临时文件未清理: %v", err)
	}
}

func TestApplyStreamRejectsDigestMismatch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	os.WriteFile(exe, []byte("old"), 0o755)
	archive := buildTarGz(t, "axivow-agent", []byte("new"))
	_, err := NewInstaller(exe).ApplyStream(Offer{
		Version: "9.9.9", OS: runtime.GOOS, Arch: runtime.GOARCH,
		ArtifactSHA256: strings.Repeat("0", 64),
	}, bytes.NewReader(archive), int64(len(archive)))
	if err == nil {
		t.Fatal("SHA 不匹配应失败")
	}
	if _, statErr := os.Stat(exe + ".artifact"); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("失败后临时文件未清理")
	}
}

func TestApplyStreamAllocStaysBounded(t *testing.T) {
	archive := buildTarGz(t, "axivow-agent", bytes.Repeat([]byte("x"), 32<<20))
	dir := t.TempDir()
	src := filepath.Join(dir, "artifact.tgz")
	if err := os.WriteFile(src, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "axivow-agent.new")
	res := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = os.Remove(dst)
			if err := ExtractAgentBinaryFile(src, dst, runtime.GOOS); err != nil {
				b.Fatal(err)
			}
		}
	})
	if got := res.AllocedBytesPerOp(); got > 2<<20 {
		t.Fatalf("流式解包分配 %d 字节，超过 2 MiB", got)
	}
}
```

`buildTarGz` 在测试文件内实现（`tar.Writer` + `gzip.Writer`，entry 名为 `axivow-agent`）。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/update -run 'TestApplyStream|TestExtract.*Alloc' -v`
Expected: FAIL（`ApplyStream` 未定义）。

- [ ] **Step 3: 实现流式路径**

`update/apply.go`：

```go
func (i *Installer) ApplyStream(o Offer, src io.Reader, size int64) (Result, error) {
	res := Result{Stage: StageVerifyOffer, JobID: o.JobID, Version: o.Version}
	fail := func(stage Stage, err error) (Result, error) { res.Stage = stage; return res, &StageError{Stage: stage, Err: err} }
	if err := supportedPlatform(runtime.GOOS); err != nil {
		return fail(StageUnsupported, err)
	}
	if i.ExePath == "" || o.Version == "" {
		return fail(StageVerifyOffer, errors.New("升级参数不完整"))
	}
	if o.OS != runtime.GOOS || o.Arch != runtime.GOARCH {
		return fail(StageVerifyOffer, fmt.Errorf("升级包平台 %s/%s 不匹配", o.OS, o.Arch))
	}
	if size <= 0 || size > MaxArtifactBytes {
		return fail(StageVerifyDigest, fmt.Errorf("升级包大小 %d 无效或超过上限 %d", size, MaxArtifactBytes))
	}
	artifactPath := i.ExePath + ".artifact"
	defer os.Remove(artifactPath)
	res.Stage = StageVerifyDigest
	sum, n, err := copyHashLimit(artifactPath, src, MaxArtifactBytes)
	if err != nil {
		return fail(StageVerifyDigest, err)
	}
	if n != size {
		return fail(StageVerifyDigest, fmt.Errorf("升级包实际 %d 字节，与声明 %d 不一致", n, size))
	}
	if !strings.EqualFold(hex.EncodeToString(sum), o.ArtifactSHA256) {
		return fail(StageVerifyDigest, errors.New("升级包 SHA-256 与 offer 不一致"))
	}
	newPath := i.newPath()
	defer os.Remove(newPath)
	res.Stage = StageExtract
	if err := ExtractAgentBinaryFile(artifactPath, newPath, runtime.GOOS); err != nil {
		return fail(StageExtract, err)
	}
	// 以下与旧 Apply 相同：版本单调性、0755、selfTest、backup、applyNewBinary。
	// 相关代码从 Apply 原样抽取为 finishApply(o, res, current) 复用。
	return i.finishApply(o, res, newPath)
}

func copyHashLimit(dst string, src io.Reader, maxBytes int64) ([]byte, int64, error) {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, maxBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if n > maxBytes {
		return nil, 0, fmt.Errorf("升级包超过上限 %d", maxBytes)
	}
	return h.Sum(nil), n, nil
}
```

`extract.go` 新增流式版本（`ExtractAgentBinary` 改为先写临时文件再调用或直接保留旧实现供测试；新函数）：

```go
const MaxBinaryBytes int64 = 256 << 20

func ExtractAgentBinaryFile(archivePath, dstPath, goos string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("升级包不是 gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("升级包中未找到目标可执行文件")
		}
		if err != nil {
			return fmt.Errorf("读取升级包: %w", err)
		}
		if path.Base(hdr.Name) != binaryName(goos) || !hdr.FileInfo().Mode().IsRegular() {
			continue
		}
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(tr, MaxBinaryBytes+1))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if written > MaxBinaryBytes {
			return fmt.Errorf("可执行文件超过上限 %d", MaxBinaryBytes)
		}
		return nil
	}
}
```

`app/upgrade.go` 删除 `io.ReadAll`，改：

```go
size := resp.ContentLength
if size <= 0 || size > update.MaxArtifactBytes {
	res.Reason = "升级包大小未知或超过上限"
	return res
}
applied, err := update.NewInstaller(exe).ApplyStream(o, resp.Body, size)
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/update -v && go test ./agent/internal/app -run 'TestUpgrade' -v`
Expected: PASS；`Apply` 旧测试仍通过（旧实现保留）。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/app/upgrade.go agent/internal/update/apply.go agent/internal/update/extract.go agent/internal/update/apply_stream_test.go
git commit -m "feat(agent-update): stream download and extraction with bounded memory"
```

---

## Task 5: 会话 PID 文件 TTL/LRU 与统一清理器

**Files:**
- Modify: `agent/internal/runtime/sessionmap.go`
- Modify: `agent/internal/app/probe_session.go`
- Create: `agent/internal/app/maintenance.go`
- Modify: `agent/internal/app/app.go`（Run 中启动，一行）
- Test: `agent/internal/runtime/sessionmap_cleanup_test.go`、`agent/internal/app/maintenance_test.go`

**Interfaces:**
- Consumes: `SessionPIDMaxAge`、`sessionFileName`。
- Produces:
  - `func CleanupSessionRecords(baseDir string, now time.Time, maxAge time.Duration, maxPerUser int) (removed int, failed int)`
  - `func ListSessionPIDsWindow(baseDir string, now time.Time, window time.Duration, maxFiles int) []SessionPID`
  - `func (a *App) runMaintenance(ctx context.Context)`；`type cleanupStats struct{ Removed, Failed int }`

- [ ] **Step 1: 写失败测试**

```go
func TestCleanupSessionRecordsRemovesExpiredAndExcess(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	write := func(session string, observed time.Time) {
		rec := SessionPID{SessionID: session, Product: ProductClaudeCode, PID: 100, PIDKind: PIDKindClient, ObservedAt: observed}
		data, _ := json.Marshal(rec)
		if err := os.WriteFile(filepath.Join(dir, sessionFileName(session)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("fresh", now.Add(-time.Minute))
	write("old", now.Add(-25*time.Hour))
	write("older", now.Add(-48*time.Hour))
	removed, failed := CleanupSessionRecords(base, now, 24*time.Hour, 1)
	if failed != 0 || removed < 2 {
		t.Fatalf("removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Stat(filepath.Join(dir, sessionFileName("fresh"))); err != nil {
		t.Fatalf("新鲜记录被误删: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) > 1 {
		t.Fatalf("剩余 %d 个文件，超过 maxPerUser=1", len(entries))
	}
}

func TestListSessionPIDsWindowSkipsStaleWithoutReading(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	os.MkdirAll(dir, 0o700)
	fresh := filepath.Join(dir, sessionFileName("fresh"))
	stale := filepath.Join(dir, sessionFileName("stale"))
	payload, _ := json.Marshal(SessionPID{SessionID: "fresh", PID: 1, ObservedAt: time.Now()})
	os.WriteFile(fresh, payload, 0o600)
	os.WriteFile(stale, payload, 0o600)
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(stale, old, old)
	got := ListSessionPIDsWindow(base, time.Now(), 24*time.Hour, 10)
	if len(got) != 1 || got[0].SessionID != "fresh" {
		t.Fatalf("got=%+v", got)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/runtime -run 'TestCleanupSessionRecords|TestListSessionPIDsWindow' -v`
Expected: FAIL（函数未定义）。

- [ ] **Step 3: 实现清理与窗口读取**

```go
// CleanupSessionRecords 删除超过 maxAge 或超出 maxPerUser 的会话记录。
// 先按 ObservedAt 删过期；仍超限时按 mtime 从旧到新删除。无法读取/删除
// 的条目计入 failed，由调用方上报覆盖缺口。
func CleanupSessionRecords(baseDir string, now time.Time, maxAge time.Duration, maxPerUser int) (removed, failed int) {
	dir := filepath.Join(baseDir, "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	type item struct {
		path string
		mod  time.Time
	}
	keep := make([]item, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			failed++
			continue
		}
		var rec SessionPID
		if data, err := os.ReadFile(path); err == nil {
			if json.Unmarshal(data, &rec) == nil && !rec.ObservedAt.IsZero() && now.Sub(rec.ObservedAt) > maxAge {
				if os.Remove(path) == nil {
					removed++
					continue
				}
				failed++
				continue
			}
		}
		keep = append(keep, item{path: path, mod: info.ModTime()})
	}
	if maxPerUser > 0 && len(keep) > maxPerUser {
		sort.Slice(keep, func(i, j int) bool { return keep[i].mod.Before(keep[j].mod) })
		for _, it := range keep[:len(keep)-maxPerUser] {
			if os.Remove(it.path) == nil {
				removed++
			} else {
				failed++
			}
		}
	}
	return removed, failed
}

// ListSessionPIDsWindow 先 stat 过滤 mtime 早于 window 的文件，再最多读取
// maxFiles 个（按 mtime 从新到旧），避免每 5 秒全量 read+JSON。
func ListSessionPIDsWindow(baseDir string, now time.Time, window time.Duration, maxFiles int) []SessionPID {
	dir := filepath.Join(baseDir, "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type item struct {
		name string
		mod  time.Time
	}
	items := make([]item, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) > window {
			continue
		}
		items = append(items, item{name: entry.Name(), mod: info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.After(items[j].mod) })
	if maxFiles > 0 && len(items) > maxFiles {
		items = items[:maxFiles]
	}
	records := make([]SessionPID, 0, len(items))
	for _, it := range items {
		data, err := os.ReadFile(filepath.Join(dir, it.name))
		if err != nil {
			continue
		}
		var rec SessionPID
		if json.Unmarshal(data, &rec) != nil || rec.SessionID == "" || rec.PID <= 0 {
			continue
		}
		rec.Product = normalizeSessionProduct(rec.Product)
		records = append(records, rec)
	}
	return records
}
```

`probe_session.go` 的 `reload` 改用：

```go
window := 2 * agentruntime.SessionPIDMaxAge // 覆盖关联时间窗并留出时钟偏差
for _, dir := range s.dirs {
	for _, rec := range agentruntime.ListSessionPIDsWindow(dir, s.now(), window, 1024) {
		index[rec.PID] = append(index[rec.PID], rec)
	}
}
```

`probeSessionAssoc` 增加 `now func() time.Time`（默认 `time.Now`）便于测试。

- [ ] **Step 4: 实现 maintenance 循环**

```go
package app

type cleanupStats struct{ Removed, Failed int }

// runMaintenance 启动先清理一次，之后按配置周期执行。任何失败都以覆盖缺口
// 上报，绝不静默。
func (a *App) runMaintenance(ctx context.Context) {
	a.cleanupOnce(ctx)
	interval := time.Duration(a.config.Runtime.MaintenanceIntervalSeconds) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.cleanupOnce(ctx)
		}
	}
}

func (a *App) cleanupOnce(ctx context.Context) {
	now := time.Now().UTC()
	ttl := time.Duration(a.config.State.SessionRecordTTLHours) * time.Hour
	maxPerUser := a.config.State.SessionRecordMaxPerUser
	dirs := append([]string{filepath.Dir(a.config.EventSpoolPath())}, a.discoveryHomes()...)
	for _, home := range a.discoveryHomes() {
		dirs = append(dirs, filepath.Join(home, ".axivow"))
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		removed, failed := agentruntime.CleanupSessionRecords(dir, now, ttl, maxPerUser)
		if failed > 0 {
			a.reportCleanupGap("session_records", dir, removed, failed)
		}
	}
	a.pruneRunMap(now)
}

func (a *App) reportCleanupGap(cleaner, scope string, removed, failed int) {
	a.logger.Warn("维护清理存在失败", "cleaner", cleaner, "removed", removed, "failed", failed)
	if a.client != nil { // App 持有 transport client 时上报；离线时只记日志
		a.client.Enqueue(coverageGapEvent("maintenance_cleanup_failed", map[string]any{
			"cleaner": cleaner, "removed": removed, "failed": failed,
			"scope_hash": platform.HashPath(scope),
		}))
	}
}
```

`App.Run` 内与 `eventLoop`/`discoveryLoop` 并列启动 `go a.runMaintenance(ctx)`。

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./agent/internal/runtime -run 'TestCleanupSessionRecords|TestListSessionPIDs|TestLoadSessionPID' -v && go test ./agent/internal/app -run 'TestProbe|TestMaintenance' -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add agent/internal/runtime/sessionmap.go agent/internal/runtime/sessionmap_cleanup_test.go agent/internal/app/probe_session.go agent/internal/app/maintenance.go agent/internal/app/maintenance_test.go agent/internal/app/app.go
git commit -m "feat(agent): TTL and LRU bounds for session PID records plus shared maintenance loop"
```

---

## Task 6: judgment-risk.json 容量与 TTL（W2 边界）

**Files:**
- Create: `agent/internal/helper/judgment_risk.go`
- Modify: `agent/internal/helper/server.go`（删除 655–702 存储块，改为调用新文件；**不触碰** judge 决策流程）
- Modify: `agent/cmd/axivow-agent/main.go`（helper.Options 传值）
- Test: `agent/internal/helper/judgment_risk_test.go`

**Interfaces:**
- Consumes: `helper.Options`。
- Produces: `type judgmentRiskLimits struct{ MaxSessions int; TTL time.Duration }`；`func loadJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits) map[string]int`；`func saveJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits, scores map[string]int)`；`Options.RiskMaxSessions int`、`Options.RiskTTL time.Duration`；常量 `judgmentRiskMaxFileBytes = 256 << 10`。

- [ ] **Step 1: 写失败测试**

```go
func TestJudgmentRiskLegacyIntFormatLoads(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".axivow"), 0o700)
	os.WriteFile(judgmentRiskPath(home), []byte(`{"scores":{"s-1":90}}`), 0o600)
	got := loadJudgmentRisk(home, time.Now(), judgmentRiskLimits{MaxSessions: 512, TTL: 24 * time.Hour})
	if got["s-1"] != 90 {
		t.Fatalf("旧格式未兼容: %+v", got)
	}
}

func TestJudgmentRiskPrunesExpiredAndExcess(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	scores := map[string]int{"fresh": 10}
	for i := 0; i < 600; i++ {
		scores[fmt.Sprintf("s-%03d", i)] = i
	}
	saveJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 32, TTL: 24 * time.Hour}, scores)
	loaded := loadJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 32, TTL: 24 * time.Hour})
	if len(loaded) > 32 {
		t.Fatalf("剩余 %d 条，超过 32", len(loaded))
	}
	if loaded["fresh"] != 10 {
		t.Fatalf("新鲜条目丢失")
	}
}

func TestJudgmentRiskExpiredEntriesDropped(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	os.MkdirAll(filepath.Join(home, ".axivow"), 0o700)
	old := now.Add(-25 * time.Hour).Format(time.RFC3339)
	body := fmt.Sprintf(`{"scores":{"old":{"score":50,"updated_at":%q},"new":{"score":5,"updated_at":%q}}}`, old, now.Format(time.RFC3339))
	os.WriteFile(judgmentRiskPath(home), []byte(body), 0o600)
	got := loadJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 512, TTL: 24 * time.Hour})
	if _, ok := got["old"]; ok {
		t.Fatalf("过期条目未删除")
	}
	if got["new"] != 5 {
		t.Fatalf("新鲜条目=%d", got["new"])
	}
}

func TestJudgmentRiskFileSizeBounded(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	scores := map[string]int{}
	for i := 0; i < 4000; i++ {
		scores[fmt.Sprintf("session-%04d-%s", i, strings.Repeat("x", 64))] = i
	}
	saveJudgmentRisk(home, now, judgmentRiskLimits{MaxSessions: 4096, TTL: 24 * time.Hour}, scores)
	info, err := os.Stat(judgmentRiskPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > judgmentRiskMaxFileBytes {
		t.Fatalf("文件 %d 字节，超过 %d", info.Size(), judgmentRiskMaxFileBytes)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/helper -run 'TestJudgmentRisk' -v`
Expected: FAIL（新签名/文件不存在）。

- [ ] **Step 3: 实现新存储文件**

```go
package helper

const judgmentRiskMaxFileBytes int64 = 256 << 10

type judgmentRiskEntry struct {
	Score     int       `json:"score"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UnmarshalJSON 兼容历史格式 {"scores":{"sid":90}}；无时间戳条目按「现在」
// 解释，随 TTL 自然过期。
func (e *judgmentRiskEntry) UnmarshalJSON(b []byte) error {
	var score int
	if err := json.Unmarshal(b, &score); err == nil {
		e.Score = score
		e.UpdatedAt = time.Now().UTC()
		return nil
	}
	type plain judgmentRiskEntry
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = judgmentRiskEntry(p)
	return nil
}

type judgmentRiskState struct {
	Scores map[string]judgmentRiskEntry `json:"scores"`
}

type judgmentRiskLimits struct {
	MaxSessions int
	TTL         time.Duration
}

func (l judgmentRiskLimits) normalized() judgmentRiskLimits {
	if l.MaxSessions <= 0 {
		l.MaxSessions = 512
	}
	if l.TTL <= 0 {
		l.TTL = 24 * time.Hour
	}
	return l
}

func loadJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits) map[string]int {
	limits = limits.normalized()
	data, err := os.ReadFile(judgmentRiskPath(home))
	if err != nil {
		return map[string]int{}
	}
	var state judgmentRiskState
	if json.Unmarshal(data, &state) != nil || state.Scores == nil {
		return map[string]int{}
	}
	out := make(map[string]int, len(state.Scores))
	for id, entry := range state.Scores {
		if entry.UpdatedAt.IsZero() || now.Sub(entry.UpdatedAt) > limits.TTL {
			continue
		}
		out[id] = entry.Score
	}
	return out
}

func saveJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits, scores map[string]int) {
	limits = limits.normalized()
	path := judgmentRiskPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	// 保留已有时间戳：未变化的会话不刷新 UpdatedAt，才能按 TTL 过期。
	previous := map[string]judgmentRiskEntry{}
	if data, err := os.ReadFile(path); err == nil {
		var state judgmentRiskState
		if json.Unmarshal(data, &state) == nil {
			previous = state.Scores
		}
	}
	type ranked struct {
		id    string
		entry judgmentRiskEntry
	}
	rankedScores := make([]ranked, 0, len(scores))
	for id, score := range scores {
		entry := judgmentRiskEntry{Score: score, UpdatedAt: now}
		if old, ok := previous[id]; ok && old.Score == score {
			entry.UpdatedAt = old.UpdatedAt
		}
		if now.Sub(entry.UpdatedAt) > limits.TTL {
			continue
		}
		rankedScores = append(rankedScores, ranked{id: id, entry: entry})
	}
	sort.Slice(rankedScores, func(i, j int) bool {
		if rankedScores[i].entry.Score != rankedScores[j].entry.Score {
			return rankedScores[i].entry.Score > rankedScores[j].entry.Score
		}
		return rankedScores[i].entry.UpdatedAt.After(rankedScores[j].entry.UpdatedAt)
	})
	state := judgmentRiskState{Scores: map[string]judgmentRiskEntry{}}
	var size int64
	for _, it := range rankedScores {
		if len(state.Scores) >= limits.MaxSessions {
			break
		}
		state.Scores[it.id] = it.entry
		b, _ := json.Marshal(it.entry)
		size += int64(len(it.id)) + int64(len(b)) + 8
		if size > judgmentRiskMaxFileBytes {
			delete(state.Scores, it.id)
			break
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".judgment-risk-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	if tmp.Chmod(0o600) != nil || writeAll(tmp, data) != nil || tmp.Close() != nil {
		return
	}
	_ = os.Rename(name, path)
}
```

`server.go` 中原 `judgmentRiskState`/`loadJudgmentRisk`/`saveJudgmentRisk`/`judgmentRiskMu` 删除；调用点改为：

```go
risk := loadJudgmentRisk(opts.Home, time.Now().UTC(), riskLimits(opts))[sessionID]
// ...
saveJudgmentRisk(opts.Home, time.Now().UTC(), riskLimits(opts), scores)
```

`riskLimits(opts)` 返回 `judgmentRiskLimits{MaxSessions: opts.RiskMaxSessions, TTL: opts.RiskTTL}`。`judgmentRiskMu` 保留在 `server.go` 或随存储移走均可，但必须仍包住 load→save 临界区。

`main.go` 构造 `helper.Options` 时传：

```go
RiskMaxSessions: cfg.Runtime.JudgmentRiskMaxSessions,
RiskTTL:         time.Duration(cfg.Runtime.JudgmentRiskTTLHours) * time.Hour,
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/helper -v && go test ./agent/internal/helper -run TestJudge -v`
Expected: PASS（W2 的 judge 语义测试不变）。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/helper/judgment_risk.go agent/internal/helper/judgment_risk_test.go agent/internal/helper/server.go agent/cmd/axivow-agent/main.go
git commit -m "feat(agent-helper): bound judgment risk table by entries, bytes and TTL"
```

---

## Task 7: Mods 队列按字节限流

**Files:**
- Modify: `agent/internal/modsbridge/server.go`
- Modify: `agent/internal/app/app.go`（`startModsBridge` 注入 `QueueMaxBytes`）
- Test: `agent/internal/modsbridge/server_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `Options.QueueMaxBytes int64`（0 用默认 32 MiB）；`Stats.RejectedQueueBytes uint64`。

- [ ] **Step 1: 写失败测试**

```go
// 复用 server_test.go 既有 startTestBridge 的构造方式与 postEvent 请求构造，
// 只把 Sink 换成阻塞实现并注入 QueueMaxBytes。
func TestQueueByteBudgetReturns503(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := startTestBridge(t, Options{
		Sink:          func(string, []byte) { started <- struct{}{}; <-release },
		QueueMaxBytes: 1 << 20,
	})
	defer func() { close(release); srv.Close() }()
	body := bytes.Repeat([]byte("x"), 700<<10)
	if code := postEvent(t, srv, body); code != http.StatusOK && code != http.StatusAccepted {
		t.Fatalf("第一条: %d", code)
	}
	<-started
	if code := postEvent(t, srv, body); code != http.StatusServiceUnavailable {
		t.Fatalf("超出字节预算应 503，实际 %d", code)
	}
	if got := srv.Stats().RejectedQueueBytes; got == 0 {
		t.Fatalf("RejectedQueueBytes 未计数")
	}
}
```

若既有 `startTestBridge` 不接受额外 `Options`，给它增加一个 `startTestBridgeWithOptions(t, opts)` 变体，内部仍调用 `Start`；`postEvent` 若只接收固定 body，则提取 `postEventBody(t, srv, body)`。Event 名沿用 `TestQueueBackpressureReturns503` 中的同一个已知事件。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/modsbridge -run TestQueueByteBudget -v`
Expected: FAIL（`QueueMaxBytes` 未定义）。

- [ ] **Step 3: 实现字节预算**

```go
const DefaultQueueMaxBytes int64 = 32 << 20

// Options 增加（由 app 从 runtime.mods_queue_max_bytes 注入）
QueueMaxBytes int64

// Stats 增加
RejectedQueueBytes uint64

// Server 增加
maxQueueBytes int64
queueBytes    atomic.Int64
rejectedQueueBytes atomic.Uint64
```

`Start` 中 `maxQueueBytes := opts.QueueMaxBytes; if maxQueueBytes <= 0 { maxQueueBytes = DefaultQueueMaxBytes }`。

`handleEvent` 在读取 body 成功后：

```go
size := int64(len(payload))
if s.queueBytes.Add(size) > s.maxQueueBytes {
	s.queueBytes.Add(-size)
	s.rejectedQueueBytes.Add(1)
	s.rejectedQueueFull.Add(1)
	http.Error(w, "队列字节预算已满", http.StatusServiceUnavailable)
	return
}
select {
case s.queue <- event{name: eventName, payload: payload}:
	s.accepted.Add(1)
default:
	s.queueBytes.Add(-size)
	s.rejectedQueueFull.Add(1)
	http.Error(w, "队列已满", http.StatusServiceUnavailable)
}
```

`worker` 出队后先 `s.queueBytes.Add(-int64(len(ev.payload)))` 再 `invokeSink`（Sink 执行期间不算排队；若要把处理中也计入，把减法放到 `invokeSink` 之后，本计划采用后者以覆盖 DLP 慢的情况）：

```go
case ev := <-s.queue:
	s.invokeSink(ev) // 同步处理
	s.queueBytes.Add(-int64(len(ev.payload)))
```

`Stats()` 增加 `RejectedQueueBytes: s.rejectedQueueBytes.Load()`。

`app.startModsBridge` 传 `QueueMaxBytes: a.config.Runtime.ModsQueueMaxBytes`。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/modsbridge -v`
Expected: PASS（既有 `TestQueueBackpressureReturns503` 仍通过）。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/modsbridge/server.go agent/internal/modsbridge/server_test.go agent/internal/app/app.go
git commit -m "feat(agent-modsbridge): enforce queue byte budget with counted 503s"
```

---

## Task 8: 发现循环增量上传

**Files:**
- Create: `agent/internal/app/skill_upload_cache.go`
- Modify: `agent/internal/app/discovery.go`
- Modify: `agent/internal/app/app.go`（`skillUploader`/`skillUploadCache` 字段与启动加载）
- Test: `agent/internal/app/skill_upload_cache_test.go`

**Interfaces:**
- Consumes: `inventory.Asset`（`AssetID`、`SourcePath`、`ContentHash`、`Version`、`ContentState`）。
- Produces:
  - `type skillUploader interface{ Upload(ctx context.Context, archive inventory.SkillArchive) (bool, error) }`（`App.skillUploader` 由装配注入，默认包装 `inventory.UploadSkill`）
  - `func skillDirFingerprint(dir string) (string, error)`
  - `type skillUploadCache`、`loadSkillUploadCache(path string, maxEntries int) (*skillUploadCache, error)`、`(*skillUploadCache).Lookup(key, fingerprint string) (skillUploadCacheEntry, bool)`、`(*skillUploadCache).Record(key, fingerprint, archiveSHA, state string)`、`(*skillUploadCache).Save() error`

- [ ] **Step 1: 写失败测试**

```go
type countingUploader struct{ calls int }

func (c *countingUploader) Upload(context.Context, inventory.SkillArchive) (bool, error) {
	c.calls++
	return true, nil
}

func TestUploadSkillArchivesSkipsUnchangedSkill(t *testing.T) {
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "skills", "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillMD := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillMD, []byte("---\nname: demo\ndescription: d\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	up := &countingUploader{}
	app := &App{
		logger:        slog.New(slog.DiscardHandler),
		skillUploader: up,
	}
	assets := []inventory.Asset{{
		AssetID: "skill-demo", AssetType: inventory.AssetSkill, SourcePath: skillMD,
	}}
	cachePath := filepath.Join(dir, "skill-upload-cache.json")
	cache, err := loadSkillUploadCache(cachePath, 64)
	if err != nil {
		t.Fatal(err)
	}
	app.skillUploadCache = cache
	app.config.Backend.Endpoint = "http://127.0.0.1:1"
	app.agentToken = "test"

	if got := app.uploadSkillArchives(assets); got != 1 {
		t.Fatalf("首次应上传 1 个，实际 %d", got)
	}
	if up.calls != 1 {
		t.Fatalf("首发 calls=%d", up.calls)
	}
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}
	// 重新加载缓存，模拟下一轮发现循环。
	cache2, _ := loadSkillUploadCache(cachePath, 64)
	app.skillUploadCache = cache2
	up.calls = 0
	if got := app.uploadSkillArchives(assets); got != 0 {
		t.Fatalf("内容未变应跳过上传，实际上传 %d", got)
	}
	if up.calls != 0 {
		t.Fatalf("uploader 被调用 %d 次", up.calls)
	}
	if assets[0].ContentHash == "" || assets[0].ContentState != "uploaded" {
		t.Fatalf("应从缓存回填哈希与状态: %+v", assets[0])
	}
}

func TestSkillUploadCacheEvictsOverCap(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "cache.json")
	cache, _ := loadSkillUploadCache(cachePath, 2)
	for i := 0; i < 5; i++ {
		cache.Record(fmt.Sprintf("skill-%d", i), "fp", "sha", "uploaded")
	}
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := loadSkillUploadCache(cachePath, 2)
	if reloaded.Len() > 2 {
		t.Fatalf("entries=%d 超过上限", reloaded.Len())
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/app -run 'TestUploadSkillArchivesSkips|TestSkillUploadCache' -v`
Expected: FAIL（类型与字段未定义）。

- [ ] **Step 3: 实现缓存与指纹**

```go
package app

const (
	skillUploadCacheName = "skill-upload-cache.json"
	skillUploadCacheTTL  = 30 * 24 * time.Hour
	// fingerprint 遍历的条目上限，避免大 Skill 目录拖慢发现循环。
	maxFingerprintEntries = 2048
)

type skillUploadCacheEntry struct {
	Fingerprint   string    `json:"fingerprint"`
	ArchiveSHA256 string    `json:"archive_sha256"`
	State         string    `json:"state"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type skillUploadCacheFile struct {
	Entries map[string]skillUploadCacheEntry `json:"entries"`
}

type skillUploadCache struct {
	mu         sync.Mutex
	path       string
	maxEntries int
	entries    map[string]skillUploadCacheEntry
	dirty      bool
	now        func() time.Time
}

func loadSkillUploadCache(path string, maxEntries int) (*skillUploadCache, error) {
	c := &skillUploadCache{path: path, maxEntries: maxEntries, entries: map[string]skillUploadCacheEntry{}, now: time.Now}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var file skillUploadCacheFile
	if err := json.Unmarshal(data, &file); err != nil {
		return c, nil // 损坏缓存按空处理，下次保存自愈
	}
	for k, v := range file.Entries {
		if c.now().Sub(v.UpdatedAt) <= skillUploadCacheTTL {
			c.entries[k] = v
		}
	}
	return c, nil
}

func (c *skillUploadCache) Lookup(key, fingerprint string) (skillUploadCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || entry.Fingerprint != fingerprint {
		return skillUploadCacheEntry{}, false
	}
	return entry, true
}

func (c *skillUploadCache) Record(key, fingerprint, archiveSHA, state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = skillUploadCacheEntry{
		Fingerprint: fingerprint, ArchiveSHA256: archiveSHA, State: state, UpdatedAt: c.now(),
	}
	c.dirty = true
}

func (c *skillUploadCache) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty {
		return nil
	}
	if c.maxEntries > 0 && len(c.entries) > c.maxEntries {
		type ranked struct {
			key string
			at  time.Time
		}
		items := make([]ranked, 0, len(c.entries))
		for k, v := range c.entries {
			items = append(items, ranked{key: k, at: v.UpdatedAt})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].at.After(items[j].at) })
		kept := map[string]skillUploadCacheEntry{}
		for _, it := range items[:c.maxEntries] {
			kept[it.key] = c.entries[it.key]
		}
		c.entries = kept
	}
	data, err := json.Marshal(skillUploadCacheFile{Entries: c.entries})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".skill-upload-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if tmp.Chmod(0o600) != nil || writeAllBytes(tmp, data) != nil || tmp.Close() != nil {
		return err
	}
	if err := os.Rename(name, c.path); err != nil {
		return err
	}
	c.dirty = false
	return nil
}

func writeAllBytes(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

// skillDirFingerprint 只哈希相对路径、大小和 mtime，不读取文件内容；
// 目录条目上限 2048，node_modules/.git/cache 跳过。
func skillDirFingerprint(dir string) (string, error) {
	h := sha256.New()
	entries := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "cache":
				return filepath.SkipDir
			}
			return nil
		}
		entries++
		if entries > maxFingerprintEntries {
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
```

`discovery.go` 的 `uploadSkillArchives` 开头缓存查询，归档/上传成功后 `Record`：

```go
key := assets[i].AssetID
fingerprint, fpErr := skillDirFingerprint(dir)
if fpErr == nil && a.skillUploadCache != nil {
	if entry, ok := a.skillUploadCache.Lookup(key, fingerprint); ok {
		switch entry.State {
		case "uploaded":
			assets[i].ContentHash = entry.ArchiveSHA256
			assets[i].Version = entry.ArchiveSHA256[:12]
			assets[i].ContentState = "uploaded"
			continue
		case "too_large":
			assets[i].ContentState = "too_large"
			assets[i].ContentHash = ""
			assets[i].Version = ""
			continue
		}
	}
}
// ...归档与上传（uploader 从 a.skillUploader 调用）...
a.skillUploadCache.Record(key, fingerprint, archive.SHA256, "uploaded")
```

上传调用改为 `a.skillUploader.Upload(ctx, archive)`；`App` 装配处默认：

```go
type defaultSkillUploader struct{ app *App }
func (d defaultSkillUploader) Upload(ctx context.Context, archive inventory.SkillArchive) (bool, error) {
	return inventory.UploadSkill(ctx, enrollment.NewHTTPClient(), d.app.config.Backend.Endpoint, d.app.agentToken, archive)
}
```

`runDiscovery` 末尾 `_ = a.skillUploadCache.Save()`（一次循环只落盘一次）。`incremental_upload=false`（指针非 nil 且 false）时跳过缓存查询但仍写缓存。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/app -run 'TestUploadSkill|TestSkillUpload|TestDiscovery' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/app/skill_upload_cache.go agent/internal/app/skill_upload_cache_test.go agent/internal/app/discovery.go agent/internal/app/app.go
git commit -m "feat(agent-discovery): skip unchanged skill archives with local fingerprint cache"
```

---

## Task 9: 内存映射上限与 egress 定时器取消

**Files:**
- Modify: `agent/internal/app/session_runs.go`、`agent/internal/app/app.go`（runByID 类型）
- Modify: `agent/internal/egress/resolver.go`
- Modify: `agent/internal/app/model_egress.go`（仅 `scheduleEgressExpiry`）
- Test: `agent/internal/app/session_runs_test.go`、`agent/internal/egress/resolver_test.go`、`agent/internal/app/egress_expiry_test.go`

**Interfaces:**
- Consumes: `Config.Runtime.RunMapMaxEntries`。
- Produces: `type runEntry struct{ runID string; lastSeen time.Time }`；`func (a *App) pruneRunMap(now time.Time)`；`func (r *Resolver) PurgeExpired(now time.Time) int`、常量 `resolverMaxEntries = 256`；`type expiryScheduler struct{ ... }` 与 `func (s *expiryScheduler) Schedule(d time.Duration, fn func())`。

- [ ] **Step 1: 写失败测试**

```go
func TestRunMapEvictsOldestWhenFull(t *testing.T) {
	a := &App{runByID: map[string]runEntry{}, runMaxEntries: 2, logger: slog.New(slog.DiscardHandler)}
	now := time.Now()
	a.runByID["a"] = runEntry{runID: "run-a", lastSeen: now}
	a.runByID["b"] = runEntry{runID: "run-b", lastSeen: now.Add(time.Second)}
	a.runByID["c"] = runEntry{runID: "run-c", lastSeen: now.Add(2 * time.Second)}
	a.pruneRunMap(now.Add(3 * time.Second))
	if len(a.runByID) != 2 {
		t.Fatalf("len=%d", len(a.runByID))
	}
	if _, ok := a.runByID["a"]; ok {
		t.Fatalf("最旧条目未被淘汰")
	}
}

func TestResolverCacheIsBounded(t *testing.T) {
	r := NewResolver(time.Hour)
	now := time.Now()
	r.now = func() time.Time { return now }
	for i := 0; i < 400; i++ {
		r.cache[fmt.Sprintf("host-%d", i)] = cacheEntry{expires: now.Add(time.Hour)}
	}
	r.PurgeExpired(now)
	if len(r.cache) > resolverMaxEntries {
		t.Fatalf("cache=%d 超过 %d", len(r.cache), resolverMaxEntries)
	}
}

func TestExpirySchedulerCancelsPreviousTimer(t *testing.T) {
	var mu sync.Mutex
	var fired []string
	s := &expiryScheduler{}
	record := func(name string) func() {
		return func() { mu.Lock(); fired = append(fired, name); mu.Unlock() }
	}
	s.Schedule(10*time.Millisecond, record("first"))
	s.Schedule(30*time.Millisecond, record("second"))
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(fired) != 1 || fired[0] != "second" {
		t.Fatalf("fired=%v，期望只触发 second", fired)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/app -run 'TestRunMap|TestExpiryScheduler' -v && go test ./agent/internal/egress -run TestResolverCacheIsBounded -v`
Expected: FAIL。

- [ ] **Step 3: 实现 runByID LRU 与 resolver 上限**

```go
type runEntry struct {
	runID    string
	lastSeen time.Time
}

func (a *App) pruneRunMap(now time.Time) {
	max := a.runMaxEntries
	if max <= 0 {
		max = 4096
	}
	if len(a.runByID) <= max {
		return
	}
	type ranked struct {
		key string
		at  time.Time
	}
	items := make([]ranked, 0, len(a.runByID))
	for key, entry := range a.runByID {
		items = append(items, ranked{key: key, at: entry.lastSeen})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	// 一次淘汰到 90%，避免每条事件都做全表排序。
	target := max - max/10
	for _, it := range items[:len(items)-target] {
		delete(a.runByID, it.key)
	}
}
```

`currentRun`：

```go
a.runMu.Lock()
defer a.runMu.Unlock()
now := time.Now()
if opensRun(rec.NativeEventName) {
	a.runByID[key] = runEntry{runID: "run-" + newRunID(), lastSeen: now}
} else if entry, ok := a.runByID[key]; ok {
	entry.lastSeen = now
	a.runByID[key] = entry
}
a.pruneRunMap(now)
return a.runByID[key].runID
```

`App` 构造处初始化 `runMaxEntries: cfg.Runtime.RunMapMaxEntries`。`app.maintenance.go` 的 `cleanupOnce` 调 `a.pruneRunMap(now)`。

`egress/resolver.go`：

```go
const resolverMaxEntries = 256

func (r *Resolver) PurgeExpired(now time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := 0
	for host, entry := range r.cache {
		if !now.Before(entry.expires) {
			delete(r.cache, host)
			removed++
		}
	}
	if len(r.cache) <= resolverMaxEntries {
		return removed
	}
	type ranked struct {
		host    string
		expires time.Time
	}
	items := make([]ranked, 0, len(r.cache))
	for host, entry := range r.cache {
		items = append(items, ranked{host: host, expires: entry.expires})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].expires.Before(items[j].expires) })
	for _, it := range items[:len(items)-resolverMaxEntries] {
		delete(r.cache, it.host)
		removed++
	}
	return removed
}
```

`Resolve` 插入缓存后调用 `r.PurgeExpired(r.now())`。

egress 定时器：

```go
// expiryScheduler 保证任一时刻至多一个过期定时器；新策略到达时取消旧的。
type expiryScheduler struct {
	mu    sync.Mutex
	timer *time.Timer
}

func (s *expiryScheduler) Schedule(d time.Duration, fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	if d < 0 {
		d = 0
	}
	s.timer = time.AfterFunc(d, fn)
}
```

`App` 增加字段 `egressExpiry expiryScheduler`；`scheduleEgressExpiry` 用 `a.egressExpiry.Schedule(wait, func(){ ...原闭包... })` 替换 `go func(){ time.Sleep(wait) ... }()`，generation 校验保留。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/app -run 'TestRun|TestEgress|TestExpiry' -v && go test ./agent/internal/egress -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/app/session_runs.go agent/internal/app/app.go agent/internal/app/model_egress.go agent/internal/app/egress_expiry_test.go agent/internal/egress/resolver.go agent/internal/egress/resolver_test.go
git commit -m "feat(agent): bound run and DNS maps and make policy expiry timer cancellable"
```

---

## Task 10: 平台缺口（Windows 日志轮转、Linux inotify 覆盖）

**Files:**
- Create: `agent/internal/logging/rotate.go`
- Modify: `agent/cmd/axivow-agent/service_windows.go`
- Modify: `agent/internal/platform/linux/file.go`
- Test: `agent/internal/logging/rotate_test.go`、`agent/internal/platform/linux/file_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `func NewRotatingWriter(path string, maxBytes int64, maxBackups int) (*RotatingWriter, error)`、`(*RotatingWriter).Write/Close`；`errWatchLimit`、`func watchLimitExceeded(current, max int) bool`。

- [ ] **Step 1: 写失败测试**

```go
func TestRotatingWriterRotatesAndKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")
	w, err := NewRotatingWriter(path, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	chunk := bytes.Repeat([]byte("a"), 400)
	for i := 0; i < 10; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > 1024 {
		t.Fatalf("当前文件 %v 超过 1024", info)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("缺少 .1 备份: %v", err)
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Fatalf("备份数超过 maxBackups=2")
	}
}

func TestWatchLimitExceeded(t *testing.T) {
	if watchLimitExceeded(4095, 4096) {
		t.Fatal("未达上限不应报告")
	}
	if !watchLimitExceeded(4096, 4096) {
		t.Fatal("达到上限应报告")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/logging -v && go test ./agent/internal/platform/linux -run TestWatchLimit -v`
Expected: FAIL（包/函数未定义）。

- [ ] **Step 3: 实现轮转 writer 与 Windows 接入**

```go
// Package logging 提供大小受限的日志文件写入，避免 Windows 服务日志无界增长。
package logging

type RotatingWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	size       int64
}

func NewRotatingWriter(path string, maxBytes int64, maxBackups int) (*RotatingWriter, error) {
	if maxBytes <= 0 {
		maxBytes = 32 << 20
	}
	if maxBackups < 1 {
		maxBackups = 3
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	w := &RotatingWriter{path: path, maxBytes: maxBytes, maxBackups: maxBackups}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *RotatingWriter) open() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.file = f
	w.size = info.Size()
	return nil
}

func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *RotatingWriter) rotateLocked() error {
	_ = w.file.Close()
	w.file = nil
	for i := w.maxBackups - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", w.path, i), fmt.Sprintf("%s.%d", w.path, i+1))
	}
	_ = os.Rename(w.path, w.path+".1")
	return w.open()
}

func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
```

`service_windows.go`：

```go
writer, err := logging.NewRotatingWriter(filepath.Join(dir, "agent.log"), 32<<20, 3)
if err != nil {
	return nil, func() {}, err
}
handler := slog.NewMultiHandler(
	slog.NewJSONHandler(os.Stdout, nil),
	slog.NewJSONHandler(writer, nil),
)
return slog.New(handler), func() { _ = writer.Close() }, nil
```

- [ ] **Step 4: Linux inotify 覆盖缺口**

```go
var errWatchLimit = errors.New("inotify 监听目录数达到上限")

func watchLimitExceeded(current, max int) bool { return current >= max }

func (w *inotifyWatcher) addDir(path string) error {
	w.mu.Lock()
	n := len(w.watches)
	w.mu.Unlock()
	if watchLimitExceeded(n, maxWatches) {
		return errWatchLimit
	}
	wd, err := syscall.InotifyAddWatch(w.fd, path, inotifyMask)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.watches[int32(wd)] = path
	w.mu.Unlock()
	return nil
}
```

`handle` 中：

```go
if operation == platform.FileCreate && mask&syscall.IN_ISDIR != 0 {
	if err := w.addDir(path); err != nil {
		w.reportWatchGap(now, err)
	}
}
```

```go
// reportWatchGap 按秒节流上报新目录无法监听；路径只给哈希，不泄漏用户目录名。
func (w *inotifyWatcher) reportWatchGap(now time.Time, err error) {
	w.watchGapCount++
	if now.Sub(w.lastWatchGapReport) < coverageReportInterval {
		return
	}
	w.lastWatchGapReport = now
	count := w.watchGapCount
	w.watchGapCount = 0
	reason := "新目录未纳入监听"
	if errors.Is(err, errWatchLimit) {
		reason = fmt.Sprintf("监听目录数达到上限 %d", maxWatches)
	}
	w.report(platform.FieldCoverage{
		Path:   "file.events",
		State:  platform.CoverageNotObserved,
		Reason: fmt.Sprintf("%s：%d 个新目录未覆盖；%v", reason, count, err),
	})
}
```

（`inotifyWatcher` 增加 `lastWatchGapReport time.Time`、`watchGapCount int`，只在 loop goroutine 访问。）

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./agent/internal/logging -v && go test ./agent/internal/platform/linux -v && GOOS=windows go build ./agent/cmd/axivow-agent`
Expected: PASS / 构建成功。

- [ ] **Step 6: 提交**

```bash
git add agent/internal/logging/rotate.go agent/internal/logging/rotate_test.go agent/cmd/axivow-agent/service_windows.go agent/internal/platform/linux/file.go agent/internal/platform/linux/file_test.go
git commit -m "feat(agent): rotate windows service log and report inotify watch gaps"
```

---

## 迁移与兼容

1. **已有超大事件文件**：不主动迁移。读者首次运行使用 `event_read_window_bytes` 从尾部读取，跳过字节数写 `AxivowCoverageGap(event_file_read_window_skipped)`；写者下一次 append 时把旧文件整体轮转为 `.1`，随后读者消费其尾部窗口并删除。停机期间最多保留 `2 × 8 MiB + 2 条记录`。
2. **`.1` 残留**：启动时无需特殊处理；`eventSpoolPaths` 自动发现 `*.1`，读完即删。若 `.1` 中尾部有崩溃半行，超过 `stalePartialGrace` 后跳过并上报，允许删除。
3. **会话文件**：首次启动清理超过 24h 或超过每用户 1024 个的记录，日志与 gap 中只出现计数与路径哈希；新鲜记录不受影响。
4. **judgment-risk.json**：旧 `{"scores":{"sid":90}}` 继续可读；首次保存后升级为 `{"score":90,"updated_at":...}`，无时间戳条目按「现在」起算 TTL。
5. **Skill 上传缓存**：首次运行为空缓存，行为与旧版一致（全量归档上传一次），之后跳过未变化 Skill。
6. **配置默认变化（破坏性）**：`state.event_file_max_bytes` 上限从 256 MiB 收紧到 8 MiB。现有部署若配置更大值将启动失败；发布说明必须列出该项，并提供 8 MiB 迁移示例。新字段均有默认值，旧 YAML 无需修改即可启动。
7. **队列/映射**：无持久化数据，无迁移。

---

## 验收门槛

**命令（仓库根目录）：**

```bash
gofmt -l agent | tee /tmp/gofmt.out; test ! -s /tmp/gofmt.out
go vet ./agent/...
go test ./agent/... -count=1
go test ./agent/internal/runtime -run 'TestAppendOnlyWriterStaysBounded|TestReadEventRecordsWindow|TestStalePartial' -v
go test ./agent/internal/transport -run 'TestFlushBatchAlloc|TestPendingBatch' -v
go test ./agent/internal/update -run 'TestApplyStream' -v
go test ./agent/internal/app -run 'TestUploadSkillArchivesSkips|TestRunMap|TestExpiryScheduler' -v
go test ./agent/internal/helper -run TestJudgmentRisk -v
go test ./agent/internal/modsbridge -run TestQueueByteBudget -v
go test ./agent/internal/logging -v
GOOS=windows go build ./agent/cmd/axivow-agent
GOOS=linux go build ./agent/cmd/axivow-agent
go build ./agent/cmd/axivow-agent
```

**数值门槛：**

| 检查 | 门槛 |
| --- | --- |
| 停机积压事件文件总字节 | ≤ `2×8 MiB + 2×2 MiB` |
| 尾窗读取单次分配 | `AllocedBytesPerOp() ≤ 4 × window`（测试用 8 MiB 窗口 → ≤32 MiB；按记录内容复核） |
| 批次预解密/分配 | 300×256 KiB 场景 `≤8 MiB/op`，条数 ≤ 预算/单条 |
| 升级解包 | 32 MiB 二进制场景 `≤2 MiB/op` |
| judgment-risk 文件 | ≤256 KiB，条目 ≤512（测试 4096 条输入后复核） |
| 会话文件 | 每用户 ≤1024，过期必删，新鲜必留 |
| Mods 队列 | 第二条约 700 KiB 入队返回 503，`RejectedQueueBytes ≥ 1` |
| Skill 未变化 | 第二轮 `uploader.Calls()==0`，`ContentHash` 从缓存回填 |
| runByID / resolver | ≤4096 / ≤256 |
| Windows 日志 | 当前文件 ≤32 MiB，备份 ≤3 |

**测试 VM（macOS `10.211.55.9`，Linux/Windows 需对应 VM）实机验证，不许在开发机替代：**

1. 停止 `com.axivow.agent` 30 分钟并持续触发 Hook，断言每用户事件文件 ≤18 MiB；重启后日志出现窗口跳过 gap，内存不随文件大小增长。
2. 升级流程在 VM 上执行一次真实升级，记录 RSS 峰值（≤ 基线 + 64 MiB）。
3. Windows：服务日志达到 32 MiB 后出现 `agent.log.1`；模拟读者打开事件文件时轮转（rename 失败回退）并确认出现 `event_file_rotation_truncated` gap 且文件仍受限。
4. Linux：在监听根下持续创建新目录超过 4096 个，确认覆盖缺口事件出现且 daemon 不中断。

---

## 风险与缓解

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 写者轮转与读者 offset 竞争：读者读到旧 inode 后文件被 rename | 旧段重放或 offset 重置 | 重放靠 Backend `(installation_id,event_id)` 幂等；`size<offset` 重置已在旧实现中；不删除未读完的 `.1` |
| Windows rename 被打开的文件阻止 | 段无法轮转 | 回退为锁内截断 + 立即写 `event_file_rotation_truncated` gap；VM 验证回退路径 |
| 删除正在被读取的 `.1` | 读者本轮 `os.Open` 失败 | 读者每次 tick 重新打开，缺失视为空；删除只在 `size==readOffset` 且持锁时执行 |
| Linux inotify 与 macOS kqueue/Windows 语义差异 | 覆盖缺口计数不同 | 只在本计划范围改 Linux；其它平台沿用既有实现，验收按平台分列 |
| 读者截断与写者追加交错 | 丢未读事件 | 截断只在 `size==readOffset` 且持锁时执行；轮转后写者总写新文件 |
| 发现指纹只含元数据 | 内容改变但 size/mtime 不变（极少数工具保留 mtime）时漏传 | 缓存 TTL 30 天强制重传；`incremental_upload=false` 可关闭；不把缓存当作安全结论 |
| judgment-risk 分数淘汰策略 | 低分频繁会话被淘汰，可能提前放行 | 保留最高分与最新条目；TTL 24h 与 W2 阈值语义解耦；W2 可调整淘汰排序 |
| 配置收紧导致旧部署启动失败 | 升级后 daemon 起不来 | 发布说明显式列出；错误信息给出合法范围 |
| W1/W2/W4/W5 并发改同一文件 | 冲突或覆盖 | 按「文件结构与所有权边界」顺序合并；任务开始前检查 `git status -- <file>`；冲突即停 |
| 批次回退上限 64 条仍为 64 MiB | W1 未合并前的临时峰值 | 只在 W1 缺席时生效；W1 合并后自动走 `ReadBatch`；验收要求两态（`budgetQueue`/`legacyQueue`）都跑 benchmark |
