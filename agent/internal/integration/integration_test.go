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
	"github.com/UzJu/Axivow/agent/internal/adapter/cursor"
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
	HooksHash    string   `json:"hooks_hash"`
	GitTracked   string   `json:"git_tracked"`
	CreatedPaths []string `json:"created_paths"`
	Reason       string   `json:"reason"`
	InstalledAt  string   `json:"installed_at"`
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
	// 状态文件不含密钥，安装者与 hook 用户可能不同：文件 0644、目录 0755。
	if info, err := os.Stat(paths.ProductStatePath); err != nil {
		t.Fatalf("Stat 状态文件: %v", err)
	} else if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("状态文件权限 = %o，期望 644", got)
	}
	if info, err := os.Stat(stateDir); err != nil {
		t.Fatalf("Stat 状态目录: %v", err)
	} else if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("状态目录权限 = %o，期望 755", got)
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

// TestCursorReinstallKeepsCreatedPathsForUninstall：重复安装时 hooks.json 已存在，
// 创建路径必须沿用上一轮记录，否则卸载会留下本安装器建的仅 version 文件。
func TestCursorReinstallKeepsCreatedPathsForUninstall(t *testing.T) {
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
	for round := 1; round <= 2; round++ {
		if err := install(); err != nil {
			t.Fatalf("第 %d 次 Install: %v", round, err)
		}
	}
	state := readCursorState(t, paths.ProductStatePath)
	if len(state.CreatedPaths) == 0 {
		t.Fatal("重复安装后状态必须保留创建路径")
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
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("重复安装后卸载应删除本安装器建的文件 %q，stat err = %v", path, err)
		}
	}
}

func TestCursorInstallDisabledPreservesPreviousPathsForUninstall(t *testing.T) {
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
	projectPath := filepath.Join(root, ".cursor", "hooks.json")
	for _, path := range []string{userPath, projectPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("首次安装缺少 %q: %v", path, err)
		}
	}

	settings := testCursorSettings()
	settings.Enabled = false
	a.Configure(settings)
	if err := install(); err != nil {
		t.Fatalf("禁用后 Install: %v", err)
	}
	state := readCursorState(t, paths.ProductStatePath)
	if state.Enabled {
		t.Fatal("禁用安装后状态应记录 enabled=false")
	}
	if state.UserPath != userPath {
		t.Fatalf("禁用安装后 user_path 被清空: %q", state.UserPath)
	}
	if len(state.Projects) != 1 || state.Projects[0].Path != projectPath {
		t.Fatalf("禁用安装后 projects 被清空: %+v", state.Projects)
	}
	if outcome := a.LastInstallOutcome(); outcome.Status != InstallStatusSkipped || outcome.Reason == "" {
		t.Fatalf("禁用安装 outcome = %+v", outcome)
	}

	if err := a.Uninstall(UninstallOptions{
		Home:             home,
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	for _, path := range []string{userPath, projectPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("Uninstall 必须按历史状态清理 %q，stat err = %v", path, err)
		}
	}
}

// TestCursorInstallReportsScopeCleanupFailure：scope 收紧时旧层清理失败必须进入
// 安装结果，不能吞错后仍报告干净的安装。
func TestCursorInstallReportsScopeCleanupFailure(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	root := t.TempDir()
	a := NewCursor()
	settings := testCursorSettings()
	settings.Scope = "project"
	a.Configure(settings)
	paths := a.Paths(home, stateDir)

	userPath := filepath.Join(home, ".cursor", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := cursor.NewIntegrationState("3.2.16")
	previous.Enabled = true
	previous.Scope = "both"
	previous.UserPath = userPath
	if err := cursor.WriteIntegrationState(paths.ProductStatePath, previous); err != nil {
		t.Fatal(err)
	}

	err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	})
	if err == nil {
		t.Fatal("旧用户级层清理失败时 Install 必须返回错误")
	}
	outcome := a.LastInstallOutcome()
	if outcome.Status != InstallStatusPartial || !strings.Contains(outcome.Reason, userPath) {
		t.Fatalf("清理失败结果 = %+v，期望 partial 且包含路径 %s", outcome, userPath)
	}
}

func TestCursorInstallMultipleProjectRoots(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	roots := []string{t.TempDir(), t.TempDir()}
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       roots,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, ".cursor", "hooks.json")); err != nil {
			t.Fatalf("缺少项目级 hooks %q: %v", root, err)
		}
	}
	state := readCursorState(t, paths.ProductStatePath)
	if len(state.Projects) != len(roots) {
		t.Fatalf("projects = %+v", state.Projects)
	}
	outcome := a.LastInstallOutcome()
	if outcome.Status != InstallStatusInstalled || len(outcome.Paths) != len(roots)+1 {
		t.Fatalf("outcome = %+v", outcome)
	}
}

