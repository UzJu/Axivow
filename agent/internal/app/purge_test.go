package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

type purgeFixture struct {
	prefix     string
	home       string
	stateDir   string
	installDir string
	exe        string
	configPath string
}

func newPurgeFixture(t *testing.T) purgeFixture {
	t.Helper()
	prefix := t.TempDir()
	f := purgeFixture{
		prefix:     prefix,
		home:       filepath.Join(prefix, "home", "alice"),
		stateDir:   filepath.Join(prefix, "var", "lib", "axivow"),
		installDir: filepath.Join(prefix, "opt", "axivow"),
	}
	f.exe = filepath.Join(f.installDir, "axivow-agent")
	f.configPath = filepath.Join(prefix, "etc", "axivow", "agent.yaml")
	writeFile(t, f.exe, "binary")
	writeFile(t, filepath.Join(f.installDir, "axivow-agent.bak"), "old")
	writeFile(t, f.configPath, "backend:\n  endpoint: https://example.test\n")
	writeFile(t, filepath.Join(f.stateDir, "identity", "agent_token"), "token")
	writeFile(t, filepath.Join(f.stateDir, "policy-cache.json"), "{}")
	writeFile(t, filepath.Join(f.stateDir, "queue", "0001.log"), "events")
	writeFile(t, filepath.Join(f.stateDir, "agent-events.jsonl"), "")
	writeFile(t, filepath.Join(f.stateDir, "egress-state.json"), "{}")
	writeFile(t, filepath.Join(f.stateDir, "mods-bridge.json"), "{}")
	writeFile(t, filepath.Join(f.home, ".axivow", "events.jsonl"), "")
	writeFile(t, filepath.Join(f.home, ".axivow", "mods-bridge.json"), "{}")
	writeFile(t, filepath.Join(f.home, ".axivow", "judge-bridge.json"), "{}")
	writeFile(t, filepath.Join(f.home, ".axivow", "quarantine", "skill.zip"), "zip")
	writeFile(t, filepath.Join(f.home, ".axivow", "notes.txt"), "user file")
	writeFile(t, filepath.Join(f.home, ".axivow", ".axivow-managed.json"), `{"version":1,"products":["claude-code"]}`)
	writeFile(t, filepath.Join(f.home, ".axivow", "agent.yaml"), "integrations: {}\n")
	writeFile(t, filepath.Join(f.home, ".axivow", "helper.log"), "helper")
	writeFile(t, filepath.Join(prefix, "var", "log", "axivow-agent.log"), "daemon")
	writeFile(t, filepath.Join(f.home, ".config", "systemd", "user", "axivow-agent-helper.service"), "[Unit]\n")
	return f
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f purgeFixture) options(serviceErr, helperErr, networkErr func() error) PurgeOptions {
	return PurgeOptions{
		Prefix:         f.prefix,
		StateDir:       f.stateDir,
		InstallDir:     f.installDir,
		ExePath:        f.exe,
		ConfigPath:     f.configPath,
		Homes:          []string{f.home},
		RemoveService:  func() error { return serviceErr() },
		RemoveHelpers:  func([]string) error { return helperErr() },
		RestoreNetwork: func(context.Context) error { return networkErr() },
	}
}

