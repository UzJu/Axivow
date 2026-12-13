package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// writeTestSessionRecord 在 <baseDir>/sessions 下写入一条与
// runtime.RecordSessionPID 相同格式的会话记录。清理器只按 .json 后缀和
// observed_at 判断，不校验文件名的哈希部分。
func writeTestSessionRecord(t *testing.T, baseDir string, rec runtime.SessionPID) string {
	t.Helper()
	dir := filepath.Join(baseDir, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("创建 sessions 目录失败: %v", err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("序列化会话记录失败: %v", err)
	}
	path := filepath.Join(dir, rec.SessionID+".json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("写入会话记录失败: %v", err)
	}
	return path
}

// waitForCondition 轮询等待条件成立，避免对后台 goroutine 时序做固定 sleep 假设。
func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("条件在超时前未满足")
}

func TestRunSessionRecordsCleanupRemovesExpiredKeepsFresh(t *testing.T) {
	base := t.TempDir()
	now := time.Now().UTC()
	expiredPath := writeTestSessionRecord(t, base, runtime.SessionPID{
		SessionID: "expired", Product: "claude-code", PID: 101,
		PIDKind: runtime.PIDKindHook, ObservedAt: now.Add(-48 * time.Hour),
	})
	freshPath := writeTestSessionRecord(t, base, runtime.SessionPID{
		SessionID: "fresh", Product: "claude-code", PID: 202,
		PIDKind: runtime.PIDKindHook, ObservedAt: now,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		// 长周期保证本用例只观察启动时的首次清理。
		RunSessionRecordsCleanup(ctx, SessionRecordsCleanupOptions{
			BaseDir:    base,
			Interval:   time.Hour,
			TTL:        DefaultSessionRecordTTL,
			MaxPerUser: DefaultSessionRecordMaxPerUser,
		})
		close(done)
	}()

	waitForCondition(t, 5*time.Second, func() bool {
		_, err := os.Stat(expiredPath)
		return os.IsNotExist(err)
	})
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("新鲜记录不应被删除: %v", err)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后清理循环未返回")
	}
}

func TestRunSessionRecordsCleanupLogsFailuresWithoutPaths(t *testing.T) {
	base := t.TempDir()
	// 直接注入一次清理失败：Windows 上普通文件也能被 ReadDir 报错，
	// 但不同 Windows 版本/文件系统的错误码映射不一致，注入更稳定。
	orig := cleanupSessionRecords
	cleanupSessionRecords = func(string, time.Time, time.Duration, int) (int, int) { return 0, 1 }
	t.Cleanup(func() { cleanupSessionRecords = orig })

	var mu sync.Mutex
	var logs []string
	logf := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		RunSessionRecordsCleanup(ctx, SessionRecordsCleanupOptions{
			BaseDir:    base,
			Interval:   time.Hour,
			TTL:        DefaultSessionRecordTTL,
			MaxPerUser: DefaultSessionRecordMaxPerUser,
			Logf:       logf,
		})
		close(done)
	}()

	waitForCondition(t, 5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(logs) > 0
	})
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后清理循环未返回")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(logs) == 0 {
		t.Fatal("清理失败应记录日志")
	}
	line := logs[0]
	if !strings.Contains(line, "WARN") || !strings.Contains(line, "cleaner=session_records") ||
		!strings.Contains(line, "failed=") {
		t.Fatalf("失败日志缺少必要字段: %q", line)
	}
	if strings.Contains(line, base) {
		t.Fatalf("失败日志不得包含目录路径: %q", line)
	}
}

func TestRunSessionRecordsCleanupReturnsWhenContextAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		RunSessionRecordsCleanup(ctx, SessionRecordsCleanupOptions{
			BaseDir:  t.TempDir(),
			Interval: time.Hour,
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("已取消的 ctx 应立即结束清理循环")
	}
}
