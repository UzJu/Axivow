package main

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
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