func TestPurgeRemovesUserFilesAndIsIdempotent(t *testing.T) {
	f := newPurgeFixture(t)
	first := false
	opts := f.options(
		func() error {
			if first {
				return platform.ErrNotInstalled
			}
			return nil
		},
		func() error {
			if first {
				return platform.ErrNotInstalled
			}
			return nil
		},
		func() error {
			if first {
				return platform.ErrNotInstalled
			}
			return nil
		},
	)
	report := Purge(context.Background(), opts)
	for _, step := range report.Steps {
		if step.Status == PurgeFailed {
			t.Errorf("第一步不应失败：%s: %v", step.Name, step.Err)
		}
	}
	first = true
	for _, path := range []string{
		filepath.Join(f.home, ".axivow", "events.jsonl"),
		filepath.Join(f.home, ".axivow", "mods-bridge.json"),
		filepath.Join(f.home, ".axivow", "judge-bridge.json"),
		filepath.Join(f.home, ".axivow", "quarantine"),
		filepath.Join(f.home, ".axivow", "agent.yaml"),
		filepath.Join(f.home, ".axivow", "helper.log"),
		filepath.Join(f.home, ".axivow", ".axivow-managed.json"),
		filepath.Join(f.stateDir, "identity"),
		filepath.Join(f.stateDir, "queue"),
		filepath.Join(f.stateDir, "policy-cache.json"),
		f.configPath,
		f.exe,
		f.installDir,
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("purge 后仍存在 %s (err=%v)", path, err)
		}
	}
	if runtime.GOOS == "darwin" {
		logPath := filepath.Join(f.prefix, "var", "log", "axivow-agent.log")
		if _, err := os.Lstat(logPath); !os.IsNotExist(err) {
			t.Errorf("purge 后仍存在 %s (err=%v)", logPath, err)
		}
	}
	// 未知用户文件与 .axivow 目录必须保留。
	if _, err := os.Stat(filepath.Join(f.home, ".axivow", "notes.txt")); err != nil {
		t.Errorf("未知用户文件不应删除: %v", err)
	}
	if _, err := os.Stat(f.stateDir); !os.IsNotExist(err) {
		t.Errorf("空的状态目录应被删除，实际 err=%v", err)
	}

	second := Purge(context.Background(), opts)
	for _, step := range second.Steps {
		if step.Status == PurgeFailed {
			t.Errorf("幂等 purge 不应失败：%s: %v", step.Name, step.Err)
		}
	}
	userStep := findStep(second, "用户 Axivow 文件（"+f.home+"）")
	if userStep == nil || userStep.Status != PurgeSkipped {
		t.Fatalf("第二次用户文件步骤应为 skipped: %+v", userStep)
	}
	if userStep = findStep(second, "删除机器级状态"); userStep == nil || userStep.Status != PurgeSkipped {
		t.Fatalf("第二次机器状态步骤应为 skipped: %+v", userStep)
	}
	if second.Failures() != 0 {
		t.Fatalf("第二次 purge failures = %d", second.Failures())
	}
}

func TestPurgeReportsPartialFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("以 root 运行时 chmod 无法制造删除失败")
	}
	f := newPurgeFixture(t)
	locked := filepath.Join(f.installDir, "locked")
	writeFile(t, filepath.Join(locked, "secret"), "x")
	if runtime.GOOS == "windows" {
		// Windows 不实现 Unix 权限位；改为持有未共享删除的文件句柄，使删除返回
		// sharing violation。
		held, err := os.OpenFile(filepath.Join(locked, "secret"), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
	} else {
		if err := os.Chmod(locked, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o700)
	}
	report := Purge(context.Background(), f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
	))
	installStep := findStep(report, "删除 Agent 二进制与安装目录")
	if installStep == nil || installStep.Status != PurgeFailed {
		t.Fatalf("安装目录删除失败必须报告 failed: %+v", installStep)
	}
	if report.Failures() == 0 {
		t.Fatal("Failures() 必须反映失败")
	}
	// 后续步骤继续执行：用户文件仍被清理。
	if _, err := os.Stat(filepath.Join(f.home, ".axivow", "events.jsonl")); !os.IsNotExist(err) {
		t.Fatal("后续用户文件清理不应被安装目录失败中断")
	}
}

