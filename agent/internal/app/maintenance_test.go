package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func newMaintenanceTestApp(t *testing.T) *App {
	t.Helper()
	return &App{logger: slog.New(slog.DiscardHandler)}
}

// cleanupSessionDir 删除过期记录并保留新鲜记录。
func TestCleanupSessionDirPrunesExpired(t *testing.T) {
	a := newMaintenanceTestApp(t)
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	write := func(session string, at time.Time) {
		rec := agentruntime.SessionPID{SessionID: session, Product: agentruntime.ProductClaudeCode, PID: 1, PIDKind: agentruntime.PIDKindClient, ObservedAt: at}
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sessionRecordNameForTest(session)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("fresh", now.Add(-time.Minute))
	write("expired", now.Add(-48*time.Hour))

	st := a.cleanupSessionDir(base, now, 24*time.Hour, 1024)
	if st.Failed != 0 || st.Removed != 1 {
		t.Fatalf("stats=%+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, sessionRecordNameForTest("fresh"))); err != nil {
		t.Fatalf("新鲜记录被误删: %v", err)
	}
}

// 维护缺口事件必须带固定 reason 和计数，且不含任何会话内容。
func TestMaintenanceGapEventFields(t *testing.T) {
	ev := maintenanceGapEvent("session_records", "/tmp/some-user", cleanupStats{Removed: 2, Failed: 1})
	if ev == nil {
		t.Fatal("事件为 nil")
	}
	if ev.NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("event name = %q", ev.NativeEventName)
	}
	fields := ev.NormalizedFields.AsMap()
	if fields["reason"] != "maintenance_cleanup_failed" {
		t.Fatalf("reason = %v", fields["reason"])
	}
	if fields["cleaner"] != "session_records" {
		t.Fatalf("cleaner = %v", fields["cleaner"])
	}
	if fields["removed"] != float64(2) && fields["removed"] != int64(2) && fields["removed"] != 2 {
		t.Fatalf("removed = %v", fields["removed"])
	}
	if _, ok := fields["scope_hash"]; !ok {
		t.Fatalf("缺少 scope_hash: %+v", fields)
	}
	for key := range fields {
		if key == "session_id" || key == "session" {
			t.Fatalf("缺口事件不得包含会话内容: %+v", fields)
		}
	}
}

// 清理失败必须写入本地事件缓冲，不能静默。
func TestReportCleanupFailureWritesCoverageGap(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{State: config.StateConfig{EventSpoolFile: spool}},
	}
	a.reportCleanupFailure("session_records", "/tmp/user", cleanupStats{Removed: 1, Failed: 2})

	records, _, err := agentruntime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("写入 %d 条事件，期望 1", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("event = %q", rec.NativeEventName)
	}
	if rec.Fields["reason"] != "maintenance_cleanup_failed" {
		t.Fatalf("reason = %v", rec.Fields["reason"])
	}
	if rec.Fields["cleaner"] != "session_records" {
		t.Fatalf("cleaner = %v", rec.Fields["cleaner"])
	}
}

func TestReportCleanupFailureSkipsSuccess(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{State: config.StateConfig{EventSpoolFile: spool}},
	}
	a.reportCleanupFailure("session_records", "/tmp/user", cleanupStats{Removed: 3})
	records, _, err := agentruntime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("成功清理不应写缺口，实际 %d 条", len(records))
	}
}

// Skill 上传缓存按 TTL 与条数上限清理。
func TestCleanupSkillUploadCachePrunes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "skill-upload-cache.json")
	now := time.Now().UTC()
	entries := map[string]maintenanceSkillUploadEntry{
		"fresh": {State: "uploaded", UpdatedAt: now.Add(-time.Hour)},
		"old":   {State: "uploaded", UpdatedAt: now.Add(-40 * 24 * time.Hour)},
		"mid":   {State: "uploaded", UpdatedAt: now.Add(-2 * time.Hour)},
	}
	data, err := json.Marshal(maintenanceSkillUploadCacheFile{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	st := cleanupSkillUploadCache(path, now, 30*24*time.Hour, 1)
	if st.Failed != 0 {
		t.Fatalf("failed=%d", st.Failed)
	}
	if st.Removed != 2 {
		t.Fatalf("removed=%d，期望 2", st.Removed)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file maintenanceSkillUploadCacheFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Entries) != 1 {
		t.Fatalf("剩余 %d 条", len(file.Entries))
	}
	if _, ok := file.Entries["fresh"]; !ok {
		t.Fatalf("最新条目被误删: %+v", file.Entries)
	}
}

func TestCleanupSkillUploadCacheMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	if st := cleanupSkillUploadCache(path, time.Now(), time.Hour, 10); st != (cleanupStats{}) {
		t.Fatalf("stats=%+v", st)
	}
}

// runMaintenance 在已取消的 context 上必须立即返回，不做任何清理。
func TestRunMaintenanceReturnsOnCanceledContext(t *testing.T) {
	a := newMaintenanceTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.runMaintenance(ctx)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runMaintenance 未在取消后返回")
	}
}

