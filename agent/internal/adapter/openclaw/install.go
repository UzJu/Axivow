package openclaw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	pluginasset "github.com/UzJu/Axivow/agent/plugins/openclaw"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// integrationState is the Axivow-owned marker for an OpenClaw integration.
// It never contains OpenClaw credentials; it records what Axivow installed and
// the previous plugin arrays needed for a precise uninstall.
type integrationState struct {
	Product         string `json:"product"`
	AdapterVersion  string `json:"adapter_version"`
	PluginID        string `json:"plugin_id,omitempty"`
	PluginVersion   string `json:"plugin_version,omitempty"`
	PluginDir       string `json:"plugin_dir,omitempty"`
	Home            string `json:"home,omitempty"`
	Mode            string `json:"mode"`
	OpenClawVersion string `json:"openclaw_version,omitempty"`
	// OpenClawVersionProbed records that Install attempted version detection
	// after this field existed. It distinguishes "known but version unknown"
	// (probed, empty version after a failed/unparsable `openclaw --version`)
	// from legacy or interrupted state that predates the probe semantics.
	OpenClawVersionProbed bool `json:"openclaw_version_probed,omitempty"`
	// OpenClawBinary/OpenClawBinaryID let the read-only steady-state check
	// detect a CLI upgrade by file identity without spawning `openclaw --version`
	// on every ensure cycle.
	OpenClawBinary     string    `json:"openclaw_binary,omitempty"`
	OpenClawBinaryID   string    `json:"openclaw_binary_id,omitempty"`
	ConfigHash         string    `json:"config_hash,omitempty"`
	PreviousAllow      []string  `json:"previous_allow,omitempty"`
	PreviousLoadPaths  []string  `json:"previous_load_paths,omitempty"`
	HookTimeoutMS      int       `json:"hook_timeout_ms,omitempty"`
	MaxObserveInflight int       `json:"max_observe_inflight,omitempty"`
	InstalledAt        time.Time `json:"installed_at"`
}

type bridgeFile struct {
	Schema             string `json:"schema"`
	AgentBinary        string `json:"agentBinary"`
	AxivowConfigPath   string `json:"axivowConfigPath"`
	OpenClawConfigPath string `json:"openclawConfigPath"`
	GatewayVersion     string `json:"gatewayVersion,omitempty"`
	PluginVersion      string `json:"pluginVersion"`
	TimeoutMS          int    `json:"timeoutMs"`
	MaxObserveInflight int    `json:"maxObserveInflight"`
	HelperStatePath    string `json:"helperStatePath,omitempty"`
	InstalledAt        string `json:"installedAt"`
}

// Install writes the embedded bridge plugin into an Axivow-managed directory and
// patches OpenClaw configuration through `openclaw config patch`. Only the
// Axivow plugin entry, allowlist item and load path are added.
func Install(ctx context.Context, cfg InstallConfig) error {
	if cfg.ProductStatePath == "" {
		return errors.New("openclaw: ProductStatePath 不能为空")
	}
	if cfg.SettingsPath == "" {
		cfg.SettingsPath = ConfigPath(cfg.Home)
	}
	exe, reason := findOpenClawBinary(cfg.Home)
	if exe == "" {
		return fmt.Errorf("%w: 未找到 OpenClaw CLI：%s", adapter.ErrProductNotInstalled, reason)
	}
	if _, err := os.Stat(cfg.SettingsPath); err != nil {
		return fmt.Errorf("OpenClaw 配置不可读：%w", err)
	}
	stateDir := filepath.Dir(cfg.ProductStatePath)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	allow, err := configGetStrings(ctx, exe, cfg.Home, cfg.SettingsPath, "plugins.allow")
	if err != nil {
		return err
	}
	loadPaths, err := configGetStrings(ctx, exe, cfg.Home, cfg.SettingsPath, "plugins.load.paths")
	if err != nil {
		return err
	}

	timeoutSeconds := cfg.HookTimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = DefaultHookTimeoutSeconds
	}
	inflight := cfg.MaxObserveInflight
	if inflight <= 0 {
		inflight = DefaultMaxObserveInflight
	}

	pluginDir := pluginDirFor(cfg.ProductStatePath)
	previousGatewayVersion := readBridgeGatewayVersion(pluginDir)
	if err := os.RemoveAll(pluginDir); err != nil {
		return err
	}
	if err := pluginasset.CopyTo(pluginDir); err != nil {
		cleanupInstall(cfg.ProductStatePath, pluginDir)
		return err
	}
	gatewayVersion, _ := detectVersionForInstall(cfg.Home)
	if gatewayVersion == "" {
		// CLI 探测失败时采纳插件此前写入 bridge.json 的实时版本，避免安装
		// 覆盖掉已知的网关版本并在下一次 ensure 再次触发重装。
		gatewayVersion = previousGatewayVersion
	}
	if err := writeBridgeFile(pluginDir, cfg, gatewayVersion, timeoutSeconds*1000, inflight); err != nil {
		cleanupInstall(cfg.ProductStatePath, pluginDir)
		return err
	}

	state := integrationState{
		Product:               productID,
		AdapterVersion:        adapterVersion,
		PluginID:              AxivowPluginID,
		PluginVersion:         pluginasset.Version,
		PluginDir:             pluginDir,
		Home:                  filepath.Clean(cfg.Home),
		Mode:                  "installing",
		OpenClawVersion:       gatewayVersion,
		OpenClawVersionProbed: true,
		OpenClawBinary:        exe,
		OpenClawBinaryID:      openClawBinaryIdentity(exe),
		PreviousAllow:         append([]string(nil), allow...),
		PreviousLoadPaths:     append([]string(nil), loadPaths...),
		HookTimeoutMS:         timeoutSeconds * 1000,
		MaxObserveInflight:    inflight,
		InstalledAt:           time.Now().UTC(),
	}
	if err := writeIntegrationState(cfg.ProductStatePath, state); err != nil {
		cleanupInstall(cfg.ProductStatePath, pluginDir)
		return err
	}
	if err := backupConfig(cfg.SettingsPath, stateDir); err != nil {
		cleanupInstall(cfg.ProductStatePath, pluginDir)
		return err
	}

	patch := buildInstallPatch(allow, loadPaths, pluginDir, supportsConversationAccess(gatewayVersion))
	if err := applyConfigPatch(ctx, exe, cfg.Home, cfg.SettingsPath, stateDir, patch, true); err != nil {
		cleanupInstall(cfg.ProductStatePath, pluginDir)
		return err
	}
	if err := applyConfigPatch(ctx, exe, cfg.Home, cfg.SettingsPath, stateDir, patch, false); err != nil {
		// 配置可能已部分生效：保留插件目录与 installing 状态供排查和卸载。
		return err
	}

	state.Mode = "bridge"
	state.ConfigHash = hashFile(cfg.SettingsPath)
	return writeIntegrationState(cfg.ProductStatePath, state)
}

