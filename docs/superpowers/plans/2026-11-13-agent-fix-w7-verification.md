# Agent W7：验证、压测与上线门槛方案

> **执行方式**：本文件是计划，不是实现。后续按 superpowers:executing-plans 逐任务执行；
> 每个任务先写失败测试、再改实现、最后跑门禁。涉及安装/运行 Agent 的场景一律在专用 VM 执行，
> 禁止在开发机安装或以系统服务运行 Agent。

**Goal**：为 W1（spool 持久化）、W2（Hook 决策）、W3（DLP）、W4（传输）、W5（部署/egress）、
W6（容量）建立统一、可机器证明的验收体系，使“修完了”对应到具体测试 ID、基准阈值、soak 判据和
分阶段 Go/No-Go，而不是人工口头确认。

**Architecture**：四层验证矩阵（L0 单元/故障注入、L1 组件、L2 VM 端到端、L3 长稳/混沌）+
一个 W7 自有的 `agent/internal/testkit` 复用包（注入式 FS、假时钟、假 exec、bufconn 假 Backend、
合成事件、进程 kill）+ 固定 runner 上的基准门禁 + JSON 健康快照。W1/W4/W6 只依赖 testkit 的稳定接口，
不各自复制假实现；W2/W3/W5 复用同一套故障与观测契约。

**Tech Stack**：Go 1.26.10、标准库优先、`google.golang.org/grpc`（仓库已有）、
`google.golang.org/grpc/test/bufconn`（已有）、`go.yaml.in/yaml/v3`（已有，仅用于测试配置）。
benchstat 仅作为 CI 工具安装，不进入 `go.mod`。不新增业务依赖。

---

## Global Constraints

- Go 1.26.10；根 `go.mod` 保持 `go 1.26.0` + `toolchain go1.26.10`，W7 不改依赖版本。
- 所有 Axivow 运行时配置只来自显式 YAML；测试配置也用 YAML，并用 `yaml.Decoder.KnownFields(true)`
  拒绝未知字段。测试进程允许使用 Go 标准测试 helper 约定的环境变量（如 `GO_WANT_HELPER_PROCESS`）
  和 CI 路径变量，但不得让 Agent 从环境变量读取业务配置。
- 只允许纯单元测试、`go vet`、benchmark、构建在开发机执行。安装包、LaunchDaemon/systemd、
  Hook/Mods 真实接入、egress 防火墙、升级、卸载、真实 AI 客户端一律在专用 VM 执行（见
  `CLAUDE.local.md` 的连接信息；凭据不写入可提交文件）。
- 禁止 git worktree；所有工作在当前离线树完成。禁止使用 `sed` 修改文件。
- `gofmt` 必须通过；面向用户输出与文档使用中文，代码标识符保留原文。
- 不引入新的第三方运行时依赖；测试 instrumentation 不得进入生产构建路径（`_test.go` 或
  `internal/testkit` 仅被测试导入）。
- testkit 包与 `observe` 健康契约由 W7 独占维护。W1 拥有 `agent/internal/spool/fsops.go`；
  W1 只通过 `fsops.go` 接口与 `fakefs_test.go` 薄适配消费 testkit；W4/W6 只能消费，
  不得在各自包内另建假 FS/假 Backend。Gate A 后接口冻结，只允许向后兼容的新增。
- 任何无法执行或未验证的场景必须显式记为 `unverified`/`skipped` 并进入报告，不得计为通过。

---

## 0. 已核实基线（写方案时的事实）

| 事实 | 证据 |
| --- | --- |
| Agent 下 0 个 benchmark | `grep -rn "func Benchmark" agent/` 为空 |
| `FileSpool` 无落盘/故障测试 | `agent/internal/spool/spool_test.go` 只测内存 `Spool`；`file.go` 369 行无对应测试 |
| `TestE2EHermesCLIHooksTest` 当前稳定失败 | `agent/internal/adapter/hermes/e2e_test.go:552` 期望 `parsed: <none`，实际 helper 不可用时 `FailClosedFallback` 对非只读工具返回 deny |
| Agent 端无 load/soak/fault | `test/load` 只有 Gateway；`test/vm/runner` 只有 DryRun 执行器 |
| 现有假 Backend | `test/tools/fakebackend` 用 bufconn 实现 Connect，但只有“全部接受 + max ACK”一种模式 |
| 现有 CI | `.github/workflows/cross-platform.yml`、`os-matrix.yml` 以 `go test ./agent/...` 为主，无 race、bench、soak、VM gate |
| 上轮实测问题 | 100KB DLP 82ms、1MB DLP 839ms（1.25MB/s）、内存放大 21–31×；逐条 ACK 597× 写放大；append 每条 `saveMeta` 占 82% 耗时；Pending 500 条预解密 152MB；升级峰值 512–768MB |

这些数字是门禁目标的来源，不是本方案执行后的结果。

---

## 1. 设计决策

### D1 分层测试矩阵

**备选**：
- A. 传统金字塔：大量单元 + 少量 E2E。Agent 的多数缺陷在文件系统、gRPC 流、进程生命周期等
  组件边界，纯单元覆盖不到。
- B. 只做 VM E2E：真实但慢、难定位、无法每次提交运行。
- C. 测试奖杯（推荐）：薄单元 + 厚组件 + 少量 VM E2E + 独立 soak。

**推荐 C**。每层职责：

| 层 | 跑什么 | 单次时长 | 运行位置 | 是否阻断合并 |
| --- | --- | --- | --- | --- |
| L0 单元/故障注入 | 纯函数、决策表、FS/时钟/exec 故障、DLP 规则、预算常量 | 单包 ≤ 10s，整套 ≤ 3m | 开发机 + GitHub hosted | 是 |
| L1 组件 | 真实 `FileSpool`/`Client`/`eventLoop`/helper server + 假 Backend/假 FS/假 exec，进程内 | 单包 ≤ 60s，整套 ≤ 8m | 开发机 + CI（含 `-race`） | 是 |
| L2 VM 端到端 | 安装包、LaunchDaemon/systemd、真实 Hook 安装、egress 真防火墙、升级/回滚、卸载残留、真实客户端 CLI | 每场景 10–45m | 专用 VM（macOS 15 arm64、Ubuntu 24.04 amd64） | Gate A/B/C |
| L3 soak/混沌 | 100 用户合成事件、掉电/断连/磁盘满、RSS/FD/goroutine/spool 深度采样 | 短跑 15m，长跑 24h | 专用 Linux VM | Nightly + Gate B/C |

**隔离规则**：L0/L1 不得调用 `pfctl`/`nft`/`netsh`、不得绑定特权端口、不得写系统目录；
这些能力只能出现在 L2，且由 `test/vm/manifest` 的 `layers` 声明。

### D2 故障注入机制：`agent/internal/testkit`

**备选**：
- A. `testing/fstest.MapFS`：只能模拟内存文件，无法表达部分写、ENOSPC、rename 原子性、fsync 失败。
  排除。
- B. `go.uber.org/goleak`、`github.com/fortytw2/leaktest`：只能查 goroutine，不能注入 FS/时钟。
  不引入新依赖。
- C. 自有 `agent/internal/testkit`：接口小、零依赖、可同时服务 W1/W4/W6。**推荐**。

**维护责任**：W7 独占 `agent/internal/testkit/**` 与 `agent/internal/testkit/backend/**`。
W1/W4/W6 通过以下冻结接口消费；新增字段必须保持零值可用，删除/改签名需 W7 + 三个消费者同时评审。

#### D2.1 注入式文件系统

```go
// agent/internal/testkit/fs.go
package testkit

import (
	"io"
	"io/fs"
	"os"
)

// File 是 Agent 状态层实际使用的 *os.File 子集。W1 的 FileSpool 改为依赖 FS，
// 生产路径注入 OSFS，测试路径注入 FaultFS。
type File interface {
	io.Reader
	io.Writer
	io.Closer
	io.Seeker
	io.ReaderAt
	Stat() (fs.FileInfo, error)
	Truncate(size int64) error
	Sync() error
	Name() string
}

// FS 是 os 文件操作的窄接口。FileSpool、eventlog、meta 写入统一走它。
type FS interface {
	Open(name string) (File, error)
	OpenFile(name string, flag int, perm fs.FileMode) (File, error)
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
	Stat(name string) (fs.FileInfo, error)
	Rename(oldpath, newpath string) error
	Remove(name string) error
	MkdirAll(path string, perm fs.FileMode) error
	ReadDir(name string) ([]fs.DirEntry, error)
	CreateTemp(dir, pattern string) (File, error)
	SyncDir(path string) error
}

// OSFS 是生产实现，逐项委托 os。
type OSFS struct{}

func (OSFS) Open(name string) (File, error)                 { return os.Open(name) }
func (OSFS) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	return os.OpenFile(name, flag, perm)
}
func (OSFS) ReadFile(name string) ([]byte, error)           { return os.ReadFile(name) }
func (OSFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (OSFS) Stat(name string) (fs.FileInfo, error)          { return os.Stat(name) }
func (OSFS) Rename(oldpath, newpath string) error           { return os.Rename(oldpath, newpath) }
func (OSFS) Remove(name string) error                       { return os.Remove(name) }
func (OSFS) MkdirAll(path string, perm fs.FileMode) error {
	return os.MkdirAll(path, perm)
}
func (OSFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }
func (OSFS) CreateTemp(dir, pattern string) (File, error) { return os.CreateTemp(dir, pattern) }
func (OSFS) SyncDir(path string) error {
	// Windows 打开目录可能失败；best-effort 由调用方决定是否计数。
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
```

