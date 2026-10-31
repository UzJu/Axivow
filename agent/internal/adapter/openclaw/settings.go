package openclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	pluginasset "github.com/UzJu/Axivow/agent/plugins/openclaw"
)

const (
	// AxivowPluginID is the OpenClaw plugin ID owned by Axivow. It is the only
	// config entry the installer adds, updates or removes.
	AxivowPluginID = "axivow-security"

	cliTimeout                = 20 * time.Second
	DefaultHookTimeoutSeconds = 5
	DefaultMaxObserveInflight = 16
)

// InstallConfig carries the primitive install inputs. It mirrors
// integration.InstallOptions without importing the integration package.
type InstallConfig struct {
	Home               string
	ExePath            string
	AxivowConfigPath   string
	SettingsPath       string
	ProductStatePath   string
	HookTimeoutSeconds int
	MaxObserveInflight int
	HelperStatePath    string
}

type cliRunner func(ctx context.Context, exe, home, configPath string, args ...string) ([]byte, error)

// runOpenClawCLI is replaceable in tests. It executes OpenClaw's own CLI; the
// environment overrides are OpenClaw's configuration contract.
var runOpenClawCLI cliRunner = defaultRunOpenClawCLI

// findOpenClawBinary is replaceable in tests.
var findOpenClawBinary = ResolveBinary

func defaultRunOpenClawCLI(ctx context.Context, exe, home, configPath string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, cliTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, args...)
	cmd.Env = append(os.Environ(),
		"OPENCLAW_CONFIG_PATH="+configPath,
		"OPENCLAW_STATE_DIR="+OpenClawHome(home),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("openclaw %s: %w (%s)", strings.Join(args, " "), err, truncateCLI(stderr.String(), 160))
	}
	return stdout.Bytes(), nil
}

func truncateCLI(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// configErrorEnvelope detects OpenClaw's `{"ok":false,...}` response for an
// absent or unreadable config path.
func configErrorEnvelope(data []byte) bool {
	var probe struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal(data, &probe); err != nil || probe.OK == nil {
		return false
	}
	return !*probe.OK
}

// configGetStrings reads a string array config path. A missing path yields an
// empty slice; execution and parse failures are errors.
func configGetStrings(ctx context.Context, exe, home, configPath, path string) ([]string, error) {
	out, err := runOpenClawCLI(ctx, exe, home, configPath, "config", "get", path, "--json")
	if err != nil {
		return nil, err
	}
	if configErrorEnvelope(out) {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(out, &values); err != nil {
		return nil, fmt.Errorf("解析 OpenClaw 配置 %s: %w", path, err)
	}
	return values, nil
}

// configGetObject reads an object config path. A missing path yields nil.
func configGetObject(ctx context.Context, exe, home, configPath, path string) (map[string]any, error) {
	out, err := runOpenClawCLI(ctx, exe, home, configPath, "config", "get", path, "--json")
	if err != nil {
		return nil, err
	}
	if configErrorEnvelope(out) {
		return nil, nil
	}
	var value map[string]any
	if err := json.Unmarshal(out, &value); err != nil {
		return nil, fmt.Errorf("解析 OpenClaw 配置 %s: %w", path, err)
	}
	return value, nil
}

func applyConfigPatch(ctx context.Context, exe, home, configPath, stateDir string, patch map[string]any, dryRun bool) error {
	data, err := json.MarshalIndent(patch, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".openclaw-patch-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	args := []string{"config", "patch", "--file", tmpName}
	if dryRun {
		args = append(args, "--dry-run", "--json")
	}
	_, err = runOpenClawCLI(ctx, exe, home, configPath, args...)
	return err
}

func buildInstallPatch(allow, loadPaths []string, pluginDir string) map[string]any {
	return map[string]any{
		"plugins": map[string]any{
			"enabled": true,
			"allow":   mergeUnique(allow, AxivowPluginID),
			"load":    map[string]any{"paths": mergeUnique(loadPaths, pluginDir)},
			"entries": map[string]any{
				AxivowPluginID: map[string]any{
					"enabled": true,
					"hooks":   map[string]any{"allowConversationAccess": true},
				},
			},
		},
	}
}

func buildUninstallPatch(allow, loadPaths []string, pluginDir string) map[string]any {
	return map[string]any{
		"plugins": map[string]any{
			"allow": removeValue(allow, AxivowPluginID),
			"load":  map[string]any{"paths": removeValue(loadPaths, pluginDir)},
			"entries": map[string]any{
				AxivowPluginID: nil,
			},
		},
	}
}

func mergeUnique(values []string, extra ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values)+len(extra))
	for _, value := range append(append([]string{}, values...), extra...) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func removeValue(values []string, drop string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == drop {
			continue
		}
		out = append(out, value)
	}
	return out
}

func pluginVersion() string { return pluginasset.Version }