func TestPurgeRunsWithCorruptConfigAndDefaultPaths(t *testing.T) {
	f := newPurgeFixture(t)
	if err := os.WriteFile(f.configPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 使用平台默认状态目录（加测试前缀），验证配置不可读时仍能清理。
	defaultState := platform.DefaultStateDir()
	if vol := filepath.VolumeName(defaultState); vol != "" {
		defaultState = strings.TrimPrefix(defaultState, vol)
	}
	defaultState = filepath.Join(f.prefix, strings.TrimPrefix(defaultState, string(filepath.Separator)))
	writeFile(t, filepath.Join(defaultState, "policy-cache.json"), "{}")
	writeFile(t, filepath.Join(defaultState, "identity", "agent_token"), "token")
	opts := PurgeOptions{
		Prefix:         f.prefix,
		ConfigPath:     f.configPath,
		Homes:          []string{f.home},
		ExePath:        filepath.Join(f.prefix, "opt", "axivow", "axivow-agent"),
		RemoveService:  func() error { return nil },
		RemoveHelpers:  func([]string) error { return nil },
		RestoreNetwork: func(context.Context) error { return nil },
	}
	report := Purge(context.Background(), opts)
	if report.Notice == "" {
		t.Fatal("未提供状态目录时应提示使用默认路径")
	}
	if report.Failures() != 0 {
		t.Fatalf("配置损坏不应阻断 purge: %+v", report.Steps)
	}
	// 默认状态目录在 Prefix 下被清理。
	if _, err := os.Stat(filepath.Join(defaultState, "policy-cache.json")); !os.IsNotExist(err) {
		t.Fatalf("默认状态目录未被清理: %v", err)
	}
	if _, err := os.Stat(f.configPath); !os.IsNotExist(err) {
		t.Fatalf("损坏配置文件未被删除: %v", err)
	}
}

func TestPurgeDryRunTouchesNothing(t *testing.T) {
	f := newPurgeFixture(t)
	opts := f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
	)
	opts.DryRun = true
	report := Purge(context.Background(), opts)
	if report.Failures() != 0 {
		t.Fatalf("dry-run 不应失败: %+v", report.Steps)
	}
	for _, path := range []string{
		filepath.Join(f.home, ".axivow", "events.jsonl"),
		f.exe,
		f.configPath,
		filepath.Join(f.stateDir, "identity", "agent_token"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("dry-run 不应删除 %s: %v", path, err)
		}
	}
	if verify := findStep(report, "校验卸载结果"); verify == nil || verify.Status != PurgeSkipped {
		t.Fatalf("dry-run 校验步骤应为 skipped: %+v", verify)
	}
}

func TestPurgeRestoreOrder(t *testing.T) {
	f := newPurgeFixture(t)
	var order []string
	record := func(name string) func() error {
		return func() error { order = append(order, name); return nil }
	}
	opts := f.options(
		record("service"),
		record("helpers"),
		record("network"),
	)
	opts.UninstallAdapters = func(string) error { order = append(order, "adapters"); return nil }
	Purge(context.Background(), opts)
	want := []string{"service", "network", "helpers", "adapters"}
	if len(order) != len(want) {
		t.Fatalf("调用顺序 = %v，期望 %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("调用顺序 = %v，期望 %v", order, want)
		}
	}
}

func TestPurgeKeepsUserAgentYAMLWithoutMarker(t *testing.T) {
	f := newPurgeFixture(t)
	if err := os.Remove(filepath.Join(f.home, ".axivow", ".axivow-managed.json")); err != nil {
		t.Fatal(err)
	}
	report := Purge(context.Background(), f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
	))
	if report.Failures() != 0 {
		t.Fatalf("purge 失败: %+v", report.Steps)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".axivow", "agent.yaml")); err != nil {
		t.Fatalf("无管理标记时 agent.yaml 必须保留: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".axivow", "events.jsonl")); !os.IsNotExist(err) {
		t.Fatal("其他 Axivow 自有文件仍应删除")
	}
}

func TestPurgeDryRunSkipsSideEffectSteps(t *testing.T) {
	f := newPurgeFixture(t)
	calls := map[string]int{}
	bump := func(name string) func() error {
		return func() error { calls[name]++; return nil }
	}
	opts := f.options(bump("service"), bump("helpers"), bump("network"))
	opts.UninstallAdapters = func(string) error { calls["adapters"]++; return nil }
	opts.DryRun = true
	report := Purge(context.Background(), opts)
	for name, count := range calls {
		if count != 0 {
			t.Fatalf("dry-run 不得调用 %s，实际 %d 次", name, count)
		}
	}
	for _, name := range []string{
		"停止并删除系统服务",
		"恢复主机网络（防火墙/DNS/代理/hosts）",
		"删除每用户 Helper 单元",
		"撤销产品集成（Hook/Mods/插件）",
	} {
		step := findStep(report, name)
		if step == nil {
			t.Fatalf("dry-run 报告缺少步骤 %q", name)
		}
		if step.Status != PurgeSkipped {
			t.Fatalf("%s 状态 = %s，期望 skipped", name, step.Status)
		}
		if len(step.Artifacts) == 0 || !strings.Contains(step.Artifacts[0], "dry-run 未执行") {
			t.Fatalf("%s 应说明 dry-run 未执行: %+v", name, step.Artifacts)
		}
	}
	if report.Failures() != 0 {
		t.Fatalf("dry-run failures = %d", report.Failures())
	}
}