// TestCursorHookGateUsesRecordedState verifies the synchronous gate never probes
// cursor-agent: version comes from the install state, and denials write a
// coverage gap carrying the CLI event name.
func TestCursorHookGateUsesRecordedState(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("假 cursor-agent 脚本仅用于 Unix 测试环境")
	}
	home := t.TempDir()
	stateDir := t.TempDir()
	statePath := filepath.Join(stateDir, "cursor-integration.json")
	marker := filepath.Join(t.TempDir(), "cursor-agent-invoked")
	fakeDir := t.TempDir()
	script := "#!/bin/sh\necho invoked >> '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fakeDir, "cursor-agent"), []byte(script), 0o755); err != nil {
		t.Fatalf("写入失败版 cursor-agent: %v", err)
	}
	t.Setenv("PATH", fakeDir)

	a := NewCursor()
	settings := testCursorSettings()
	settings.StatePath = statePath
	a.Configure(settings)
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")

	gate := func() (bool, string) {
		return a.HookAllowed(HookGateInput{
			Home: home, EventName: "preToolUse", SpoolPath: spoolPath, InstanceID: "cursor-inst",
		})
	}
	assertGap := func() {
		t.Helper()
		records, _, err := runtime.ReadEventRecords(spoolPath, 0)
		if err != nil {
			t.Fatalf("读取 spool: %v", err)
		}
		for _, rec := range records {
			if rec.NativeEventName != "preToolUse" {
				continue
			}
			if rec.Fields["reason"] == nil || rec.Fields["reason"] == "" {
				t.Fatalf("coverage gap 缺少原因: %+v", rec.Fields)
			}
			return
		}
		t.Fatalf("缺少 native_event_name=preToolUse 的 coverage gap：%+v", records)
	}

	allowed, reason := gate()
	if allowed || reason == "" {
		t.Fatalf("状态缺失时必须拒绝，allowed=%v reason=%q", allowed, reason)
	}
	assertGap()

	state := cursor.NewIntegrationState("2.9.0")
	state.Enabled = true
	if err := cursor.WriteIntegrationState(statePath, state); err != nil {
		t.Fatalf("写入状态: %v", err)
	}
	allowed, reason = gate()
	if allowed || reason == "" {
		t.Fatalf("状态版本不足时必须拒绝，allowed=%v reason=%q", allowed, reason)
	}

	state = cursor.NewIntegrationState("3.2.16")
	state.Enabled = true
	if err := cursor.WriteIntegrationState(statePath, state); err != nil {
		t.Fatalf("写入状态: %v", err)
	}
	if allowed, reason := gate(); !allowed {
		t.Fatalf("状态版本达标时应允许，reason=%q", reason)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("HookGate 不得执行 cursor-agent，stat err = %v", err)
	}
}

// TestCursorInstallProbeFailureKeepsRecordedVersion verifies a transient
// cursor-agent failure during install does not erase the last known good
// version or hash, so the synchronous gate keeps working. The probe is injected
// so this test runs unconditionally, including on machines with Cursor.app.
func TestCursorInstallProbeFailureKeepsRecordedVersion(t *testing.T) {
	home := t.TempDir()
	stateDir := t.TempDir()
	original := cursorDetectVersion
	cursorDetectVersion = func(string) (string, string) {
		return "", "注入的版本探测失败"
	}
	t.Cleanup(func() { cursorDetectVersion = original })

	a := NewCursor()
	paths := a.Paths(home, stateDir)
	settings := testCursorSettings()
	settings.StatePath = paths.ProductStatePath
	a.Configure(settings)
	previous := cursor.NewIntegrationState("3.22.12")
	previous.Enabled = true
	previous.HooksHash = "previous-hash"
	previous.UserPath = filepath.Join(home, ".cursor", "hooks.json")
	if err := cursor.WriteIntegrationState(paths.ProductStatePath, previous); err != nil {
		t.Fatalf("写入上一轮状态: %v", err)
	}

	root := t.TempDir()
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{root},
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	state := readCursorState(t, paths.ProductStatePath)
	if state.ProductVersion != "3.22.12" {
		t.Fatalf("探测失败后 product_version = %q，期望保留 3.22.12", state.ProductVersion)
	}
	if state.HooksHash != "previous-hash" {
		t.Fatalf("探测失败后 hooks_hash = %q，期望保留", state.HooksHash)
	}
	if state.Reason == "" {
		t.Fatal("探测失败应记录 reason")
	}
	if outcome := a.LastInstallOutcome(); outcome.Status != InstallStatusSkipped {
		t.Fatalf("探测失败 outcome = %+v", outcome)
	}

	allowed, reason := a.HookAllowed(HookGateInput{
		Home: home, EventName: "preToolUse", SpoolPath: filepath.Join(t.TempDir(), "events.jsonl"), InstanceID: "cursor-inst",
	})
	if !allowed {
		t.Fatalf("保留的版本达标时 HookGate 应允许，reason=%q", reason)
	}
}

func TestCursorInstallProjectScopeWithoutRootsSkips(t *testing.T) {
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	a := NewCursor()
	settings := testCursorSettings()
	settings.Scope = "project"
	a.Configure(settings)
	paths := a.Paths(home, stateDir)
	if err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	outcome := a.LastInstallOutcome()
	if outcome.Status != InstallStatusSkipped || !strings.Contains(outcome.Reason, "项目根") {
		t.Fatalf("零路径安装 outcome = %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("scope=project 不得写用户级文件，stat err = %v", err)
	}
}

func TestCursorInstallPartialOutcomeWhenOneRootFails(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("目录权限语义仅在 Unix 测试环境验证")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	fakeCursorAgent(t, "3.2.16")
	home := t.TempDir()
	stateDir := t.TempDir()
	good := t.TempDir()
	bad := t.TempDir()
	if err := os.Chmod(bad, 0o500); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	defer os.Chmod(bad, 0o700)
	a := NewCursor()
	a.Configure(testCursorSettings())
	paths := a.Paths(home, stateDir)
	err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/bin/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		ProductStatePath: paths.ProductStatePath,
		Workspaces:       []string{good, bad},
	})
	if err == nil {
		t.Fatal("一个根不可写时 Install 应返回错误")
	}
	outcome := a.LastInstallOutcome()
	if outcome.Status != InstallStatusPartial {
		t.Fatalf("outcome = %+v，期望 partial", outcome)
	}
	if _, statErr := os.Stat(filepath.Join(good, ".cursor", "hooks.json")); statErr != nil {
		t.Fatalf("可写根应成功安装: %v", statErr)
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
