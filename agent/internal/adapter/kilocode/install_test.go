package kilocode

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testInstallOptions(t *testing.T) InstallOptions {
	t.Helper()
	home := t.TempDir()
	stateDir := filepath.Join(home, ".axivow")
	return InstallOptions{
		Home:              home,
		ExePath:           filepath.Join(home, "bin", "axivow-agent"),
		ConfigPath:        filepath.Join(home, "etc", "agent.yaml"),
		PluginDir:         filepath.Join(home, "kilo-plugin"),
		HelperStatePath:   filepath.Join(stateDir, "helper.json"),
		ProductStatePath:  filepath.Join(stateDir, installStateFileName),
		ProductVersion:    "7.8.18",
		HookTimeoutMS:     1500,
		FallbackTimeoutMS: 3000,
		ObserveThrottleMS: 1000,
	}
}

func readInstallDocument(t *testing.T, path string) kiloInstallDocument {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取安装状态 %s: %v", path, err)
	}
	var document kiloInstallDocument
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatalf("解析安装状态 %s: %v", path, err)
	}
	return document
}

func TestInstallWritesOwnedPlugin(t *testing.T) {
	opts := testInstallOptions(t)
	if err := Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}

	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	data, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("读取插件 %s: %v", pluginPath, err)
	}
	content := string(data)

	firstLine := content
	if index := strings.IndexByte(firstLine, '\n'); index >= 0 {
		firstLine = firstLine[:index]
	}
	if !strings.Contains(firstLine, pluginMarker) {
		t.Fatalf("插件首行缺少 marker %q，实际: %q", pluginMarker, firstLine)
	}

	stateJSON, err := json.Marshal(opts.HelperStatePath)
	if err != nil {
		t.Fatalf("编码 helper 路径: %v", err)
	}
	exeJSON, err := json.Marshal(opts.ExePath)
	if err != nil {
		t.Fatalf("编码 exe 路径: %v", err)
	}
	configJSON, err := json.Marshal(opts.ConfigPath)
	if err != nil {
		t.Fatalf("编码配置路径: %v", err)
	}
	for _, want := range []string{
		"const STATE_PATH = " + string(stateJSON) + ";",
		"const EXE_PATH = " + string(exeJSON) + ";",
		"const CONFIG_PATH = " + string(configJSON) + ";",
		`const PRODUCT_VERSION = "7.8.18";`,
		"const HOOK_TIMEOUT_MS = 1500;",
		"const FALLBACK_TIMEOUT_MS = 3000;",
		"const OBSERVE_THROTTLE_MS = 1000;",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("渲染后的插件缺少 %q", want)
		}
	}
	if strings.Contains(content, "__AXIVOW_") {
		t.Error("渲染后的插件仍包含未替换的占位符")
	}

	info, err := os.Stat(pluginPath)
	if err != nil {
		t.Fatalf("stat 插件: %v", err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("插件权限 = %o，期望 0600", perm)
	}

	document := readInstallDocument(t, opts.ProductStatePath)
	if document.Product != productID {
		t.Fatalf("安装状态 product = %q，期望 %q", document.Product, productID)
	}
	if document.State != installStateValue {
		t.Fatalf("安装状态 state = %q，期望 %q", document.State, installStateValue)
	}
	if document.ProductVersion != "7.8.18" {
		t.Fatalf("productVersion = %q，期望 7.8.18", document.ProductVersion)
	}
	if document.PluginPath != pluginPath {
		t.Fatalf("pluginPath = %q，期望 %q", document.PluginPath, pluginPath)
	}
	hash, err := PluginHash(pluginPath)
	if err != nil {
		t.Fatalf("PluginHash: %v", err)
	}
	if document.PluginHash != hash {
		t.Fatalf("pluginHash = %q，期望 %q", document.PluginHash, hash)
	}
	if document.UpdatedAt.IsZero() {
		t.Fatal("updatedAt 不应为零值")
	}

	stateInfo, err := os.Stat(opts.ProductStatePath)
	if err != nil {
		t.Fatalf("stat 安装状态: %v", err)
	}
	if perm := stateInfo.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("安装状态权限 = %o，期望 0600", perm)
	}
}

func TestInstallIsIdempotent(t *testing.T) {
	opts := testInstallOptions(t)
	if err := Install(opts); err != nil {
		t.Fatalf("首次 Install: %v", err)
	}
	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	first, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("读取插件: %v", err)
	}
	firstInfo, err := os.Stat(pluginPath)
	if err != nil {
		t.Fatalf("stat 插件: %v", err)
	}

	if err := Install(opts); err != nil {
		t.Fatalf("重复 Install: %v", err)
	}
	second, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("重复读取插件: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("重复安装改变了插件内容")
	}
	secondInfo, err := os.Stat(pluginPath)
	if err != nil {
		t.Fatalf("重复 stat 插件: %v", err)
	}
	if !firstInfo.ModTime().Equal(secondInfo.ModTime()) {
		t.Fatal("内容未变化时不应重写插件文件")
	}
}

