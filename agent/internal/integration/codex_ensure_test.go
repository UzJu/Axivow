package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
)

// TestCodexNeedsInstallFastPath 覆盖 helper 周期复查的只读快速路径：只有
// hooks.json 指纹一致、安装状态存在且 CLI 可解析时才跳过完整 Install。
func TestCodexNeedsInstallFastPath(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	available := true
	a := &Codex{
		hooksAllowed:       allowAllHooks,
		binaryAvailable:    func(string) bool { return available },
		systemHooksManaged: func() (bool, error) { return false, nil },
	}
	paths := a.Paths(home, stateDir)
	opts := InstallOptions{
		Home:                    home,
		ExePath:                 "/opt/axivow/axivow-agent",
		AxivowConfigPath:        "/etc/axivow/agent.yaml",
		SettingsPath:            paths.SettingsPath,
		ProductStatePath:        paths.ProductStatePath,
		HookTimeoutSeconds:      8,
		HookTimeoutShortSeconds: 2,
	}
	if !a.NeedsInstall(opts) {
		t.Fatal("尚未安装时必须需要安装")
	}

	timeouts := codex.HookTimeouts{Normal: opts.HookTimeoutSeconds, Short: opts.HookTimeoutShortSeconds}
	if err := codex.InstallHooks(paths.SettingsPath, opts.ExePath, opts.AxivowConfigPath, timeouts); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	hash := codex.ExpectedHooksHash(opts.ExePath, opts.AxivowConfigPath, timeouts)
	if err := codex.WriteIntegrationState(paths.ProductStatePath, codex.NewIntegrationState(home, hash)); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}
	if a.NeedsInstall(opts) {
		t.Fatal("hooks.json 与状态文件一致时不应重新安装")
	}

	// 超时变化会改变期望指纹，必须重新安装以更新 handler。
	changed := opts
	changed.HookTimeoutSeconds = 9
	if !a.NeedsInstall(changed) {
		t.Fatal("超时变化必须触发重新安装")
	}

	// 状态文件缺失表示安装证据不完整。
	if err := os.Remove(paths.ProductStatePath); err != nil {
		t.Fatal(err)
	}
	if !a.NeedsInstall(opts) {
		t.Fatal("状态文件缺失时必须重新安装")
	}

	// CLI 不可解析时必须回退到完整 Install 路径。
	available = false
	if !a.NeedsInstall(opts) {
		t.Fatal("CLI 不可解析时必须重新安装")
	}
}