```go
// agent/internal/testkit/faultfs.go
package testkit

import (
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"time"
)

var (
	ErrNoSpace    = errors.New("no space left on device")
	ErrReadOnlyFS = errors.New("read-only file system")
	ErrIOFailure  = errors.New("injected i/o failure")
)

func ErrENOSPC() error {
	return &fs.PathError{Op: "write", Path: "disk", Err: ErrNoSpace}
}

type Op string

const (
	OpOpen     Op = "open"
	OpOpenFile Op = "openfile"
	OpRead     Op = "read"
	OpWrite    Op = "write"
	OpSync     Op = "sync"
	OpRename   Op = "rename"
	OpRemove   Op = "remove"
	OpMkdirAll Op = "mkdirall"
	OpStat     Op = "stat"
	OpTruncate Op = "truncate"
)

// Fault 描述一次注入。After 表示第 N 次匹配操作后触发（1 起）；0 等同 1。
// Partial 仅对 OpWrite 生效：先写入 Partial 字节，再返回 Err，模拟 torn write。
// Once 为 true 时触发一次后自动移除。
type Fault struct {
	Op      Op
	Path    string // filepath.Match 模式；空串匹配全部
	After   int
	Err     error
	Partial int
	Once    bool
}

type OpRecord struct {
	Op    Op
	Path  string
	Bytes int
	Err   error
	At    time.Time
}

type FaultFS struct {
	base FS

	mu      sync.Mutex
	faults  []Fault
	hits    map[Op]int
	records []OpRecord
	written int64
}

func NewFaultFS(base FS, faults ...Fault) *FaultFS {
	return &FaultFS{base: base, faults: append([]Fault(nil), faults...), hits: map[Op]int{}}
}

func (f *FaultFS) Inject(fault Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fault.After <= 0 {
		fault.After = 1
	}
	f.faults = append(f.faults, fault)
}

func (f *FaultFS) Records() []OpRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]OpRecord(nil), f.records...)
}

func (f *FaultFS) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = nil
	f.hits = map[Op]int{}
	f.records = nil
	f.written = 0
}

// FailNextWrite 保留 W1 fakefs_test.go 的 failNextWrite 语义：下一次对 path 的
// Write 先写入 afterBytes 字节，再返回 err；只触发一次。afterBytes<=0 时等价于
// 直接返回 err。路径先做精确匹配，再做 filepath.Match，避免路径里的元字符误伤。
func (f *FaultFS) FailNextWrite(path string, afterBytes int, err error) {
	f.Inject(Fault{Op: OpWrite, Path: path, After: 1, Partial: afterBytes, Err: err, Once: true})
}

func (f *FaultFS) WrittenBytes() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written
}

func (f *FaultFS) next(op Op, path string) (Fault, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits[op]++
	for i := range f.faults {
		cand := f.faults[i]
		if cand.Op != op {
			continue
		}
		if cand.Path != "" && cand.Path != path {
			ok, _ := filepath.Match(cand.Path, path)
			if !ok {
				continue
			}
		}
		if f.hits[op] < cand.After {
			continue
		}
		if cand.Once {
			f.faults = append(f.faults[:i], f.faults[i+1:]...)
		}
		return cand, true
	}
	return Fault{}, false
}

func (f *FaultFS) record(op Op, path string, n int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if op == OpWrite && n > 0 {
		f.written += int64(n)
	}
	f.records = append(f.records, OpRecord{Op: op, Path: path, Bytes: n, Err: err, At: time.Now()})
}

// ReadDir/CreateTemp/SyncDir 与 Open/OpenFile 同一模式：next+record 后委托 base。
func (f *FaultFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if fault, ok := f.next(OpRead, name); ok && fault.Err != nil {
		f.record(OpRead, name, 0, fault.Err)
		return nil, fault.Err
	}
	entries, err := f.base.ReadDir(name)
	f.record(OpRead, name, 0, err)
	return entries, err
}

func (f *FaultFS) CreateTemp(dir, pattern string) (File, error) {
	if fault, ok := f.next(OpOpenFile, dir); ok && fault.Err != nil {
		f.record(OpOpenFile, dir, 0, fault.Err)
		return nil, fault.Err
	}
	file, err := f.base.CreateTemp(dir, pattern)
	f.record(OpOpenFile, dir, 0, err)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, fs: f, path: file.Name()}, nil
}

func (f *FaultFS) SyncDir(path string) error {
	if fault, ok := f.next(OpSync, path); ok && fault.Err != nil {
		f.record(OpSync, path, 0, fault.Err)
		return fault.Err
	}
	err := f.base.SyncDir(path)
	f.record(OpSync, path, 0, err)
	return err
}

func (f *FaultFS) Open(name string) (File, error) {
	if fault, ok := f.next(OpOpen, name); ok && fault.Err != nil {
		f.record(OpOpen, name, 0, fault.Err)
		return nil, fault.Err
	}
	file, err := f.base.Open(name)
	f.record(OpOpen, name, 0, err)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, fs: f, path: name}, nil
}

func (f *FaultFS) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	if fault, ok := f.next(OpOpenFile, name); ok && fault.Err != nil {
		f.record(OpOpenFile, name, 0, fault.Err)
		return nil, fault.Err
	}
	file, err := f.base.OpenFile(name, flag, perm)
	f.record(OpOpenFile, name, 0, err)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, fs: f, path: name}, nil
}

// ReadFile/WriteFile/Stat/Rename/Remove/MkdirAll 同样在调用前后 next+record；
// WriteFile 的 Err 注入等价于“打开后写入失败”，用于 meta 落盘失败。
func (f *FaultFS) Rename(oldpath, newpath string) error {
	if fault, ok := f.next(OpRename, oldpath); ok && fault.Err != nil {
		f.record(OpRename, oldpath, 0, fault.Err)
		return fault.Err
	}
	err := f.base.Rename(oldpath, newpath)
	f.record(OpRename, oldpath, 0, err)
	return err
}

type faultFile struct {
	File
	fs   *FaultFS
	path string
}

func (f *faultFile) Write(p []byte) (int, error) {
	fault, ok := f.fs.next(OpWrite, f.path)
	if !ok {
		n, err := f.File.Write(p)
		f.fs.record(OpWrite, f.path, n, err)
		return n, err
	}
	limit := fault.Partial
	if limit <= 0 || limit > len(p) {
		limit = len(p)
	}
	n, err := f.File.Write(p[:limit])
	f.fs.record(OpWrite, f.path, n, err)
	if fault.Err != nil {
		return n, fault.Err
	}
	return n, err
}

func (f *faultFile) Sync() error {
	if fault, ok := f.fs.next(OpSync, f.path); ok && fault.Err != nil {
		f.fs.record(OpSync, f.path, 0, fault.Err)
		return fault.Err
	}
	err := f.File.Sync()
	f.fs.record(OpSync, f.path, 0, err)
	return err
}

func (f *faultFile) Truncate(size int64) error {
	if fault, ok := f.fs.next(OpTruncate, f.path); ok && fault.Err != nil {
		f.fs.record(OpTruncate, f.path, 0, fault.Err)
		return fault.Err
	}
	err := f.File.Truncate(size)
	f.fs.record(OpTruncate, f.path, 0, err)
	return err
}
```

**关键约束**：`FaultFS` 只模拟错误，不改变成功路径的字节内容；torn write 必须真的留下
`Partial` 字节，供 W1 的 rebuild 逻辑读取。`ReadFile`/`WriteFile`/`Stat`/`Remove`/`MkdirAll`
在实现中同样接入 `next`/`record`，保持操作日志完整。

#### D2.1a 与 W1 `fileOps` 的唯一适配层

W1 已在 `agent/internal/spool/fsops.go` 定义未导出的 `fileOps`（`MkdirAll`/`OpenAppend`/
`OpenRead`/`CreateTemp`/`Rename`/`Remove`/`ReadDir`/`Stat`/`SyncDir`）。为了避免 W1 的
`fakefs_test.go` 与 W7 `FaultFS` 出现两套短写模拟，**跨包唯一故障实现是 `testkit.FaultFS`**；
W1 的 `fakefs_test.go` 只保留一个薄适配类型，把 `failNextWrite`/`writtenBytes` 转调 testkit。

这里有一个必须明确的 Go 类型约束：W1 的 `fileOps.OpenAppend` 返回未导出接口
`spool.appendFile`。外部包无法在方法签名中写出这个未导出类型，因此 `testkit.SpoolFS`
**不能直接满足** `fileOps`；它返回具体句柄类型（方法集满足 W1 接口），由 spool 包内的
`faultFS` 适配器把句柄赋给 `appendFile`/`readFile`/`tempFile`。这样既不引入 import cycle
（testkit 不导入 spool），又只有一套故障引擎。

```go
// agent/internal/testkit/spoolfs.go —— W7 所有
package testkit

import (
	"io/fs"
	"os"
	"sort"
)

// 具体句柄类型：测试包内的适配器把它们赋给 spool 的未导出接口。
type AppendHandle struct{ File }

func (h *AppendHandle) Size() (int64, error) {
	info, err := h.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

type ReadHandle struct{ File }

type TempHandle struct{ File }

func (h *TempHandle) Size() (int64, error) {
	info, err := h.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// SpoolFS 提供与 W1 fileOps 同名的方法；返回具体句柄而不是命名接口。
type SpoolFS struct {
	inner *FaultFS
}

func NewSpoolFS(base FS) *SpoolFS { return &SpoolFS{inner: NewFaultFS(base)} }

func (s *SpoolFS) FailNextWrite(path string, afterBytes int, err error) {
	s.inner.FailNextWrite(path, afterBytes, err)
}
func (s *SpoolFS) WrittenBytes() int64 { return s.inner.WrittenBytes() }

func (s *SpoolFS) MkdirAll(path string, perm fs.FileMode) error {
	return s.inner.MkdirAll(path, perm)
}

func (s *SpoolFS) OpenAppend(path string) (*AppendHandle, error) {
	f, err := s.inner.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &AppendHandle{File: f}, nil
}

func (s *SpoolFS) OpenRead(path string) (*ReadHandle, error) {
	f, err := s.inner.Open(path)
	if err != nil {
		return nil, err
	}
	return &ReadHandle{File: f}, nil
}

func (s *SpoolFS) CreateTemp(dir, pattern string) (*TempHandle, error) {
	f, err := s.inner.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &TempHandle{File: f}, nil
}

func (s *SpoolFS) Rename(oldPath, newPath string) error { return s.inner.Rename(oldPath, newPath) }
func (s *SpoolFS) Remove(path string) error             { return s.inner.Remove(path) }

func (s *SpoolFS) ReadDir(path string) ([]string, error) {
	entries, err := s.inner.ReadDir(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

func (s *SpoolFS) Stat(path string) (size int64, exists bool, err error) {
	info, err := s.inner.Stat(path)
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return info.Size(), true, nil
}

func (s *SpoolFS) SyncDir(path string) error { return s.inner.SyncDir(path) }
```

W1 的 `fakefs_test.go` 改为（保留原 `failNextWrite`/`writtenBytes` 语义）：

```go
// agent/internal/spool/fakefs_test.go —— W1 所有，薄适配
package spool

import (
	"os"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

type faultFS struct{ inner *testkit.SpoolFS }

func newFaultFS() *faultFS { return &faultFS{inner: testkit.NewSpoolFS(testkit.OSFS{})} }

func (f *faultFS) failNextWrite(path string, afterBytes int, err error) {
	f.inner.FailNextWrite(path, afterBytes, err)
}
func (f *faultFS) writtenBytes() int64 { return f.inner.WrittenBytes() }

func (f *faultFS) MkdirAll(path string, perm os.FileMode) error {
	return f.inner.MkdirAll(path, perm)
}
func (f *faultFS) OpenAppend(path string) (appendFile, error) {
	return f.inner.OpenAppend(path) // *testkit.AppendHandle 满足 appendFile
}
func (f *faultFS) OpenRead(path string) (readFile, error) {
	return f.inner.OpenRead(path)
}
func (f *faultFS) CreateTemp(dir, pattern string) (tempFile, error) {
	return f.inner.CreateTemp(dir, pattern)
}
func (f *faultFS) Rename(oldPath, newPath string) error { return f.inner.Rename(oldPath, newPath) }
func (f *faultFS) Remove(path string) error             { return f.inner.Remove(path) }
func (f *faultFS) ReadDir(path string) ([]string, error) { return f.inner.ReadDir(path) }
func (f *faultFS) Stat(path string) (int64, bool, error)  { return f.inner.Stat(path) }
func (f *faultFS) SyncDir(path string) error             { return f.inner.SyncDir(path) }

var _ fileOps = (*faultFS)(nil)
```

**合并顺序**：W1 先落 `agent/internal/spool/fsops.go`（接口与 `realFS()`）；W7 随后落
`agent/internal/testkit/faultfs.go` + `spoolfs.go`；W1 最后把 `fakefs_test.go` 替换为上述
适配器并删除自建 mapFS。任何一方都不得在对方文件里追加第二套短写/ENOSPC 模拟。

#### D2.2 可注入时钟

```go
// agent/internal/testkit/clock.go
package testkit

import (
	"sync"
	"time"
)

type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

type Ticker interface {
	C() <-chan time.Time
	Stop()
	Reset(d time.Duration)
}

// Clock 只暴露 Agent 需要的四个操作；生产实现直接委托 time 包。
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	NewTimer(d time.Duration) Timer
	NewTicker(d time.Duration) Ticker
}

type SystemClock struct{}

func (SystemClock) Now() time.Time                   { return time.Now() }
func (SystemClock) Since(t time.Time) time.Duration  { return time.Since(t) }
func (SystemClock) NewTimer(d time.Duration) Timer   { return &systemTimer{t: time.NewTimer(d)} }
func (SystemClock) NewTicker(d time.Duration) Ticker { return &systemTicker{t: time.NewTicker(d)} }

type systemTimer struct{ t *time.Timer }

func (t *systemTimer) C() <-chan time.Time          { return t.t.C }
func (t *systemTimer) Stop() bool                   { return t.t.Stop() }
func (t *systemTimer) Reset(d time.Duration) bool   { return t.t.Reset(d) }

type systemTicker struct{ t *time.Ticker }

func (t *systemTicker) C() <-chan time.Time        { return t.t.C }
func (t *systemTicker) Stop()                      { t.t.Stop() }
func (t *systemTicker) Reset(d time.Duration)      { t.t.Reset(d) }

type fakeTimer struct {
	clock    *FakeClock
	ch       chan time.Time
	deadline time.Time
	dur      time.Duration
	ticker   time.Duration
	active   bool
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.active
	t.active = false
	return was
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.active
	t.dur = d
	t.deadline = t.clock.now.Add(d)
	t.active = true
	return was
}

type fakeTicker struct{ *fakeTimer }

func (t *fakeTicker) Stop() { t.fakeTimer.Stop() }

func (t *fakeTicker) Reset(d time.Duration) {
	t.fakeTimer.Reset(d)
	t.clock.mu.Lock()
	t.ticker = d
	t.clock.mu.Unlock()
}

type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

func NewFakeClock(start time.Time) *FakeClock { return &FakeClock{now: start} }

func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *FakeClock) Since(t time.Time) time.Duration { return c.Now().Sub(t) }

func (c *FakeClock) NewTimer(d time.Duration) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{clock: c, ch: make(chan time.Time, 1), deadline: c.now.Add(d), dur: d, active: true}
	c.timers = append(c.timers, ft)
	return ft
}

func (c *FakeClock) newTicker(d time.Duration) Ticker {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{clock: c, ch: make(chan time.Time, 1), deadline: c.now.Add(d), dur: d, ticker: d, active: true}
	c.timers = append(c.timers, ft)
	return &fakeTicker{fakeTimer: ft}
}

func (c *FakeClock) NewTicker(d time.Duration) Ticker { return c.newTicker(d) }

// Advance 推进逻辑时间并触发所有到期 timer/ticker。
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	var fire []*fakeTimer
	for _, t := range c.timers {
		if t.active && !t.deadline.After(now) {
			fire = append(fire, t)
			if t.ticker > 0 {
				t.deadline = t.deadline.Add(t.ticker)
			} else {
				t.active = false
			}
		}
	}
	c.mu.Unlock()
	for _, t := range fire {
		select {
		case t.ch <- now:
		default:
		}
	}
}
```

