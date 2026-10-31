package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestRegistryRegisterGetList(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(NewClaudeCode()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := reg.Register(NewClaudeCode()); err == nil {
		t.Fatal("重复注册应失败")
	}
	got, ok := reg.Get(adapter.ProductID("claude-code"))
	if !ok || got == nil {
		t.Fatal("应能按产品 ID 取回 adapter")
	}
	ids := reg.List()
	if len(ids) != 1 || ids[0] != "claude-code" {
		t.Fatalf("List = %v", ids)
	}
}

func TestDefaultAdaptersIncludesClaudeCodexAndCursor(t *testing.T) {
	reg := DefaultAdapters()
	for _, id := range []adapter.ProductID{"claude-code", "codex", "cursor"} {
		agentAdapter, ok := reg.Get(id)
		if !ok || agentAdapter == nil {
			t.Fatalf("默认注册表缺少产品 %q", id)
		}
		if agentAdapter.Descriptor().ID != id {
			t.Fatalf("产品 ID = %q", agentAdapter.Descriptor().ID)
		}
	}
	if got := len(reg.List()); got != 3 {
		t.Fatalf("默认注册表产品数量 = %d，want 3：%v", got, reg.List())
	}
	if codex, ok := reg.Get("codex"); !ok {
		t.Fatal("默认注册表缺少 codex")
	} else if _, ok := codex.(HookHandler); ok {
		t.Fatal("Codex 首期不应实现 HookHandler")
	}
	claudeAdapter, ok := reg.Get("claude-code")
	if !ok {
		t.Fatal("默认注册表缺少 claude-code")
	}
	if _, ok := claudeAdapter.(HookHandler); !ok {
		t.Fatal("Claude Code 应实现 HookHandler")
	}
	cursorAdapter, ok := reg.Get("cursor")
	if !ok {
		t.Fatal("默认注册表缺少 cursor")
	}
	if _, ok := cursorAdapter.(HookHandler); !ok {
		t.Fatal("Cursor 应实现 HookHandler")
	}
	if _, ok := cursorAdapter.(HookGate); !ok {
		t.Fatal("Cursor 应实现 HookGate，以便禁用/版本不足时退出 0")
	}
}

func TestClaudeCodeDescriptorAndDiscovery(t *testing.T) {
	a := NewClaudeCode()
	d := a.Descriptor()
	if d.ID != "claude-code" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	if a.InstanceID(t.TempDir()) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), t.TempDir(), nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "claude-code" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestCodexDescriptorAndDiscovery(t *testing.T) {
	a := NewCodex()
	d := a.Descriptor()
	if d.ID != "codex" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	home := t.TempDir()
	if a.InstanceID(home) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), home, nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "codex" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestCursorDescriptorAndDiscovery(t *testing.T) {
	a := NewCursor()
	d := a.Descriptor()
	if d.ID != "cursor" || d.Version == "" {
		t.Fatalf("descriptor = %+v", d)
	}
	home := t.TempDir()
	if a.InstanceID(home) == "" {
		t.Fatal("InstanceID 不能为空")
	}
	snap := a.Discover(context.Background(), home, nil)
	if snap.ObservedAt.IsZero() {
		t.Fatal("Discover 应设置观察时间")
	}
	if snap.SourceScope != "cursor" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
}

func TestCursorPathsResolution(t *testing.T) {
	home := t.TempDir()
	stateDir := t.TempDir()
	paths := NewCursor().Paths(home, stateDir)
	if want := filepath.Join(home, ".cursor", "hooks.json"); paths.SettingsPath != want {
		t.Fatalf("SettingsPath = %q, want %q", paths.SettingsPath, want)
	}
	if want := filepath.Join(stateDir, "cursor-integration.json"); paths.ProductStatePath != want {
		t.Fatalf("ProductStatePath = %q, want %q", paths.ProductStatePath, want)
	}
}

// fakeCursorAgent puts a scripted cursor-agent first on PATH so version
// detection never executes a real Cursor installation.
func fakeCursorAgent(t *testing.T, version string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("假 cursor-agent 脚本仅用于 Unix 测试环境")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho '" + version + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "cursor-agent"), []byte(script), 0o755); err != nil {
		t.Fatalf("写入假 cursor-agent: %v", err)
	}
	t.Setenv("PATH", dir)
}