func TestInstallRefusesForeignFile(t *testing.T) {
	opts := testInstallOptions(t)
	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o700); err != nil {
		t.Fatalf("创建插件目录: %v", err)
	}
	foreign := []byte("// user plugin\nexport default { id: 'user' };\n")
	if err := os.WriteFile(pluginPath, foreign, 0o600); err != nil {
		t.Fatalf("写外部插件: %v", err)
	}

	err := Install(opts)
	if !errors.Is(err, ErrForeignPluginFile) {
		t.Fatalf("Install 错误 = %v，期望 ErrForeignPluginFile", err)
	}
	got, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("读取外部插件: %v", err)
	}
	if !bytes.Equal(got, foreign) {
		t.Fatal("拒绝覆盖时不得修改外部文件")
	}
}

func TestInstallVersionGate(t *testing.T) {
	opts := testInstallOptions(t)
	opts.ProductVersion = "7.7.9"
	if err := Install(opts); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("Install 错误 = %v，期望 ErrUnsupportedVersion", err)
	}
	if _, err := os.Stat(PluginPath(opts.Home, opts.PluginDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("低于 7.8.0 时不得写插件，stat 错误 = %v", err)
	}

	// 显式 plugin_dir 也不能绕过低于下限的已知版本。
	opts = testInstallOptions(t)
	opts.ProductVersion = "7.7.9"
	opts.PluginDir = filepath.Join(opts.Home, "explicit-plugin")
	if err := Install(opts); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("显式 plugin_dir 下 Install 错误 = %v，期望 ErrUnsupportedVersion", err)
	}
}

func TestInstallUnknownVersionRequiresEvidence(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows 的默认配置目录来自 %AppData%，测试必须隔离，避免
		// runner 上真实存在的 Kilo 目录被当作“已有安装证据”。
		t.Setenv("AppData", filepath.Join(t.TempDir(), "AppData"))
	}
	// 未知版本且无 plugin_dir、无 Kilo 配置目录：拒绝。
	opts := testInstallOptions(t)
	opts.ProductVersion = ""
	opts.PluginDir = ""
	if err := Install(opts); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("Install 错误 = %v，期望 ErrUnsupportedVersion", err)
	}

	// 已存在的 Kilo 配置目录：允许安装并报告 unknown runtime。
	opts = testInstallOptions(t)
	opts.ProductVersion = ""
	opts.PluginDir = ""
	if err := os.MkdirAll(GlobalConfigDir(opts.Home), 0o700); err != nil {
		t.Fatalf("创建 Kilo 配置目录: %v", err)
	}
	if err := Install(opts); err != nil {
		t.Fatalf("Kilo 配置目录存在时 Install: %v", err)
	}

	// 显式 plugin_dir：允许安装。
	opts = testInstallOptions(t)
	opts.ProductVersion = ""
	opts.PluginDir = filepath.Join(opts.Home, "explicit-plugin")
	if err := Install(opts); err != nil {
		t.Fatalf("显式 plugin_dir 时 Install: %v", err)
	}
	if _, err := os.Stat(PluginPath(opts.Home, opts.PluginDir)); err != nil {
		t.Fatalf("显式 plugin_dir 时应写入插件: %v", err)
	}
}

func TestUninstallRemovesOnlyOwnedPlugin(t *testing.T) {
	opts := testInstallOptions(t)
	if err := Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	pluginDir := filepath.Dir(PluginPath(opts.Home, opts.PluginDir))
	other := filepath.Join(pluginDir, "user-plugin.js")
	if err := os.WriteFile(other, []byte("export default {};\n"), 0o600); err != nil {
		t.Fatalf("写用户插件: %v", err)
	}

	if err := Uninstall(opts); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(PluginPath(opts.Home, opts.PluginDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Axivow 插件应被删除，stat 错误 = %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("卸载不得删除用户插件: %v", err)
	}
	if _, err := os.Stat(opts.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("安装状态应被删除，stat 错误 = %v", err)
	}
	if info, err := os.Stat(pluginDir); err != nil || !info.IsDir() {
		t.Fatalf("卸载不得删除插件目录: err=%v", err)
	}
}

func TestUninstallMissingFileIsNoop(t *testing.T) {
	opts := testInstallOptions(t)
	if err := Uninstall(opts); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
}

func TestUninstallPreservesForeignPlugin(t *testing.T) {
	opts := testInstallOptions(t)
	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o700); err != nil {
		t.Fatalf("创建插件目录: %v", err)
	}
	foreign := []byte("// user plugin\n")
	if err := os.WriteFile(pluginPath, foreign, 0o600); err != nil {
		t.Fatalf("写外部插件: %v", err)
	}
	if err := Uninstall(opts); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	got, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("外部插件不应被删除: %v", err)
	}
	if !bytes.Equal(got, foreign) {
		t.Fatal("卸载不得修改外部插件")
	}
}

func TestPluginHashMatchesContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), pluginFileName)
	content := []byte("// hello\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("写文件: %v", err)
	}
	sum := sha256.Sum256(content)
	want := hex.EncodeToString(sum[:])
	got, err := PluginHash(path)
	if err != nil {
		t.Fatalf("PluginHash: %v", err)
	}
	if got != want {
		t.Fatalf("PluginHash = %q，期望 %q", got, want)
	}
}

