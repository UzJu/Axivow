package deepseekharness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// stubVersion replaces the CLI probe so tests never execute a host install.
func stubVersion(t *testing.T, version, reason string) {
	t.Helper()
	previous := detectVersion
	detectVersion = func(string, string) (string, string) { return version, reason }
	t.Cleanup(func() { detectVersion = previous })
}

// writeProfile creates a Harness profile with an optional Axivow bundle.
func writeProfile(t *testing.T, home, profile string, selected, resolved bool) string {
	t.Helper()
	profileDir := filepath.Join(home, ".dsh", "profiles", profile)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bundles := "[]"
	if selected {
		bundles = `["` + AxivowBundleName + `"]`
	}
	manifest := `{"name":"` + profile + `","dsh":{"profile":{"bundles":` + bundles + `}}}`
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if resolved {
		bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(AxivowBundleName))
		if err := os.MkdirAll(bundleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundleDir, "package.json"), []byte(`{"name":"`+AxivowBundleName+`","version":"0.2.0"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"index.js", "session.js", "inventory.js", "control.js"} {
			if err := os.WriteFile(filepath.Join(bundleDir, name), []byte("export {};\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		bridgeData := fmt.Sprintf(`{"bundleName":%q,"profile":%q}`, AxivowBundleName, profile)
		if err := os.WriteFile(filepath.Join(bundleDir, "bridge.json"), []byte(bridgeData), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return profileDir
}

func capabilityByName(caps []adapter.Capability, name string) (adapter.Capability, bool) {
	for _, c := range caps {
		if c.Name == name {
			return c, true
		}
	}
	return adapter.Capability{}, false
}

func TestGateStateOK(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	writeProfile(t, home, "web", true, true)
	report := New().GateState(home)
	if report.State != "ok" || !report.Selected || !report.BundleResolved {
		t.Fatalf("report = %+v", report)
	}
}

func TestGateStateNotSelected(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	writeProfile(t, home, "web", false, false)
	report := New().GateState(home)
	if report.State != "not_selected" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestGateStateBundleMissing(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	writeProfile(t, home, "web", true, false)
	report := New().GateState(home)
	if report.State != "bundle_incomplete" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestGateStateRequiresBridgeConfiguration(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	profileDir := writeProfile(t, home, "web", true, false)
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(AxivowBundleName))
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// package.json alone is not a working installation: the packer may omit
	// bridge.json, which leaves the plugin without helper/CLI configuration.
	if err := os.WriteFile(filepath.Join(bundleDir, "package.json"), []byte(`{"name":"`+AxivowBundleName+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if report := New().GateState(home); report.State != "bundle_incomplete" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestGateStateRequiresImportedModules(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	profileDir := writeProfile(t, home, "web", true, true)
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(AxivowBundleName))
	// 删除被 import 的模块后，即使 manifest 与 bridge.json 都在，也不能算
	// 可加载的安装。
	if err := os.Remove(filepath.Join(bundleDir, "session.js")); err != nil {
		t.Fatal(err)
	}
	if report := New().GateState(home); report.State != "bundle_incomplete" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestGateStateRejectsForeignProfileBridge(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	profileDir := writeProfile(t, home, "web", true, true)
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(AxivowBundleName))
	if err := os.WriteFile(filepath.Join(bundleDir, "bridge.json"), []byte(`{"bundleName":"`+AxivowBundleName+`","profile":"headless"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if report := New().GateState(home); report.State != "bundle_incomplete" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestGateStateUnknownVersionStillResolvesProfile(t *testing.T) {
	stubVersion(t, "0.2.2-alpha.3", "")
	home := t.TempDir()
	writeProfile(t, home, "web", true, true)
	report := New().GateState(home)
	if report.State != "ok" || report.VersionState != adapter.CapabilityUnknown {
		t.Fatalf("report = %+v", report)
	}
	caps := New().Capabilities(home)
	observe, _ := capabilityByName(caps, "hook:observe:tool/call")
	if observe.State != adapter.CapabilityUnknown {
		t.Fatalf("observe state = %q", observe.State)
	}
	if strings.Contains(observe.Reason, "未选择") {
		t.Fatalf("reason = %q", observe.Reason)
	}
}

func TestGateStateProfileMissing(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	report := New().GateState(home)
	if report.State != "profile_missing" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestProfileReadFailureIsInstallationDiagnosticOnly(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	a := New()
	if err := os.MkdirAll(ProfileDir(a.HarnessHome(home), a.Profile()), 0700); err != nil {
		t.Fatal(err)
	}
	var installationReason string
	for _, capability := range a.Capabilities(home) {
		if capability.Name == "hook:install" {
			installationReason = capability.Reason
		}
		if (strings.HasPrefix(capability.Name, "hook:observe:") || strings.HasPrefix(capability.Name, "hook:sync:")) &&
			strings.Contains(capability.Reason, "package.json") {
			t.Fatalf("profile diagnostic leaked into %s: %s", capability.Name, capability.Reason)
		}
	}
	if !strings.Contains(installationReason, "package.json") {
		t.Fatalf("missing installation diagnosis: %q", installationReason)
	}
}

func TestGateStateUnsupportedVersion(t *testing.T) {
	stubVersion(t, "0.2.1", "")
	home := t.TempDir()
	writeProfile(t, home, "web", true, true)
	report := New().GateState(home)
	if report.State != "unsupported_version" {
		t.Fatalf("state = %q", report.State)
	}
}

func TestCapabilitiesObserveSupportedSyncPendingReview(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	writeProfile(t, home, "web", true, true)
	caps := New().Capabilities(home)

	observe, ok := capabilityByName(caps, "hook:observe:tool/call")
	if !ok || observe.State != adapter.CapabilitySupported {
		t.Fatalf("observe capability = %+v (found=%v)", observe, ok)
	}
	syncCap, ok := capabilityByName(caps, "hook:sync:tools/pre-execute")
	if !ok || syncCap.State != adapter.CapabilityPendingReview {
		t.Fatalf("sync capability = %+v (found=%v)", syncCap, ok)
	}
	for _, action := range syncCap.Actions {
		if action == "redact" {
			t.Fatal("DeepSeek Harness must not declare redact")
		}
	}
}

func TestCapabilitiesUnsupportedWhenNotSelected(t *testing.T) {
	stubVersion(t, MinSupportedVersion, "")
	home := t.TempDir()
	writeProfile(t, home, "web", false, false)
	caps := New().Capabilities(home)
	observe, _ := capabilityByName(caps, "hook:observe:tool/call")
	if observe.State != adapter.CapabilityUnsupported {
		t.Fatalf("observe state = %q", observe.State)
	}
	if !strings.Contains(observe.Reason, AxivowBundleName) {
		t.Fatalf("reason = %q", observe.Reason)
	}
}
