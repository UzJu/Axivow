package cursor

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("写入测试脚本: %v", err)
	}
	return path
}

// useInfoPlist 指向测试自建的 Info.plist，避免测试读取宿主机上的 Cursor.app。
func useInfoPlist(t *testing.T, path string) {
	t.Helper()
	old := infoPlistPath
	infoPlistPath = path
	t.Cleanup(func() { infoPlistPath = old })
}

func TestCursorHomeAndHooksPath(t *testing.T) {
	home := filepath.Join(t.TempDir(), "alice")
	if got, want := CursorHome(home), filepath.Join(home, ".cursor"); got != want {
		t.Fatalf("CursorHome = %q, want %q", got, want)
	}
	if got, want := HooksPath(home), filepath.Join(home, ".cursor", "hooks.json"); got != want {
		t.Fatalf("HooksPath = %q, want %q", got, want)
	}
	if got := CursorHome(""); got == "" || !strings.HasSuffix(got, ".cursor") {
		t.Fatalf("CursorHome(\"\") = %q", got)
	}
}

func TestCursorInstanceIDIsStableAndProductScoped(t *testing.T) {
	home := t.TempDir()
	id := CursorInstanceID(home)
	if !strings.HasPrefix(id, "cursor-") {
		t.Fatalf("InstanceID = %q，缺少 cursor 前缀", id)
	}
	if len(id) != len("cursor-")+16 {
		t.Fatalf("InstanceID = %q，应为 cursor- + 8 字节十六进制", id)
	}
	if again := CursorInstanceID(home); again != id {
		t.Fatalf("同一 home 的 InstanceID 不稳定：%q != %q", id, again)
	}
	if other := CursorInstanceID(t.TempDir()); other == id {
		t.Fatal("不同 home 的 InstanceID 不应相同")
	}
}

func TestDetectVersionFromCursorAgent(t *testing.T) {
	binDir := t.TempDir()
	writeScript(t, binDir, "cursor-agent", "#!/bin/sh\necho \"1.7.3\"\n")
	t.Setenv("PATH", binDir)
	useInfoPlist(t, filepath.Join(t.TempDir(), "Info.plist"))

	version, reason := DetectVersion(t.TempDir())
	if version != "1.7.3" {
		t.Fatalf("version = %q, reason = %q", version, reason)
	}
	if reason != "" {
		t.Fatalf("成功探测不应返回 reason：%q", reason)
	}
}

func TestDetectVersionFailureDoesNotGuess(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	useInfoPlist(t, filepath.Join(t.TempDir(), "Info.plist"))

	// systemPaths 置空，避免测试读取宿主机真实 Cursor 安装。
	version, reason := detectVersion(t.TempDir(), exec.LookPath, nil, runtime.GOOS, infoPlistPath)
	if version != "" {
		t.Fatalf("探测失败时必须返回空版本，得到 %q", version)
	}
	if reason == "" {
		t.Fatal("探测失败必须返回原因")
	}
}

func TestDetectVersionFallsBackToInfoPlistOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Info.plist 回退仅适用于 macOS")
	}
	t.Setenv("PATH", t.TempDir())
	plist := filepath.Join(t.TempDir(), "Info.plist")
	body := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>com.todesktop.230313mzl4w4u92</string>
	<key>CFBundleShortVersionString</key>
	<string>3.2.16</string>
</dict>
</plist>
`
	if err := os.WriteFile(plist, []byte(body), 0o600); err != nil {
		t.Fatalf("写入 Info.plist: %v", err)
	}
	useInfoPlist(t, plist)

	// systemPaths 置空，避免测试读取宿主机真实 Cursor 安装。
	version, reason := detectVersion(t.TempDir(), exec.LookPath, nil, "darwin", plist)
	if version != "3.2.16" {
		t.Fatalf("version = %q, reason = %q", version, reason)
	}
}

func TestDetectVersionIgnoresInfoPlistOffDarwin(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	plist := filepath.Join(t.TempDir(), "Info.plist")
	if err := os.WriteFile(plist, []byte(`<plist><dict><key>CFBundleShortVersionString</key><string>9.9.9</string></dict></plist>`), 0o600); err != nil {
		t.Fatalf("写入 Info.plist: %v", err)
	}

	version, reason := detectVersion(t.TempDir(), exec.LookPath, nil, "linux", plist)
	if version != "" {
		t.Fatalf("非 macOS 不应读取 Info.plist，得到 %q", version)
	}
	if reason == "" {
		t.Fatal("探测失败必须返回原因")
	}
}

func TestCapabilitiesReportsVersionAndDiscoveryOnly(t *testing.T) {
	binDir := t.TempDir()
	writeScript(t, binDir, "cursor-agent", "#!/bin/sh\necho \"1.7.3\"\n")
	t.Setenv("PATH", binDir)
	useInfoPlist(t, filepath.Join(t.TempDir(), "Info.plist"))

	caps := Capabilities(t.TempDir())
	byName := map[string]adapterCapability{}
	for _, c := range caps {
		byName[c.Name] = adapterCapability{state: string(c.State), version: c.ProductVersion, surface: c.Surface}
		if strings.HasPrefix(c.Name, "hook:") {
			t.Fatalf("Task 7 之前不得上报 hook 能力：%q", c.Name)
		}
	}
	if len(caps) != 2 {
		t.Fatalf("Capabilities 数量 = %d，want 2", len(caps))
	}
	version, ok := byName["cursor.version"]
	if !ok || version.state != "supported" || version.version != "1.7.3" {
		t.Fatalf("cursor.version = %+v", version)
	}
	discovery, ok := byName["discovery:assets"]
	if !ok || discovery.state != "supported" {
		t.Fatalf("discovery:assets = %+v", discovery)
	}
	if version.surface != "unknown" || discovery.surface != "unknown" {
		t.Fatalf("Cursor 能力表面无法区分 IDE/CLI 时应为 unknown：%+v", byName)
	}
}

func TestIntegrationStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "cursor-integration.json")
	if err := WriteIntegrationState(path, NewIntegrationState("3.2.16")); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取状态文件: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("状态文件不是合法 JSON: %v", err)
	}
	if raw["product"] != "cursor" {
		t.Fatalf("product = %v", raw["product"])
	}
	if raw["adapter_version"] == "" || raw["adapter_version"] == nil {
		t.Fatalf("adapter_version = %v", raw["adapter_version"])
	}
	if raw["product_version"] != "3.2.16" {
		t.Fatalf("product_version = %v", raw["product_version"])
	}
	if _, ok := raw["installed_at"].(string); !ok {
		t.Fatalf("installed_at = %v", raw["installed_at"])
	}
	if err := RemoveIntegrationState(path); err != nil {
		t.Fatalf("RemoveIntegrationState: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("卸载后状态文件应被删除，stat err = %v", err)
	}
	if err := RemoveIntegrationState(path); err != nil {
		t.Fatalf("重复删除不应报错: %v", err)
	}
}

// adapterCapability 是测试侧的最小投影，避免在断言里反复取字段。
type adapterCapability struct {
	state   string
	version string
	surface string
}
