package codex

import (
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestRuntimeStatePathUsesCodexHome(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(CodexHome(home), ".axivow-hook-state.json")
	if got := RuntimeStatePath(home); got != want {
		t.Fatalf("RuntimeStatePath = %q，期望 %q", got, want)
	}
}

func TestReadRuntimeStateMissingReturnsNotExist(t *testing.T) {
	home := t.TempDir()
	if _, err := ReadRuntimeState(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("缺失状态文件错误 = %v，期望 os.ErrNotExist", err)
	}
}

func TestWriteRuntimeStateIsPrivateAndRoundTrips(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	state := RuntimeState{
		LastHookEventAt: &now,
		HooksHash:       "hash-abc",
		TrustRequired:   true,
	}
	if err := WriteRuntimeState(home, state); err != nil {
		t.Fatalf("WriteRuntimeState: %v", err)
	}
	info, err := os.Stat(RuntimeStatePath(home))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); goruntime.GOOS != "windows" && got != 0o600 {
		t.Fatalf("状态文件权限 = %o，期望 600", got)
	}
	got, err := ReadRuntimeState(home)
	if err != nil {
		t.Fatalf("ReadRuntimeState: %v", err)
	}
	if got.HooksHash != "hash-abc" || !got.TrustRequired || got.LastHookEventAt == nil {
		t.Fatalf("状态内容错误: %+v", got)
	}
	if got.UpdatedAt.IsZero() {
		t.Fatal("写入时必须刷新 updated_at")
	}
}

func TestWriteIntegrationStateMirrorsInstallEvidence(t *testing.T) {
	home := t.TempDir()
	productPath := filepath.Join(t.TempDir(), "codex-integration.json")
	if err := WriteIntegrationState(productPath, NewIntegrationState(home, "hash-install")); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}
	state, err := ReadRuntimeState(home)
	if err != nil {
		t.Fatalf("ReadRuntimeState: %v", err)
	}
	if state.HooksHash != "hash-install" || !state.TrustRequired {
		t.Fatalf("安装证据未写入运行状态: %+v", state)
	}
	if state.LastHookEventAt != nil {
		t.Fatal("安装完成时尚未收到事件，last_hook_event_at 应为空")
	}
}

func TestInstallResetsLastHookEventWhenHashChanges(t *testing.T) {
	home := t.TempDir()
	productPath := filepath.Join(t.TempDir(), "codex-integration.json")
	now := time.Now().UTC()
	if err := WriteRuntimeState(home, RuntimeState{LastHookEventAt: &now, HooksHash: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteIntegrationState(productPath, NewIntegrationState(home, "new")); err != nil {
		t.Fatal(err)
	}
	state, err := ReadRuntimeState(home)
	if err != nil {
		t.Fatal(err)
	}
	if state.HooksHash != "new" {
		t.Fatalf("hooks_hash = %q，期望 new", state.HooksHash)
	}
	if state.LastHookEventAt != nil {
		t.Fatal("hooks 定义变化后必须回到 pending_review（清除 last_hook_event_at）")
	}

	// 同一指纹重装是幂等的，应保留既有事件证据。
	if err := WriteRuntimeState(home, RuntimeState{LastHookEventAt: &now, HooksHash: "new"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteIntegrationState(productPath, NewIntegrationState(home, "new")); err != nil {
		t.Fatal(err)
	}
	state, err = ReadRuntimeState(home)
	if err != nil {
		t.Fatal(err)
	}
	if state.LastHookEventAt == nil {
		t.Fatal("同一 hooks 指纹重装不应清除 last_hook_event_at")
	}
}

func TestRemoveRuntimeStateOnlyRemovesOwnFile(t *testing.T) {
	home := t.TempDir()
	dir := CodexHome(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(keep, []byte("model = \"gpt-5\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeState(home, RuntimeState{HooksHash: "hash-1"}); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRuntimeState(home); err != nil {
		t.Fatalf("RemoveRuntimeState: %v", err)
	}
	if _, err := os.Stat(RuntimeStatePath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后运行状态应删除: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("卸载不得删除 Codex 配置目录中的用户文件: %v", err)
	}
	// 重复删除应幂等。
	if err := RemoveRuntimeState(home); err != nil {
		t.Fatalf("重复 RemoveRuntimeState: %v", err)
	}
}

func TestHandleHookDoesNotRefreshWhenSpoolWriteFails(t *testing.T) {
	dir := t.TempDir()
	setCodexHome(t, dir)
	if err := WriteRuntimeState("", RuntimeState{HooksHash: "hash-1"}); err != nil {
		t.Fatal(err)
	}
	// spoolPath 是目录：AppendEventRecord 打开文件必然失败，此时不得产生
	// “已收到事件”的运行证据。
	spoolDir := t.TempDir()
	policy := runtime.Policy{Version: "1", Mode: runtime.ModeObserve}
	if _, err := runCodexHook(t, policy, `{"hook_event_name":"SessionStart","session_id":"sess-1"}`, spoolDir); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	state, err := ReadRuntimeState("")
	if err != nil {
		t.Fatal(err)
	}
	if state.LastHookEventAt != nil {
		t.Fatal("spool 写入失败时不得刷新 last_hook_event_at")
	}
}

// setCodexHome 把当前进程的 CODEX_HOME 指向临时目录，使 HandleHook 的
// 运行状态刷新落在测试目录而不是真实用户目录。
func setCodexHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("CODEX_HOME", dir)
	if got := RuntimeStatePath(""); got != filepath.Join(dir, ".axivow-hook-state.json") {
		t.Fatalf("CODEX_HOME 未生效: RuntimeStatePath = %q", got)
	}
}

func TestHandleHookRefreshesLastHookEvent(t *testing.T) {
	dir := t.TempDir()
	setCodexHome(t, dir)
	if err := WriteRuntimeState("", RuntimeState{HooksHash: "hash-1", TrustRequired: true}); err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	policy := runtime.Policy{Version: "1", Mode: runtime.ModeObserve}
	if _, err := runCodexHook(t, policy, `{"hook_event_name":"SessionStart","session_id":"sess-1"}`, spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	state, err := ReadRuntimeState("")
	if err != nil {
		t.Fatal(err)
	}
	if state.LastHookEventAt == nil {
		t.Fatal("成功记录事件后应刷新 last_hook_event_at")
	}
	if state.HooksHash != "hash-1" || !state.TrustRequired {
		t.Fatalf("刷新不得丢失安装证据: %+v", state)
	}
}

func TestHandleHookDoesNotCreateRuntimeState(t *testing.T) {
	dir := t.TempDir()
	setCodexHome(t, dir)
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	policy := runtime.Policy{Version: "1", Mode: runtime.ModeObserve}
	if _, err := runCodexHook(t, policy, `{"hook_event_name":"SessionStart","session_id":"sess-1"}`, spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if _, err := os.Stat(RuntimeStatePath("")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("没有安装证据时 HandleHook 不应创建运行状态: %v", err)
	}
}
