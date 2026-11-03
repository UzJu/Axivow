package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/kilocode"
	"github.com/UzJu/Axivow/agent/internal/config"
	discoverykilocode "github.com/UzJu/Axivow/agent/internal/discovery/kilocode"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// kiloCodeStateDir is the default Axivow state directory used by capability
// probes. It only matches installs that keep the default state location.
func kiloCodeStateDir(home string) string { return filepath.Join(home, ".axivow") }

// KiloCode adapts the global Kilo Code JS plugin installer and hook handler.
// Axivow only writes its own plugin file and state; Kilo's configuration is
// never modified.
type KiloCode struct {
	// binaryPath 是 integrations.kilocode.binary_path 的覆盖值。
	binaryPath string
}

func NewKiloCode() *KiloCode { return &KiloCode{} }

// Configure applies the deployment's binary_path override for discovery.
func (k *KiloCode) Configure(binaryPath string) {
	k.binaryPath = strings.TrimSpace(binaryPath)
}

// ConfigureKiloCode applies integrations.kilocode.binary_path to the registered
// adapter. A missing adapter is a no-op.
func ConfigureKiloCode(registry *Registry, binaryPath string) {
	if registry == nil {
		return
	}
	a, ok := registry.Get("kilocode")
	if !ok {
		return
	}
	if k, ok := a.(*KiloCode); ok {
		k.Configure(binaryPath)
	}
}

func (*KiloCode) Descriptor() adapter.Descriptor { return kilocode.New().Descriptor() }

func (*KiloCode) InstanceID(home string) string { return kilocode.InstanceID(home) }

// Capabilities probes Kilo without a config path, so it uses the platform
// default plugin directory and <home>/.axivow as the state directory. An
// installation that sets integrations.kilocode.plugin_dir or stores state
// elsewhere is not reflected here until a config-aware probe is added; this
// result must not be read as proof for a custom layout.
func (*KiloCode) Capabilities(home string) []adapter.Capability {
	version, _ := kilocode.DetectVersion("")
	return kilocode.Capabilities(home, "", kiloCodeStateDir(home), version)
}

// Discover reports Kilo installation, config-file evidence and project plugin
// risk assets through the controlled read-only scanner. It never parses JSONC
// and never records provider keys, env values or file contents.
func (k *KiloCode) Discover(_ context.Context, home string, workspaces []string) inventory.Snapshot {
	return discoverykilocode.ScanWithOptions(discoverykilocode.Options{
		Home:       home,
		Workspaces: workspaces,
		BinaryPath: k.binaryPath,
	})
}

func (*KiloCode) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		// Axivow never edits Kilo's own configuration.
		SettingsPath:     kilocode.SettingsPath(),
		ProductStatePath: kilocode.ProductStatePath(axivowStateDir),
	}
}

// Install maps integrations.kilocode onto the installer's plain options. The
// adapter package deliberately does not import config or integration types, so
// the YAML mapping stays in this layer.
func (*KiloCode) Install(opts InstallOptions) error {
	cfg, err := loadAxivowConfig(opts.AxivowConfigPath)
	if err != nil {
		return err
	}
	kiloConfig := cfg.Integrations.Kilocode
	version, _ := kilocode.DetectVersion(kiloConfig.BinaryPath)
	return kilocode.Install(kilocode.InstallOptions{
		Home:              opts.Home,
		PluginDir:         kiloConfig.PluginDir,
		ExePath:           opts.ExePath,
		ConfigPath:        opts.AxivowConfigPath,
		HelperStatePath:   kiloHelperStatePath(opts.HelperStatePath, opts.ProductStatePath),
		ProductStatePath:  opts.ProductStatePath,
		ProductVersion:    version,
		HookTimeoutMS:     kiloConfig.HookTimeoutMS,
		FallbackTimeoutMS: kiloConfig.FallbackTimeoutMS,
		ObserveThrottleMS: observeThrottleMS(kiloConfig.ObserveThrottleMS),
	})
}

