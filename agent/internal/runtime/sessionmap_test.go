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
	if err := RecordSessionPID(spool, "sess-1", "cursor", 4242); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4242 || rec.SessionID != "sess-1" {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Product != "cursor" {
		t.Fatalf("product = %q, want cursor", rec.Product)
	}
	if time.Since(rec.ObservedAt) > time.Minute {
		t.Fatalf("observed_at 过旧: %v", rec.ObservedAt)
	}
	if _, err := LoadSessionPID(dir, "sess-2"); err == nil {
		t.Fatal("未知会话不应返回记录")
	}
}

func TestRecordSessionPIDDefaultsToClaudeCode(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", "  ", 4242); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != DefaultSessionProduct {
		t.Fatalf("product = %q, want %q", rec.Product, DefaultSessionProduct)
	}
}

func TestLoadSessionPIDBackfillsLegacyProduct(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	// 历史记录没有 product 字段。
	data, _ := json.Marshal(struct {
		SessionID  string    `json:"session_id"`
		PID        int       `json:"pid"`
		ObservedAt time.Time `json:"observed_at"`
	}{SessionID: "sess-1", PID: 4242, ObservedAt: time.Now()})
	path := filepath.Join(sessions, sessionFileName("sess-1"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != "claude-code" {
		t.Fatalf("product = %q, want claude-code", rec.Product)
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