func testCursorSettings() CursorSettings {
	return CursorSettings{
		Enabled:                 true,
		Scope:                   "both",
		TimeoutSeconds:          10,
		FailClosed:              false,
		RedactAllowUpdatedInput: true,
	}
}

func readCursorState(t *testing.T, path string) cursorIntegrationStateJSON {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取集成状态: %v", err)
	}
	var state cursorIntegrationStateJSON
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("集成状态不是合法 JSON: %v", err)
	}
	return state
}

// cursorIntegrationStateJSON mirrors the fields this task writes so the test
// does not depend on the adapter's internal struct layout.
type cursorIntegrationStateJSON struct {
	Product        string `json:"product"`
	AdapterVersion string `json:"adapter_version"`
	ProductVersion string `json:"product_version"`
	Scope          string `json:"scope"`
	Enabled        bool   `json:"enabled"`
	UserPath       string `json:"user_path"`
	Projects       []struct {
		Root       string `json:"root"`
		Path       string `json:"path"`
		GitTracked string `json:"git_tracked"`
	} `json:"projects"`
	Skipped []struct {
		Root   string `json:"root"`
		Reason string `json:"reason"`
	} `json:"skipped"`
	HooksHash   string `json:"hooks_hash"`
	GitTracked  string `json:"git_tracked"`
	Reason      string `json:"reason"`
	InstalledAt string `json:"installed_at"`
}

func TestCursorInstallWritesUserAndProjectHooks(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	userPath := filepath.Join(home, ".cursor", "hooks.json")
	projectPath := filepath.Join(root, ".cursor", "hooks.json")
	for _, path := range []string{userPath, projectPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("缺少 hooks.json %q: %v", path, err)
		}
	}
	state := readCursorState(t, paths.ProductStatePath)
	if state.Product != "cursor" || state.AdapterVersion == "" || state.InstalledAt == "" {
		t.Fatalf("状态基础字段不完整: %+v", state)
	}
	if state.ProductVersion != "3.2.16" {
		t.Fatalf("product_version = %q", state.ProductVersion)
	}
	if state.Scope != "both" || !state.Enabled {
		t.Fatalf("scope/enabled = %q/%v", state.Scope, state.Enabled)
	}
	if state.UserPath != userPath {
		t.Fatalf("user_path = %q，期望 %q", state.UserPath, userPath)
	}
	if len(state.Projects) != 1 || state.Projects[0].Root != root || state.Projects[0].Path != projectPath {
		t.Fatalf("projects = %+v", state.Projects)
	}
	if state.HooksHash == "" {
		t.Fatal("hooks_hash 不能为空")
	}
	switch state.GitTracked {
	case "tracked", "untracked", "unknown":
	default:
		t.Fatalf("git_tracked = %q", state.GitTracked)
	}
}

func TestCursorInstallDisabledWritesNoHooks(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	a := NewCursor()
	settings := testCursorSettings()
	settings.Enabled = false
	a.Configure(settings)
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	for _, path := range []string{filepath.Join(home, ".cursor", "hooks.json"), filepath.Join(root, ".cursor", "hooks.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("enabled=false 时不应写 %q，stat err = %v", path, err)
		}
	}
	state := readCursorState(t, paths.ProductStatePath)
	if state.Enabled {
		t.Fatal("状态应记录 enabled=false")
	}
}

func TestCursorInstallBelowVersionGateWritesNoHooks(t *testing.T) {
	fakeCursorAgent(t, "2.9.0")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	for _, path := range []string{filepath.Join(home, ".cursor", "hooks.json"), filepath.Join(root, ".cursor", "hooks.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("版本不足时不应写 %q，stat err = %v", path, err)
		}
	}
	state := readCursorState(t, paths.ProductStatePath)
	if state.Reason == "" {
		t.Fatal("版本不足时状态应记录原因")
	}
}

