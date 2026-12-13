package deepseekharness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type dshCall struct {
	args []string
}

func stubInstallEnvironment(t *testing.T) (*[]dshCall, string) {
	return stubInstallEnvironmentCapture(t, nil)
}

// stubInstallEnvironmentCapture 与 stubInstallEnvironment 相同，并可记录
// resolveBinary 收到的 home，用于断言 CLI 探测使用的是用户 home。
func stubInstallEnvironmentCapture(t *testing.T, resolvedHome *string) (*[]dshCall, string) {
	t.Helper()
	stubVersion(t, MinSupportedVersion, "")
	previousBinary := resolveBinary
	resolveBinary = func(home, _ string) (string, string) {
		if resolvedHome != nil {
			*resolvedHome = home
		}
		return filepath.Join("fake", "dsh"), ""
	}
	t.Cleanup(func() { resolveBinary = previousBinary })

	calls := &[]dshCall{}
	previousRun := runDSH
	runDSH = func(_ context.Context, _ string, harnessHome string, args ...string) ([]byte, error) {
		*calls = append(*calls, dshCall{args: args})
		profile := ""
		command := ""
		for i, arg := range args {
			if arg == "--profile" && i+1 < len(args) {
				profile = args[i+1]
			}
		}
		for _, arg := range args {
			if arg == "add" || arg == "remove" {
				command = arg
			}
		}
		bundleDir := filepath.Join(harnessHome, "profiles", profile, "node_modules", filepath.FromSlash(AxivowBundleName))
		manifestPath := filepath.Join(harnessHome, "profiles", profile, "package.json")
		switch command {
		case "add":
			if err := updateBundles(manifestPath, true); err != nil {
				return nil, err
			}
			if err := os.MkdirAll(bundleDir, 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(bundleDir, "package.json"), []byte(`{"name":"`+AxivowBundleName+`","version":"0.2.0"}`), 0o644); err != nil {
				return nil, err
			}
			bridgeData := `{"bundleName":"` + AxivowBundleName + `","profile":"` + profile + `"}`
			if err := os.WriteFile(filepath.Join(bundleDir, "bridge.json"), []byte(bridgeData), 0o600); err != nil {
				return nil, err
			}
			for _, name := range []string{"index.js", "session.js", "inventory.js", "control.js"} {
				if err := os.WriteFile(filepath.Join(bundleDir, name), []byte("export {};\n"), 0o644); err != nil {
					return nil, err
				}
			}
		case "remove":
			if err := updateBundles(manifestPath, false); err != nil {
				return nil, err
			}
			if err := os.RemoveAll(bundleDir); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	t.Cleanup(func() { runDSH = previousRun })
	return calls, filepath.Join("fake", "dsh")
}

// updateBundles mimics `dsh plugin add/remove` selecting or deselecting the
// bundle in the profile manifest.
func updateBundles(path string, add bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	dsh, _ := manifest["dsh"].(map[string]any)
	if dsh == nil {
		dsh = map[string]any{}
		manifest["dsh"] = dsh
	}
	profile, _ := dsh["profile"].(map[string]any)
	if profile == nil {
		profile = map[string]any{}
		dsh["profile"] = profile
	}
	var bundles []any
	if existing, ok := profile["bundles"].([]any); ok {
		bundles = existing
	}
	if add {
		found := false
		for _, item := range bundles {
			if item == AxivowBundleName {
				found = true
			}
		}
		if !found {
			bundles = append(bundles, AxivowBundleName)
		}
	} else {
		kept := bundles[:0]
		for _, item := range bundles {
			if item != AxivowBundleName {
				kept = append(kept, item)
			}
		}
		bundles = kept
	}
	profile["bundles"] = bundles
	data, err = json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func TestInstallWritesBundleAndRegistersProfile(t *testing.T) {
	calls, _ := stubInstallEnvironment(t)
	home := t.TempDir()
	profileDir := filepath.Join(home, ".dsh", "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"web"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", "deepseek-harness-integration.json")
	cfg := InstallConfig{
		HarnessHome:        filepath.Join(home, ".dsh"),
		Profile:            "web",
		AgentBinary:        "/opt/axivow/axivow-agent",
		AxivowConfigPath:   "/opt/axivow/agent.yaml",
		ProductStatePath:   statePath,
		HelperStatePath:    "/tmp/helper.json",
		HookTimeoutSeconds: 5,
		FailClosed:         true,
		MaxObserveInflight: 8,
	}
	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}

	bundleDir := BundleDirFor(statePath)
	for _, name := range []string{"package.json", "index.js", "session.js", "inventory.js", "control.js", "cordis.patch.yml", "bridge.json"} {
		if _, err := os.Stat(filepath.Join(bundleDir, name)); err != nil {
			t.Fatalf("bundle 缺少 %s: %v", name, err)
		}
	}
	bridgeData, err := os.ReadFile(filepath.Join(bundleDir, "bridge.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bridge bridgeFile
	if err := json.Unmarshal(bridgeData, &bridge); err != nil {
		t.Fatal(err)
	}
	if !bridge.FailClosed || bridge.TimeoutMS != 5000 || bridge.HelperStatePath != "/tmp/helper.json" {
		t.Fatalf("bridge = %+v", bridge)
	}
	// 新安装必须同时打开运行时目录观察；旧 bundle 没有该开关时保持关闭。
	if !bridge.InventoryEnabled {
		t.Fatalf("bridge.inventoryEnabled = false, want true: %+v", bridge)
	}
	if bridge.BundleName != AxivowBundleName || bridge.Profile != "web" {
		t.Fatalf("bridge = %+v", bridge)
	}

	state, err := ReadIntegrationState(statePath)
	if err != nil || state == nil {
		t.Fatalf("state: %v", err)
	}
	if state.Mode != "bundle" || state.Profile != "web" || state.BundleDir != bundleDir {
		t.Fatalf("state = %+v", state)
	}

	if len(*calls) != 1 {
		t.Fatalf("dsh calls = %+v", *calls)
	}
	args := strings.Join((*calls)[0].args, " ")
	if !strings.Contains(args, "plugin --profile web add ") {
		t.Fatalf("dsh args = %q", args)
	}
}

// TestInstallResolvesBinaryAgainstUserHome：CLI 探测必须使用 OS 用户 home，
// 而不是 DSH_HOME 数据目录；两者不同时才能覆盖 PATH/%APPDATA% 分支。
func TestInstallResolvesBinaryAgainstUserHome(t *testing.T) {
	var gotHome string
	stubInstallEnvironmentCapture(t, &gotHome)

	harnessHome := filepath.Join(t.TempDir(), "dsh-data")
	profileDir := filepath.Join(harnessHome, "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"web"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	userHome := filepath.Join(t.TempDir(), "user-home")
	err := Install(context.Background(), InstallConfig{
		HarnessHome:      harnessHome,
		UserHome:         userHome,
		Profile:          "web",
		ProductStatePath: filepath.Join(t.TempDir(), "state", "deepseek-harness-integration.json"),
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if gotHome != userHome {
		t.Fatalf("CLI 探测 home = %q，期望用户 home %q", gotHome, userHome)
	}
}

func TestInstallRejectsUninitializedProfile(t *testing.T) {
	stubInstallEnvironment(t)
	harnessHome := filepath.Join(t.TempDir(), ".dsh")
	if err := os.MkdirAll(filepath.Join(harnessHome, "profiles", "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := Install(context.Background(), InstallConfig{
		HarnessHome:      harnessHome,
		Profile:          "web",
		ProductStatePath: filepath.Join(t.TempDir(), "state.json"),
	})
	if err == nil || !strings.Contains(err.Error(), "未初始化") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallRejectsMissingHarnessHome(t *testing.T) {
	stubInstallEnvironment(t)
	err := Install(context.Background(), InstallConfig{
		HarnessHome:      filepath.Join(t.TempDir(), "absent"),
		Profile:          "web",
		ProductStatePath: filepath.Join(t.TempDir(), "state.json"),
	})
	if err == nil || !strings.Contains(err.Error(), "home 不存在") {
		t.Fatalf("err = %v", err)
	}
}

func TestUninstallKeepsBundleWhenProfileUnreadable(t *testing.T) {
	stubInstallEnvironment(t)
	home := t.TempDir()
	profileDir := filepath.Join(home, ".dsh", "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(profileDir, "package.json")
	if err := os.WriteFile(manifestPath, []byte(`{"name":"web"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", "deepseek-harness-integration.json")
	cfg := InstallConfig{HarnessHome: filepath.Join(home, ".dsh"), Profile: "web", ProductStatePath: statePath}
	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := os.WriteFile(manifestPath, []byte(`{broken`), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Uninstall(context.Background(), InstallConfig{HarnessHome: cfg.HarnessHome, ProductStatePath: statePath})
	if err == nil || !strings.Contains(err.Error(), "无法确认") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(BundleDirFor(statePath)); statErr != nil {
		t.Fatalf("bundle 目录不应被删除: %v", statErr)
	}
}

func TestUninstallUsesRecordedProfileOverConfig(t *testing.T) {
	calls, _ := stubInstallEnvironment(t)
	home := t.TempDir()
	profileDir := filepath.Join(home, ".dsh", "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"web"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", "deepseek-harness-integration.json")
	if err := Install(context.Background(), InstallConfig{
		HarnessHome: filepath.Join(home, ".dsh"), Profile: "web", ProductStatePath: statePath,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	// Configuration now says headless, but the recorded install owns web.
	if err := Uninstall(context.Background(), InstallConfig{
		HarnessHome: filepath.Join(home, ".dsh"), Profile: "headless", ProductStatePath: statePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	last := (*calls)[len(*calls)-1]
	joined := strings.Join(last.args, " ")
	if !strings.Contains(joined, "--profile web remove") {
		t.Fatalf("uninstall used the wrong profile: %q", joined)
	}
}

func TestFindInstalledStateFiltersHomeAndProfile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, home, profile, mode string) {
		t.Helper()
		state := integrationState{
			Product: productID, HarnessHome: home, Profile: profile,
			BundleDir: filepath.Join(dir, name+"-bundle"), Mode: mode,
		}
		if err := writeIntegrationState(filepath.Join(dir, name), state); err != nil {
			t.Fatal(err)
		}
	}
	write(productID+"-a.json", "/home/a", "web", "bundle")
	write(productID+"-b.json", "/home/b", "web", "bundle")
	// An unfinished registration is still cleanable.
	write(productID+"-d.json", "/home/c", "web", "registering")
	if state, _, err := FindInstalledState(dir, "/home/c", ""); err != nil || state == nil || state.Mode != "registering" {
		t.Fatalf("registering state not found: state=%+v err=%v", state, err)
	}

	state, path, err := FindInstalledState(dir, "/home/a", "")
	if err != nil || state == nil || state.HarnessHome != "/home/a" || path == "" {
		t.Fatalf("state=%+v path=%q err=%v", state, path, err)
	}
	if state, _, err := FindInstalledState(dir, "/home/a", "headless"); err != nil || state != nil {
		t.Fatalf("state=%+v err=%v", state, err)
	}

	write(productID+"-c.json", "/home/a", "headless", "bundle")
	if _, _, err := FindInstalledState(dir, "/home/a", ""); err == nil {
		t.Fatal("two installations for one home must be reported as ambiguous")
	}
	if state, _, err := FindInstalledState(dir, "/home/a", "headless"); err != nil || state == nil || state.Profile != "headless" {
		t.Fatalf("state=%+v err=%v", state, err)
	}

	// A failed install must not make a live bundle ambiguous: the completed
	// installation wins over the unfinished registration.
	write(productID+"-e.json", "/home/e", "web", "bundle")
	write(productID+"-f.json", "/home/e", "headless", "registering")
	if state, _, err := FindInstalledState(dir, "/home/e", ""); err != nil || state == nil || state.Mode != "bundle" {
		t.Fatalf("live bundle should win: state=%+v err=%v", state, err)
	}
	write(productID+"-g.json", "/home/g", "web", "registering")
	write(productID+"-h.json", "/home/g", "headless", "registering")
	if _, _, err := FindInstalledState(dir, "/home/g", ""); err == nil {
		t.Fatal("two unfinished registrations must be reported as ambiguous")
	}
}

func TestUninstallFindsRecordedStateAfterProfileChange(t *testing.T) {
	calls, _ := stubInstallEnvironment(t)
	home := t.TempDir()
	harnessHome := filepath.Join(home, ".dsh")
	profileDir := filepath.Join(harnessHome, "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"web"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	webState := StatePathFor(stateDir, harnessHome, "web")
	if err := Install(context.Background(), InstallConfig{
		HarnessHome: harnessHome, Profile: "web", ProductStatePath: webState,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	// The operator changed the configured profile: Paths now yields the
	// headless marker, which does not exist. Uninstall must follow the recorded
	// installation instead of silently doing nothing.
	headlessState := StatePathFor(stateDir, harnessHome, "headless")
	if err := Uninstall(context.Background(), InstallConfig{
		HarnessHome: harnessHome, Profile: "headless", ProductStatePath: headlessState,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(webState); !os.IsNotExist(err) {
		t.Fatalf("recorded state still present: %v", err)
	}
	last := (*calls)[len(*calls)-1]
	if !strings.Contains(strings.Join(last.args, " "), "--profile web remove") {
		t.Fatalf("uninstall used the wrong profile: %v", last.args)
	}
}

func TestUninstallRefusesCorruptState(t *testing.T) {
	stubInstallEnvironment(t)
	statePath := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(statePath, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Uninstall(context.Background(), InstallConfig{ProductStatePath: statePath})
	if err == nil || !strings.Contains(err.Error(), "无法读取") {
		t.Fatalf("err = %v", err)
	}
}

func TestUninstallRefusesBundleOutsideStateDir(t *testing.T) {
	stubInstallEnvironment(t)
	stateDir := t.TempDir()
	outside := t.TempDir()
	outsideBundle := filepath.Join(outside, "victim")
	if err := os.MkdirAll(outsideBundle, 0o755); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(stateDir, "state.json")
	state := `{"product":"deepseek-harness","bundle_dir":` + strconv.Quote(outsideBundle) + `,"profile":"web","harness_home":` + strconv.Quote(outside) + `,"mode":"bundle"}`
	if err := os.WriteFile(statePath, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Uninstall(context.Background(), InstallConfig{ProductStatePath: statePath})
	if err == nil || !strings.Contains(err.Error(), "拒绝删除") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(outsideBundle); statErr != nil {
		t.Fatalf("outside directory was deleted: %v", statErr)
	}
}

func TestInstallKeepsPreviousStateWhenAddFails(t *testing.T) {
	stubInstallEnvironment(t)
	home := t.TempDir()
	profileDir := filepath.Join(home, ".dsh", "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"web"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", "deepseek-harness-integration.json")
	cfg := InstallConfig{HarnessHome: filepath.Join(home, ".dsh"), Profile: "web", ProductStatePath: statePath}
	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}

	previousRun := runDSH
	runDSH = func(context.Context, string, string, ...string) ([]byte, error) {
		return nil, errors.New("simulated pnpm failure")
	}
	t.Cleanup(func() { runDSH = previousRun })
	if err := Install(context.Background(), cfg); err == nil {
		t.Fatal("expected reinstall failure")
	}
	state, err := ReadIntegrationState(statePath)
	if err != nil || state == nil {
		t.Fatalf("previous state lost: %v", err)
	}
	if state.Mode != "bundle" {
		t.Fatalf("state = %+v", state)
	}
}

func TestUninstallRemovesBundleAndState(t *testing.T) {
	calls, _ := stubInstallEnvironment(t)
	home := t.TempDir()
	profileDir := filepath.Join(home, ".dsh", "profiles", "web")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"web","dsh":{"profile":{"bundles":["` + AxivowBundleName + `"]}}}`
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", "deepseek-harness-integration.json")
	cfg := InstallConfig{
		HarnessHome:      filepath.Join(home, ".dsh"),
		Profile:          "web",
		ProductStatePath: statePath,
	}
	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := Uninstall(context.Background(), InstallConfig{HarnessHome: cfg.HarnessHome, ProductStatePath: statePath}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(BundleDirFor(statePath)); !os.IsNotExist(err) {
		t.Fatalf("bundle dir still present: %v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state still present: %v", err)
	}
	last := (*calls)[len(*calls)-1]
	if !strings.Contains(strings.Join(last.args, " "), "remove "+AxivowBundleName) {
		t.Fatalf("last call = %v", last.args)
	}
}
