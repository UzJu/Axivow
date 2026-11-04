package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
)

type harnessFixture struct {
	harnessHome string
	profileDir  string
	bundleDir   string
	stateDir    string
	statePath   string
}

func newHarnessFixture(t *testing.T) harnessFixture {
	t.Helper()
	root := t.TempDir()
	harnessHome := filepath.Join(root, ".dsh")
	profileDir := filepath.Join(harnessHome, "profiles", "web")
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(deepseekharness.AxivowBundleName))
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"web","dsh":{"profile":{"bundles":["`+deepseekharness.AxivowBundleName+`"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "package.json"), []byte(`{"name":"`+deepseekharness.AxivowBundleName+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// 每个被 import 的模块都必须存在，否则 BundleResolved 拒绝该安装。
	for _, name := range []string{"index.js", "session.js", "inventory.js", "control.js"} {
		if err := os.WriteFile(filepath.Join(bundleDir, name), []byte("export {};\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bridge := `{"bundleName":"` + deepseekharness.AxivowBundleName + `","profile":"web"}`
	if err := os.WriteFile(filepath.Join(bundleDir, "bridge.json"), []byte(bridge), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	statePath := deepseekharness.StatePathFor(stateDir, harnessHome, "web")
	state := map[string]any{
		"product":      "deepseek-harness",
		"bundle_name":  deepseekharness.AxivowBundleName,
		"bundle_dir":   bundleDir,
		"harness_home": harnessHome,
		"profile":      "web",
		"profile_dir":  profileDir,
		"mode":         "bundle",
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return harnessFixture{harnessHome: harnessHome, profileDir: profileDir, bundleDir: bundleDir, stateDir: stateDir, statePath: statePath}
}

func gateInput(t *testing.T, f harnessFixture) HookGateInput {
	t.Helper()
	return HookGateInput{
		Home:       f.harnessHome,
		EventName:  "tools/pre-execute",
		SpoolPath:  filepath.Join(t.TempDir(), "events.jsonl"),
		StateDir:   f.stateDir,
		InstanceID: "instance-1",
	}
}

func configuredHarness(f harnessFixture, enabled bool) *DeepSeekHarness {
	h := NewDeepSeekHarness()
	h.Configure(DeepSeekHarnessSettings{
		Enabled: enabled,
		Home:    f.harnessHome,
		Profile: "web",
	})
	return h
}

func TestDeepSeekHarnessHookGateAllowsInstalledBundle(t *testing.T) {
	f := newHarnessFixture(t)
	allowed, reason := configuredHarness(f, true).HookAllowed(gateInput(t, f))
	if !allowed {
		t.Fatalf("allowed = false: %s", reason)
	}
}

func TestDeepSeekHarnessHookGateLetsDisabledReachHandler(t *testing.T) {
	f := newHarnessFixture(t)
	// Disabled must reach the adapter so it can answer an explicit allow; an
	// empty gate answer would let fail_closed deny a switched-off integration.
	allowed, reason := configuredHarness(f, false).HookAllowed(gateInput(t, f))
	if !allowed {
		t.Fatalf("allowed=false reason=%q", reason)
	}
}

func TestDeepSeekHarnessHookGateLetsDisabledUninstalledReachHandler(t *testing.T) {
	f := newHarnessFixture(t)
	if err := os.Remove(f.statePath); err != nil {
		t.Fatal(err)
	}
	allowed, reason := configuredHarness(f, false).HookAllowed(gateInput(t, f))
	if !allowed {
		t.Fatalf("disabled integration must be answered with an explicit allow: %q", reason)
	}
}

func TestDeepSeekHarnessHookGateRefusesMissingStateDir(t *testing.T) {
	f := newHarnessFixture(t)
	in := gateInput(t, f)
	in.StateDir = ""
	allowed, reason := configuredHarness(f, true).HookAllowed(in)
	if allowed || !strings.Contains(reason, "状态目录") {
		t.Fatalf("allowed=%v reason=%q", allowed, reason)
	}
}

func TestDeepSeekHarnessHookGateRefusesMissingState(t *testing.T) {
	f := newHarnessFixture(t)
	if err := os.Remove(f.statePath); err != nil {
		t.Fatal(err)
	}
	allowed, reason := configuredHarness(f, true).HookAllowed(gateInput(t, f))
	if allowed || !strings.Contains(reason, "未安装") {
		t.Fatalf("allowed=%v reason=%q", allowed, reason)
	}
}

func TestDeepSeekHarnessHookGateRefusesRegisteringMode(t *testing.T) {
	f := newHarnessFixture(t)
	state, err := os.ReadFile(f.statePath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(state, &parsed); err != nil {
		t.Fatal(err)
	}
	parsed["mode"] = "registering"
	data, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	allowed, reason := configuredHarness(f, true).HookAllowed(gateInput(t, f))
	if allowed || !strings.Contains(reason, "未完成注册") {
		t.Fatalf("allowed=%v reason=%q", allowed, reason)
	}
}

func TestDeepSeekHarnessHookGateRefusesIncompleteBundle(t *testing.T) {
	f := newHarnessFixture(t)
	if err := os.Remove(filepath.Join(f.bundleDir, "bridge.json")); err != nil {
		t.Fatal(err)
	}
	allowed, reason := configuredHarness(f, true).HookAllowed(gateInput(t, f))
	if allowed || !strings.Contains(reason, "完整") {
		t.Fatalf("allowed=%v reason=%q", allowed, reason)
	}
}

func TestDeepSeekHarnessHookGateFallsBackToRecordedProfile(t *testing.T) {
	f := newHarnessFixture(t)
	// Configuration says headless while the only recorded install is web. The
	// gate follows the recorded install so the CLI fallback keeps matching the
	// bundle that is actually registered.
	h := NewDeepSeekHarness()
	h.Configure(DeepSeekHarnessSettings{Enabled: true, Home: f.harnessHome, Profile: "headless"})
	allowed, reason := h.HookAllowed(gateInput(t, f))
	if !allowed {
		t.Fatalf("allowed=false reason=%q", reason)
	}
}

func TestDeepSeekHarnessHookGateRefusesAmbiguousInstallations(t *testing.T) {
	f := newHarnessFixture(t)
	// A second recorded installation makes the fallback ambiguous.
	second := filepath.Join(f.stateDir, "deepseek-harness-second.json")
	state := map[string]any{
		"product":      "deepseek-harness",
		"bundle_dir":   f.bundleDir,
		"harness_home": f.harnessHome,
		"profile":      "headless",
		"profile_dir":  f.profileDir,
		"mode":         "bundle",
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, data, 0o600); err != nil {
		t.Fatal(err)
	}
	h := NewDeepSeekHarness()
	h.Configure(DeepSeekHarnessSettings{Enabled: true, Home: f.harnessHome, Profile: "absent"})
	allowed, reason := h.HookAllowed(gateInput(t, f))
	if allowed || !strings.Contains(reason, "多个") {
		t.Fatalf("allowed=%v reason=%q", allowed, reason)
	}
}