func TestPurgeNonDryRunInvokesCallbacks(t *testing.T) {
	f := newPurgeFixture(t)
	calls := map[string]int{}
	bump := func(name string) func() error {
		return func() error { calls[name]++; return nil }
	}
	opts := f.options(bump("service"), bump("helpers"), bump("network"))
	opts.UninstallAdapters = func(string) error { calls["adapters"]++; return nil }
	Purge(context.Background(), opts)
	for _, name := range []string{"service", "helpers", "network", "adapters"} {
		if calls[name] != 1 {
			t.Fatalf("%s 调用次数 = %d，期望 1", name, calls[name])
		}
	}
}

func TestAdapterStepDoesNotDowngradeFileErrors(t *testing.T) {
	p := &purger{opts: PurgeOptions{Homes: []string{"/home/a"}}}
	p.opts.UninstallAdapters = func(string) error {
		return fmt.Errorf("read state: %w", os.ErrNotExist)
	}
	if step := p.adapterStep(); step.Status != PurgeFailed {
		t.Fatalf("文件读取失败不得降级为 skipped，实际 %+v", step)
	}
}

func TestUsePlatformInstallPurgeRequiresNonDryRun(t *testing.T) {
	p := &purger{opts: PurgeOptions{DryRun: true}}
	if p.usePlatformInstallPurge() {
		t.Fatal("dry-run 绝不能启用平台删除/重启登记路径")
	}
	p.opts.DryRun = false
	p.opts.Prefix = t.TempDir()
	if p.usePlatformInstallPurge() {
		t.Fatal("测试前缀下不应启用平台删除路径")
	}
}

func TestNetworkStepSkipsWhenNoStateFilesFound(t *testing.T) {
	f := newPurgeFixture(t)
	var gotDirs []string
	opts := f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
	)
	opts.RestoreNetwork = nil
	opts.RestoreNetworkDirs = func(_ context.Context, dirs []string) (bool, error) {
		gotDirs = append([]string(nil), dirs...)
		return false, nil
	}
	report := Purge(context.Background(), opts)
	step := findStep(report, "恢复主机网络（防火墙/DNS/代理/hosts）")
	if step == nil || step.Status != PurgeSkipped {
		t.Fatalf("未找到状态文件时必须报 skipped: %+v", step)
	}
	if len(step.Artifacts) == 0 || !strings.Contains(step.Artifacts[0], "未找到 egress 状态文件") {
		t.Fatalf("skipped 需说明原因: %+v", step.Artifacts)
	}
	foundCustom := false
	for _, dir := range gotDirs {
		if dir == f.stateDir {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("候选目录应包含显式 StateDir，实际 %v", gotDirs)
	}
}

func TestNetworkStepFindsCustomStateDir(t *testing.T) {
	f := newPurgeFixture(t)
	opts := f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
	)
	opts.RestoreNetwork = nil
	opts.RestoreNetworkDirs = func(_ context.Context, dirs []string) (bool, error) {
		for _, dir := range dirs {
			if dir == f.stateDir {
				return true, nil
			}
		}
		return false, nil
	}
	step := (&purger{opts: opts}).networkStep(context.Background())
	if step.Status != PurgeOK {
		t.Fatalf("找到自定义状态目录时应报 ok: %+v", step)
	}
}