func TestCursorInstallScopeProjectOnlyThenUserCleanup(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	install := func() error {
		return a.Install(InstallOptions{
			Home:             home,
			ExePath:          "/opt/axivow/bin/axivow-agent",
			AxivowConfigPath: "/etc/axivow/agent.yaml",
			ProductStatePath: paths.ProductStatePath,
			Workspaces:       []string{root},
		})
	}
	if err := install(); err != nil {
		t.Fatalf("首次 Install: %v", err)
	}
	userPath := filepath.Join(home, ".cursor", "hooks.json")
	if _, err := os.Stat(userPath); err != nil {
		t.Fatalf("scope=both 应写用户级文件: %v", err)
	}

	settings := testCursorSettings()
	settings.Scope = "project"
	a.Configure(settings)
	if err := install(); err != nil {
		t.Fatalf("切换 scope Install: %v", err)
	}
	if _, err := os.Stat(userPath); !os.IsNotExist(err) {
		t.Fatalf("scope 切到 project 后应清理用户级文件，stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".cursor", "hooks.json")); err != nil {
		t.Fatalf("项目级文件应保留: %v", err)
	}
	state := readCursorState(t, paths.ProductStatePath)
	if state.Scope != "project" || state.UserPath != "" {
		t.Fatalf("scope/user_path = %q/%q", state.Scope, state.UserPath)
	}
}

func TestCursorInstallRecordsSkippedRoots(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	missing := filepath.Join(t.TempDir(), "gone")
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root, missing},
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	state := readCursorState(t, paths.ProductStatePath)
	if len(state.Projects) != 1 || state.Projects[0].Root != root {
		t.Fatalf("projects = %+v", state.Projects)
	}
	if len(state.Skipped) != 1 || state.Skipped[0].Root != missing || state.Skipped[0].Reason == "" {
		t.Fatalf("skipped = %+v", state.Skipped)
	}
}

func TestCursorUninstallRemovesInstalledHooks(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	for _, path := range []string{
		filepath.Join(home, ".cursor", "hooks.json"),
		filepath.Join(root, ".cursor", "hooks.json"),
		paths.ProductStatePath,
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("卸载后应删除 %q，stat err = %v", path, err)
		}
	}
}

func TestCursorHandleHookHonoursDisabledAndRedactToggle(t *testing.T) {
	a := NewCursor()
	settings := testCursorSettings()
	settings.Enabled = false
	a.Configure(settings)
	buffer := &bytes.Buffer{}
	if err := a.HandleHook(strings.NewReader("not json"), buffer, runtime.Policy{}, "", "cursor-inst"); err != nil {
		t.Fatalf("禁用时 HandleHook 应直接返回 nil: %v", err)
	}
	if buffer.Len() != 0 {
		t.Fatalf("禁用时不应产生输出: %q", buffer.String())
	}

	settings.Enabled = true
	settings.RedactAllowUpdatedInput = false
	a.Configure(settings)
	policy := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "r1", Priority: 100, Event: "preToolUse",
			Field: "tool_input", Detector: "secret.api_key",
			Action: runtime.ActionRedact, Replacement: "[X]",
		}},
	}
	input := `{"conversation_id":"c","generation_id":"g","hook_event_name":"preToolUse","cursor_version":"3.2.16","tool_name":"Shell","tool_use_id":"t","cwd":"/x","tool_input":{"command":"echo sk-ant-0123456789abcdef"}}`
	buffer.Reset()
	if err := a.HandleHook(strings.NewReader(input), buffer, policy, "", "cursor-inst"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	out := buffer.String()
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策输出不是 JSON: %v (%q)", err, out)
	}
	if decision["permission"] != "deny" {
		t.Fatalf("redact_allow_updated_input=false 时应降级 deny，输出 = %q", out)
	}
	if _, ok := decision["updated_input"]; ok {
		t.Fatalf("redact_allow_updated_input=false 时不得输出 updated_input，输出 = %q", out)
	}
}

func TestInstanceIDsDifferPerProductAndHome(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	if NewClaudeCode().InstanceID(homeA) == NewClaudeCode().InstanceID(homeB) {
		t.Fatal("不同 home 的 Claude InstanceID 不应相同")
	}
	if NewCodex().InstanceID(homeA) == NewCodex().InstanceID(homeB) {
		t.Fatal("不同 home 的 Codex InstanceID 不应相同")
	}
	if NewCursor().InstanceID(homeA) == NewCursor().InstanceID(homeB) {
		t.Fatal("不同 home 的 Cursor InstanceID 不应相同")
	}
	if NewClaudeCode().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("同一 home 下不同产品 InstanceID 不应相同")
	}
	if NewCursor().InstanceID(homeA) == NewClaudeCode().InstanceID(homeA) ||
		NewCursor().InstanceID(homeA) == NewCodex().InstanceID(homeA) {
		t.Fatal("Cursor InstanceID 不应与 Claude/Codex 冲突")
	}
}
