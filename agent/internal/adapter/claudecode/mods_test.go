package claudecode

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	modsasset "github.com/UzJu/Axivow/agent/mods/claude-code"
)

func testTarget() ModsTarget {
	return ModsTarget{Version: "2.1.287", Surface: "cli"}
}

func testBridge(t *testing.T) ModsBridge {
	t.Helper()
	return ModsBridge{
		URL:        "http://127.0.0.1:47827/v1/mods",
		Capability: "mods-test-capability",
		StatePath:  filepath.Join(t.TempDir(), "mods-bridge.json"),
	}
}

func readJSONFile[T any](t *testing.T, path string) T {
	t.Helper()
	var value T
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("解析 %s 失败: %v", path, err)
	}
	return value
}

func jsString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("编码 JS 字符串: %v", err)
	}
	return string(b)
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s 权限期望 %o，得到 %o", path, want, got)
	}
}

func TestInstallModsUsesOfficialSkillsDirLayout(t *testing.T) {
	claudeDir := t.TempDir()
	bridge := testBridge(t)
	dir, err := InstallMods(claudeDir, bridge, testTarget())
	if err != nil {
		t.Fatalf("安装失败: %v", err)
	}
	wantDir := filepath.Join(claudeDir, "skills", ModsPluginName)
	if dir != wantDir {
		t.Fatalf("安装目录应为官方 skills-dir 位置 %s，得到 %s", wantDir, dir)
	}
	if !ModsInstalled(claudeDir) {
		t.Fatal("安装后应识别 Axivow Mods")
	}

	manifestPath := filepath.Join(dir, ".claude-plugin", "plugin.json")
	hooksPath := filepath.Join(dir, "hooks", "hooks.json")
	registerPath := filepath.Join(dir, "hooks", "register.js")
	bridgePath := filepath.Join(dir, "hooks", "bridge.js")
	for _, path := range []string{manifestPath, hooksPath, registerPath, bridgePath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("缺少官方布局文件 %s: %v", path, err)
		}
		assertPerm(t, path, 0o600)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugin.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("不得在插件根目录写 plugin.json（官方 manifest 位于 .claude-plugin/plugin.json）")
	}
	for _, path := range []string{dir, filepath.Join(dir, ".claude-plugin"), filepath.Join(dir, "hooks")} {
		assertPerm(t, path, 0o700)
	}

	manifest := readJSONFile[struct {
		Name        string            `json:"name"`
		Version     string            `json:"version"`
		Description string            `json:"description"`
		Author      map[string]string `json:"author"`
		Metadata    map[string]string `json:"metadata"`
		UserConfig  map[string]struct {
			Type    string `json:"type"`
			Default bool   `json:"default"`
		} `json:"userConfig"`
	}](t, manifestPath)
	if manifest.Name != ModsPluginName {
		t.Fatalf("manifest name 不符: %q", manifest.Name)
	}
	if manifest.Version != adapterVersion {
		t.Fatalf("manifest version 不符: %q != %q", manifest.Version, adapterVersion)
	}
	if manifest.Metadata["marker"] != ModsMarker {
		t.Fatalf("marker 应位于 metadata: %v", manifest.Metadata)
	}
	if manifest.Metadata["mode"] != "observe" {
		t.Fatalf("metadata.mode 应为 observe: %v", manifest.Metadata)
	}
	classic, ok := manifest.UserConfig["classicFallback"]
	if !ok || classic.Type != "boolean" || classic.Default {
		t.Fatalf("userConfig.classicFallback 应为 boolean 且默认 false: %+v", manifest.UserConfig)
	}

	hooks := readJSONFile[struct {
		Modules []string `json:"modules"`
	}](t, hooksPath)
	if !slices.Equal(hooks.Modules, []string{"./register.js"}) {
		t.Fatalf("hooks.json modules 不符: %v", hooks.Modules)
	}

	register, err := os.ReadFile(registerPath)
	if err != nil {
		t.Fatal(err)
	}
	js := string(register)
	for _, want := range []string{
		"export function register(on, options)",
		"import { bridge } from './bridge.js';",
		"async function*",
		"yield* next(e)",
		"$.http.fetch",
		"$.fs.read",
		"$.ui.log",
		".catch(async (",
		"observeFailure(",
		"bridge URL 不是 loopback",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("register.js 缺少 %q", want)
		}
	}
	for _, event := range modsbridge.SubscribedEvents {
		if !strings.Contains(js, "on('"+event+"'") {
			t.Fatalf("register.js 缺少字符串字面量事件 %q", event)
		}
	}
	for _, event := range modsbridge.ClassicFallbackEvents {
		if !strings.Contains(js, "on('"+event+"'") {
			t.Fatalf("register.js 缺少 classic 回退事件 %q", event)
		}
	}
	wantOn := len(modsbridge.SubscribedEvents) + len(modsbridge.ClassicFallbackEvents)
	if got := strings.Count(js, "\n  on('") + strings.Count(js, "\n    on('"); got != wantOn {
		t.Fatalf("register.js 注册了 %d 个事件，期望 %d 个（不得注册未实现事件）", got, wantOn)
	}
	for _, want := range []string{
		"selfCallDepth",
		"next.origin.plugin === PLUGIN_NAME",
		"isBridgeUrl",
		"THROTTLE_MS",
		"coalesced",
		"classicFallback",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("register.js 缺少 API 事件守卫/节流标记 %q", want)
		}
	}
	for _, forbidden := range []string{
		"for (const event of", // 不得用循环变量注册事件
		"await fetch(",        // 必须使用 $.http.fetch
		"Authorization",       // 不得携带 Backend 身份
		"api.anthropic.com",   // 不直连模型/Backend
	} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("register.js 不应包含 %q", forbidden)
		}
	}

	bridgeJS, err := os.ReadFile(bridgePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{bridge.URL, bridge.Capability, jsString(t, bridge.StatePath)} {
		if !strings.Contains(string(bridgeJS), want) {
			t.Fatalf("bridge.js 缺少 %q", want)
		}
	}
}

