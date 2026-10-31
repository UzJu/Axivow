package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecordAndLoadSessionPID(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", "hermes", 4242); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4242 || rec.SessionID != "sess-1" || rec.Product != "hermes" {
		t.Fatalf("record = %+v", rec)
	}
	if time.Since(rec.ObservedAt) > time.Minute {
		t.Fatalf("observed_at 过旧: %v", rec.ObservedAt)
	}
	if _, err := LoadSessionPID(dir, "sess-2"); err == nil {
		t.Fatal("未知会话不应返回记录")
	}
}

func TestLoadSessionPIDDefaultsLegacyProduct(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	// 历史记录没有 product 字段；只能按 claude-code 解释，不能当成未知产品。
	data, _ := json.Marshal(map[string]any{
		"session_id":  "sess-legacy",
		"pid":         4242,
		"observed_at": time.Now().UTC(),
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-legacy")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadSessionPID(dir, "sess-legacy")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != "claude-code" {
		t.Fatalf("历史记录 Product = %q，期望 claude-code", rec.Product)
	}
}

func TestLoadSessionPIDRejectsMismatchedSession(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(SessionPID{SessionID: "other", PID: 1, ObservedAt: time.Now()})
	path := filepath.Join(sessions, sessionFileName("sess-1"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSessionPID(dir, "sess-1"); err == nil {
		t.Fatal("内容与会话不匹配时应拒绝")
	}
}
