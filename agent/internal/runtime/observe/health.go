// Package observe 定义 Agent 本地健康快照契约 axivow.agent_health/v1。
//
// 快照由 daemon 每 30 秒原子写入 state.health_file，并与同一周期的结构化
// 日志共用 JSON 字段。本包只负责契约、校验与原子写，不负责采集。
//
// 字段所有权（冻结后不得另建同名/不同语义计数器）：
//   - W1：SpoolAppended、SpoolAcked、SpoolDropped、SpoolWriteErrors、
//     SpoolCorruptRecords、EventsEnqueued
//   - W2：HookDecisions、HookFallbacks、HookTimeouts、HelperRestarts
//   - W3：DLPScanned、DLPHits、DLPTruncated
//   - W4：EventsSent、EventsAcked、TransportReconnects、UnauthenticatedRetry
//   - W6：SpoolDepth、SpoolBytes、CoverageGaps（以及 SpoolDropped 的淘汰来源）
package observe

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Schema 是健康快照的版本化 schema 标识。
const Schema = "axivow.agent_health/v1"

var (
	// ErrSchema 表示 schema 不匹配。
	ErrSchema = errors.New("observe: health snapshot schema 不匹配")
	// ErrPID 表示 PID 非法。
	ErrPID = errors.New("observe: health snapshot pid 必须大于 0")
	// ErrCollectedAt 表示 collected_at 为零值。
	ErrCollectedAt = errors.New("observe: health snapshot collected_at 不能为零值")
)

// Counters 是只增不减的运行时计数器。新增字段必须保持零值可用。
type Counters struct {
	// W1 spool 写入与生命周期。
	SpoolAppended       uint64 `json:"spool_appended"`
	SpoolAcked          uint64 `json:"spool_acked"`
	SpoolDropped        uint64 `json:"spool_dropped"`
	SpoolWriteErrors    uint64 `json:"spool_write_errors"`
	SpoolCorruptRecords uint64 `json:"spool_corrupt_records"`
	EventsEnqueued      uint64 `json:"events_enqueued"`

	// W4 传输层。
	EventsSent           uint64 `json:"events_sent"`
	EventsAcked          uint64 `json:"events_acked"`
	TransportReconnects  uint64 `json:"transport_reconnects"`
	UnauthenticatedRetry uint64 `json:"unauthenticated_retry"`

	// W3 本地 DLP。
	DLPScanned   uint64 `json:"dlp_scanned"`
	DLPHits      uint64 `json:"dlp_hits"`
	DLPTruncated uint64 `json:"dlp_truncated"`

	// W2 Hook 预算与 helper 生命周期。
	HookDecisions  uint64 `json:"hook_decisions"`
	HookFallbacks  uint64 `json:"hook_fallbacks"`
	HookTimeouts   uint64 `json:"hook_timeouts"`
	HelperRestarts uint64 `json:"helper_restarts"`

	// W6 覆盖缺口（淘汰、损坏、拒绝等不可投递事件）。
	CoverageGaps uint64 `json:"coverage_gaps"`
}

// Snapshot 是写入 state.health_file 的完整健康状态。
type Snapshot struct {
	Schema      string    `json:"schema"`
	CollectedAt time.Time `json:"collected_at"`
	PID         int       `json:"pid"`
	Counters    Counters  `json:"counters"`
	// SpoolDepth/SpoolBytes 是即时队列状态，由 W6 采集。
	SpoolDepth uint64 `json:"spool_depth"`
	SpoolBytes uint64 `json:"spool_bytes"`
	// Healthy 与 Reasons 是对外可判定的结论；无法检查时不得标成 true。
	Healthy bool     `json:"healthy"`
	Reasons []string `json:"reasons,omitempty"`
}

// Validate 校验 schema、PID 与时间。计数单调性不做断言（快照是采样值）。
func (s Snapshot) Validate() error {
	if s.Schema != Schema {
		return fmt.Errorf("%w: 期望 %q，实际 %q", ErrSchema, Schema, s.Schema)
	}
	if s.PID <= 0 {
		return fmt.Errorf("%w: %d", ErrPID, s.PID)
	}
	if s.CollectedAt.IsZero() {
		return ErrCollectedAt
	}
	return nil
}

// Write 以 0600 权限原子写入健康快照：CreateTemp → Write → fsync → Close →
// Rename → SyncDir。rename 失败时保留旧文件，不会留下半截 JSON。
func Write(path string, s Snapshot) error {
	return writeSnapshot(osFS{}, path, s)
}

// Read 读取并解析健康快照。不自动调用 Validate，便于诊断不完整快照。
func Read(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	var s Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return Snapshot{}, fmt.Errorf("observe: 解析健康快照 %s: %w", path, err)
	}
	return s, nil
}

// fileOps 是原子写需要的文件操作子集，便于测试注入 FaultFS。
type fileOps interface {
	MkdirAll(path string, perm os.FileMode) error
	CreateTemp(dir, pattern string) (writeFile, error)
	Rename(oldpath, newpath string) error
	Remove(name string) error
	SyncDir(path string) error
}

type writeFile interface {
	io.Writer
	Sync() error
	Close() error
	Name() string
}

type osFS struct{}

func (osFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }

// os.CreateTemp 在 Unix 上以 0600 创建文件，rename 后目标保持该权限。
func (osFS) CreateTemp(dir, pattern string) (writeFile, error) {
	return os.CreateTemp(dir, pattern)
}

func (osFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }
func (osFS) Remove(name string) error             { return os.Remove(name) }

// SyncDir 为 best-effort：Windows 打开目录可能失败，不阻断快照写入。
func (osFS) SyncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	_ = f.Sync()
	return nil
}

// writeSnapshot 是 Write 的可注入实现；spool/observe 的测试用薄适配器把
// testkit.FaultFS 的返回类型转成 writeFile。
func writeSnapshot(fs fileOps, path string, s Snapshot) error {
	if err := s.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := fs.CreateTemp(dir, ".health-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(cause error) error {
		_ = tmp.Close()
		_ = fs.Remove(name)
		return cause
	}
	n, err := tmp.Write(data)
	if err != nil {
		return fail(err)
	}
	if n != len(data) {
		return fail(fmt.Errorf("observe: 健康快照短写 %d/%d", n, len(data)))
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = fs.Remove(name)
		return err
	}
	if err := fs.Rename(name, path); err != nil {
		_ = fs.Remove(name)
		return err
	}
	_ = fs.SyncDir(dir)
	return nil
}