func TestPluginHashMissingFile(t *testing.T) {
	if _, err := PluginHash(filepath.Join(t.TempDir(), "missing.js")); err == nil {
		t.Fatal("缺失文件应返回错误")
	}
}

func TestInstallRejectsInvalidPaths(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*InstallOptions)
	}{
		{"empty exe", func(o *InstallOptions) { o.ExePath = "" }},
		{"relative exe", func(o *InstallOptions) { o.ExePath = "bin/axivow-agent" }},
		{"empty config", func(o *InstallOptions) { o.ConfigPath = "" }},
		{"relative config", func(o *InstallOptions) { o.ConfigPath = "agent.yaml" }},
		{"empty helper state", func(o *InstallOptions) { o.HelperStatePath = "" }},
		{"relative helper state", func(o *InstallOptions) { o.HelperStatePath = ".axivow/helper.json" }},
		{"relative plugin dir", func(o *InstallOptions) { o.PluginDir = "plugins" }},
		{"relative product state", func(o *InstallOptions) { o.ProductStatePath = "kilocode-install.json" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testInstallOptions(t)
			tc.mutate(&opts)
			err := Install(opts)
			if !errors.Is(err, ErrInvalidInstallOptions) {
				t.Fatalf("Install 错误 = %v，期望 ErrInvalidInstallOptions", err)
			}
			pluginPath := PluginPath(opts.Home, opts.PluginDir)
			if filepath.IsAbs(pluginPath) {
				if _, statErr := os.Stat(pluginPath); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("无效选项不得写插件，stat 错误 = %v", statErr)
				}
			}
		})
	}
}

func TestInstallRejectsTokenInjection(t *testing.T) {
	opts := testInstallOptions(t)
	opts.ExePath = filepath.Join(filepath.Dir(opts.ExePath), "__AXIVOW_STATE_PATH__")
	if err := Install(opts); !errors.Is(err, ErrInvalidInstallOptions) {
		t.Fatalf("Install 错误 = %v，期望 ErrInvalidInstallOptions", err)
	}
	if _, err := os.Stat(PluginPath(opts.Home, opts.PluginDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token 注入不得写插件，stat 错误 = %v", err)
	}
}

func TestInstallTightensExistingMode(t *testing.T) {
	opts := testInstallOptions(t)
	if err := Install(opts); err != nil {
		t.Fatalf("首次 Install: %v", err)
	}
	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	if err := os.Chmod(pluginPath, 0o644); err != nil {
		t.Fatalf("放宽权限: %v", err)
	}
	if err := Install(opts); err != nil {
		t.Fatalf("重复 Install: %v", err)
	}
	info, err := os.Stat(pluginPath)
	if err != nil {
		t.Fatalf("stat 插件: %v", err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("重复安装后权限 = %o，期望 0600", perm)
	}
}

func TestUninstallPreservesForeignState(t *testing.T) {
	opts := testInstallOptions(t)
	foreign := []byte(`{"product":"other","state":"installed"}`)
	if err := os.MkdirAll(filepath.Dir(opts.ProductStatePath), 0o700); err != nil {
		t.Fatalf("创建状态目录: %v", err)
	}
	if err := os.WriteFile(opts.ProductStatePath, foreign, 0o600); err != nil {
		t.Fatalf("写外部状态: %v", err)
	}
	if err := Uninstall(opts); err == nil {
		t.Fatal("外部状态应导致 Uninstall 返回错误")
	}
	got, err := os.ReadFile(opts.ProductStatePath)
	if err != nil {
		t.Fatalf("外部状态不应被删除: %v", err)
	}
	if !bytes.Equal(got, foreign) {
		t.Fatal("Uninstall 不得修改外部状态文件")
	}
}

func TestUninstallPreservesCorruptState(t *testing.T) {
	opts := testInstallOptions(t)
	corrupt := []byte("not json")
	if err := os.MkdirAll(filepath.Dir(opts.ProductStatePath), 0o700); err != nil {
		t.Fatalf("创建状态目录: %v", err)
	}
	if err := os.WriteFile(opts.ProductStatePath, corrupt, 0o600); err != nil {
		t.Fatalf("写损坏状态: %v", err)
	}
	if err := Uninstall(opts); err == nil {
		t.Fatal("无法证明归属的状态应导致 Uninstall 返回错误")
	}
	got, err := os.ReadFile(opts.ProductStatePath)
	if err != nil {
		t.Fatalf("无法证明归属的状态不应被删除: %v", err)
	}
	if !bytes.Equal(got, corrupt) {
		t.Fatal("Uninstall 不得修改无法证明归属的状态文件")
	}
}

func TestInstallStateUpdatedAtIsUTC(t *testing.T) {
	opts := testInstallOptions(t)
	if err := Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}
	document := readInstallDocument(t, opts.ProductStatePath)
	if document.UpdatedAt.Location() != time.UTC {
		t.Fatalf("updatedAt 必须是 UTC，实际 %v", document.UpdatedAt.Location())
	}
}
