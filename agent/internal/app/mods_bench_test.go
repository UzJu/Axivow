package app

import (
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
)

// newModsBenchApp 构造一个只依赖临时目录的 App，用于测量 Mods 单 worker
// 路径（含 DLP 与 spool 写入）的单事件成本。
func newModsBenchApp(b *testing.B) *App {
	b.Helper()
	dir := b.TempDir()
	return &App{
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		config:      config.Config{State: config.StateConfig{EventSpoolFile: filepath.Join(dir, "events.jsonl"), PolicyCacheFile: filepath.Join(dir, "policy.json")}},
		modsSynthID: "synthetic-bench",
	}
}

func modsBenchBody(b *testing.B, event, sessionID string, payload map[string]any) []byte {
	b.Helper()
	body, err := json.Marshal(map[string]any{
		"schema":    "axivow.claudecode.mods/v1",
		"event":     event,
		"sessionId": sessionID,
		"payload":   payload,
	})
	if err != nil {
		b.Fatal(err)
	}
	return body
}

// BenchmarkIngestModsEvent1MB 测量约 1MiB payload 的单事件处理耗时；DLP 会在
// 单字段/总预算上限处截断，耗时必须保持有界。
func BenchmarkIngestModsEvent1MB(b *testing.B) {
	a := newModsBenchApp(b)
	body := modsBenchBody(b, "tool.call", "session-1", map[string]any{
		"tool_name": "Bash",
		"args":      map[string]any{"command": strings.Repeat("echo hello; ", (1<<20)/12)},
	})
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.ingestModsEvent("tool.call", body)
	}
}
