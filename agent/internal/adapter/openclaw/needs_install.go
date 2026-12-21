package openclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	pluginasset "github.com/UzJu/Axivow/agent/plugins/openclaw"
)

// detectVersionForInstall is replaceable in tests so Install observes the
// OpenClaw gateway version without spawning a real client. The steady-state
// check compares the CLI binary identity and the plugin-refreshed bridge.json
// gatewayVersion instead of invoking this every cycle.
var detectVersionForInstall = DetectVersion

// openClawBinaryIdentity returns a stable, cheap-to-compute fingerprint of the
// resolved CLI binary. A changed path, symlink target, size, mode, mtime or
// (on Unix) device/inode forces one full Install, which re-probes the version
// and persists the new identity; otherwise NeedsInstall avoids spawning
// `openclaw --version`. Device/inode identifies a same-path replacement whose
// portable metadata happens to match.
func openClawBinaryIdentity(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		canonical = path
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return fmt.Sprintf("%s|%d|%d|%d%s", canonical, info.Size(), info.ModTime().UnixNano(),
		info.Mode().Perm(), binaryIdentityPlatformFields(info))
}

// NeedsInstall is the read-only steady-state check used by the per-user helper
// ensure loop. It returns false only when the recorded integration state, the
// managed plugin files, bridge parameters, the gateway version reported in
// bridge.json, the OpenClaw CLI binary identity and the OpenClaw configuration
// all match the current install options. Any read failure, missing or tampered
// file, unknown state or version drift returns true so the caller falls back to
// a full Install. It never writes files, never invokes `openclaw --version`,
// and never invokes config patch/set/unset.
//
// Probe semantics: Install records OpenClawVersionProbed even when the CLI
// version probe fails and no bridge gatewayVersion is available yet, writing
// an empty OpenClawVersion. When the plugin later refreshes bridge.json with
// the live gateway version, NeedsInstall checks the configuration shape against
// that live version instead of looping: a version compatible with the existing
// shape stays steady, while an incompatible one triggers Install. Install
// adopts the previously reported bridge gatewayVersion whenever the CLI probe
// fails, so the next write uses the live version and converges without a loop.
// Binary identity changes still force a reprobe. Legacy state missing the
// probe marker forces one refresh.
func NeedsInstall(cfg InstallConfig) bool {
	if cfg.ProductStatePath == "" {
		return true
	}
	if cfg.SettingsPath == "" {
		cfg.SettingsPath = ConfigPath(cfg.Home)
	}
	timeoutSeconds := cfg.HookTimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = DefaultHookTimeoutSeconds
	}
	inflight := cfg.MaxObserveInflight
	if inflight <= 0 {
		inflight = DefaultMaxObserveInflight
	}
	timeoutMS := timeoutSeconds * 1000

	state, err := readIntegrationState(cfg.ProductStatePath)
	if err != nil {
		return true
	}
	pluginDir := pluginDirFor(cfg.ProductStatePath)
	if state.Product != productID || state.PluginID != AxivowPluginID ||
		state.Mode != "bridge" || state.PluginVersion != pluginasset.Version ||
		state.AdapterVersion != adapterVersion ||
		filepath.Clean(state.PluginDir) != pluginDir ||
		filepath.Clean(state.Home) != filepath.Clean(cfg.Home) {
		return true
	}
	if state.HookTimeoutMS != timeoutMS || state.MaxObserveInflight != inflight {
		return true
	}
	// ConfigHash 为空说明状态可能是安装中断或损坏的产物。
	if state.ConfigHash == "" || hashFile(cfg.SettingsPath) != state.ConfigHash {
		return true
	}
	if !pluginFilesMatch(pluginDir) {
		return true
	}
	bridge, ok := bridgeFileMatches(pluginDir, cfg, timeoutMS, inflight)
	if !ok {
		return true
	}
	exe, _ := findOpenClawBinary(cfg.Home)
	if exe == "" {
		return true
	}
	binaryID := openClawBinaryIdentity(exe)
	if state.OpenClawBinary == "" || state.OpenClawBinaryID == "" || binaryID == "" ||
		filepath.Clean(state.OpenClawBinary) != filepath.Clean(exe) ||
		state.OpenClawBinaryID != binaryID {
		// Missing identity (older state) or a changed binary requires one full
		// Install to probe the version and refresh the recorded identity.
		return true
	}
	if !state.OpenClawVersionProbed {
		// 旧状态缺少版本探测语义标记：完整 Install 会重新探测并明确记录
		// "版本已知" 或 "已知但版本未知"，即使 bridge.json 已有实时版本。
		return true
	}
	version := state.OpenClawVersion
	if version != "" && bridge.GatewayVersion != version {
		// 插件运行时会把实时网关版本写回 bridge.json；已知版本与其不一致
		// 说明网关已升级或回退，需要重装以重探版本并修正配置形态。
		return true
	}
	effectiveVersion := version
	if effectiveVersion == "" && bridge.GatewayVersion != "" {
		// 安装期 CLI 探测失败时状态版本为空，但插件已经报告实时网关版本：
		// 用实时版本校验配置形态。形状一致（例如实时版本仍支持
		// conversation access）保持稳态；形状不一致（例如实时版本回退到
		// 旧版）返回 true，Install 会采纳该实时版本并收敛，不会循环。
		effectiveVersion = bridge.GatewayVersion
	}
	if !configMatches(context.Background(), exe, cfg.Home, cfg.SettingsPath, pluginDir, effectiveVersion) {
		return true
	}
	return false
}