#### D2.3 假 Backend（bufconn，可控制 ACK/断连/慢响应/Unauthenticated）

```go
// agent/internal/testkit/backend/backend.go
package backend

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

type AckMode int

const (
	// MaxSeq 复现当前 Backend 行为：ACK 批次内最大 sequence，不证明中间连续。
	// 对应 W4 handleAck 的范围校验；Agent 不能把它当成所有中间事件已投递。
	MaxSeq AckMode = iota
	// Contiguous 只 ACK 已连续接受的最大 sequence，用于验证严格连续性语义。
	Contiguous
	// AckNone 只记录不 ACK，用于背压测试。
	AckNone
	// AckReject 回 Rejected，不推进 sequence；W1 必须把拒绝原因计入 Stats()。
	AckReject
	// AckBeyondNext ACK 一个大于 spool NextSequence 的序号，用于验证 W1 的越界 ACK
	// 范围校验不会让队列永久不可发。
	AckBeyondNext
	// MaxSeqWithGap ACK 最大 sequence，但从 AcceptedEventIds 中漏掉 GapSequence，
	// 用于验证 Agent 不会把“max ACK”误当成所有中间事件已接受。
	MaxSeqWithGap
)

type Behavior struct {
	Welcome                *agentv1.AgentWelcome
	Policy                 *agentv1.PolicySnapshot
	RequireBearer          string
	Unauthenticated        bool
	AckMode                AckMode
	AckDelay               time.Duration
	DisconnectAfterBatches int
	Reject                 *agentv1.AckRejection
	GapSequence            uint64
	BeyondNextSequence     uint64 // AckBeyondNext 使用；为 0 时取批次最大序号 + 100
}

type Backend struct {
	agentv1.UnimplementedAgentControlServiceServer

	lis *bufconn.Listener
	gs  *grpc.Server
	beh Behavior

	mu      sync.Mutex
	hellos  []*agentv1.AgentHello
	batches []*agentv1.RuntimeEventBatch
	acks    int
}

func Start(tb testing.TB, beh Behavior) *Backend {
	tb.Helper()
	lis := bufconn.Listen(1 << 20)
	b := &Backend{lis: lis, gs: grpc.NewServer(), beh: beh}
	agentv1.RegisterAgentControlServiceServer(b.gs, b)
	go func() { _ = b.gs.Serve(lis) }()
	tb.Cleanup(b.Close)
	return b
}

func (b *Backend) Dial(tb testing.TB) *grpc.ClientConn {
	tb.Helper()
	conn, err := grpc.NewClient(
		"passthrough:///bufconn",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return b.lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		tb.Fatalf("dial fake backend: %v", err)
	}
	tb.Cleanup(func() { _ = conn.Close() })
	return conn
}

func (b *Backend) SetBehavior(beh Behavior) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.beh = beh
}

func (b *Backend) Hellos() []*agentv1.AgentHello {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*agentv1.AgentHello, len(b.hellos))
	for i, h := range b.hellos {
		out[i] = proto.Clone(h).(*agentv1.AgentHello)
	}
	return out
}

func (b *Backend) Batches() []*agentv1.RuntimeEventBatch {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*agentv1.RuntimeEventBatch, len(b.batches))
	for i, batch := range b.batches {
		out[i] = proto.Clone(batch).(*agentv1.RuntimeEventBatch)
	}
	return out
}

func (b *Backend) AcksSent() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.acks
}

func (b *Backend) WaitBatches(ctx context.Context, n int) error {
	for {
		if len(b.Batches()) >= n {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (b *Backend) Close() {
	b.gs.Stop()
	_ = b.lis.Close()
}

func (b *Backend) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	b.mu.Lock()
	beh := b.beh
	b.mu.Unlock()

	md, _ := metadata.FromIncomingContext(stream.Context())
	if beh.Unauthenticated {
		return status.Error(codes.Unauthenticated, "invalid token")
	}
	if beh.RequireBearer != "" {
		got := md.Get("authorization")
		if len(got) != 1 || got[0] != "Bearer "+beh.RequireBearer {
			return status.Error(codes.Unauthenticated, "invalid token")
		}
	}

	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello == nil {
		return status.Error(codes.InvalidArgument, "hello required")
	}
	b.mu.Lock()
	b.hellos = append(b.hellos, proto.Clone(hello).(*agentv1.AgentHello))
	b.mu.Unlock()

	welcome := beh.Welcome
	if welcome == nil {
		welcome = &agentv1.AgentWelcome{EndpointId: "fake-endpoint", ServerTimeUnixNano: time.Now().UnixNano()}
	}
	if err := stream.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{Welcome: proto.Clone(welcome).(*agentv1.AgentWelcome)},
	}); err != nil {
		return err
	}
	if beh.Policy != nil {
		if err := stream.Send(&agentv1.BackendMessage{
			Body: &agentv1.BackendMessage_Policy{Policy: proto.Clone(beh.Policy).(*agentv1.PolicySnapshot)},
		}); err != nil {
			return err
		}
	}

	batches := 0
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		batch := msg.GetEvents()
		if batch == nil {
			continue
		}
		batches++
		b.mu.Lock()
		b.batches = append(b.batches, proto.Clone(batch).(*agentv1.RuntimeEventBatch))
		beh = b.beh
		b.mu.Unlock()

		if beh.DisconnectAfterBatches > 0 && batches >= beh.DisconnectAfterBatches {
			return status.Error(codes.Unavailable, "injected disconnect")
		}
		if beh.AckDelay > 0 {
			time.Sleep(beh.AckDelay)
		}
		for _, ack := range acksFor(beh, batch) {
			b.mu.Lock()
			b.acks++
			b.mu.Unlock()
			if err := stream.Send(&agentv1.BackendMessage{
				Body: &agentv1.BackendMessage_Ack{Ack: ack},
			}); err != nil {
				return err
			}
		}
	}
}

func acksFor(beh Behavior, batch *agentv1.RuntimeEventBatch) []*agentv1.AgentAck {
	switch beh.AckMode {
	case AckNone:
		return nil
	case AckReject:
		rej := beh.Reject
		if rej == nil {
			rej = &agentv1.AckRejection{Reason: "injected rejection"}
		}
		return []*agentv1.AgentAck{{Rejected: []*agentv1.AckRejection{proto.Clone(rej).(*agentv1.AckRejection)}}}
	case AckBeyondNext:
		next := beh.BeyondNextSequence
		if next == 0 {
			next = ackMax(batch).AcknowledgedThroughSequence + 100
		}
		return []*agentv1.AgentAck{{AcknowledgedThroughSequence: next}}
	case Contiguous:
		// 只接受按 sequence 连续到达的事件；遇到第一个空洞即停止。
		ack := &agentv1.AgentAck{}
		for _, e := range batch.Events {
			if e.Sequence != ack.AcknowledgedThroughSequence+1 {
				break
			}
			ack.AcknowledgedThroughSequence = e.Sequence
			ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.EventId)
		}
		return []*agentv1.AgentAck{ack}
	case MaxSeqWithGap:
		ack := ackMax(batch)
		filtered := ack.AcceptedEventIds[:0]
		for _, id := range ack.AcceptedEventIds {
			if id != eventIDForSequence(batch, beh.GapSequence) {
				filtered = append(filtered, id)
			}
		}
		ack.AcceptedEventIds = filtered
		return []*agentv1.AgentAck{ack}
	default:
		return []*agentv1.AgentAck{ackMax(batch)}
	}
}

func ackMax(batch *agentv1.RuntimeEventBatch) *agentv1.AgentAck {
	ack := &agentv1.AgentAck{}
	for _, e := range batch.Events {
		ack.AcceptedEventIds = append(ack.AcceptedEventIds, e.EventId)
		if e.Sequence > ack.AcknowledgedThroughSequence {
			ack.AcknowledgedThroughSequence = e.Sequence
		}
	}
	return ack
}

func eventIDForSequence(batch *agentv1.RuntimeEventBatch, seq uint64) string {
	for _, e := range batch.Events {
		if e.Sequence == seq {
			return e.EventId
		}
	}
	return ""
}
```

**与 W1/W4 的 ACK 语义对齐**：W1 的 `FileSpool` 暴露 `Ack`/`Retire`/`Stats`/`Close`，
W4 的 `recvLoop` 只调用 `handleAck(AcknowledgedThroughSequence)`。因此：
- `MaxSeq` 对应真实 Backend 的 `backend/internal/transport/agentgrpc/events.go`（批次最大序号，
  不保证中间连续）；Agent 不得据此跳过未投递事件，未接受项必须由 `Retire`/`Stats` 显式处理。
- `Contiguous` 只推进连续前缀，用于验证 W4 `handleAck` 不把空洞当成已接受。
- `AckNone` 用于背压；`AckReject` 不推进，W1 必须把拒绝原因计入 `Stats()` 并转覆盖缺口。
- `AckBeyondNext` 用于 W1 的越界 ACK 范围校验（`Ack` 超过 `NextSequence` 不得让队列永久不可发）。
- `MaxSeqWithGap` 用于 `W4-TR-05`，验证 `AcceptedEventIds` 缺项与 max sequence 并存时的处理。

**语义漂移防护**：`test/tools/fakebackend` 继续服务黑盒 L2/L3，但 W7 在
`agent/internal/testkit/backend/parity_test.go` 里同时启动两套 fake backend，用相同批次断言两者
`AcknowledgedThroughSequence` 与 `AcceptedEventIds` 一致；Proto 变更导致漂移时 parity 测试失败。
真实 Backend 的 max-ack 行为由 `backend/internal/transport/agentgrpc/events.go` 固化，W4 修复若改变
ACK 语义，必须同时更新 `Behavior` 和 parity 测试。

#### D2.4 假 exec（W5 单元测试用）

`nft`/`pfctl`/`netsh`/`systemctl`/`launchctl` 不能出现在开发机单元测试中。提供：

```go
// agent/internal/testkit/exec.go
package testkit

import "context"

type CommandResult struct {
	Stdout []byte
	Stderr []byte
	Err    error
}

type Exec interface {
	Run(ctx context.Context, name string, args ...string) CommandResult
}

type Call struct {
	Name string
	Args []string
}

type FakeExec struct {
	mu        sync.Mutex
	calls     []Call
	responses []CommandResult
}

func (f *FakeExec) Push(res CommandResult) { ... }
func (f *FakeExec) Calls() []Call          { ... }
func (f *FakeExec) Run(ctx context.Context, name string, args ...string) CommandResult { ... }
```

W5 的平台实现改为接受 `Exec`，生产注入 `OSExec`，单元测试注入 `FakeExec` 并断言命令序列；
真实防火墙效果只在 L2 VM 验证。

### D3 基准与门禁

**备选**：
- A. 只设绝对阈值：新机器/新 Go 版本会误报。
- B. 只做相对回归：无法阻止“本来就很慢”的实现通过。**推荐 A+B**：Gate A 用绝对上限
  证明 P0 热点达标；之后用相对基线（中位数 +15%）防回归。

**方法与防抖**：
- 只在固定 runner（`self-hosted, linux, x64, axivow-bench`）跑门禁；GitHub hosted 只跑
  `-bench . -benchtime=100ms` 并标记 `report-only`，不阻断。