// Uninstall removes only Axivow's plugin entry, allowlist item and load path,
// then deletes the managed plugin directory and state file.
func Uninstall(ctx context.Context, cfg InstallConfig) error {
	if cfg.SettingsPath == "" {
		cfg.SettingsPath = ConfigPath(cfg.Home)
	}
	state, _ := readIntegrationState(cfg.ProductStatePath)
	pluginDir := state.PluginDir
	if pluginDir == "" {
		pluginDir = pluginDirFor(cfg.ProductStatePath)
	}

	var configErr error
	exe, reason := findOpenClawBinary(cfg.Home)
	if exe == "" {
		configErr = fmt.Errorf("%w: OpenClaw CLI 未安装（%s）；配置条目可能仍存在", adapter.ErrProductNotInstalled, reason)
	} else {
		allow, err := configGetStrings(ctx, exe, cfg.Home, cfg.SettingsPath, "plugins.allow")
		if err != nil {
			configErr = err
		} else {
			loadPaths, err := configGetStrings(ctx, exe, cfg.Home, cfg.SettingsPath, "plugins.load.paths")
			if err != nil {
				configErr = err
			} else {
				patch := buildUninstallPatch(allow, loadPaths, pluginDir)
				stateDir := filepath.Dir(cfg.ProductStatePath)
				if err := applyConfigPatch(ctx, exe, cfg.Home, cfg.SettingsPath, stateDir, patch, true); err != nil {
					configErr = err
				} else if err := applyConfigPatch(ctx, exe, cfg.Home, cfg.SettingsPath, stateDir, patch, false); err != nil {
					configErr = err
				}
			}
		}
	}

	if err := os.RemoveAll(pluginDir); err != nil && configErr == nil {
		configErr = err
	}
	if err := os.Remove(cfg.ProductStatePath); err != nil && !errors.Is(err, os.ErrNotExist) && configErr == nil {
		configErr = err
	}
	return configErr
}

func pluginDirFor(productStatePath string) string {
	return filepath.Join(filepath.Dir(productStatePath), "openclaw-plugin", AxivowPluginID)
}

func cleanupInstall(statePath, pluginDir string) {
	_ = os.RemoveAll(pluginDir)
	_ = os.Remove(statePath)
}

func writeBridgeFile(pluginDir string, cfg InstallConfig, gatewayVersion string, timeoutMS, inflight int) error {
	data, err := json.MarshalIndent(bridgeFile{
		Schema:             "axivow.openclaw.bridgefile/v1",
		AgentBinary:        cfg.ExePath,
		AxivowConfigPath:   cfg.AxivowConfigPath,
		OpenClawConfigPath: cfg.SettingsPath,
		GatewayVersion:     gatewayVersion,
		PluginVersion:      pluginasset.Version,
		TimeoutMS:          timeoutMS,
		MaxObserveInflight: inflight,
		HelperStatePath:    cfg.HelperStatePath,
		InstalledAt:        time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(pluginDir, "bridge.json"), append(data, '\n'))
}

func backupConfig(settingsPath, stateDir string) error {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return fmt.Errorf("备份 OpenClaw 配置失败：%w", err)
	}
	return writeFileAtomic(filepath.Join(stateDir, "openclaw-config-backup.json"), data)
}

func hashFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readIntegrationState(path string) (integrationState, error) {
	var state integrationState
	if path == "" {
		return state, os.ErrNotExist
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	return state, nil
}

func writeIntegrationState(path string, state integrationState) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".openclaw-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
