package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func writeSessionRecordForCleanup(t *testing.T, dir, session string, observed time.Time) string {
	t.Helper()
	rec := SessionPID{SessionID: session, Product: ProductClaudeCode, PID: 100, PIDKind: PIDKindClient, ObservedAt: observed}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sessionFileName(session))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// 过期记录必须删除，新鲜记录必须保留；超量时按 mtime LRU 淘汰，绝不能
// 用 ObservedAt 之外的推测删除仍新鲜的记录。
func TestCleanupSessionRecordsRemovesExpiredAndExcess(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	freshPath := writeSessionRecordForCleanup(t, dir, "fresh", now.Add(-time.Minute))
	writeSessionRecordForCleanup(t, dir, "old", now.Add(-25*time.Hour))
	writeSessionRecordForCleanup(t, dir, "older", now.Add(-48*time.Hour))

	removed, failed := CleanupSessionRecords(base, now, 24*time.Hour, 1)
	if failed != 0 {
		t.Fatalf("failed=%d，期望 0", failed)
	}
	if removed != 2 {
		t.Fatalf("removed=%d，期望 2", removed)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("新鲜记录被误删: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("剩余 %d 个文件，超过 maxPerUser=1", len(entries))
	}
}

// 超出条数上限时按 mtime 从旧到新删除，最新记录必须保留。
func TestCleanupSessionRecordsEvictsOldestByMTime(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	oldest := writeSessionRecordForCleanup(t, dir, "oldest", now)
	middle := writeSessionRecordForCleanup(t, dir, "middle", now)
	newest := writeSessionRecordForCleanup(t, dir, "newest", now)
	// 三个文件都新鲜（ObservedAt 在 TTL 内），只按 mtime 决定 LRU。
	oldTime := now.Add(-3 * time.Hour)
	midTime := now.Add(-2 * time.Hour)
	newTime := now.Add(-time.Hour)
	for path, at := range map[string]time.Time{oldest: oldTime, middle: midTime, newest: newTime} {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	removed, failed := CleanupSessionRecords(base, now, 24*time.Hour, 2)
	if failed != 0 || removed != 1 {
		t.Fatalf("removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatalf("最旧记录未被淘汰: %v", err)
	}
	for _, path := range []string{middle, newest} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("较新记录被误删 %s: %v", path, err)
		}
	}
}

// 删除失败必须计入 failed，不能静默跳过（维护循环据此上报覆盖缺口）。
func TestCleanupSessionRecordsCountsRemoveFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 目录权限语义不同，无法制造删除失败")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	writeSessionRecordForCleanup(t, dir, "expired", now.Add(-48*time.Hour))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	removed, failed := CleanupSessionRecords(base, now, 24*time.Hour, 1024)
	if removed != 0 {
		t.Fatalf("不可删除时 removed=%d", removed)
	}
	if failed == 0 {
		t.Fatal("删除失败必须计入 failed")
	}
}

// 窗口读取必须先 stat 过滤，不读取 mtime 过旧的记录。
func TestListSessionPIDsWindowSkipsStaleWithoutReading(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	writeSessionRecordForCleanup(t, dir, "fresh", now)
	stale := writeSessionRecordForCleanup(t, dir, "stale", now)
	old := now.Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	got := ListSessionPIDsWindow(base, now, 24*time.Hour, 10)
	if len(got) != 1 || got[0].SessionID != "fresh" {
		t.Fatalf("got=%+v", got)
	}
}

// 最多只读取最新的 maxFiles 个文件。
func TestListSessionPIDsWindowCapsFiles(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	names := []string{"s0", "s1", "s2", "s3"}
	for i, name := range names {
		path := writeSessionRecordForCleanup(t, dir, name, now)
		at := now.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	got := ListSessionPIDsWindow(base, now.Add(10*time.Minute), 24*time.Hour, 2)
	if len(got) != 2 {
		t.Fatalf("读取了 %d 个文件，期望 2", len(got))
	}
	if got[0].SessionID != "s3" || got[1].SessionID != "s2" {
		t.Fatalf("应读取最新的两个: %+v", got)
	}
}

func TestListSessionPIDsWindowMissingDir(t *testing.T) {
	if got := ListSessionPIDsWindow(t.TempDir(), time.Now(), 24*time.Hour, 10); len(got) != 0 {
		t.Fatalf("got=%+v", got)
	}
}
