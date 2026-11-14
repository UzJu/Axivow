package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// reload 只读取 mtime 落在窗口内的会话记录，不再全量解析旧文件。
func TestProbeSessionReloadUsesMTimeWindow(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := agentruntime.RecordSessionPID(spool, "sess-fresh", agentruntime.ProductClaudeCode, 1001, agentruntime.PIDKindClient); err != nil {
		t.Fatal(err)
	}
	if err := agentruntime.RecordSessionPID(spool, "sess-stale", agentruntime.ProductClaudeCode, 1002, agentruntime.PIDKindClient); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "sessions", sessionRecordNameForTest("sess-stale"))
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	assoc := &probeSessionAssoc{dirs: []string{dir}, refreshAfter: time.Minute, now: func() time.Time { return now }}
	assoc.reload()

	if len(assoc.byPID[1001]) != 1 || assoc.byPID[1001][0].SessionID != "sess-fresh" {
		t.Fatalf("新鲜记录未载入: %+v", assoc.byPID)
	}
	if len(assoc.byPID[1002]) != 0 {
		t.Fatalf("过期记录被载入: %+v", assoc.byPID[1002])
	}
}

// reload 单独使用时也必须设置 loadedAt，便于 lookup 的刷新判断。
func TestProbeSessionReloadSetsLoadedAt(t *testing.T) {
	assoc := &probeSessionAssoc{dirs: []string{t.TempDir()}, refreshAfter: time.Minute}
	now := time.Now().UTC()
	assoc.now = func() time.Time { return now }
	assoc.reload()
	if !assoc.loadedAt.Equal(now) {
		t.Fatalf("loadedAt=%v，期望 %v", assoc.loadedAt, now)
	}
}