- 每个基准 `-count=10`，benchstat 取中位数；先跑 1 轮 warmup 丢弃。
- `GOMAXPROCS=4`、默认 `GOGC`、关闭并行测试；benchmark 内禁止 `b.Parallel`。
- 相对门禁：`current_median > baseline_median * 1.15` 失败；`alloc/op` 同样 +15%。
- 基线文件 `test/agent/bench/baseline/<goos>-<goarch>-<govern>.txt`，由 Gate A 通过后由 W7
  提交；Go 工具链升级时重取基线并在 PR 说明。
- 绝对目标（Gate A 必须满足）：

| Benchmark | 输入 | 绝对目标 | 说明 |
| --- | --- | --- | --- |
| `BenchmarkFileSpoolAppend1KB` | 1KB/条，2 进程各 200 条 | ≤ 1.5ms/op，≤ 3 allocs/op，≤ 3KB/op | 消除每条 `saveMeta` |
| `BenchmarkFileSpoolPending500` | 500×1KB 未 ACK | ≤ 20ms，heap ≤ 4MB | 对比当前 152MB 预解密 |
| `BenchmarkFileSpoolAck1` | 100k 条中 ACK 1 条 | ≤ 2ms，写字节 ≤ 8KB | 消除 597× 全量重写 |
| `BenchmarkDLP1KB` | 单字段 1KB | ≤ 1.0ms，≤ 8 allocs | Hook 同步预算 |
| `BenchmarkDLP100KB` | 单字段 100KB | ≤ 15ms，内存放大 ≤ 5× | 当前 82ms/21–31× |
| `BenchmarkDLP1MB` | 单字段 1MB | ≤ 120ms，heap ≤ 5MB | 当前 839ms；吞吐 ≥ 8MB/s |
| `BenchmarkModsBridge1MB` | 1MB Mods 事件 | ≤ 150ms | 当前 800ms |
| `BenchmarkFlushBatch500` | 500×1KB | ≤ 10ms | 批次构造与序列化 |
| `BenchmarkEventLoopDrain1000` | 100 用户、1000 条 | ≤ 2s，≥ 500 events/s | W6 吞吐 |
| `BenchmarkHelperHookE2E` | 热 helper、本地回环 | p50 ≤ 25ms，p99 ≤ 60ms | 含 DLP 与决策 |
| `BenchmarkHelperNewSession` | 冷会话、100 进程 | p99 ≤ 20ms | 当前 70ms 枚举 |
| `BenchmarkSessionMapSweep100` | 100 用户 | ≤ 50ms | 全量重扫 |
| `BenchmarkDiscoveryCycle100Homes` | 100 home | ≤ 2s CPU | 当前 19s |
| `BenchmarkEventLogReadTail` | 1GB 文件、读尾部 | heap ≤ 32MB | 禁止 `io.ReadAll` 全量 |
| soak `UpgradePeakRSS` | 升级过程中采样 | ≤ 256MB | 当前 512–768MB |

### D4 soak 设计

**备选**：
- A. 只跑长时间 loadgen：无法验证掉电/断连后的数据一致性。
- B. 在单元测试里循环 24h：不可行。
- C. 独立 Go soak 程序 + 真实 Agent 子进程 + 故障编排。**推荐 C**。

**工作负载**：100 个合成用户，每用户每 10 秒产生 1 条约 1KB 事件（总 10 events/s），
每 5 分钟一个 1000 条突发；事件带 `user_id`、`session_id`、单调 `client_seq` 和唯一 `event_id`。
soak 程序作为假 Backend 记录 ACK，同时可选转发到真实 Backend 做对照。

**故障编排**（YAML）：

```yaml
# test/agent/soak/soak-24h.yaml
schema: axivow.agent-soak/v1
duration: 24h
warmup: 10m
users: 100
event_interval: 10s
event_bytes: 1024
burst_every: 5m
burst_events: 1000
faults:
  - at: 2h
    kind: kill9
  - at: 4h
    kind: disconnect
    duration: 10m
  - at: 6h
    kind: disk_full
    duration: 30s
  - at: 8h
    kind: kill9
  - at: 12h
    kind: disk_full
    duration: 2m
thresholds:
  max_rss_growth_percent: 10
  max_fd_growth: 5
  max_goroutine_growth: 10
  max_unaccounted_events: 0
  max_duplicate_events: 0
  max_spool_depth: 200000
  max_cpu_percent: 80
```

**采样指标**：每 15 秒写一行 CSV/JSONL：`rss_bytes`、`fd_count`、`goroutines`、
`cpu_percent`、`spool_depth`、`spool_dropped`、`events_produced`、`events_acked`、
`coverage_gap_reported`、`helper_restarts`、`transport_reconnects`、`health_healthy`。
Linux 用 `/proc/<pid>/{statm,status,fd}`，macOS 用 `ps -o rss=` 与 `/dev/fd` 计数；只跑 Linux VM 门禁。

**通过判据（全部满足）**：
1. 守恒：`produced == acked + final_spool_depth + dropped`。
2. `dropped == coverage_gap_reported`（每个被淘汰事件都有覆盖缺口，不静默丢失）。
3. `duplicates == 0`（`event_id` 唯一；重连重放必须被 Backend 幂等吸收）。
4. RSS：warmup 结束时的采样为基线，之后最大 RSS ≤ 基线 × 1.10。
5. FD 增长 ≤ 5，goroutine 增长 ≤ 10（warmup 后）。
6. spool 深度始终 ≤ `max_spool_depth`，磁盘用量 ≤ `spool_max_bytes` × 1.1。
7. 每次 kill -9/磁盘满后 60 秒内 `health_healthy=true`，且无不可读记录累积。
8. CPU 24h 平均 ≤ 80%，无单核持续打满。
9. 升级场景峰值 RSS ≤ 256MB。

**短跑**：`soak-short.yaml` 15 分钟、10 用户、每 2 分钟注入一次断连/磁盘满，用于 nightly；
短跑只验证判据 1/2/3/5/7，不验证 24h 内存曲线。

### D5 可观测性契约

**备选**：
- A. Agent 新增本地 HTTP `/metrics`：增加监听面和权限风险，且与“Agent 无管理端口”现状冲突。
- B. 只写日志：soak 解析困难，字段易漂移。
- C. 原子 JSON 健康快照 + 结构化日志（推荐）。

**契约**（`agent/internal/observe`，W7 定义字段，W2/W4/W6 负责递增）：

```go
// agent/internal/observe/health.go
package observe

import "time"

const Schema = "axivow.agent_health/v1"

type Counters struct {
	SpoolAppended        uint64 `json:"spool_appended"`
	SpoolAcked           uint64 `json:"spool_acked"`
	SpoolDropped         uint64 `json:"spool_dropped"`
	SpoolWriteErrors     uint64 `json:"spool_write_errors"`
	SpoolCorruptRecords  uint64 `json:"spool_corrupt_records"`
	EventsEnqueued       uint64 `json:"events_enqueued"`
	EventsSent           uint64 `json:"events_sent"`
	EventsAcked          uint64 `json:"events_acked"`
	DLPScanned           uint64 `json:"dlp_scanned"`
	DLPHits              uint64 `json:"dlp_hits"`
	DLPTruncated         uint64 `json:"dlp_truncated"`
	HookDecisions        uint64 `json:"hook_decisions"`
	HookFallbacks        uint64 `json:"hook_fallbacks"`
	HookTimeouts         uint64 `json:"hook_timeouts"`
	HelperRestarts       uint64 `json:"helper_restarts"`
	TransportReconnects  uint64 `json:"transport_reconnects"`
	UnauthenticatedRetry uint64 `json:"unauthenticated_retry"`
	CoverageGaps         uint64 `json:"coverage_gaps"`
}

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

func Write(path string, s Snapshot) error // 0600，tmp+fsync+rename，原子替换
func Read(path string) (Snapshot, error)
func (s Snapshot) Validate() error       // schema、PID>0、CollectedAt 非零、计数单调不做断言
```

- 生产路径：daemon 每 30 秒（与心跳同周期）写 `state.health_file`，并在同一周期输出一条
  `agent_health` 结构化日志（slog，字段与 JSON key 一致）。
- 不新增配置字段时默认写到 `state.health_file`；W1 在 `configs/agent.yaml` 增加
  `state.health_file` 与严格校验（与 W7 同一 PR 协调）。
- 心跳 proto 的 `SpoolDepth`/`LastAckedSequence` 保持不变；需要上传的计数由 W4 在后续协议
  版本中增加，W7 不扩大 proto 范围。
- 字段冻结后，W2/W4/W6 不得另建同名计数器或不同语义的 `dropped`。

### D6 CI 集成

**备选**：
- A. 全部塞进现有 `cross-platform.yml`：文件已 17KB，且 bench/VM 需要专用 runner，混在一起
  超时和权限难管理。
- B. 新建 `.github/workflows/agent-verification.yml` 承载 W7 门禁，现有 workflow 只保留
  构建与既有测试（推荐）。

**推荐 B**。`Makefile` 目标：

```make
test-agent:
	go test -short -count=1 -timeout 15m ./agent/...

test-agent-race:
	go test -race -count=1 -timeout 20m \
		./agent/internal/spool ./agent/internal/transport ./agent/internal/runtime \
		./agent/internal/app ./agent/internal/helper

bench-agent:
	bash scripts/ci/agent-bench.sh

bench-agent-baseline:
	BENCH_WRITE_BASELINE=1 bash scripts/ci/agent-bench.sh

soak-agent-short:
	go run ./test/agent/soak -config test/agent/soak/soak-short.yaml

soak-agent:
	go run ./test/agent/soak -config test/agent/soak/soak-24h.yaml

vm-verify:
	bash scripts/vm-agent-verify.sh --config test/vm/agent/vm.yaml
```

- `make test` 保持 `go test ./...` 不变，避免破坏既有入口；`make check` 增加 `test-agent`。
- `test-agent` 用 `-short` 跳过依赖真实 AI CLI 的测试（Hermes E2E 改为默认跳过、仅
  `AXIVOW_REAL_CLI=1` 或 VM 场景启用）。
- workflow 约定与现有 `.github/workflows/cross-platform.yml` 一致：`actions/setup-go@v5` +
  `go-version-file: go.mod` + `cache: true`，不在 workflow 硬编码 Go 版本；矩阵使用
  `ubuntu-latest`/`macos-latest`/`windows-latest`；bench/VM job 使用自托管 runner 时同样从
  `go.mod` 解析工具链。Agent 门禁不需要 Node（现有 Node 步骤只服务 DSH/前端）。
- 超时：unit 15m、race 20m、bench 45m、soak-short 30m、vm-verify 120m。
- 失败输出：`go test -json` 落盘为 artifact；bench 输出 `benchstat.txt`；
  soak 输出 `samples.csv`、`report.json`、脱敏后的 Agent 日志尾部 200 行。
- 禁止对断言失败自动重试；只允许基础设施错误（runner 掉线、VM 获取失败）重试 1 次并标记。

---

## 2. 文件结构（新增/修改）

### 新增

