package observe

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/testkit"
)

func validSnapshot(pid int) Snapshot {
	return Snapshot{
		Schema:      Schema,
		CollectedAt: time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC),
		PID:         pid,
		Counters: Counters{
			SpoolAppended:       10,
			SpoolAcked:          7,
			SpoolDropped:        1,
			SpoolWriteErrors:    2,
			SpoolCorruptRecords: 1,
			EventsEnqueued:      10,
			EventsSent:          9,
			EventsAcked:         7,
			TransportReconnects: 2,
			DLPScanned:          10,
			DLPHits:             3,
			HookDecisions:       4,
			HookFallbacks:       1,
			HookTimeouts:        1,
			HelperRestarts:      1,
			CoverageGaps:        3,
		},
		SpoolDepth: 3,
		SpoolBytes: 4096,
		Healthy:    true,
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "health.json")
	in := validSnapshot(4242)
	in.Reasons = []string{"transport reconnecting"}

	if err := Write(path, in); err != nil {
		t.Fatalf("Write: %v", err)
	}
	out, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if out.Schema != in.Schema || out.PID != in.PID || !out.CollectedAt.Equal(in.CollectedAt) {
		t.Fatalf("元数据不一致: %+v", out)
	}
	if out.Counters != in.Counters {
		t.Fatalf("计数器不一致: %+v", out.Counters)
	}
	if out.SpoolDepth != in.SpoolDepth || out.SpoolBytes != in.SpoolBytes || out.Healthy != in.Healthy {
		t.Fatalf("状态不一致: %+v", out)
	}
	if len(out.Reasons) != 1 || out.Reasons[0] != in.Reasons[0] {
		t.Fatalf("Reasons = %v", out.Reasons)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("健康快照权限 = %04o, want 0600", perm)
		}
	}
}

// faultOps 把 testkit.FaultFS 的返回类型适配为 observe 内部接口。适配器必须
// 由消费方测试持有，避免生产代码依赖 testkit。
type faultOps struct{ inner *testkit.FaultFS }

func (f faultOps) MkdirAll(path string, perm os.FileMode) error {
	return f.inner.MkdirAll(path, perm)
}
func (f faultOps) CreateTemp(dir, pattern string) (writeFile, error) {
	return f.inner.CreateTemp(dir, pattern)
}
func (f faultOps) Rename(oldpath, newpath string) error { return f.inner.Rename(oldpath, newpath) }
func (f faultOps) Remove(name string) error             { return f.inner.Remove(name) }
func (f faultOps) SyncDir(path string) error            { return f.inner.SyncDir(path) }

var _ fileOps = faultOps{}

func TestSnapshotWriteIsAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "health.json")
	first := validSnapshot(1)
	if err := Write(path, first); err != nil {
		t.Fatalf("预置旧快照: %v", err)
	}

	ffs := testkit.NewFaultFS(testkit.OSFS{})
	ffs.Inject(testkit.Fault{Op: testkit.OpRename, Err: testkit.ErrIOFailure, Once: true})
	second := validSnapshot(2)
	second.Healthy = false
	if err := writeSnapshot(faultOps{inner: ffs}, path, second); !errors.Is(err, testkit.ErrIOFailure) {
		t.Fatalf("rename 失败应返回注入错误，实际 %v", err)
	}

	out, err := Read(path)
	if err != nil {
		t.Fatalf("rename 失败后旧快照应仍可读: %v", err)
	}
	if out.PID != first.PID {
		t.Fatalf("旧快照被替换: pid=%d", out.PID)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("失败路径遗留临时文件: %v", entries)
	}
}

func TestSnapshotValidateRejects(t *testing.T) {
	cases := map[string]func(*Snapshot){
		"empty schema":   func(s *Snapshot) { s.Schema = "" },
		"wrong schema":   func(s *Snapshot) { s.Schema = "axivow.agent_health/v2" },
		"pid zero":       func(s *Snapshot) { s.PID = 0 },
		"pid negative":   func(s *Snapshot) { s.PID = -1 },
		"zero collected": func(s *Snapshot) { s.CollectedAt = time.Time{} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := validSnapshot(10)
			mutate(&s)
			if err := s.Validate(); err == nil {
				t.Fatal("Validate 应返回错误")
			}
		})
	}
	if err := validSnapshot(10).Validate(); err != nil {
		t.Fatalf("合法快照被拒绝: %v", err)
	}
}

func TestWriteRejectsInvalidSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "health.json")
	if err := Write(path, Snapshot{}); err == nil {
		t.Fatal("Write 应拒绝非法快照")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("非法快照不应落盘: %v", err)
	}
}

func TestReadRejectsTruncatedJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "health.json")
	if err := os.WriteFile(path, []byte(`{"schema":"axivow.agent_health/v1"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Fatal("半截 JSON 应返回解析错误")
	}
}
