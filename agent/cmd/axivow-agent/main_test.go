package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// CLI 用法错误必须是 Claude Code 的非阻断退出码（1），不能是会阻断
// PreToolUse/UserPromptSubmit 的 exit 2；真正的 deny 只通过 Hook JSON 输出。
func TestRunHookCommandFlagErrorIsNonBlocking(t *testing.T) {
	if code := runHookCommand([]string{"-not-a-real-flag"}); code != 1 {
		t.Fatalf("参数解析失败退出码 = %d，期望 1", code)
	}
}

// Codex 安装命令携带 --managed-by axivow；其他取值按用法错误退出 1。
func TestRunHookCommandRejectsForeignManagedBy(t *testing.T) {
	if code := runHookCommand([]string{"--managed-by", "someone-else"}); code != 1 {
		t.Fatalf("未知 --managed-by 退出码 = %d，期望 1", code)
	}
}

func TestShouldInstallRespectsCodexEnabled(t *testing.T) {
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	claudeAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("claude-code"))
	if !ok {
		t.Fatal("缺少 claude-code adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.Codex.Enabled = &disabled
	if shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("enabled=false 时应跳过 Codex 安装")
	}
	if !shouldInstall(false, cfg, codexAdapter) {
		t.Fatal("卸载不应受 enabled=false 影响")
	}
	if !shouldInstall(true, cfg, claudeAdapter) {
		t.Fatal("其他产品不受 Codex 开关影响")
	}
	if shouldInstall(true, nil, codexAdapter) {
		t.Fatal("配置不可用时应跳过 Codex 安装（无法确认 enabled）")
	}
	if !shouldInstall(false, nil, codexAdapter) {
		t.Fatal("配置不可用不应影响卸载")
	}
	enabled := true
	cfg.Integrations.Codex.Enabled = &enabled
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("enabled=true 时应安装")
	}
}

// 生产默认路径在 per-user helper 内执行 HandleHook，那里拿到的 PID 是 helper。
// Hook 进程必须在调用 helper 之前就记录自己，否则 Kill Switch 无法沿 PPID
// 解析出真正的 AI 客户端。
func TestRecordHookSessionPIDRecordsCurrentHookProcess(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	payload := []byte(`{"session_id":"sess-main-1","hook_event_name":"PreToolUse"}`)
	recordHookSessionPID(spool, "codex", payload)

	rec, err := runtime.LoadSessionPID(dir, "sess-main-1")
	if err != nil {
		t.Fatalf("应写入会话记录: %v", err)
	}
	if rec.Product != "codex" {
		t.Fatalf("product = %q，期望 codex", rec.Product)
	}
	switch rec.EffectivePIDKind() {
	case runtime.PIDKindHook:
		// 测试进程的祖先链里没有产品客户端时保留 hook 记录。
		if rec.PID != os.Getpid() {
			t.Fatalf("hook 记录 PID = %d，期望当前进程 %d", rec.PID, os.Getpid())
		}
	case runtime.PIDKindClient:
		// 测试进程恰好运行在产品客户端之下时允许解析成客户端。
		if rec.PID <= 0 {
			t.Fatalf("client 记录 PID 无效: %d", rec.PID)
		}
	default:
		t.Fatalf("未知 pid_kind: %q", rec.PIDKind)
	}
}

func TestRecordHookSessionPIDSkipsPayloadWithoutSession(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	recordHookSessionPID(spool, "codex", []byte(`{"hook_event_name":"PreToolUse"}`))
	recordHookSessionPID(spool, "codex", []byte("not json"))
	recordHookSessionPID(spool, "", []byte(`{"session_id":"sess-main-2"}`))
	recordHookSessionPID("", "codex", []byte(`{"session_id":"sess-main-3"}`))

	entries, err := os.ReadDir(filepath.Join(dir, "sessions"))
	if err == nil && len(entries) != 0 {
		t.Fatalf("缺少 session_id 或 spool 时不应写入记录，实际 %d 条", len(entries))
	}
}
