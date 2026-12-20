package openclaw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type callRecorder struct {
	inner *fakeCLI
	calls []string
}

func (r *callRecorder) run(ctx context.Context, exe, home, configPath string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, strings.Join(args, " "))
	return r.inner.run(ctx, exe, home, configPath, args...)
}

func (r *callRecorder) reset() { r.calls = nil }

func (r *callRecorder) sawWrite() bool {
	for _, call := range r.calls {
		for _, verb := range []string{"patch", "set", "unset"} {
			for _, field := range strings.Fields(call) {
				if field == verb {
					return true
				}
			}
		}
	}
	return false
}

type steadyFixture struct {
	t            *testing.T
	cfg          InstallConfig
	settingsPath string
	statePath    string
	pluginDir    string
	binPath      string
	fake         *fakeCLI
	cli          *callRecorder
	version      *string
	versionCalls *int
}

func openclawSettings(pluginDir string, conversationAccess bool) map[string]any {
	entry := map[string]any{"enabled": true}
	if conversationAccess {
		entry["hooks"] = map[string]any{"allowConversationAccess": true}
	}
	return map[string]any{
		"plugins": map[string]any{
			"enabled": true,
			"allow":   []any{"other", AxivowPluginID},
			"load":    map[string]any{"paths": []any{"/old/plugins", pluginDir}},
			"entries": map[string]any{AxivowPluginID: entry},
		},
	}
}

func writeSettingsFile(t *testing.T, path string, settings map[string]any) {
	t.Helper()
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newSteadyFixture(t *testing.T, version string) *steadyFixture {
	t.Helper()
	home := t.TempDir()
	settings := filepath.Join(home, ".openclaw", "openclaw.json")
	statePath := filepath.Join(t.TempDir(), "state", "openclaw-integration.json")
	pluginDir := pluginDirFor(statePath)
	writeSettingsFile(t, settings, openclawSettings(pluginDir, supportsConversationAccess(version)))
	binPath := filepath.Join(home, "openclaw-cli")
	if err := os.WriteFile(binPath, []byte("openclaw-binary-"+version), 0o700); err != nil {
		t.Fatal(err)
	}

	fake := &fakeCLI{allow: []string{"other", AxivowPluginID}, loadPaths: []string{"/old/plugins", pluginDir}}
	rec := &callRecorder{inner: fake}
	ver := version
	versionCalls := new(int)
	oldRunner, oldBinary, oldVersion := runOpenClawCLI, findOpenClawBinary, detectVersionForInstall
	runOpenClawCLI = rec.run
	findOpenClawBinary = func(string) (string, string) { return binPath, "" }
	detectVersionForInstall = func(string) (string, string) {
		*versionCalls++
		return ver, ""
	}
	t.Cleanup(func() {
		runOpenClawCLI = oldRunner
		findOpenClawBinary = oldBinary
		detectVersionForInstall = oldVersion
	})

	cfg := InstallConfig{
		Home:               home,
		ExePath:            "/fake/bin/axivow-agent",
		AxivowConfigPath:   "/fake/agent.yaml",
		SettingsPath:       settings,
		ProductStatePath:   statePath,
		HookTimeoutSeconds: 7,
		MaxObserveInflight: 9,
		HelperStatePath:    "/fake/helper.json",
	}
	if err := Install(context.Background(), cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}
	fake.patches = nil
	rec.reset()
	*versionCalls = 0
	return &steadyFixture{
		t: t, cfg: cfg, settingsPath: settings, statePath: statePath,
		pluginDir: pluginDir, binPath: binPath, fake: fake, cli: rec,
		version: &ver, versionCalls: versionCalls,
	}
}

// replaceBinary simulates an OpenClaw CLI upgrade: same path, new file
// identity and new reported version.
func (f *steadyFixture) replaceBinary(version string) {
	f.t.Helper()
	*f.version = version
	data := []byte("openclaw-binary-" + version + "-upgraded")
	if err := os.WriteFile(f.binPath, data, 0o700); err != nil {
		f.t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(f.binPath, future, future); err != nil {
		f.t.Fatal(err)
	}
}

// setBridgeVersion simulates the plugin refreshing bridge.json with the live
// gateway version at runtime.
func (f *steadyFixture) setBridgeVersion(version string) {
	f.t.Helper()
	bridgePath := filepath.Join(f.pluginDir, "bridge.json")
	data, err := os.ReadFile(bridgePath)
	if err != nil {
		f.t.Fatal(err)
	}
	var bridge bridgeFile
	if err := json.Unmarshal(data, &bridge); err != nil {
		f.t.Fatal(err)
	}
	bridge.GatewayVersion = version
	out, err := json.MarshalIndent(bridge, "", "  ")
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(bridgePath, append(out, '\n'), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *steadyFixture) rewrite(settings map[string]any) {
	writeSettingsFile(f.t, f.settingsPath, settings)
	f.refreshHash()
}

func (f *steadyFixture) refreshHash() {
	state, err := readIntegrationState(f.statePath)
	if err != nil {
		f.t.Fatalf("readIntegrationState: %v", err)
	}
	state.ConfigHash = hashFile(f.settingsPath)
	if err := writeIntegrationState(f.statePath, state); err != nil {
		f.t.Fatalf("writeIntegrationState: %v", err)
	}
}

func (f *steadyFixture) updateState(mutate func(*integrationState)) {
	f.t.Helper()
	state, err := readIntegrationState(f.statePath)
	if err != nil {
		f.t.Fatalf("readIntegrationState: %v", err)
	}
	mutate(&state)
	if err := writeIntegrationState(f.statePath, state); err != nil {
		f.t.Fatalf("writeIntegrationState: %v", err)
	}
}

func (f *steadyFixture) reinstall() {
	f.t.Helper()
	if err := Install(context.Background(), f.cfg); err != nil {
		f.t.Fatalf("Install: %v", err)
	}
	f.fake.patches = nil
	f.cli.reset()
	*f.versionCalls = 0
}