func TestPurgeKeepsUnknownFilesInCustomStateDir(t *testing.T) {
	f := newPurgeFixture(t)
	unknown := filepath.Join(f.stateDir, "user-notes.txt")
	writeFile(t, unknown, "keep me")
	opts := f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return platform.ErrNotInstalled },
	)
	report := Purge(context.Background(), opts)
	if report.Failures() != 0 {
		t.Fatalf("未知文件不应导致失败: %+v", report.Steps)
	}
	if _, err := os.Stat(unknown); err != nil {
		t.Fatalf("自定义状态目录中的未知文件必须保留: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.stateDir, "policy-cache.json")); !os.IsNotExist(err) {
		t.Fatal("Axivow 自有缓存仍应删除")
	}
}

func TestPurgeRemovesKnownStateFilePatternsAndKeepsUnknown(t *testing.T) {
	f := newPurgeFixture(t)
	known := []string{
		filepath.Join(f.stateDir, "assets-snapshot-claude-code.json"),
		filepath.Join(f.stateDir, "agent-events.jsonl.lock"),
		filepath.Join(f.stateDir, "health.json"),
		filepath.Join(f.stateDir, "skill-upload-cache.json"),
		filepath.Join(f.stateDir, "session-risk.json"),
		filepath.Join(f.stateDir, "command-journal.json"),
		filepath.Join(f.stateDir, "mcp-tools.json"),
		filepath.Join(f.stateDir, "rulepack-session.json"),
	}
	for _, path := range known {
		writeFile(t, path, "{}")
	}
	unknown := filepath.Join(f.stateDir, "user-notes.txt")
	writeFile(t, unknown, "keep")
	report := Purge(context.Background(), f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return platform.ErrNotInstalled },
	))
	if report.Failures() != 0 {
		t.Fatalf("purge 失败: %+v", report.Steps)
	}
	for _, path := range known {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("已知状态文件未删除: %s (err=%v)", path, err)
		}
	}
	if _, err := os.Stat(unknown); err != nil {
		t.Fatalf("未知用户文件必须保留: %v", err)
	}
	if _, err := os.Stat(f.stateDir); err != nil {
		t.Fatalf("因未知文件保留的 stateDir 应存在: %v", err)
	}
	step := findStep(report, "删除机器级状态")
	if step == nil || step.Status != PurgeOK {
		t.Fatalf("机器状态步骤应为 ok: %+v", step)
	}
	foundNote := false
	for _, artifact := range step.Artifacts {
		if strings.Contains(artifact, "状态目录仍含未知文件") {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatalf("报告应说明目录因未知文件保留: %+v", step.Artifacts)
	}
}

func TestPurgeRemovesStateDirWhenOnlyKnownFiles(t *testing.T) {
	f := newPurgeFixture(t)
	writeFile(t, filepath.Join(f.stateDir, "assets-snapshot-codex.json"), "{}")
	writeFile(t, filepath.Join(f.stateDir, "agent-events.jsonl.lock"), "")
	report := Purge(context.Background(), f.options(
		func() error { return nil },
		func() error { return nil },
		func() error { return platform.ErrNotInstalled },
	))
	if report.Failures() != 0 {
		t.Fatalf("purge 失败: %+v", report.Steps)
	}
	if _, err := os.Stat(f.stateDir); !os.IsNotExist(err) {
		t.Fatalf("仅含已知文件时 stateDir 必须删除，实际 err=%v", err)
	}
}

func TestAdapterStepTreatsSentinelProductNotInstalledAsSkipped(t *testing.T) {
	p := &purger{opts: PurgeOptions{Homes: []string{"/home/a"}}}
	p.opts.UninstallAdapters = func(string) error {
		return fmt.Errorf("openclaw: OpenClaw CLI 未安装：%w", integration.ErrProductNotInstalled)
	}
	if step := p.adapterStep(); step.Status != PurgeSkipped {
		t.Fatalf("ErrProductNotInstalled 应为 skipped，实际 %+v", step)
	}
}

func TestAdapterStepTreatsMissingProductAsSkipped(t *testing.T) {
	p := &purger{opts: PurgeOptions{Homes: []string{"/home/a"}}}
	p.opts.UninstallAdapters = func(string) error {
		return fmt.Errorf("openclaw: %w", exec.ErrNotFound)
	}
	step := p.adapterStep()
	if step.Status != PurgeSkipped {
		t.Fatalf("产品 CLI 不存在应为 skipped，实际 %+v", step)
	}
}

