package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestStartUserSessionRecordsCleanupPrunesUserDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("创建 sessions 目录失败: %v", err)
	}
	now := time.Now().UTC()
	writeRecord := func(sessionID string, observedAt time.Time) string {
		t.Helper()
		data, err := json.Marshal(runtime.SessionPID{
			SessionID: sessionID, Product: "claude-code", PID: 321,
			PIDKind: runtime.PIDKindHook, ObservedAt: observedAt,
		})
		if err != nil {
			t.Fatalf("序列化会话记录失败: %v", err)
		}
		path := filepath.Join(dir, sessionID+".json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("写入会话记录失败: %v", err)
		}
		return path
	}
	expiredPath := writeRecord("expired", now.Add(-48*time.Hour))
	freshPath := writeRecord("fresh", now)

	var cfg config.Config
	cfg.State.EventSpoolFile = filepath.Join(base, "events.jsonl")
	cfg.State.SessionRecordTTLHours = 24
	cfg.State.SessionRecordMaxPerUser = 1024
	cfg.Runtime.MaintenanceIntervalSeconds = 1

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startUserSessionRecordsCleanup(ctx, cfg)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(expiredPath); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("helper 未在启动时清理过期会话记录")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("新鲜记录不应被删除: %v", err)
	}
}