func TestInstallModsSkipsUnchangedTree(t *testing.T) {
	claudeDir := t.TempDir()
	bridge := testBridge(t)
	dir, err := InstallMods(claudeDir, bridge, testTarget())
	if err != nil {
		t.Fatalf("安装失败: %v", err)
	}
	hooksPath := filepath.Join(dir, "hooks", "hooks.json")
	first, err := os.Stat(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallMods(claudeDir, bridge, testTarget()); err != nil {
		t.Fatalf("重复安装失败: %v", err)
	}
	second, err := os.Stat(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(first, second) {
		t.Fatal("内容未变化时不应替换插件目录，否则 Claude Code 会重复输出重载日志")
	}

	bridge.Capability = "rotated-capability"
	if _, err := InstallMods(claudeDir, bridge, testTarget()); err != nil {
		t.Fatalf("bridge 轮换后安装失败: %v", err)
	}
	third, err := os.Stat(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(second, third) {
		t.Fatal("bridge 变化后必须重写插件文件")
	}
}

func TestInstallModsWritesReviewedSourceVerbatim(t *testing.T) {
	claudeDir := t.TempDir()
	dir, err := InstallMods(claudeDir, testBridge(t), testTarget())
	if err != nil {
		t.Fatal(err)
	}
	installedRegister, err := os.ReadFile(filepath.Join(dir, "hooks", "register.js"))
	if err != nil {
		t.Fatal(err)
	}
	if string(installedRegister) != modsasset.RegisterJS {
		t.Fatal("安装的 register.js 必须与仓库审阅版本逐字节一致")
	}
	installedHooks, err := os.ReadFile(filepath.Join(dir, "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(installedHooks) != modsasset.HooksJSON {
		t.Fatal("安装的 hooks.json 必须与仓库版本逐字节一致")
	}

	sourceManifest := readJSONFile[struct {
		Name       string            `json:"name"`
		Version    string            `json:"version"`
		Metadata   map[string]string `json:"metadata"`
		UserConfig map[string]struct {
			Type    string `json:"type"`
			Default bool   `json:"default"`
		} `json:"userConfig"`
	}](t, filepath.Join("..", "..", "..", "mods", "claude-code", ".claude-plugin", "plugin.json"))
	if sourceManifest.Name != ModsPluginName || sourceManifest.Version != adapterVersion {
		t.Fatalf("源码 plugin.json 与安装器不一致: %+v", sourceManifest)
	}
	if sourceManifest.Metadata["marker"] != ModsMarker {
		t.Fatalf("源码 plugin.json marker 不符: %+v", sourceManifest.Metadata)
	}
	if classic, ok := sourceManifest.UserConfig["classicFallback"]; !ok || classic.Type != "boolean" || classic.Default {
		t.Fatalf("源码 plugin.json userConfig.classicFallback 不符: %+v", sourceManifest.UserConfig)
	}

	sourceJS, err := os.ReadFile(filepath.Join("..", "..", "..", "mods", "claude-code", "hooks", "register.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range modsbridge.SubscribedEvents {
		if !strings.Contains(string(sourceJS), "on('"+event+"'") {
			t.Fatalf("源码 hooks/register.js 缺少事件 %q", event)
		}
	}
	for _, event := range modsbridge.ClassicFallbackEvents {
		if !strings.Contains(string(sourceJS), "on('"+event+"'") {
			t.Fatalf("源码 hooks/register.js 缺少 classic 事件 %q", event)
		}
	}
	for _, want := range []string{"export function register(on, options)", "yield* next(e)", "$.http.fetch", "process.spawn", "model.complete"} {
		if !strings.Contains(string(sourceJS), want) {
			t.Fatalf("源码 hooks/register.js 缺少 %q", want)
		}
	}

	sourceTS, err := os.ReadFile(filepath.Join("..", "..", "..", "mods", "claude-code", "src", "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sourceTS), "'../hooks/register.js'") {
		t.Fatal("src/index.ts 应 re-export hooks/register.js，避免两份事件注册漂移")
	}
}

func TestInstallAndUninstallModsOnlyTouchesOwnedDir(t *testing.T) {
	claudeDir := t.TempDir()
	skillsDir := filepath.Join(claudeDir, "skills")
	other := filepath.Join(skillsDir, "other-plugin")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "plugin.json"), []byte(`{"name":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := InstallMods(claudeDir, testBridge(t), testTarget()); err != nil {
		t.Fatal(err)
	}
	if err := UninstallMods(claudeDir); err != nil {
		t.Fatal(err)
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("卸载后不应残留 Axivow Mods")
	}
	if _, err := os.Stat(filepath.Join(other, "plugin.json")); err != nil {
		t.Fatal("卸载误删了其他插件")
	}
	if err := UninstallMods(claudeDir); err != nil {
		t.Fatalf("重复卸载应幂等: %v", err)
	}
}

func TestUninstallModsRefusesForeignDirs(t *testing.T) {
	cases := map[string]string{
		"new layout": filepath.Join("skills", ModsPluginName, ".claude-plugin", "plugin.json"),
		"legacy":     filepath.Join("plugins", ModsPluginName, "plugin.json"),
	}
	for name, rel := range cases {
		t.Run(name, func(t *testing.T) {
			claudeDir := t.TempDir()
			path := filepath.Join(claudeDir, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(`{"name":"not-ours"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := UninstallMods(claudeDir); err == nil {
				t.Fatal("非 Axivow 所有的目录应拒绝删除")
			}
		})
	}
}

func TestInstallModsRefusesForeignTargetDir(t *testing.T) {
	claudeDir := t.TempDir()
	dir := ModsPluginDir(claudeDir)
	if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, ".claude-plugin", "plugin.json")
	if err := os.WriteFile(foreign, []byte(`{"name":"not-ours"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallMods(claudeDir, testBridge(t), testTarget()); err == nil {
		t.Fatal("非 Axivow 管理的目标目录应拒绝覆盖")
	}
	if data, err := os.ReadFile(foreign); err != nil || !strings.Contains(string(data), "not-ours") {
		t.Fatal("拒绝覆盖时不应修改外部插件")
	}
}

func TestInstallModsFromStateUsesBridgeProtocol(t *testing.T) {
	claudeDir := t.TempDir()
	statePath := filepath.Join(t.TempDir(), "mods-state.json")
	state := modsbridge.State{
		URL:        "http://127.0.0.1:48231/v1/mods",
		Capability: "mods-test-capability",
	}
	if err := modsbridge.SaveState(statePath, state); err != nil {
		t.Fatalf("写入 state 失败: %v", err)
	}

	dir, err := InstallModsFromState(claudeDir, statePath, testTarget())
	if err != nil {
		t.Fatalf("从 state 安装失败: %v", err)
	}
	if !ModsInstalled(claudeDir) {
		t.Fatal("安装后应识别 Axivow Mods")
	}

	bridgeJS, err := os.ReadFile(filepath.Join(dir, "hooks", "bridge.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{state.URL, state.Capability, jsString(t, statePath)} {
		if !strings.Contains(string(bridgeJS), want) {
			t.Fatalf("bridge.js 未包含 state 中的 %q: %s", want, bridgeJS)
		}
	}

	registerJS, err := os.ReadFile(filepath.Join(dir, "hooks", "register.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(registerJS)
	if !strings.Contains(js, "x-axivow-capability") {
		t.Fatal("register.js 应携带 x-axivow-capability 请求头")
	}
	for _, event := range modsbridge.SubscribedEvents {
		if !strings.Contains(js, `on('`+event+`'`) {
			t.Fatalf("register.js 缺少订阅事件 %q", event)
		}
	}
	for _, forbidden := range []string{"Authorization", "backend", "token-refresh"} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("register.js 不应包含 %q（插件只 observe，不直连 Backend）", forbidden)
		}
	}
}

func TestInstallModsFromStateBootstrapsBeforeAgentStart(t *testing.T) {
	claudeDir := t.TempDir()
	statePath := filepath.Join(t.TempDir(), "missing.json")
	dir, err := InstallModsFromState(claudeDir, statePath, testTarget())
	if err != nil {
		t.Fatalf("首次安装（Agent 尚未写入 state）应安装插件: %v", err)
	}
	if !ModsInstalled(claudeDir) {
		t.Fatal("首次安装后应识别 Axivow Mods")
	}
	bridgeJS, err := os.ReadFile(filepath.Join(dir, "hooks", "bridge.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bridgeJS), jsString(t, statePath)) {
		t.Fatal("bootstrap bridge.js 必须携带绝对 state 路径")
	}
	if !strings.Contains(string(bridgeJS), `url: ""`) || !strings.Contains(string(bridgeJS), `capability: ""`) {
		t.Fatalf("state 缺失时不得写入伪造端点或 capability: %s", bridgeJS)
	}

	invalidClaudeDir := t.TempDir()
	invalidStatePath := filepath.Join(t.TempDir(), "mods-state.json")
	if err := os.WriteFile(invalidStatePath, []byte(`{"url":"http://192.0.2.1/v1/mods"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallModsFromState(invalidClaudeDir, invalidStatePath, testTarget()); err == nil {
		t.Fatal("已存在但无效的 state 应拒绝安装")
	}
	if ModsInstalled(invalidClaudeDir) {
		t.Fatal("无效 state 不应留下插件目录")
	}

	relative := ModsBridge{
		URL:        "http://127.0.0.1:48231/v1/mods",
		Capability: "cap-1",
		StatePath:  "relative/mods-bridge.json",
	}
	if _, err := InstallMods(t.TempDir(), relative, testTarget()); err == nil {
		t.Fatal("相对 state 路径应被拒绝（插件按会话 cwd 解析相对路径）")
	}
}

func TestInstallModsRejectsNonLoopbackBridge(t *testing.T) {
	claudeDir := t.TempDir()
	statePath := filepath.Join(t.TempDir(), "mods-bridge.json")
	cases := []ModsBridge{
		{URL: "http://192.0.2.10:47827/v1/mods", Capability: "cap-1", StatePath: statePath},
		{URL: "https://127.0.0.1:47827/v1/mods", Capability: "cap-1", StatePath: statePath},
		{URL: "http://127.0.0.1:47827/other", Capability: "cap-1", StatePath: statePath},
		{URL: "", Capability: "cap-1", StatePath: statePath},
		{URL: "http://127.0.0.1:47827/v1/mods", Capability: "", StatePath: statePath},
		{URL: "http://127.0.0.1:47827/v1/mods", Capability: "cap-1", StatePath: ""},
	}
	for _, bridge := range cases {
		if _, err := InstallMods(claudeDir, bridge, testTarget()); err == nil {
			t.Fatalf("bridge %+v 应被拒绝", bridge)
		}
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("被拒绝的 bridge 不应写入插件")
	}
}

func TestModsSupportVersionGate(t *testing.T) {
	cases := []struct {
		name    string
		version string
		surface string
		want    bool
	}{
		{"cli below", "2.1.286", "cli", false},
		{"cli minimum", "2.1.287", "cli", true},
		{"cli newer", "2.1.310", "cli", true},
		{"empty surface defaults to cli", "2.1.286", "", false},
		{"desktop below", "2.1.285", "desktop", false},
		{"desktop minimum", "2.1.286", "desktop", true},
		{"vs-code below", "2.1.298", "vs-code", false},
		{"vs-code minimum", "2.1.299", "vs-code", true},
		{"unknown version", "", "cli", false},
		{"unparsable version", "Claude Code", "cli", false},
		{"prerelease accepted", "2.1.287-beta.1", "cli", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := ModsSupport(tc.version, tc.surface)
			if status.Supported != tc.want {
				t.Fatalf("ModsSupport(%q, %q)=%v，期望 %v（%s）",
					tc.version, tc.surface, status.Supported, tc.want, status.Reason)
			}
			if status.RequiredVersion == "" {
				t.Fatal("RequiredVersion 不应为空")
			}
		})
	}
}

func TestInstallModsUnsupportedWritesNothing(t *testing.T) {
	claudeDir := t.TempDir()
	_, err := InstallMods(claudeDir, testBridge(t), ModsTarget{Version: "2.1.286", Surface: "cli"})
	if err == nil {
		t.Fatal("低于最低版本应返回 unsupported 错误")
	}
	if !IsModsUnsupported(err) {
		t.Fatalf("错误应为 ModsUnsupportedError，得到 %T: %v", err, err)
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("unsupported 时不得静默安装插件")
	}
	if _, statErr := os.Stat(ModsPluginDir(claudeDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("unsupported 时不得创建插件目录")
	}
}

func TestModsInstallStatusFile(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state", "mods-bridge.json")
	statusPath := ModsStatusPath(statePath)
	if statusPath != filepath.Join(filepath.Dir(statePath), ModsStatusFileName) {
		t.Fatalf("状态路径不符: %s", statusPath)
	}
	want := ModsInstallStatus{
		State:           ModsStateUnsupported,
		Product:         "claude-code",
		AdapterVersion:  adapterVersion,
		ProductVersion:  "2.1.280",
		Surface:         "cli",
		RequiredVersion: "2.1.287",
		Reason:          "版本过低",
	}
	if err := WriteModsStatus(statusPath, want); err != nil {
		t.Fatal(err)
	}
	assertPerm(t, statusPath, 0o600)
	got, err := LoadModsStatus(statusPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != want.State || got.Reason != want.Reason || got.ProductVersion != want.ProductVersion {
		t.Fatalf("状态内容不符: %+v", got)
	}
	if got.UpdatedAt.IsZero() {
		t.Fatal("UpdatedAt 应写入")
	}
}

func TestModsFailureIsRecordedWithoutInstalling(t *testing.T) {
	claudeDir := t.TempDir()
	statePath := filepath.Join(t.TempDir(), "mods-bridge.json")
	statusPath := ModsStatusPath(statePath)
	status := ModsInstallStatus{
		State:          ModsStateFailed,
		Product:        "claude-code",
		AdapterVersion: adapterVersion,
		ProductVersion: "2.1.314",
		Surface:        "cli",
		Error:          "bridge state 不可读",
	}
	if err := WriteModsStatus(statusPath, status); err != nil {
		t.Fatal(err)
	}
	if ModsInstalled(claudeDir) {
		t.Fatal("Mods 失败时不应写入插件")
	}
	got, err := LoadModsStatus(statusPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != ModsStateFailed || got.Error == "" {
		t.Fatalf("失败状态应保留原因: %+v", got)
	}
}

func TestClassicFallbackMatchesManagedSettingsHooks(t *testing.T) {
	want := make([]string, 0, len(managedEvents))
	for _, event := range managedEvents {
		want = append(want, "classic."+event)
	}
	if !slices.Equal(want, modsbridge.ClassicFallbackEvents) {
		t.Fatalf("classic 回退清单必须与 Settings Hook managedEvents 一一对应:\nwant=%v\ngot=%v",
			want, modsbridge.ClassicFallbackEvents)
	}
}

func TestModsManifestMatchesBridgeEvents(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "mods", "claude-code", "manifest.yaml"))
	if err != nil {
		t.Fatalf("读取 manifest 失败: %v", err)
	}
	var manifest struct {
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Mode         string `yaml:"mode"`
			Verification string `yaml:"verification"`
			Entry        string `yaml:"entry"`
			Layout       struct {
				PluginManifest     string   `yaml:"pluginManifest"`
				HooksConfig        string   `yaml:"hooksConfig"`
				HooksModules       []string `yaml:"hooksModules"`
				HooksModuleExports string   `yaml:"hooksModuleExports"`
			} `yaml:"layout"`
			Loading struct {
				InstallDir          string `yaml:"installDir"`
				Origin              string `yaml:"origin"`
				RequiresFlag        bool   `yaml:"requiresFlag"`
				RequiresMarketplace bool   `yaml:"requiresMarketplace"`
			} `yaml:"loading"`
			UserConfig struct {
				ClassicFallback struct {
					Type    string `yaml:"type"`
					Default bool   `yaml:"default"`
				} `yaml:"classicFallback"`
			} `yaml:"userConfig"`
			EventCoverage struct {
				Subscribed      int `yaml:"subscribed"`
				ClassicFallback int `yaml:"classicFallback"`
				Planned         int `yaml:"planned"`
			} `yaml:"eventCoverage"`
			SubscribedEvents      []string `yaml:"subscribedEvents"`
			ClassicFallbackEvents []string `yaml:"classicFallbackEvents"`
			PlannedEvents         []string `yaml:"plannedEvents"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("解析 manifest 失败: %v", err)
	}
	if manifest.Metadata.Name != ModsPluginName {
		t.Fatalf("manifest 插件名应为 %q，得到 %q", ModsPluginName, manifest.Metadata.Name)
	}
	if manifest.Spec.Mode != "observe" {
		t.Fatalf("Mods adapter 必须是 observe 模式，得到 %q", manifest.Spec.Mode)
	}
	if manifest.Spec.Verification != "partially-verified" {
		t.Fatalf("仅基础事件实机验证时应标记 partially-verified，得到 %q", manifest.Spec.Verification)
	}
	if manifest.Spec.UserConfig.ClassicFallback.Type != "boolean" || manifest.Spec.UserConfig.ClassicFallback.Default {
		t.Fatalf("manifest userConfig.classicFallback 应为 boolean 且默认 false: %+v", manifest.Spec.UserConfig)
	}
	if manifest.Spec.EventCoverage.Subscribed != len(modsbridge.SubscribedEvents) ||
		manifest.Spec.EventCoverage.ClassicFallback != len(modsbridge.ClassicFallbackEvents) ||
		manifest.Spec.EventCoverage.Planned != len(modsbridge.PlannedEvents) {
		t.Fatalf("eventCoverage 计数与代码不一致: %+v", manifest.Spec.EventCoverage)
	}
	if manifest.Spec.Entry != "hooks/register.js" {
		t.Fatalf("entry 应为 hooks/register.js，得到 %q", manifest.Spec.Entry)
	}
	if manifest.Spec.Layout.PluginManifest != ".claude-plugin/plugin.json" ||
		manifest.Spec.Layout.HooksConfig != "hooks/hooks.json" ||
		!slices.Equal(manifest.Spec.Layout.HooksModules, []string{"./register.js"}) ||
		manifest.Spec.Layout.HooksModuleExports != "register(on, options)" {
		t.Fatalf("manifest 布局与官方布局不一致: %+v", manifest.Spec.Layout)
	}
	if manifest.Spec.Loading.InstallDir != "~/.claude/skills/axivow-mods" ||
		manifest.Spec.Loading.Origin != "skills-dir" ||
		manifest.Spec.Loading.RequiresFlag ||
		manifest.Spec.Loading.RequiresMarketplace {
		t.Fatalf("manifest 加载方式与官方 skills-dir 自动加载不一致: %+v", manifest.Spec.Loading)
	}
	if !slices.Equal(manifest.Spec.SubscribedEvents, modsbridge.SubscribedEvents) {
		t.Fatalf("manifest subscribedEvents 与 modsbridge.SubscribedEvents 不一致:\nmanifest=%v\nbridge=%v",
			manifest.Spec.SubscribedEvents, modsbridge.SubscribedEvents)
	}
	if !slices.Equal(manifest.Spec.ClassicFallbackEvents, modsbridge.ClassicFallbackEvents) {
		t.Fatalf("manifest classicFallbackEvents 与 modsbridge.ClassicFallbackEvents 不一致:\nmanifest=%v\nbridge=%v",
			manifest.Spec.ClassicFallbackEvents, modsbridge.ClassicFallbackEvents)
	}
	if !slices.Equal(manifest.Spec.PlannedEvents, modsbridge.PlannedEvents) {
		t.Fatalf("manifest plannedEvents 与 modsbridge.PlannedEvents 不一致:\nmanifest=%v\nbridge=%v",
			manifest.Spec.PlannedEvents, modsbridge.PlannedEvents)
	}
}
