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
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4242, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4242 || rec.SessionID != "sess-1" {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Product != ProductCodex || rec.PIDKind != PIDKindHook {
		t.Fatalf("产品/进程类型未持久化: %+v", rec)
	}
	if rec.EffectiveProduct() != ProductCodex || rec.EffectivePIDKind() != PIDKindHook {
		t.Fatalf("Effective* 与记录不一致: %+v", rec)
	}
	if time.Since(rec.ObservedAt) > time.Minute {
		t.Fatalf("observed_at 过旧: %v", rec.ObservedAt)
	}
	if _, err := LoadSessionPID(dir, "sess-2"); err == nil {
		t.Fatal("未知会话不应返回记录")
	}
}

func TestRecordSessionPIDDefaultsProductAndKind(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", "", 4242, ""); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != ProductClaudeCode || rec.PIDKind != PIDKindHook {
		t.Fatalf("空产品/类型应按 claude-code/hook 落盘: %+v", rec)
	}
}

func TestLoadSessionPIDLegacyRecordDefaults(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	// Task 8 之前写入的记录只有 session_id/pid/observed_at。
	legacy := map[string]any{
		"session_id":  "sess-1",
		"pid":         4242,
		"observed_at": time.Now().UTC(),
	}
	data, _ := json.Marshal(legacy)
	path := filepath.Join(sessions, sessionFileName("sess-1"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.EffectiveProduct() != ProductClaudeCode {
		t.Fatalf("历史记录应按 claude-code 兼容: %q", rec.EffectiveProduct())
	}
	if rec.EffectivePIDKind() != PIDKindHook {
		t.Fatalf("历史记录应按 hook 兼容: %q", rec.EffectivePIDKind())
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
