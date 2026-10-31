package main

import (
	"bytes"
	"io"
	"os"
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
	if !shouldInstall(true, nil, codexAdapter) {
		t.Fatal("缺少配置时应按默认启用处理")
	}
	enabled := true
	cfg.Integrations.Codex.Enabled = &enabled
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("enabled=true 时应安装")
	}
}

func TestShouldInstallRespectsWorkBuddyEnabled(t *testing.T) {
	workBuddyAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("缺少 workbuddy adapter")
	}
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.WorkBuddy.Enabled = &disabled
	if shouldInstall(true, cfg, workBuddyAdapter) {
		t.Fatal("enabled=false 时应跳过 WorkBuddy 安装")
	}
	if !shouldInstall(false, cfg, workBuddyAdapter) {
		t.Fatal("卸载不应受 WorkBuddy enabled=false 影响")
	}
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("其他产品不受 WorkBuddy 开关影响")
	}
	if !shouldInstall(true, nil, workBuddyAdapter) {
		t.Fatal("缺少配置时应按默认启用处理")
	}
}

// 每个产品读取自己的配置块；WorkBuddy 没有短超时，Claude Code 不消费超时。
func TestHookTimeoutsUsePerProductConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Codex.HookTimeoutSeconds = 8
	cfg.Integrations.Codex.HookTimeoutShortSeconds = 2
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 30

	if normal, short := hookTimeouts(cfg, adapter.ProductID("codex")); normal != 8 || short != 2 {
		t.Fatalf("codex 超时 = %d/%d，期望 8/2", normal, short)
	}
	if normal, short := hookTimeouts(cfg, adapter.ProductID("workbuddy")); normal != 30 || short != 0 {
		t.Fatalf("workbuddy 超时 = %d/%d，期望 30/0", normal, short)
	}
	if normal, short := hookTimeouts(cfg, adapter.ProductID("claude-code")); normal != 0 || short != 0 {
		t.Fatalf("claude-code 超时 = %d/%d，期望 0/0", normal, short)
	}
}

// 配置加载失败时 WorkBuddy 必须被跳过安装：adapter 不做默认归一化，写入
// "timeout": 0 会绕过 1–120 约定。其他产品保持既有行为（Codex 用 adapter
// 默认值），enabled=false 仍按原规则跳过。
func TestWorkBuddyInstallSkippedWithoutLoadedConfig(t *testing.T) {
	workBuddyAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("缺少 workbuddy adapter")
	}
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	claudeAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("claude-code"))
	if !ok {
		t.Fatal("缺少 claude-code adapter")
	}

	if reason := skipInstallReason(nil, workBuddyAdapter); reason == "" {
		t.Fatal("cfg=nil 时必须跳过 WorkBuddy 安装，避免写入 timeout 0")
	}
	if reason := skipInstallReason(nil, codexAdapter); reason != "" {
		t.Fatalf("cfg=nil 不应跳过 Codex 安装：%s", reason)
	}
	if reason := skipInstallReason(nil, claudeAdapter); reason != "" {
		t.Fatalf("cfg=nil 不应跳过 Claude Code 安装：%s", reason)
	}

	cfg := &config.Config{}
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 10
	if reason := skipInstallReason(cfg, workBuddyAdapter); reason != "" {
		t.Fatalf("已加载配置但合法超时时不应跳过：%s", reason)
	}

	disabled := false
	cfg.Integrations.WorkBuddy.Enabled = &disabled
	if reason := skipInstallReason(cfg, workBuddyAdapter); reason == "" {
		t.Fatal("enabled=false 时应跳过 WorkBuddy 安装")
	}
}

// 输入超过 1 MiB 时必须先输出合法 {} 再返回非阻断退出码 1：WorkBuddy 把空
// stdout 当非法 JSON，Claude Code/Codex 则把 {} 视为无意见。
func TestRunHookCommandOversizeWritesNoOpinion(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdin, oldStdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	defer func() {
		os.Stdin, os.Stdout = oldStdin, oldStdout
		_ = inR.Close()
		_ = outR.Close()
	}()

	go func() {
		_, _ = inW.Write(bytes.Repeat([]byte("a"), 1<<20+1))
		_ = inW.Close()
	}()

	code := runHookCommand(nil)
	_ = outW.Close()
	out, readErr := io.ReadAll(outR)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if code != 1 {
		t.Fatalf("超限输入退出码 = %d，期望 1", code)
	}
	if string(out) != "{}\n" {
		t.Fatalf("超限输入 stdout = %q，期望 %q", out, "{}\n")
	}
}