```text
agent/internal/testkit/fs.go                         # FS/File/OSFS（W7 所有）
agent/internal/testkit/fs_test.go
agent/internal/testkit/faultfs.go                    # Fault/FaultFS/OpRecord（W7 所有，跨包唯一故障实现）
agent/internal/testkit/faultfs_test.go
agent/internal/testkit/spoolfs.go                    # SpoolFS：适配 W1 fileOps（W7 所有）
agent/internal/testkit/spoolfs_test.go
agent/internal/testkit/clock.go                      # Clock/Timer/Ticker/FakeClock
agent/internal/testkit/clock_test.go
agent/internal/testkit/exec.go                       # Exec/FakeExec/OSExec
agent/internal/testkit/exec_test.go
agent/internal/testkit/process_unix.go               # StartProcess/Kill9
agent/internal/testkit/process_windows.go
agent/internal/testkit/backend/backend.go            # bufconn 假 Backend
agent/internal/testkit/backend/backend_test.go
agent/internal/testkit/backend/parity_test.go        # 与 test/tools/fakebackend 对齐
agent/internal/testkit/eventgen/eventgen.go          # 100 用户合成事件
agent/internal/testkit/eventgen/eventgen_test.go
agent/internal/observe/health.go                     # Snapshot/Counters/Write/Read
agent/internal/observe/health_test.go
agent/internal/spool/file_fault_test.go              # W1 torn write/ENOSPC/meta
agent/internal/spool/file_crash_test.go              # W1 跨进程/kill -9
agent/internal/spool/file_bench_test.go              # W1 append/pending/ack
agent/internal/helper/budget_test.go                 # W2 预算层级
agent/internal/helper/fallback_semantics_test.go     # W2 observe/fail_closed 矩阵
agent/internal/helper/decision_audit_test.go         # W2 决策审计
agent/internal/helper/bench_test.go                  # W2 新会话枚举/端到端
agent/internal/runtime/dlp_bench_test.go             # W3 1KB/100KB/1MB
agent/internal/runtime/dlp_budget_test.go            # W3 分配/截断/去重
agent/internal/modsbridge/server_bench_test.go       # W3 Mods 1MB
agent/internal/transport/reconnect_test.go           # W4 断连/退避/Unauthenticated
agent/internal/transport/backpressure_test.go        # W4 单写者/recv 阻塞/max-ack
agent/internal/transport/flush_bench_test.go         # W4 批次
agent/internal/platform/egress/apply_fakeexec_test.go# W5 命令序列
agent/internal/app/egress_ownership_test.go          # W5 两套 egress 不互删
agent/internal/app/policy_leak_test.go               # W6 sleeper goroutine
agent/internal/app/eventloop_bench_test.go           # W6 吞吐
agent/internal/app/skill_disposition_test.go         # W6 discovery 重归档
agent/internal/runtime/eventlog_bench_test.go        # W6 有界读取
agent/internal/runtime/sessionmap_bench_test.go      # W6 全量重扫
agent/internal/modsbridge/queue_bound_test.go        # W6 队列内存
agent/internal/helper/watch_budget_test.go           # W6 inotify 预算
agent/internal/platform/log_rotation_windows_test.go # W6 Windows 日志轮转
agent/internal/platform/service_test.go              # W5 RemoveService 错误传播
test/agent/soak/main.go                              # soak 入口
test/agent/soak/config.go                            # YAML 严格加载
test/agent/soak/metrics_linux.go                     # /proc 采样
test/agent/soak/metrics_darwin.go                    # ps/lsof 采样
test/agent/soak/checks.go                            # 守恒/增长判据
test/agent/soak/main_test.go                         # 判据单元测试
test/agent/soak/soak-short.yaml
test/agent/soak/soak-24h.yaml
test/agent/soak/README.md
test/agent/fault/orchestrator.go                     # kill9/disconnect/disk_full
test/agent/fault/orchestrator_test.go
test/agent/bench/README.md                           # 基线格式与重取流程
test/agent/bench/baseline/.gitkeep
test/vm/agent/verify.go                              # VM 场景执行器
test/vm/agent/scenarios/deploy.yaml                  # 安装/权限/TLS/升级/卸载
test/vm/agent/scenarios/egress.yaml                  # egress 生效/恢复/并存
test/vm/agent/scenarios/capacity.yaml                # 升级峰值/长稳
scripts/ci/agent-bench.sh                            # 包装 benchmark + benchstat
scripts/ci/agent-race.sh                             # race 门禁
scripts/vm-agent-verify.sh                           # VM 编排与清理
.github/workflows/agent-verification.yml             # W7 CI 门禁
docs/operations/agent-verification-runbook.md        # 运行手册
```

### 修改

```text
agent/internal/spool/file.go                         # 注入 FS/Clock；错误计数；torn tail 截断（W1 所有）
agent/internal/spool/fsops.go                        # fileOps/realFS（W1 所有；先落盘，W7 SpoolFS 适配它）
agent/internal/spool/fakefs_test.go                  # W1 所有；只保留 testkit.SpoolFS 的薄适配
agent/internal/spool/segment.go                      # W1 所有；段 writer/reader
agent/internal/spool/meta.go                         # W1 所有；meta v2 原子写
agent/internal/spool/recover.go                      # W1 所有；启动扫描/残尾截断
agent/internal/runtime/eventlog.go                   # 注入 FS；有界读取
agent/internal/transport/client.go                   # 单写者、keepalive、退避、Unauthenticated
agent/internal/app/events.go                         # 注入 Clock；健康计数
agent/internal/helper/server.go                      # 预算/fallback 语义挂钩
agent/internal/helper/fallback.go                    # 按 mode/fail_closed 决策
agent/internal/platform/{darwin,windows,linux}/egress.go # 注入 Exec
agent/internal/platform/egress/*.go                  # 注入 Exec，表/anchor 归属
agent/internal/platform/service_*.go                 # 错误传播
agent/internal/app/app.go                            # 装配 OSFS/SystemClock/OSExec
agent/internal/config/config.go                      # state.health_file（与 W1 协调）
configs/agent.yaml                                   # state.health_file 示例
agent/internal/adapter/hermes/e2e_test.go            # 基线定性 + 真 CLI 默认跳过
test/tools/fakebackend/fakebackend.go                # 只做兼容修补，不扩展行为
Makefile                                             # test-agent/race/bench/soak/vm 目标
.github/workflows/os-matrix.yml                      # 改调 make test-agent
.github/workflows/cross-platform.yml                 # 增加 race job 或引用 make test-agent-race
```

不修改：`api/proto/**`、`api/gen/**`、`go.mod`/`go.sum`、Backend 源码（除 W5 的 install.sh
测试读取 assets）、Frontend。W5 的 install.sh 位于
`backend/internal/transport/http/assets/install.sh`，W7 只加测试，不改脚本内容。

**W1/W7 合并顺序（强制）**：
1. W1 先落 `agent/internal/spool/fsops.go`（`fileOps` 与 `realFS()`），不改 testkit。
2. W7 落 `agent/internal/testkit/faultfs.go` + `spoolfs.go`，按上述签名适配 `fileOps`。
3. W1 最后把 `agent/internal/spool/fakefs_test.go` 替换为薄适配器，删除自建 mapFS；
   此前不得并行写同一个测试文件。
4. `agent/internal/spool/fsops.go` 归 W1，`agent/internal/testkit/{faultfs,spoolfs}.go` 归 W7；
   任一方都不在对方文件中新增第二套故障注入。

---

## 3. 任务清单

### Task 1：testkit FS、故障注入与 W1 fileOps 适配

**Files**
- Create: `agent/internal/testkit/fs.go`、`fs_test.go`、`faultfs.go`、`faultfs_test.go`、
  `spoolfs.go`、`spoolfs_test.go`

**Interfaces**
- `FS`、`File`、`OSFS`、`Fault`、`Op`、`FaultFS`、`ErrNoSpace`、`ErrReadOnlyFS`、`ErrENOSPC()`
- `SpoolFS`、`NewSpoolFS`、`AppendHandle`、`ReadHandle`、`TempHandle`、`FailNextWrite`、`WrittenBytes`

- [ ] Step 1: 写 `TestOSFSRoundTrip`：`MkdirAll`→`WriteFile`→`ReadFile`→`Rename`→`Stat`→`Remove` 全成功。
- [ ] Step 2: 写 `TestFaultFSInjectsENOSPCOnNthWrite`：

```go
func TestFaultFSInjectsENOSPCOnNthWrite(t *testing.T) {
	dir := t.TempDir()
	ffs := NewFaultFS(OSFS{})
	ffs.Inject(Fault{Op: OpWrite, Path: "*.log", After: 2, Err: ErrENOSPC(), Once: true})

	f, err := ffs.OpenFile(filepath.Join(dir, "queue.log"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write([]byte("first")); err != nil {
		t.Fatalf("第一次写入不应失败: %v", err)
	}
	if _, err := f.Write([]byte("second")); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("第二次写入应返回 ENOSPC，实际 %v", err)
	}
	if _, err := f.Write([]byte("third")); err != nil {
		t.Fatalf("Once 故障触发后应恢复: %v", err)
	}
}
```

- [ ] Step 3: 写 `TestFaultFSPartialWriteLeavesTornRecord`：断言写入 5 字节后返回 ENOSPC，
  文件实际长度为 5，且 `Records()` 有 `Bytes:5, Err:ErrNoSpace`。
- [ ] Step 4: 写 `TestFaultFSReadOnlyOpen` 与 `TestFaultFSRenameFailure`。
- [ ] Step 5: 写 `TestSpoolFSHandles`：`OpenAppend` 句柄 `Write`/`Size`/`Truncate` 正确；
  `OpenRead` 可用 `ReadAt`；`CreateTemp` 返回带 `Name` 的临时文件；`ReadDir` 按字典序返回。
- [ ] Step 6: 写 `TestFailNextWritePreservesW1Semantics`：`FailNextWrite(path, 5, ErrNoSpace)` 后
  一次写入返回 `n=5`、错误为 `ErrNoSpace`，`WrittenBytes()==5`，下一次写入恢复。
- [ ] Step 7: `gofmt`，`go test ./agent/internal/testkit -run 'TestFaultFS|TestOSFS|TestSpoolFS|TestFailNextWrite' -count=1`。

### Task 2：可注入时钟、进程控制与合成事件

**Files**
- Create: `agent/internal/testkit/clock.go`、`clock_test.go`、`process_unix.go`、
  `process_windows.go`、`exec.go`、`exec_test.go`、`eventgen/eventgen.go`、`eventgen/eventgen_test.go`

**Interfaces**
- `Clock`、`SystemClock`、`NewFakeClock`、`Advance`、`Timer`、`Ticker`
- `StartProcess(tb testing.TB, argv []string, env map[string]string) *Process`、
  `(*Process).Kill9(tb)`、`(*Process).WaitExit(tb, time.Duration) error`、`PID()`
- `Exec`、`OSExec`、`FakeExec`、`CommandResult`、`Call`
- `eventgen.User(seed, n, size int) *agentv1.RuntimeEvent`、`eventgen.Stream(users int) <-chan *agentv1.RuntimeEvent`

- [ ] Step 1: `TestFakeClockAdvanceFiresTimers`：两个 timer，`Advance` 后按到期顺序收到。
- [ ] Step 2: `TestFakeClockTickerStops`：ticker `Stop` 后 `Advance` 不再发。
- [ ] Step 3: `TestStartProcessKill9`：启动 `sleep 60`（Windows 用 `cmd /c timeout`），
  `Kill9` 后 `WaitExit` 在 5 秒内返回，退出码非 0。
- [ ] Step 4: `TestFakeExecReplaysResponses`：按顺序返回预设 stdout/err，断言 `Calls()` 参数完整。
- [ ] Step 5: `TestEventGenUniqueIDs`：生成 10000 条，`event_id` 无重复，`user_id` 覆盖 100 个，
  每条 `proto.Size` 在 `size ± 64` 内。

### Task 3：假 Backend 与 parity 测试

**Files**
- Create: `agent/internal/testkit/backend/backend.go`、`backend_test.go`、`parity_test.go`

**Interfaces**
- `backend.Start(tb, Behavior) *Backend`、`Dial(tb) *grpc.ClientConn`、`SetBehavior`、
  `Hellos`、`Batches`、`AcksSent`、`WaitBatches`、`Close`
- `AckMode`: `MaxSeq`、`Contiguous`、`AckNone`、`AckReject`、`AckBeyondNext`、`MaxSeqWithGap`

- [ ] Step 1: `TestBackendRejectsMissingBearer`：`RequireBearer="tok"`，无 metadata 的客户端收到
  `codes.Unauthenticated`。
- [ ] Step 2: `TestBackendAckModes`：表驱动验证 `MaxSeq`（批次最大序号）、`Contiguous`
  （只推进连续前缀）、`AckNone`（0 ACK）、`AckReject`（Rejected 非空、seq 不推进）、
  `AckBeyondNext`（ACK 序号大于 NextSequence）。
- [ ] Step 3: `TestBackendDisconnectAfterBatches`：第 2 个批次后流关闭，客户端收到 `Unavailable`。
- [ ] Step 4: `TestBackendMaxSeqWithGap`：`GapSequence=2` 时 ACK 的
  `AcknowledgedThroughSequence=3`，但 `AcceptedEventIds` 不含序号 2 的 ID。
- [ ] Step 5: `TestParityWithLegacyFakeBackend`：同一批次分别发给 testkit Backend 与
  `test/tools/fakebackend`，断言两者的 max ACK 与 accepted IDs 一致。
- [ ] Step 6: `go test -race ./agent/internal/testkit/backend -count=1`。

### Task 4：健康快照契约

**Files**
- Create: `agent/internal/observe/health.go`、`health_test.go`

**Interfaces**
- `observe.Schema = "axivow.agent_health/v1"`、`Counters`、`Snapshot`、`Write(path, Snapshot)`、
  `Read(path)`、`Validate()`