// Uninstall removes only Axivow-owned files: the marker-owned plugin, the
// install state and the runtime heartbeat. Reading the config is best effort:
// a missing or unreadable config must not leave a plugin behind, so the plugin
// directory is recovered from the install state when the YAML cannot be read.
func (*KiloCode) Uninstall(opts UninstallOptions) error {
	var kiloConfig config.KilocodeIntegrationConfig
	// helper.json 与事件 spool 同目录，而不是策略缓存目录；配置不可读时回退
	// 到安装状态目录，保持与旧调用方兼容。
	helperStatePath := helperStatePathFor(opts.ProductStatePath)
	if cfg, err := loadAxivowConfig(opts.AxivowConfigPath); err == nil {
		kiloConfig = cfg.Integrations.Kilocode
		helperStatePath = filepath.Join(filepath.Dir(cfg.EventSpoolPath()), "helper.json")
	}
	pluginDir := kiloConfig.PluginDir
	if pluginDir == "" {
		pluginDir = pluginDirFromInstallState(opts.ProductStatePath)
	}
	var errs []error
	if err := kilocode.Uninstall(kilocode.InstallOptions{
		Home:             opts.Home,
		PluginDir:        pluginDir,
		ExePath:          opts.ExePath,
		ConfigPath:       opts.AxivowConfigPath,
		HelperStatePath:  helperStatePath,
		ProductStatePath: opts.ProductStatePath,
	}); err != nil {
		errs = append(errs, err)
	}
	if opts.ProductStatePath != "" {
		stateDir := filepath.Dir(opts.ProductStatePath)
		if err := os.Remove(kilocode.RuntimeStatePath(stateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("删除 Kilo 运行时状态: %w", err))
		}
	}
	return errors.Join(errs...)
}

func (*KiloCode) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return kilocode.New().HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}

// loadAxivowConfig reads the YAML config for integrations.kilocode. Install
// requires the path because the plugin directory and timeouts come from YAML;
// callers that only uninstall may ignore the error and fall back to defaults.
func loadAxivowConfig(path string) (config.Config, error) {
	if strings.TrimSpace(path) == "" {
		return config.Config{}, errors.New("缺少 Axivow 配置路径，无法确定 Kilo 集成参数")
	}
	cfg, err := config.Load(path)
	if err != nil {
		return config.Config{}, fmt.Errorf("读取 Kilo 集成配置: %w", err)
	}
	return cfg, nil
}

// kiloHelperStatePath prefers the helper.json path resolved by the assembly
// layer (beside the event spool) and keeps the historical install-state
// fallback for callers and tests that do not provide it.
func kiloHelperStatePath(explicit, productStatePath string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	return helperStatePathFor(productStatePath)
}

// helperStatePathFor keeps helper.json beside the Kilo install state, matching
// the plugin template's helper state path.
func helperStatePathFor(productStatePath string) string {
	if strings.TrimSpace(productStatePath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(productStatePath), "helper.json")
}

// observeThrottleMS maps the YAML pointer to the installer's plain field. A nil
// pointer keeps the installer default (0 disables throttling explicitly); the
// config loader always applies the documented default, so nil only occurs when
// a caller bypasses YAML validation.
func observeThrottleMS(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

// pluginDirFromInstallState recovers the plugin directory recorded by the
// installer. Kilo's uninstaller only deletes marker-owned files, so a crafted
// state file cannot point it at a foreign plugin.
func pluginDirFromInstallState(productStatePath string) string {
	if strings.TrimSpace(productStatePath) == "" {
		return ""
	}
	data, err := os.ReadFile(productStatePath)
	if err != nil {
		return ""
	}
	var state struct {
		PluginPath string `json:"pluginPath"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return ""
	}
	if strings.TrimSpace(state.PluginPath) == "" {
		return ""
	}
	return filepath.Dir(state.PluginPath)
}