// pluginFilesMatch verifies the managed plugin directory contains exactly the
// embedded plugin assets (byte-for-byte, as regular files) plus bridge.json.
func pluginFilesMatch(pluginDir string) bool {
	info, err := os.Lstat(pluginDir)
	if err != nil || !info.IsDir() {
		return false
	}
	expected := map[string]bool{"bridge.json": true}
	match := true
	err = fs.WalkDir(pluginasset.Files(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			match = false
			return nil
		}
		if path == "." || entry.IsDir() {
			return nil
		}
		expected[path] = true
		target := filepath.Join(pluginDir, filepath.FromSlash(path))
		if info, err := os.Lstat(target); err != nil || !info.Mode().IsRegular() {
			match = false
			return nil
		}
		want, err := fs.ReadFile(pluginasset.Files(), path)
		if err != nil {
			match = false
			return nil
		}
		got, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(got, want) {
			match = false
		}
		return nil
	})
	if err != nil || !match {
		return false
	}
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() || !expected[entry.Name()] {
			return false
		}
	}
	return true
}

// readBridgeGatewayVersion returns the plugin-reported live gateway version
// from an existing bridge.json. Install reads it before replacing the managed
// plugin directory so a failed CLI probe can adopt the live version instead of
// overwriting the configuration with an unknown-version shape.
func readBridgeGatewayVersion(pluginDir string) string {
	data, err := os.ReadFile(filepath.Join(pluginDir, "bridge.json"))
	if err != nil {
		return ""
	}
	var bridge bridgeFile
	if err := json.Unmarshal(data, &bridge); err != nil {
		return ""
	}
	return versionPattern.FindString(strings.TrimSpace(bridge.GatewayVersion))
}

// bridgeFileMatches compares the installer-owned bridge parameters. InstalledAt
// is intentionally ignored. GatewayVersion is returned for the caller to check
// against the recorded version, because the plugin refreshes the live gateway
// version in bridge.json at runtime (this is not drift while the recorded
// version is "known but unknown").
func bridgeFileMatches(pluginDir string, cfg InstallConfig, timeoutMS, inflight int) (bridgeFile, bool) {
	data, err := os.ReadFile(filepath.Join(pluginDir, "bridge.json"))
	if err != nil {
		return bridgeFile{}, false
	}
	var bridge bridgeFile
	if err := json.Unmarshal(data, &bridge); err != nil {
		return bridgeFile{}, false
	}
	ok := bridge.Schema == "axivow.openclaw.bridgefile/v1" &&
		bridge.AgentBinary == cfg.ExePath &&
		bridge.AxivowConfigPath == cfg.AxivowConfigPath &&
		bridge.OpenClawConfigPath == cfg.SettingsPath &&
		bridge.PluginVersion == pluginasset.Version &&
		bridge.TimeoutMS == timeoutMS &&
		bridge.MaxObserveInflight == inflight &&
		bridge.HelperStatePath == cfg.HelperStatePath
	return bridge, ok
}

// configMatches verifies the Axivow-owned configuration values match what
// buildInstallPatch writes. It is strictly read-only: configGetObject parses
// JSON and common JSON5 directly; only files with unsupported syntax fall back
// to read-only `openclaw config get <path> --json` (no write operations or
// config mutation are introduced).
func configMatches(ctx context.Context, exe, home, configPath, pluginDir, version string) bool {
	plugins, err := configGetObject(ctx, exe, home, configPath, "plugins")
	if err != nil || plugins == nil {
		return false
	}
	if enabled, ok := plugins["enabled"].(bool); !ok || !enabled {
		return false
	}
	if allowRaw, exists := plugins["allow"]; exists && allowRaw != nil {
		allow, ok := stringList(allowRaw)
		if !ok || !containsTrimmed(allow, AxivowPluginID) {
			return false
		}
	}
	load, ok := plugins["load"].(map[string]any)
	if !ok {
		return false
	}
	loadPaths, ok := stringList(load["paths"])
	if !ok || !containsTrimmed(loadPaths, pluginDir) {
		return false
	}
	entries, ok := plugins["entries"].(map[string]any)
	if !ok {
		return false
	}
	entry, ok := entries[AxivowPluginID].(map[string]any)
	if !ok {
		return false
	}
	for key := range entry {
		if key != "enabled" && key != "hooks" {
			return false
		}
	}
	if enabled, ok := entry["enabled"].(bool); !ok || !enabled {
		return false
	}
	hooksRaw, hasHooks := entry["hooks"]
	if supportsConversationAccess(version) {
		hooks, ok := hooksRaw.(map[string]any)
		if !ok || len(hooks) != 1 {
			return false
		}
		allowed, ok := hooks["allowConversationAccess"].(bool)
		if !ok || !allowed {
			return false
		}
	} else if hasHooks {
		return false
	}
	return true
}

func stringList(value any) ([]string, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func containsTrimmed(values []string, want string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == want {
			return true
		}
	}
	return false
}