func TestAdapterStepTreatsExit127AsSkipped(t *testing.T) {
	p := &purger{opts: PurgeOptions{Homes: []string{"/home/a"}}}
	p.opts.UninstallAdapters = func(string) error {
		return exec.Command("sh", "-c", "exit 127").Run()
	}
	if step := p.adapterStep(); step.Status != PurgeSkipped {
		t.Fatalf("exit 127 应为 skipped，实际 %+v", step)
	}
}

func TestAdapterStepMixedSuccessAndMissingIsOK(t *testing.T) {
	p := &purger{opts: PurgeOptions{Homes: []string{"/home/a", "/home/b"}}}
	p.opts.UninstallAdapters = func(home string) error {
		if home == "/home/a" {
			return nil
		}
		return fmt.Errorf("openclaw: %w", exec.ErrNotFound)
	}
	if step := p.adapterStep(); step.Status != PurgeOK {
		t.Fatalf("有成功项时应为 ok，实际 %+v", step)
	}
}

func TestAdapterStepRealErrorFails(t *testing.T) {
	p := &purger{opts: PurgeOptions{Homes: []string{"/home/a"}}}
	p.opts.UninstallAdapters = func(string) error { return errors.New("permission denied") }
	if step := p.adapterStep(); step.Status != PurgeFailed {
		t.Fatalf("真实错误应为 failed，实际 %+v", step)
	}
}

func TestPurgeUserFilesDryRun(t *testing.T) {
	f := newPurgeFixture(t)
	steps := PurgeUserFiles(f.home, true)
	if len(steps) != 1 || steps[0].Status != PurgeOK {
		t.Fatalf("dry-run 用户文件步骤 = %+v", steps)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".axivow", "events.jsonl")); err != nil {
		t.Fatal("dry-run 不应删除文件")
	}
}

func findStep(report PurgeReport, name string) *PurgeStepResult {
	for i := range report.Steps {
		if report.Steps[i].Name == name {
			return &report.Steps[i]
		}
	}
	return nil
}

func TestPurgeUserFilesRemovesAxivowOwnedRuntimeArtifacts(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(filepath.Join(base, "openclaw-plugin"), 0o700); err != nil {
		t.Fatal(err)
	}
	owned := []string{
		"events.jsonl.1",
		"events.jsonl.lock",
		"helper.lock",
		"agent.yaml.axivow.20261206T000000.bak",
		"agent.yaml.bak-20261205",
		"cursor-integration.json",
		"openclaw-config-backup.json",
		".openclaw-set-1.json",
	}
	for _, name := range owned {
		writeFile(t, filepath.Join(base, name), "{}")
	}
	unknown := filepath.Join(base, "user-notes.txt")
	writeFile(t, unknown, "keep")

	steps := PurgeUserFiles(home, false)
	if len(steps) != 1 || steps[0].Status != PurgeOK {
		t.Fatalf("用户文件步骤 = %+v", steps)
	}
	for _, name := range owned {
		if _, err := os.Lstat(filepath.Join(base, name)); !os.IsNotExist(err) {
			t.Errorf("Axivow 自有文件未删除: %s (err=%v)", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(base, "openclaw-plugin")); !os.IsNotExist(err) {
		t.Errorf("openclaw-plugin 目录未删除: %v", err)
	}
	if _, err := os.Stat(unknown); err != nil {
		t.Fatalf("未知用户文件必须保留: %v", err)
	}
}

func TestPurgeUserFilesRemovesEmptyStateDir(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".axivow")
	writeFile(t, filepath.Join(base, ".axivow-managed.json"), "{}")
	writeFile(t, filepath.Join(base, "events.jsonl.lock"), "")
	if steps := PurgeUserFiles(home, false); steps[0].Status != PurgeOK {
		t.Fatalf("用户文件步骤 = %+v", steps)
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("仅含 Axivow 文件时 .axivow 目录应删除: %v", err)
	}
}