- [ ] Step 1: `TestSnapshotRoundTrip`：写→读字段一致，文件权限 0600。
- [ ] Step 2: `TestSnapshotWriteIsAtomic`：在 `Write` 前预置旧文件，注入 `FaultFS` 使 rename 失败，
  旧文件仍可读且 `Read` 不返回半截 JSON。
- [ ] Step 3: `TestSnapshotValidateRejectsWrongSchema`：空 schema、PID 0、零时间报错。
- [ ] Step 4: 在 `docs/operations/agent-verification-runbook.md` 记录字段归属：W1 负责
  `Spool*`，W2 负责 `Hook*`/`HelperRestarts`，W3 负责 `DLP*`，W4 负责 `EventsSent`/
  `TransportReconnects`/`UnauthenticatedRetry`，W6 负责 `SpoolDepth`/`SpoolBytes`/`CoverageGaps`。

### Task 5：W1 spool 故障、并发与基准

**Files**
- Create: `agent/internal/spool/file_fault_test.go`、`file_crash_test.go`、`file_bench_test.go`
- Modify: `agent/internal/spool/file.go`、`fsops.go`、`fakefs_test.go`（由 W1 所有；W7 提供
  `testkit.SpoolFS` 与测试；`fakefs_test.go` 只保留 `var _ fileOps = (*faultFS)(nil)` 薄适配）

**Interfaces**
- `FileSpool` 通过 `fileOps` 注入 FS；`newFaultFS()` 返回的 `*faultFS` 实现 `fileOps`，
  内部委托 `testkit.SpoolFS`；测试只调用 `failNextWrite`/`writtenBytes`，不另建短写模拟。

- [ ] Step 1: `TestFileSpoolTornTailTruncatesAndReportsGap`：写 3 条完整记录后，用
  `newFaultFS().failNextWrite(path, 5, testkit.ErrNoSpace)` 追加 5 字节 torn record；重新打开；
  断言前 3 条可读、`Dropped()==1`、健康计数 `SpoolCorruptRecords==1`、下一次 append 可读。
- [ ] Step 2: `TestFileSpoolWriteErrorSurfacedAndCounted`：在 append 的 `Write` 注入 ENOSPC；
  断言 append 返回错误（或显式 `WriteErrors` 计数增加），`LastAcked` 不前进，
  健康快照 `Healthy=false` 且 `Reasons` 含 `spool_write_error`。
- [ ] Step 3: `TestFileSpoolCorruptMetaRecovers`：把 `queue.meta` 写成 `{bad`；`OpenFileSpool`
  必须成功，从 `queue.log` 重建 index 与 `nextSeq`，把坏 meta 改名为 `queue.meta.corrupt`。
- [ ] Step 4: `TestFileSpoolAckAppendOnly`：100k 条记录后 ACK 1 条；断言 `queue.log` 未被整体
  重写（mtime/大小不变或只追加小游标），写字节 ≤ 8KB，后续 `Pending` 正确。
- [ ] Step 5: `TestFileSpoolAckBeyondNextSequence`：`Ack(NextSequence()+100)` 后仍能 append，
  `Pending(0)` 只返回新记录，不出现序号回退。
- [ ] Step 6: `TestFileSpoolEvictionReportsGap`：容量 2、写 3 条；断言被淘汰序号写入覆盖缺口
  计数，`LastAcked` 不冒充“已 ACK”。
- [ ] Step 7: `TestFileSpoolConcurrentAppendProcesses`：用测试二进制 helper 模式启动 2 个子进程
  各写 200 条，父进程 reopen 后断言 400 条完整、序号唯一、JSON/密文均可解密。
- [ ] Step 8: `TestFileSpoolUniqueTemp`：同一目录两个 `FileSpool` 并发 compact，断言 tmp 名不冲突、
  最终日志可读。
- [ ] Step 9: 实现 `BenchmarkFileSpoolAppend1KB`、`BenchmarkFileSpoolPending500`、
  `BenchmarkFileSpoolAck1`，输入与目标见 D3。

### Task 6：W2 Hook 预算、fallback 语义与 Hermes 基线

**Files**
- Create: `agent/internal/helper/budget_test.go`、`fallback_semantics_test.go`、
  `decision_audit_test.go`、`bench_test.go`
- Modify: `agent/internal/helper/fallback.go`、`agent/internal/helper/server.go`、
  `agent/internal/adapter/hermes/e2e_test.go`

**Interfaces**
- `helper.DecisionMode`（`observe`/`enforce`）、`Options.FailClosed bool`、
  `Decision{Action, Reason, Source}`；Hook CLI 预算常量集中到
  `agent/internal/helper/budget.go`。

- [ ] Step 1: 基线定性：复跑 `go test ./agent/internal/adapter/hermes -run TestE2EHermesCLIHooksTest -count=1`，
  记录实际输出与退出码。结论写进测试注释：fail-closed deny 是当前预期，测试过期。
- [ ] Step 2: 改写 `TestE2EHermesCLIHooksTest`：默认 `t.Skip`，仅 `AXIVOW_REAL_CLI=1` 时运行；
  期望改为“helper 不可用 + fail_closed=true → block；fail_closed=false → 允许但写覆盖缺口”。
- [ ] Step 3: `TestHookBudgetHierarchy`：

```go
func TestHookBudgetHierarchy(t *testing.T) {
	const (
		helperAuthBudget = 500 * time.Millisecond
		transportRTT     = 50 * time.Millisecond
		adapterParse     = 20 * time.Millisecond
	)
	cli := HookCLIBudget() // 由 budget.go 提供，默认 1500ms
	need := helperAuthBudget + 2*transportRTT + adapterParse
	if cli <= need {
		t.Fatalf("CLI 预算 %s 必须大于 helper 授权预算 + 传输 + 解析 = %s", cli, need)
	}
}
```

- [ ] Step 4: `TestFailClosedFallbackMatrix`：表驱动 `{mode: observe|enforce, failClosed: true|false,
  helper: down|timeout, tool: readonly|mutating}`；断言只有 `enforce && failClosed && mutating`
  返回 deny，其余返回 allow + `AxivowCoverageGap` 记录；observe 模式永不 deny。
- [ ] Step 5: `TestHookOversizeInputFailsClosed`：>1MiB stdin 在 `fail_closed=true` 时返回 deny，
  在 false 时返回 `{}` 并记录 `input_oversize` 覆盖缺口；两种模式都不得静默 allow。
- [ ] Step 6: `TestHookDecisionAuditTrail`：每次 deny/fallback 写一条审计记录（决策、原因、策略版本、
  产品、事件），不含原始 payload；断言字段集合与脱敏。
- [ ] Step 7: `TestPolicyTimeoutBudgetMatrix`：Kilo `hook_timeout_ms=1500`、Codex
  `hook_timeout_seconds=10`、Claude 默认 10s 下，策略获取/研判预算均小于对应 Hook 超时。
- [ ] Step 8: `TestHookHelperRestartFailClosed`：启动 helper→`Kill9`→立即调用 hook；
  断言 500ms 内返回确定决策（deny 或 allow+gap），不挂起，`HelperRestarts` 递增。
- [ ] Step 9: 实现 `BenchmarkHelperHookE2E`（热 helper 回环）与
  `BenchmarkHelperNewSession`（冷会话 100 进程）。

### Task 7：W3 DLP 预算、去重与基准

**Files**
- Create: `agent/internal/runtime/dlp_bench_test.go`、`dlp_budget_test.go`、
  `agent/internal/modsbridge/server_bench_test.go`

**Interfaces**
- `runtime.ScanBudget{MaxFieldBytes int64, MaxFields int}`、`DLPResult.Coverage` 新增
  `truncated` 原因；`ScrubFieldsWith` 保持签名。

- [ ] Step 1: `TestDLPBudget150KB`：150KB 字段在默认预算下被完整扫描或显式标记 truncated，
  不得因超预算直接拒绝整个事件且不记录。
- [ ] Step 2: `TestDLPScanCapCoverageTruncated`：10MB 字段命中上限，`Coverage` 含
  `truncated` + `reason`，`Detections` 只基于已扫描片段。
- [ ] Step 3: `TestDLPDeduplicatesIdenticalPayload`：同一事件内重复出现的同一文本只扫描一次，
  `DLPScanned` 计数按去重后计算，命中数仍正确。
- [ ] Step 4: `TestDLPThroughput`：1MB 字段重复 20 次，`bytes/sec ≥ 8MB/s`（测试内部计时，
  只作冒烟，门禁以 benchmark 为准）。
- [ ] Step 5: `TestDLPAllocationBudget`：`testing.AllocsPerRun` + `runtime.ReadMemStats`；
  1MB 输入的堆增量 ≤ 5MB，分配次数 ≤ 20。
- [ ] Step 6: 实现 `BenchmarkDLP1KB`、`BenchmarkDLP100KB`、`BenchmarkDLP1MB`、
  `BenchmarkModsBridge1MB`。

### Task 8：W4 传输正确性与基准

**Files**
- Create: `agent/internal/transport/reconnect_test.go`、`backpressure_test.go`、
  `flush_bench_test.go`
- Modify: `agent/internal/transport/client.go`（W4 所有）

**Interfaces**
- `Client` 只允许 `sendLoop` 调用 `stream.Send`；`recvLoop` 通过 `outbox`/`sendControl` 转发。
- `DialOptions(cfg) []grpc.DialOption` 暴露 keepalive；`Run` 遇到 `Unauthenticated` 返回
  `ErrUnauthenticated`，由上层决定重新 enroll，不再无限重试。

- [ ] Step 1: `TestTransportSendSerialized`：`testkit/backend` 记录每个连接的并发 Send 数，
  同时触发心跳、事件 flush、ActionResult；断言最大并发为 1，`-race` 无 DATA RACE。
- [ ] Step 2: `TestTransportRecvLoopDoesNotBlockAck`：Backend 先发 Policy，`OnPolicy` 故意 sleep
  20s，再发 ACK；断言 spool 在 200ms 内完成 ACK（当前会阻塞，用于驱动 W4 修复）。
- [ ] Step 3: `TestTransportKeepaliveConfigured`：`DialOptions` 含 keepalive（Time ≤ 30s，
  Timeout ≤ 10s）与读超时；断言 `grpc.WithKeepaliveParams` 存在。
- [ ] Step 4: `TestReconnectBackoffResets`：Backend 前 3 次 `DisconnectAfterBatches=1`，
  第 4 次正常；断言第 4 次重连的等待时间回落到初始值（假时钟驱动）。
- [ ] Step 5: `TestUnauthenticatedStopsRetry`：Backend `Unauthenticated=true`；断言客户端在
  ≤2 次尝试后返回错误，`UnauthenticatedRetry` 计数为 1，不进入指数退避循环。
- [ ] Step 6: `TestCapabilitiesResentOnChange`：`SetCapabilities` 变更→`ForceDisconnect`→重连；
  断言新连接收到更新后的能力帧。
- [ ] Step 7: `TestTransportMaxAckNonContiguous`：Backend `MaxSeqWithGap`，GapSequence=2；
  断言 agent 不把序号 2 当作已接受，后续重发包含它，或显式记录覆盖缺口。
- [ ] Step 8: 实现 `BenchmarkFlushBatch500`。

### Task 9：W5 部署、egress 与卸载（单元 + VM）

**Files**
- Create: `agent/internal/platform/egress/apply_fakeexec_test.go`、
  `agent/internal/app/egress_ownership_test.go`、`agent/internal/platform/service_test.go`、
  `backend/internal/transport/http/assets/install_test.go`、
  `test/vm/agent/scenarios/deploy.yaml`、`test/vm/agent/scenarios/egress.yaml`、
  `test/vm/agent/verify.go`、`scripts/vm-agent-verify.sh`
- Modify: `agent/internal/platform/{darwin,windows,linux}/egress.go`、
  `agent/internal/platform/egress/*.go`、`agent/internal/platform/service_*.go`
  （W5 所有，W7 提供测试）

**Interfaces**
- 平台 egress 接受 `testkit.Exec`；`egress.Plan` 与平台规则表/anchor 名集中到
  `egress.Ownership{Table, Anchor, Comment}`。
- `install_test.go` 直接读取嵌入 asset 字符串，不启动 Backend。

- [ ] Step 1: `TestEgressCommandSequenceLinux`：`FakeExec` 断言 `nft` 事务参数、表名、默认策略；
  `default_action=deny` 时包含 drop，`Restore` 只删 Axivow 表。
