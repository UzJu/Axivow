package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestShouldInstallRespectsKilocodeEnabled(t *testing.T) {
	registry := integration.DefaultAdapters()
	kiloAdapter, ok := registry.Get(adapter.ProductID("kilocode"))
	if !ok {
		t.Fatal("缺少 kilocode adapter")
	}
	codexAdapter, ok := registry.Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.Kilocode.Enabled = &disabled
	if shouldInstall(true, cfg, kiloAdapter) {
		t.Fatal("integrations.kilocode.enabled=false 时应跳过 Kilo 安装")
	}
	if !shouldInstall(false, cfg, kiloAdapter) {
		t.Fatal("卸载不应受 Kilo enabled=false 影响")
	}
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("Codex 不受 Kilo 开关影响")
	}
	if !shouldInstall(true, nil, kiloAdapter) {
		t.Fatal("缺少配置时应按默认启用处理")
	}
	enabled := true
	cfg.Integrations.Kilocode.Enabled = &enabled
	if !shouldInstall(true, cfg, kiloAdapter) {
		t.Fatal("enabled=true 时应安装 Kilo")
	}
}

// TestRunHookCommandRejectsOversizeWithoutCoverageGap pins the CLI transport
// limit: runHookCommand rejects stdin over 1 MiB before loading the config or
// running the adapter, so it must exit non-zero and must not write a coverage
// gap. The adapter-direct oversize gap is covered by the adapter unit tests;
// the plugin itself rejects payloads above 240 KiB (Task 6+7).
func TestRunHookCommandRejectsOversizeWithoutCoverageGap(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "agent.yaml")
	body := "backend:\n" +
		"  endpoint: \"http://127.0.0.1:8080\"\n" +
		"  grpc_addr: \"127.0.0.1:9443\"\n" +
		"state:\n" +
		"  identity_dir: \"identity\"\n" +
		"  policy_cache_file: \"policy.json\"\n" +
		"  event_spool_file: \"events.jsonl\"\n"
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("写入配置: %v", err)
	}

	stdinPath := filepath.Join(dir, "stdin.json")
	if err := os.WriteFile(stdinPath, []byte(strings.Repeat("a", (1<<20)+1)), 0o600); err != nil {
		t.Fatalf("写入 stdin 文件: %v", err)
	}
	stdin, err := os.Open(stdinPath)
	if err != nil {
		t.Fatalf("打开 stdin 文件: %v", err)
	}
	defer stdin.Close()
	originalStdin := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = originalStdin }()

	if code := runHookCommand([]string{"--agent", "kilocode", "--config", configPath}); code == 0 {
		t.Fatal("超过 1 MiB 的 stdin 应返回非零退出码")
	}
	spoolPath := filepath.Join(dir, "events.jsonl")
	if _, err := os.Stat(spoolPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CLI 在读取阶段拒绝超限输入，不得写覆盖缺口: %v", err)
	}
}
