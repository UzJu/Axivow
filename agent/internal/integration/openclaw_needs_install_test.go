package integration

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	pluginasset "github.com/UzJu/Axivow/agent/plugins/openclaw"
)

// TestOpenClawNeedsInstallFastPath 覆盖 helper 周期复查的只读快速路径：稳态下
// NeedsInstall 返回 false，ensure 周期不会再次调用 Install；配置、参数、插件
// 或状态变化时回退完整 Install 修复。
func TestOpenClawNeedsInstallFastPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试使用 POSIX shell 伪造 openclaw CLI")
	}
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	adapter := &OpenClaw{}
	var _ InstallChecker = adapter

	paths := adapter.Paths(home, stateDir)
	pluginDir := filepath.Join(stateDir, "openclaw-plugin", "axivow-security")
	settings := map[string]any{
		"plugins": map[string]any{
			"enabled": true,
			"allow":   []any{"other", "axivow-security"},
			"load":    map[string]any{"paths": []any{"/old/plugins", pluginDir}},
			"entries": map[string]any{
				"axivow-security": map[string]any{
					"enabled": true,
					"hooks":   map[string]any{"allowConversationAccess": true},
				},
			},
		},
	}
	if err := os.MkdirAll(filepath.Dir(paths.SettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.SettingsPath, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(t.TempDir(), "openclaw-cli.log")
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> '" + strings.ReplaceAll(logPath, "'", "'\\''") + "'\n" +
		"if [ \"$1\" = \"--version\" ]; then\n" +
		"  echo 'OpenClaw 2026.10.9 (test)'\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo '{\"ok\":true}'\n"
	if err := os.WriteFile(filepath.Join(binDir, "openclaw"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// 清空 PATH，确保解析到用户目录下的测试 CLI 而不是宿主机真实安装。
	t.Setenv("PATH", t.TempDir())

	opts := InstallOptions{
		Home:               home,
		ExePath:            "/opt/axivow/axivow-agent",
		AxivowConfigPath:   filepath.Join(home, ".axivow", "agent.yaml"),
		SettingsPath:       paths.SettingsPath,
		ProductStatePath:   paths.ProductStatePath,
		HookTimeoutSeconds: 7,
		MaxObserveInflight: 9,
		HelperStatePath:    filepath.Join(stateDir, "helper.json"),
	}
	if !adapter.NeedsInstall(opts) {
		t.Fatal("尚未安装时必须需要安装")
	}
	if err := adapter.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if adapter.NeedsInstall(opts) {
		t.Fatal("稳态下 NeedsInstall 应为 false")
	}

	// 模拟 ensure 周期：稳态下不调用 Install，也不调用 config patch/set/unset。
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	installCalls := 0
	for i := 0; i < 3; i++ {
		if adapter.NeedsInstall(opts) {
			installCalls++
			if err := adapter.Install(opts); err != nil {
				t.Fatalf("Install: %v", err)
			}
		}
	}
	if installCalls != 0 {
		t.Fatalf("稳态 ensure 周期触发了 %d 次 Install", installCalls)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(logData)), "\n") {
		if line == "" {
			continue
		}
		if line == "--version" {
			t.Fatalf("稳态 NeedsInstall 调用了 openclaw --version：%q", line)
		}
		if strings.Contains(line, "config patch") || strings.Contains(line, "config set") || strings.Contains(line, "config unset") {
			t.Fatalf("NeedsInstall 调用了配置写操作：%q", line)
		}
	}

	// 插件把实时 gatewayVersion 写回 bridge.json 后不一致时必须重装收敛，
	// 且 NeedsInstall 自身不调用 CLI 写操作或 --version。
	bridgePath := filepath.Join(pluginDir, "bridge.json")
	bridgeRaw, err := os.ReadFile(bridgePath)
	if err != nil {
		t.Fatal(err)
	}
	var bridge map[string]any
	if err := json.Unmarshal(bridgeRaw, &bridge); err != nil {
		t.Fatal(err)
	}
	bridge["gatewayVersion"] = "2026.12.5"
	bridgeData, err := json.MarshalIndent(bridge, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bridgePath, append(bridgeData, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !adapter.NeedsInstall(opts) {
		t.Fatal("bridge.json gatewayVersion 变化时必须重新安装")
	}
	if logData, err := os.ReadFile(logPath); err != nil {
		t.Fatal(err)
	} else if len(strings.TrimSpace(string(logData))) != 0 {
		t.Fatalf("NeedsInstall 探测 gatewayVersion 漂移时不应调用 CLI：%q", string(logData))
	}
	if err := adapter.Install(opts); err != nil {
		t.Fatalf("bridge version Install: %v", err)
	}
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if adapter.NeedsInstall(opts) {
		t.Fatal("bridge.json 版本重装后应恢复稳态")
	}
	if logData, err := os.ReadFile(logPath); err != nil {
		t.Fatal(err)
	} else if len(strings.TrimSpace(string(logData))) != 0 {
		t.Fatalf("稳态 NeedsInstall 不应调用 CLI：%q", string(logData))
	}

	// OpenClaw CLI 二进制身份变化（升级）必须触发一次完整 Install，之后恢复稳态。
	scriptPath := filepath.Join(binDir, "openclaw")
	scriptData, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, append(scriptData, []byte("# upgraded\n")...), 0o700); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(scriptPath, future, future); err != nil {
		t.Fatal(err)
	}
	if !adapter.NeedsInstall(opts) {
		t.Fatal("CLI 文件身份变化时必须重新安装")
	}
	if err := adapter.Install(opts); err != nil {
		t.Fatalf("upgrade Install: %v", err)
	}
	if adapter.NeedsInstall(opts) {
		t.Fatal("升级重装后应恢复稳态")
	}

	// 选项变化必须触发完整 Install。
	changed := opts
	changed.ExePath = "/opt/axivow/axivow-agent-new"
	if !adapter.NeedsInstall(changed) {
		t.Fatal("ExePath 变化时必须重新安装")
	}

	// 插件文件缺失必须触发修复，修复后回到稳态。
	indexPath := filepath.Join(pluginDir, "index.js")
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if !adapter.NeedsInstall(opts) {
		t.Fatal("插件文件缺失时必须重新安装")
	}
	if err := adapter.Install(opts); err != nil {
		t.Fatalf("repair Install: %v", err)
	}
	if adapter.NeedsInstall(opts) {
		t.Fatal("修复后应回到稳态")
	}
	embedded, err := fs.ReadFile(pluginasset.Files(), "index.js")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(embedded) {
		t.Fatal("修复后的 index.js 应与内置资源一致")
	}

	// 状态损坏必须回退完整 Install。
	if err := os.WriteFile(paths.ProductStatePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !adapter.NeedsInstall(opts) {
		t.Fatal("状态损坏时必须重新安装")
	}
}