- [ ] Step 2: `TestEgressOwnershipNoCollision`：两套 egress 同时启用，表/anchor 名不同；
  `Restore` 只清理自己的对象，另一套规则仍在。
- [ ] Step 3: `TestRemoveServicePropagatesError`：`FakeExec` 让 `systemctl`/`launchctl` 失败；
  断言错误返回，不被吞掉。
- [ ] Step 4: `TestInstallScriptTLSDefault`：读取 `assets/install.sh`，断言写入的 YAML 包含
  `grpc_tls` 块且默认 `enabled: true` 或强制 `ca_file`；明文地址不得成为默认。
- [ ] Step 5: `TestInstallScriptMatchesReleaseManifest`：`install.sh` 的下载路径、版本占位、
  SHA-256 校验与 `configs/agent-releases/release-index.yaml` schema 一致。
- [ ] Step 6: 实现 `test/vm/agent/verify.go`：读取场景 YAML，通过 SSH 执行安装/服务/egress/
  卸载步骤；每步失败即停，收集脱敏日志，结束时删除 VM 临时目录。
- [ ] Step 7: `deploy.yaml` 场景：
  `install → start → heartbeat → TLS 强制（TestVMDeployTLS）→ permissions matrix → upgrade → rollback → reinstall → restart budget → purge without config → uninstall residue（TestVMUninstallResidue）`。
- [ ] Step 8: `egress.yaml` 场景：apply 真防火墙、验证目标被阻断/loopback 可用、与
  model egress 并存、`shutdown` 与 `uninstall` 均 Revert、重启后规则恢复。
- [ ] Step 9: 在 VM 上实跑 macOS 15 arm64 与 Ubuntu 24.04 amd64；报告 `passed`/`unverified`。

### Task 10：W6 容量与有界性

**Files**
- Create: `agent/internal/runtime/eventlog_bench_test.go`、`sessionmap_bench_test.go`、
  `agent/internal/app/policy_leak_test.go`、`eventloop_bench_test.go`、
  `agent/internal/app/skill_disposition_test.go`、`agent/internal/modsbridge/queue_bound_test.go`、
  `agent/internal/helper/watch_budget_test.go`、
  `agent/internal/platform/log_rotation_windows_test.go`、`test/vm/agent/scenarios/capacity.yaml`

- [ ] Step 1: `TestEventLogReadBoundedMemory`：生成 1GB 稀疏日志，只读尾部 1MB；
  断言堆增量 ≤ 32MB，禁止 `io.ReadAll` 全量。
- [ ] Step 2: `TestEventLoopProducerBound`：生产者持续 append，消费者按 offset 读取；
  断言文件只在“全部读完且大小未变”时截断，记录零丢失。
- [ ] Step 3: `TestEventFileBoundedUnderStoppedDaemon`：daemon 停止期间持续 append；
  断言文件达到 `event_file_max_bytes` 后生产者被阻塞/降级并记录缺口，不无限增长。
- [ ] Step 4: `TestFileSpoolPendingBoundedMemory`：500 条 1KB 未 ACK 记录，`Pending(0, 500)`
  的峰值堆增量 ≤ 4MB，禁止一次性预解密全部记录；`TestJudgmentRiskFileBounded`：写 100 万条
  风险记录；文件大小与读取内存有上限。
- [ ] Step 5: `TestPolicyApplyNoGoroutineLeak`：连续应用 100 个策略版本；goroutine 增量 ≤ 2，
  旧 sleeper 可取消。
- [ ] Step 6: `TestModsQueueMemoryBound`：1000 条 1MB 事件突发；队列容量受限、丢弃计数准确、
  RSS 峰值 ≤ 64MB。
- [ ] Step 7: `TestHelperWatchBudget`：创建 1000 个新目录；inotify/fsevents 监控数量有上限，
  超限记录覆盖缺口。
- [ ] Step 8: `TestWindowsLogRotation`（`//go:build windows`）：日志超过阈值后轮转，保留文件数有上限。
- [ ] Step 9: 实现 `BenchmarkSessionMapSweep100`、`BenchmarkDiscoveryCycle100Homes`、
  `BenchmarkEventLogReadTail`。
- [ ] Step 10: `capacity.yaml` 场景：升级过程采样峰值 RSS ≤ 256MB；daemon 停止 10 分钟再启动，
  事件不丢、读取内存有界。

### Task 11：soak 与混沌编排

**Files**
- Create: `test/agent/soak/main.go`、`config.go`、`metrics_linux.go`、`metrics_darwin.go`、
  `checks.go`、`main_test.go`、`soak-short.yaml`、`soak-24h.yaml`、`README.md`、
  `test/agent/fault/orchestrator.go`、`orchestrator_test.go`

**Interfaces**
- `soak.Config`、`soak.Sample`、`soak.Report`、`soak.Check(report, cfg) error`
- `fault.Orchestrator`：`Kill9(pid)`、`Disconnect(fakeBackend, d)`、`FillDisk(dir, percent, d)`

- [ ] Step 1: `TestLoadConfigRejectsUnknownFields`：多一个 `duraton` 键必须报错。
- [ ] Step 2: `TestCheckAccountedEvents`：

```go
func TestCheckAccountedEvents(t *testing.T) {
	base := Report{Produced: 1000, Acked: 900, FinalDepth: 90, Dropped: 10, GapReported: 10}
	if err := Check(base, Config{}); err != nil {
		t.Fatalf("守恒报告不应失败: %v", err)
	}
	base.Dropped = 11
	if err := Check(base, Config{}); err == nil {
		t.Fatal("未记账丢失必须失败")
	}
}
```

- [ ] Step 3: `TestCheckGrowthThresholds`：RSS 超 10%、FD 超 5、goroutine 超 10 分别失败。
- [ ] Step 4: 实现 `metrics_linux.go`：从 `/proc/<pid>/statm` 读 RSS、`/proc/<pid>/status`
  读线程数、`/proc/<pid>/fd` 计数、`/proc/<pid>/stat` 计算 CPU。
- [ ] Step 5: 实现 `metrics_darwin.go`：`ps -o rss=,pcpu=` 与 `lsof -p`；仅用于本地观察，
  门禁以 Linux VM 为准。
- [ ] Step 6: 实现 `fault.Orchestrator`：`Kill9` 用 `syscall.Kill(pid, SIGKILL)`；
  `FillDisk` 用 `fallocate`/`dd` 在目标目录写临时文件，到期删除；`Disconnect` 调用假 Backend
  的 `SetBehavior(AckNone)` 或关闭流。
- [ ] Step 7: `soak-short.yaml`：15m、10 用户、每 2 分钟故障；`soak-24h.yaml` 按 D4。
- [ ] Step 8: `W6-CAP-02` 长停场景：在 soak 中停止 daemon 10 分钟并持续 append，重启后断言
  事件文件不超过 `event_file_max_bytes`、无未记账丢失；该场景同时由 Task 10 的
  `TestEventFileBoundedUnderStoppedDaemon` 在 L3 覆盖。
- [ ] Step 9: 运行 `go test ./test/agent/... -count=1` 与 `go run ./test/agent/soak -config
  test/agent/soak/soak-short.yaml`（开发机只跑短跑、不安装服务；完整 24h 在 VM）。

### Task 12：CI、Makefile、运行手册与基线冻结

**Files**
- Create: `scripts/ci/agent-bench.sh`、`scripts/ci/agent-race.sh`、
  `.github/workflows/agent-verification.yml`、
  `docs/operations/agent-verification-runbook.md`、`test/agent/bench/README.md`
- Modify: `Makefile`、`.github/workflows/os-matrix.yml`、`.github/workflows/cross-platform.yml`

- [ ] Step 1: 写 `scripts/ci/agent-bench.sh`：`BENCH_COUNT=10`、`BENCHTIME=200ms`、
  `-run '^$' -bench .`；输出 `out/current.txt`，若 `BENCH_WRITE_BASELINE=1` 则写
  `test/agent/bench/baseline/<goos>-<goarch>-<govern>.txt`，否则用 benchstat 比较，
  中位数回归 >15% 退出 1。
- [ ] Step 2: 写 `scripts/ci/agent-race.sh`：`CGO_ENABLED=0 go test -race ...`，输出 JSON，
  出现 `DATA RACE` 退出 1。
- [ ] Step 3: 新建 workflow `agent-verification.yml`，包含：
  - `agent-unit`：ubuntu/macos/windows，`make test-agent`，timeout 20m。
  - `agent-race`：ubuntu，`make test-agent-race`，timeout 25m。
  - `agent-bench`：`[self-hosted, linux, x64, axivow-bench]`，timeout 45m，上传 benchstat。
  - `agent-soak-short`：nightly，`make soak-agent-short`，timeout 30m。
  - `agent-vm-verify`：`workflow_dispatch` + nightly，自托管 macOS runner，timeout 120m。
  - 所有 job 使用 `actions/setup-go@v5` + `go-version-file: go.mod` + `cache: true`，与
    `cross-platform.yml` 保持一致；不在 YAML 里写死 Go 版本。
- [ ] Step 4: 修改 `os-matrix.yml` 的 unit job 使用 `make test-agent`；`cross-platform.yml`
  增加 `make test-agent-race`（或复用新 workflow 的 race job）。
- [ ] Step 5: 写运行手册：环境前提、命令、VM 获取/清理、失败取证、日志脱敏、Gate 判定表。
- [ ] Step 6: 首次在固定 runner 跑 `make bench-agent-baseline`，人工确认绝对目标全部满足后
  提交基线；记录主机、CPU、Go 版本、命令。
- [ ] Step 7: 跑 `make check`；确认没有新增依赖、`gofmt` 干净、无 worktree。

---

## 4. 回归清单：P0/P1 → 测试 ID

> 层级：L0 单元、L1 组件、L2 VM 端到端、L3 soak/混沌。`testkit` 列标注依赖。
> 所有 P0 行必须全绿才能进入 Gate A；P1 行进入 Gate B。

### P0

| 问题 | 测试 ID / 名称 | 工作流 | 层级 | testkit |
| --- | --- | --- | --- | --- |
| P0-1 FileSpool 残尾错位，rebuild 不截断 | `W1-SPOOL-01 TestFileSpoolTornTailTruncatesAndReportsGap` | W1 | L1 | SpoolFS |
| P0-2 FileSpool 写入失败静默 | `W1-SPOOL-02 TestFileSpoolWriteErrorSurfacedAndCounted` | W1 | L1 | SpoolFS |
| P0-3 meta 损坏导致启动崩溃循环 | `W1-SPOOL-03 TestFileSpoolCorruptMetaRecovers` | W1 | L1 | SpoolFS |
| P0-4 Hook 预算倒挂（CLI 200ms < helper 500ms） | `W2-HOOK-01 TestHookBudgetHierarchy` | W2 | L0/L1 | Clock |
| P0-5 FailClosedFallback 无条件 deny | `W2-HOOK-02 TestFailClosedFallbackMatrix` | W2 | L0 | - |
| P0-6 DLP 100KB 82ms、重复扫描 | `W3-DLP-01 TestDLPBudget150KB` + `BenchmarkDLP100KB` | W3 | L0 | - |
| P0-7 DLP 1MB 839ms、21–31× 内存 | `W3-DLP-02 TestDLPAllocationBudget` + `BenchmarkDLP1MB` | W3 | L0 | - |
| P0-8 gRPC 默认明文承载 Bearer | `W5-DEP-01 TestInstallScriptTLSDefault` + `W5-VM-01 TestVMDeployTLS` | W5 | L0 + L2 | FakeExec/VM |

### P1 W1

| 问题 | 测试 ID / 名称 | 层级 | testkit |
| --- | --- | --- | --- |
| 每次 ACK 全量重写（597× 写放大） | `W1-SPOOL-04 TestFileSpoolAckAppendOnly` | L1 | SpoolFS |
| append 每条 saveMeta（82% 耗时） | `W1-BENCH-01 BenchmarkFileSpoolAppend1KB` | L0 | SpoolFS |
| Pending 每条 open/close | `W1-BENCH-02 BenchmarkFileSpoolPending500` | L0 | SpoolFS |
| 无跨进程锁、固定 tmp 名 | `W1-SPOOL-05 TestFileSpoolConcurrentAppendProcesses` + `W1-SPOOL-06 TestFileSpoolUniqueTemp` | L1 | FS/Process |
| enforceLimit 虚报 lastAcked | `W1-SPOOL-07 TestFileSpoolEvictionReportsGap` | L1 | SpoolFS |
| ACK 超过 nextSeq 导致永久不可发 | `W1-SPOOL-08 TestFileSpoolAckBeyondNextSequence` | L1 | SpoolFS + backend `AckBeyondNext` |
| 后端 max-ack 与连续 ACK 假设不一致 | `W4-TR-05 TestTransportMaxAckNonContiguous` | L1 | backend `MaxSeqWithGap` + W1 `handleAck`/`Stats` |