// sessionRecordNameForTest mirrors runtime.sessionFileName, which is unexported.
func sessionRecordNameForTest(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// writeSessionRecordForTest 在 sessionsDir 下写入一条会话记录。
func writeSessionRecordForTest(t *testing.T, sessionsDir, session string, at time.Time) string {
	t.Helper()
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := agentruntime.SessionPID{SessionID: session, Product: agentruntime.ProductClaudeCode, PID: 1, PIDKind: agentruntime.PIDKindClient, ObservedAt: at}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sessionsDir, sessionRecordNameForTest(session))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// sessionCleanupDirs 只包含 daemon 自己的 spool 目录；用户 home 的会话记录
// 由 per-user helper 清理，不能出现在 daemon 的清理范围里（Linux 主服务
// ProtectHome=read-only，对用户目录删除必然失败）。
func TestSessionCleanupDirsOnlyDaemonSpool(t *testing.T) {
	base := t.TempDir()
	spool := filepath.Join(base, "state", "events.jsonl")
	homesRoot := filepath.Join(base, "homes")
	for _, user := range []string{"alice", "bob"} {
		if err := os.MkdirAll(filepath.Join(homesRoot, user, ".axivow"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{
			State:     config.StateConfig{EventSpoolFile: spool},
			Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(homesRoot, "*")},
		},
	}
	dirs := a.sessionCleanupDirs()
	if len(dirs) != 1 || dirs[0] != filepath.Join(base, "state") {
		t.Fatalf("dirs=%v，期望只含 daemon spool 目录", dirs)
	}
	for _, home := range a.discoveryHomes() {
		for _, dir := range dirs {
			if dir == filepath.Join(home, ".axivow") {
				t.Fatalf("用户 home 不应进入 daemon 清理目录: %s", home)
			}
		}
	}

	// spool 未配置时没有任何清理目录。
	empty := &App{logger: slog.New(slog.DiscardHandler)}
	if dirs := empty.sessionCleanupDirs(); len(dirs) != 0 {
		t.Fatalf("未配置 spool 时 dirs=%v，期望为空", dirs)
	}
}

// cleanupOnce 会删除 daemon spool 目录里的过期会话记录，且成功时不产生缺口事件。
func TestCleanupOncePrunesDaemonSessionRecords(t *testing.T) {
	base := t.TempDir()
	spool := filepath.Join(base, "events.jsonl")
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{State: config.StateConfig{EventSpoolFile: spool}},
	}
	now := time.Now().UTC()
	sessions := filepath.Join(base, "sessions")
	freshPath := writeSessionRecordForTest(t, sessions, "fresh", now.Add(-time.Minute))
	expiredPath := writeSessionRecordForTest(t, sessions, "expired", now.Add(-48*time.Hour))

	st := a.cleanupOnce(context.Background())
	if st.Failed != 0 || st.Removed != 1 {
		t.Fatalf("stats=%+v", st)
	}
	if _, err := os.Stat(expiredPath); !os.IsNotExist(err) {
		t.Fatalf("过期记录未被删除: %v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("新鲜记录被误删: %v", err)
	}
	records, _, err := agentruntime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("成功清理不应写缺口，实际 %d 条", len(records))
	}
}

// daemon 自有目录清理失败（如不可写）仍必须上报覆盖缺口，不能静默。
func TestCleanupOnceReportsDaemonDirFailure(t *testing.T) {
	base := t.TempDir()
	spool := filepath.Join(base, "events.jsonl")
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{State: config.StateConfig{EventSpoolFile: spool}},
	}
	now := time.Now().UTC()
	sessions := filepath.Join(base, "sessions")
	writeSessionRecordForTest(t, sessions, "expired", now.Add(-48*time.Hour))
	// 只读 sessions 目录使 os.Remove 失败（只给读+执行权限，仍可枚举和读取）。
	if err := os.Chmod(sessions, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(sessions, 0o700); err != nil {
			t.Errorf("恢复目录权限失败: %v", err)
		}
	}()

	st := a.cleanupOnce(context.Background())
	if st.Failed == 0 || st.Removed != 0 {
		t.Fatalf("stats=%+v，期望删除失败", st)
	}
	records, _, err := agentruntime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("失败应写入 1 条缺口事件，实际 %d 条", len(records))
	}
	if records[0].NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("event = %q", records[0].NativeEventName)
	}
	if records[0].Fields["cleaner"] != "session_records" {
		t.Fatalf("cleaner = %v", records[0].Fields["cleaner"])
	}
	if records[0].Fields["reason"] != "maintenance_cleanup_failed" {
		t.Fatalf("reason = %v", records[0].Fields["reason"])
	}
}

// 用户 ~/.axivow 的过期会话记录归 per-user helper 清理：daemon 不删除、不报缺口。
func TestCleanupOnceLeavesUserHomesToHelper(t *testing.T) {
	base := t.TempDir()
	spool := filepath.Join(base, "state", "events.jsonl")
	home := filepath.Join(base, "homes", "alice")
	now := time.Now().UTC()
	userRecord := writeSessionRecordForTest(t, filepath.Join(home, ".axivow", "sessions"), "expired", now.Add(-48*time.Hour))
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{
			State:     config.StateConfig{EventSpoolFile: spool},
			Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(base, "homes", "*")},
		},
	}

	st := a.cleanupOnce(context.Background())
	if st.Removed != 0 || st.Failed != 0 {
		t.Fatalf("stats=%+v，daemon 不应处理用户目录", st)
	}
	if _, err := os.Stat(userRecord); err != nil {
		t.Fatalf("用户目录记录应由 helper 处理，daemon 不应删除: %v", err)
	}
	records, _, err := agentruntime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("不应产生缺口事件，实际 %d 条", len(records))
	}
}