### P1 W2

| 问题 | 测试 ID / 名称 | 层级 | testkit |
| --- | --- | --- | --- |
| >1MiB 输入输出 `{}` 等于放行 | `W2-HOOK-03 TestHookOversizeInputFailsClosed` | L0 | - |
| ToolGrant/fallback deny 无决策审计 | `W2-HOOK-04 TestHookDecisionAuditTrail` | L0/L1 | FS |
| 新会话 70ms 进程表枚举挤占预算 | `W2-BENCH-01 BenchmarkHelperNewSession` | L0 | - |
| policy 超时 60s 与 Kilo/Codex 不一致 | `W2-HOOK-05 TestPolicyTimeoutBudgetMatrix` | L0 | Clock |
| helper 重启窗口 fail-closed | `W2-HOOK-06 TestHookHelperRestartFailClosed` | L1 | Process |
| Hermes CLI 测试稳定失败（基线定性） | `BASE-01 TestE2EHermesCLIHooksTest`（默认 skip，VM 启用） | L2 | - |

### P1 W3

| 问题 | 测试 ID / 名称 | 层级 | testkit |
| --- | --- | --- | --- |
| 同一 payload 重复扫描 | `W3-DLP-03 TestDLPDeduplicatesIdenticalPayload` | L0 | - |
| Mods 单 worker 1MB 事件 0.8s | `W3-BENCH-01 BenchmarkModsBridge1MB` | L0 | - |
| 超长字段无扫描上限与 coverage | `W3-DLP-04 TestDLPScanCapCoverageTruncated` | L0 | - |

### P1 W4

| 问题 | 测试 ID / 名称 | 层级 | testkit |
| --- | --- | --- | --- |
| 同一 gRPC 流双 goroutine 并发 Send | `W4-TR-01 TestTransportSendSerialized` | L1 | backend |
| recvLoop 内同步策略/升级/命令导致 ACK 停摆 | `W4-TR-02 TestTransportRecvLoopDoesNotBlockAck` | L1 | backend/Clock |
| 无 keepalive/读超时 | `W4-TR-03 TestTransportKeepaliveConfigured` | L0 | - |
| 退避成功后不重置 | `W4-TR-04 TestReconnectBackoffResets` | L1 | backend/Clock |
| Unauthenticated 用旧令牌无限重试 | `W4-TR-06 TestUnauthenticatedStopsRetry` | L1 | backend |
| 能力变化不重发 | `W4-TR-07 TestCapabilitiesResentOnChange` | L1 | backend |

### P1 W5

| 问题 | 测试 ID / 名称 | 层级 | testkit |
| --- | --- | --- | --- |
| systemd 加固与 per-user 写入/egress 冲突 | `W5-VM-02 TestVMDeployPermissionsMatrix` | L2 | VM |
| purge 不恢复网络、不删用户 helper 单元 | `W5-VM-03 TestVMUninstallRestoresNetworkAndHelpers` | L2 | VM |
| RemoveService 吞错、Linux RemoveHelperTask no-op | `W5-DEP-02 TestRemoveServicePropagatesError` | L1 | FakeExec |
| 两套 egress 共用 nft 表互相清除 | `W5-DEP-03 TestEgressOwnershipNoCollision` + `W5-VM-04 TestVMEgressCoexistence` | L0 + L2 | FakeExec/VM |
| 停机/卸载不 Revert | `W5-VM-05 TestVMShutdownRevertsEgress` | L2 | VM |
| 重装不重启服务 | `W5-VM-06 TestVMReinstallRestartsService` | L2 | VM |
| 重启无 StartLimit | `W5-VM-07 TestVMRestartBudget` | L2 | VM |
| purge 依赖配置可加载 | `W5-VM-08 TestVMPurgeWithoutConfig` | L2 | VM |
| 过期 assets/install.sh | `W5-DEP-04 TestInstallScriptMatchesReleaseManifest` | L0 | - |

### P1 W6

| 问题 | 测试 ID / 名称 | 层级 | testkit |
| --- | --- | --- | --- |
| 事件文件仅读者截断 | `W6-CAP-01 TestEventLoopProducerBound` | L1 | FS/Clock |
| 停机期间文件无界增长 | `W6-CAP-02 TestEventFileBoundedUnderStoppedDaemon` | L3 | FS/Process |
| 重启 `io.ReadAll` OOM | `W6-CAP-03 TestEventLogReadBoundedMemory` + `BenchmarkEventLogReadTail` | L0 | FS |
| Pending 预解密 500 条 152MB | `W6-CAP-04 TestFileSpoolPendingBoundedMemory` + `BenchmarkFileSpoolPending500` | L0 | SpoolFS |
| 升级峰值 512–768MB | `W6-CAP-05 TestSoakUpgradePeakRSS` | L3/L2 | VM |
| sessionmap 只增 + 每 5s 全量重扫 | `W6-CAP-06 BenchmarkSessionMapSweep100` | L0 | - |
| judgment-risk.json 无界 | `W6-CAP-07 TestJudgmentRiskFileBounded` | L1 | FS |
| 每次策略下发累积 sleeper goroutine | `W6-CAP-08 TestPolicyApplyNoGoroutineLeak` | L1 | Clock/Process |
| Mods 队列最坏 512MiB | `W6-CAP-09 TestModsQueueMemoryBound` | L1 | - |
| 发现循环每 15 分钟重归档全部 Skill | `W6-CAP-10 BenchmarkDiscoveryCycle100Homes` | L0 | FS |
| Windows 日志无轮转 | `W6-CAP-11 TestWindowsLogRotation` | L0/VM | - |
| inotify 新目录绕过上限 | `W6-CAP-12 TestHelperWatchBudget` | L1 | FS |

### 持续门槛

| 门槛 | 测试 ID / 命令 | 层级 |
| --- | --- | --- |
| race 全量 0 DATA RACE | `GATE-RACE make test-agent-race` | L1 |
| Agent 至少有 benchmark | `GATE-BENCH make bench-agent`（清单 ≥ 14 个） | L0 |
| 无未记账事件丢失 | `GATE-SOAK Check(report, cfg)` | L3 |
| 无安装残留 | `W5-VM-09 TestVMUninstallResidue` | L2 |

---

## 5. 上线门槛（Go / No-Go）

### Gate A：第一批 P0 修复后（允许进入集成）

必须全绿：
- `W1-SPOOL-01/02/03`、`W2-HOOK-01/02`、`W3-DLP-01/02`、`W5-DEP-01`。
- `W5-VM-01 TestVMDeployTLS` 在 macOS + Linux VM 实机通过（P0-8 不允许只跑单元）。
- `GATE-RACE`：`go test -race` 0 DATA RACE。
- `GATE-BENCH`：`BenchmarkFileSpoolAppend1KB`、`BenchmarkFileSpoolPending500`、
  `BenchmarkFileSpoolAck1`、`BenchmarkDLP1KB/100KB/1MB` 达到 D3 绝对目标。
- `make test-agent` 在 ubuntu/macos/windows 全绿；Hermes E2E 默认 skip，不阻塞。

允许在开发机：所有 L0/L1、benchmark、构建、`go vet`。
必须 VM：`W5-VM-01`。

### Gate B：第二批 P1 硬化后（允许进入预发布）

必须全绿：
- 全部 P1 W1–W4 测试 ID。
- W5 的 `W5-DEP-02/03/04` + `W5-VM-02/03/04/05/06/07/08/09` 在 macOS 与 Linux VM 通过。
- W6 的 `W6-CAP-01/03/04/06/07/08/09/10/11/12`；`W6-CAP-02/05` 在短 soak 中通过。
- `soak-short`（15m）：守恒、覆盖缺口、无重复、FD/goroutine 判据全绿。
- 所有 D3 基准达到绝对目标，且相对基线回归 ≤ 15%。
- `BASE-01` 完成定性：Hermes 测试期望已修正，真实 CLI 路径在 VM 通过。

允许在开发机：L0/L1、短 soak（不安装服务）、benchmark。
必须 VM：所有 `W5-VM-*`、`BASE-01`、`W6-CAP-05`。

### Gate C：正式投产前

必须全绿：
- Gate A + Gate B 全部项。
- `soak-24h` 在 Linux VM 连续通过 2 次（不同日期），判据 1–9 全部满足。
- macOS VM 执行 24h soak 或至少 8h soak，FD/goroutine/RSS 判据一致；Windows 至少 2h soak
  （无 LaunchDaemon 场景，服务生命周期单独由 `os-matrix` 覆盖）。
- 升级场景 `W6-CAP-05` 峰值 RSS ≤ 256MB；卸载后无网络规则、无 helper 单元、无服务残留。
- 固定 runner 上连续 3 次 `make bench-agent` 全部在基线 +15% 内。
- 运行手册完成演练：值班人员按手册能在 30 分钟内定位一次注入故障并恢复。
- 所有未验证项在发布说明中列为已知限制，不得写成“已验证”。

允许在开发机：仅 L0/L1/benchmark。
必须 VM：24h soak、macOS/Linux 部署矩阵、升级/卸载、egress、真实客户端 CLI。

---

## 6. 风险与缓解

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 基准抖动导致误报 | 合并被无关波动阻塞 | 只用固定 runner 门禁；`-count=10` + benchstat 中位数；相对阈值 15%；hosted runner 只报告不阻断 |
| soak 资源成本高 | 24h 占用 VM/磁盘 | 短跑 nightly、24h 每周；soak 数据按大小轮转；结束后删除临时状态；只保留 CSV/JSON 报告 |
| VM 获取与清理失败 | Gate B/C 卡住或残留 | 场景 YAML 声明快照 ID/租约；执行器 watchdog 2h 强删；失败现场只保留脱敏日志 |
| 假 Backend 与真实 Backend 语义漂移（max-ack） | 测试通过但生产错误 | `parity_test.go` 锁定 legacy fake；ACK 语义变更必须同时更新 `Behavior`、parity、真实 handler 测试 |
| testkit API 频繁变动 | W1/W4/W6 返工 | Gate A 后冻结；只允许新增；W7 独占评审；接口变更需三消费者确认 |
| DLP 语料过拟合 | 只对样例达标 | 性能门禁与语料门禁分离；`dlp_corpus_test.go` 保留负例；新增真实样本进独立 holdout |
| VM-only 约束拖慢反馈 | P0 修复验证慢 | P0 的单元/组件层先行；只有“安装/真实防火墙/真实客户端”下放 VM；VM 场景可并行 |
| Hermes 测试默认 skip 掩盖回归 | 真实 CLI 路径无人跑 | VM Gate B/C 强制运行 `BASE-01`；`AXIVOW_REAL_CLI=1` 在本机仅允许临时调试，不进 CI |
| Go 工具链升级使旧基线失效 | 基准整体漂移 | 基线绑定 `<govern>`；升级 PR 重取基线并单独评审；不与业务改动混提 |
| race 与 cgo 冲突 | race job 失败 | Agent race 使用 `CGO_ENABLED=0`；Backend/DSH 的 cgo 测试留在现有 workflow |
| 观测字段重复定义 | 同名字段语义分叉 | `observe.Counters` 是唯一契约；W2/W4/W6 只递增；runbook 记录归属；新增字段走 W7 评审 |

---

## 7. 交付物与验收

1. `agent/internal/testkit/**` + `agent/internal/observe/health.go` 可编译、有测试、接口冻结。
2. 12 个任务全部勾选，且每个任务的最小测试先红后绿。
3. 回归清单中所有 P0/P1 行都有对应测试 ID，且没有 `t.Skip` 之外的“未实现”占位。
4. `Makefile` 六个新目标可运行；CI workflow 语法通过 `actionlint`（本地可选）或 YAML 解析。
5. 固定 runner 上生成并提交基线；benchstat 输出可复现。
6. `docs/operations/agent-verification-runbook.md` 包含：开发机/VM 边界、命令、故障注入、
   失败取证、Gate A/B/C 判定表、脱敏要求。
7. 最终报告逐项列出：变更文件、验证命令与结果、VM 实机项、未验证项/已知限制。
