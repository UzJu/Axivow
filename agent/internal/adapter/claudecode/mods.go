package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	modsasset "github.com/UzJu/Axivow/agent/mods/claude-code"
)

const (
	// ModsMarker 是写入插件 manifest metadata 的所有权标记。卸载只删除带该
	// 标记的 Axivow 自有目录。
	ModsMarker = "axivow-managed-mods"
	// ModsPluginName 是 Claude Code manifest 的 name，也是 skills 目录名。
	ModsPluginName = "axivow-mods"
	// ModsStatusFileName 是 Mods 安装结果状态文件，位于 Agent 状态目录。
	ModsStatusFileName = "mods-install.json"
)

// Mods 安装结果状态。capabilities 应读取该状态，避免把安装失败或版本不支持
// 报告为可用。
const (
	ModsStateInstalled   = "installed"
	ModsStateUnsupported = "unsupported"
	ModsStateFailed      = "failed"
	ModsStateSkipped     = "skipped"
)

// ModsBridge 描述 loopback 端点与插件读取的 state 文件。URL/Capability 是
// 安装时的回退值；StatePath 指向 Agent 每次启动写入的 { url, capability }，
// 插件在 session.start 与 401 时重新读取，以跟随 capability 轮换和动态端口。
type ModsBridge struct {
	URL        string `json:"url"`
	Capability string `json:"capability"`
	StatePath  string `json:"statePath,omitempty"`
}

// ModsTarget 是安装时的 Claude Code 版本与运行表面，用于官方最低版本门控。
type ModsTarget struct {
	Version string
	Surface string
}

// ModsSupportStatus 是 Mods 版本门控结果。
type ModsSupportStatus struct {
	Supported       bool
	RequiredVersion string
	Reason          string
}

// ModsInstallStatus 是写入 Agent 状态目录的安装结果，供 capabilities/诊断读取。
type ModsInstallStatus struct {
	State           string    `json:"state"`
	Product         string    `json:"product"`
	AdapterVersion  string    `json:"adapterVersion"`
	ProductVersion  string    `json:"productVersion,omitempty"`
	Surface         string    `json:"surface,omitempty"`
	RequiredVersion string    `json:"requiredVersion,omitempty"`
	PluginDir       string    `json:"pluginDir,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	Error           string    `json:"error,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// ModsUnsupportedError 表示当前客户端版本/表面低于官方 Mods 门槛，安装器必须
// 明确报告 unsupported，而不是静默安装。
type ModsUnsupportedError struct {
	Version         string
	Surface         string
	RequiredVersion string
	Reason          string
}

func (e *ModsUnsupportedError) Error() string {
	return e.Reason
}

// IsModsUnsupported 报告错误是否为版本门控拒绝。
func IsModsUnsupported(err error) bool {
	var target *ModsUnsupportedError
	return errors.As(err, &target)
}

// ModsPluginDir 返回官方自动加载位置：~/.claude/skills/axivow-mods。
// 含 .claude-plugin/plugin.json 的目录会被 Claude Code 作为 skills-dir 插件
// 自动加载（origin 为 @skills-dir），无需 --plugin-dir 或 marketplace。
// 依据 https://code.claude.com/docs/en/plugins/loading#find-where-a-plugin-came-from
func ModsPluginDir(claudeDir string) string {
	return filepath.Join(claudeDir, "skills", ModsPluginName)
}

// legacyModsPluginDir 是旧版安装位置；Claude Code 不会扫描它，卸载/升级时清理。
func legacyModsPluginDir(claudeDir string) string {
	return filepath.Join(claudeDir, "plugins", ModsPluginName)
}

// ModsMinimumVersion 返回按运行表面计算的官方 Mods 最低版本。
// 终端/CLI 为 2.1.287；Desktop 为 2.1.286；VS Code 扩展保守取 2.1.299。
func ModsMinimumVersion(surface string) string {
	switch strings.ToLower(strings.TrimSpace(surface)) {
	case "desktop":
		return "2.1.286"
	case "vs-code", "vscode":
		return "2.1.299"
	default:
		return "2.1.287"
	}
}

// ModsSupport 判断检测到的版本是否达到该表面的 Mods 最低版本。版本未知或无法
// 解析时返回 unsupported，不猜测可用。
func ModsSupport(version, surface string) ModsSupportStatus {
	required := ModsMinimumVersion(surface)
	version = strings.TrimSpace(version)
	if version == "" {
		return ModsSupportStatus{
			RequiredVersion: required,
			Reason:          "未探测到 Claude Code 版本，无法确认 Mods 可用；不安装",
		}
	}
	cmp, ok := compareVersions(version, required)
	if !ok {
		return ModsSupportStatus{
			RequiredVersion: required,
			Reason:          fmt.Sprintf("无法解析 Claude Code 版本 %q；不安装 Mods", version),
		}
	}
	if cmp < 0 {
		return ModsSupportStatus{
			RequiredVersion: required,
			Reason: fmt.Sprintf("Claude Code %s 低于 %s 表面 Mods 最低版本 %s；不安装",
				version, surfaceLabel(surface), required),
		}
	}
	return ModsSupportStatus{Supported: true, RequiredVersion: required}
}

// InstallMods 把 Axivow 自有插件安装到官方自动加载位置。它先做版本门控，只
// 管理 skills/axivow-mods，拒绝覆盖非 Axivow 目录，文件 0600、目录 0700。
func InstallMods(claudeDir string, bridge ModsBridge, target ModsTarget) (string, error) {
	support := ModsSupport(target.Version, target.Surface)
	if !support.Supported {
		return "", &ModsUnsupportedError{
			Version:         target.Version,
			Surface:         target.Surface,
			RequiredVersion: support.RequiredVersion,
			Reason:          support.Reason,
		}
	}
	hasURL := strings.TrimSpace(bridge.URL) != ""
	hasCapability := strings.TrimSpace(bridge.Capability) != ""
	if hasURL != hasCapability {
		return "", errors.New("Mods bridge URL 与 capability 必须同时提供或同时留空")
	}
	if hasURL {
		if err := modsbridge.ValidateState(modsbridge.State{URL: bridge.URL, Capability: bridge.Capability}); err != nil {
			return "", fmt.Errorf("Mods bridge 地址无效: %w", err)
		}
	}
	if strings.TrimSpace(bridge.StatePath) == "" || !filepath.IsAbs(bridge.StatePath) {
		return "", fmt.Errorf("Mods bridge state 路径必须是绝对路径，收到 %q", bridge.StatePath)
	}

	finalDir := ModsPluginDir(claudeDir)
	if _, err := os.Stat(finalDir); err == nil {
		if !ModsInstalled(claudeDir) {
			return "", fmt.Errorf("拒绝覆盖非 Axivow 管理的 Mods 目录: %s", finalDir)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	manifest, err := renderModsManifest()
	if err != nil {
		return "", err
	}
	bridgeJS, err := renderBridgeJS(bridge)
	if err != nil {
		return "", err
	}
	files := []modsFile{
		{name: filepath.Join(".claude-plugin", "plugin.json"), data: manifest},
		{name: filepath.Join("hooks", "hooks.json"), data: []byte(modsasset.HooksJSON)},
		{name: filepath.Join("hooks", "register.js"), data: []byte(modsasset.RegisterJS)},
		{name: filepath.Join("hooks", "bridge.js"), data: []byte(bridgeJS)},
	}
	// The per-user helper re-runs installation on every ensure interval. Claude
	// Code reloads a Mods plugin whenever its files change, so replacing an
	// identical plugin tree spams the user's session with reload notices.
	if modsFilesUnchanged(finalDir, files) {
		return finalDir, nil
	}

	skillsDir := filepath.Dir(finalDir)
	if err := os.MkdirAll(skillsDir, 0o700); err != nil {
		return "", fmt.Errorf("创建 Claude Code skills 目录 %s: %w", skillsDir, err)
	}
	tmpDir, err := os.MkdirTemp(skillsDir, ".axivow-mods-")
	if err != nil {
		return "", fmt.Errorf("创建 Mods 安装临时目录: %w", err)
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	for _, dir := range []string{".claude-plugin", "hooks"} {
		path := filepath.Join(tmpDir, dir)
		if err := os.Mkdir(path, 0o700); err != nil {
			return "", fmt.Errorf("创建 Mods 插件目录 %s: %w", path, err)
		}
	}
	for _, file := range files {
		if err := writeFile0600(filepath.Join(tmpDir, file.name), file.data); err != nil {
			return "", err
		}
	}

	// 官方自动加载路径只要求 .claude-plugin/plugin.json；先清理旧位置，再用
	// 完整目录替换新位置，避免部分写入被 Claude Code 读到。
	if err := removeOwnedModsDir(legacyModsPluginDir(claudeDir)); err != nil {
		return "", err
	}
	if err := os.RemoveAll(finalDir); err != nil {
		return "", fmt.Errorf("替换旧 Mods 目录 %s: %w", finalDir, err)
	}
	if err := os.Rename(tmpDir, finalDir); err != nil {
		return "", fmt.Errorf("安装 Mods 插件到 %s: %w", finalDir, err)
	}
	installed = true
	if err := os.Chmod(finalDir, 0o700); err != nil {
		return "", fmt.Errorf("设置 Mods 目录权限: %w", err)
	}
	return finalDir, nil
}

// InstallModsFromState 读取运行中 Agent 写入的 bridge state 后安装插件。
// state 尚不存在时（首次安装、Agent 服务尚未启动）仍按官方布局安装插件，
// bridge.js 只携带 statePath；插件会在 session.start 读取 Agent 启动后写入的
// 实际 URL/capability。state 存在但无效时拒绝安装，避免把错误端点写进插件。
func InstallModsFromState(claudeDir, statePath string, target ModsTarget) (string, error) {
	state, err := modsbridge.LoadState(statePath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return InstallMods(claudeDir, ModsBridge{StatePath: statePath}, target)
	case err != nil:
		return "", fmt.Errorf("读取 Mods bridge state %s: %w", statePath, err)
	default:
		return InstallMods(claudeDir, ModsBridge{
			URL:        state.URL,
			Capability: state.Capability,
			StatePath:  statePath,
		}, target)
	}
}

// UninstallMods 只删除带 Axivow 标记的插件目录（新位置与旧位置），并保留其他
// 插件和用户 skills。
func UninstallMods(claudeDir string) error {
	var errs []error
	for _, dir := range []string{ModsPluginDir(claudeDir), legacyModsPluginDir(claudeDir)} {
		if err := removeOwnedModsDir(dir); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ModsInstalled 报告官方自动加载位置（或旧位置）是否存在 Axivow 自有插件。
func ModsInstalled(claudeDir string) bool {
	return ownedModsDir(ModsPluginDir(claudeDir)) || ownedModsDir(legacyModsPluginDir(claudeDir))
}

// ModsStatusPath 返回与 bridge state 同目录的安装状态文件路径。
func ModsStatusPath(bridgeStatePath string) string {
	if strings.TrimSpace(bridgeStatePath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(bridgeStatePath), ModsStatusFileName)
}

// WriteModsStatus 原子写入安装状态文件（0600）。
func WriteModsStatus(path string, status ModsInstallStatus) error {
	if path == "" {
		return nil
	}
	status.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建 Mods 状态目录 %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".mods-install-*")
	if err != nil {
		return fmt.Errorf("创建 Mods 状态临时文件: %w", err)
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
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换 Mods 状态 %s: %w", path, err)
	}
	return os.Chmod(path, 0o600)
}

// LoadModsStatus 读取安装状态文件。
func LoadModsStatus(path string) (ModsInstallStatus, error) {
	var status ModsInstallStatus
	data, err := os.ReadFile(path)
	if err != nil {
		return status, err
	}
	if err := json.Unmarshal(data, &status); err != nil {
		return status, fmt.Errorf("解析 Mods 安装状态 %s: %w", path, err)
	}
	return status, nil
}

// AdapterVersion 返回 Claude Code adapter 版本，供安装状态记录。
func AdapterVersion() string { return adapterVersion }

const modsBridgeJS = `// Generated by axivow-agent; do not edit.
// url/capability 是安装时的回退值。插件在 session.start 与收到 401 时从
// statePath 重新读取 Agent 每次启动轮换后的真实 loopback 地址与 capability。
export const bridge = {
  url: %s,
  capability: %s,
  statePath: %s,
};
`

func renderModsManifest() ([]byte, error) {
	manifest := struct {
		Name        string            `json:"name"`
		Version     string            `json:"version"`
		Description string            `json:"description"`
		Author      map[string]string `json:"author"`
		Metadata    map[string]string `json:"metadata"`
		UserConfig  map[string]any    `json:"userConfig"`
	}{
		Name:        ModsPluginName,
		Version:     adapterVersion,
		Description: "Axivow observe-only Claude Code Mods adapter: forwards Mods events to the local Axivow Agent loopback bridge",
		Author:      map[string]string{"name": "Axivow"},
		Metadata: map[string]string{
			"marker":  ModsMarker,
			"adapter": "claude-code",
			"mode":    "observe",
		},
		UserConfig: map[string]any{
			"classicFallback": map[string]any{
				"type":        "boolean",
				"title":       "Classic Settings Hook fallback",
				"description": "Register classic.<Event> Mods hooks only when Go Settings Hooks are unavailable. Leave off to avoid duplicate collection.",
				"default":     false,
			},
		},
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func renderBridgeJS(bridge ModsBridge) (string, error) {
	values := make([]string, 0, 3)
	for _, value := range []string{bridge.URL, bridge.Capability, bridge.StatePath} {
		encoded, err := json.Marshal(value)
		if err != nil {
			return "", err
		}
		values = append(values, string(encoded))
	}
	return fmt.Sprintf(modsBridgeJS, values[0], values[1], values[2]), nil
}

// modsFile is one managed file of the installed Mods plugin, keyed by its path
// relative to the plugin directory.
type modsFile struct {
	name string
	data []byte
}

// modsFilesUnchanged reports whether every managed file already exists with the
// exact desired content, so installation can skip replacing an identical tree.
func modsFilesUnchanged(dir string, files []modsFile) bool {
	for _, file := range files {
		current, err := os.ReadFile(filepath.Join(dir, file.name))
		if err != nil || !bytes.Equal(current, file.data) {
			return false
		}
	}
	return true
}

func writeFile0600(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("创建 %s: %w", path, err)
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("设置 %s 权限: %w", path, err)
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("写入 %s: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("同步 %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("关闭 %s: %w", path, err)
	}
	return nil
}

func ownedModsDir(dir string) bool {
	for _, manifest := range []string{
		filepath.Join(dir, ".claude-plugin", "plugin.json"),
		filepath.Join(dir, "plugin.json"),
	} {
		data, err := os.ReadFile(manifest)
		if err == nil && bytes.Contains(data, []byte(ModsMarker)) {
			return true
		}
	}
	return false
}

func removeOwnedModsDir(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, manifest := range []string{
		filepath.Join(dir, ".claude-plugin", "plugin.json"),
		filepath.Join(dir, "plugin.json"),
	} {
		data, err := os.ReadFile(manifest)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !bytes.Contains(data, []byte(ModsMarker)) {
			return fmt.Errorf("拒绝删除非 Axivow 管理的 Mods 目录: %s", dir)
		}
		return os.RemoveAll(dir)
	}
	return fmt.Errorf("拒绝删除缺少 Axivow 标记的 Mods 目录: %s", dir)
}

func compareVersions(have, required string) (int, bool) {
	haveParts, ok := parseVersion(have)
	if !ok {
		return 0, false
	}
	requiredParts, ok := parseVersion(required)
	if !ok {
		return 0, false
	}
	for i := range haveParts {
		if haveParts[i] < requiredParts[i] {
			return -1, true
		}
		if haveParts[i] > requiredParts[i] {
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(version string) ([3]int, bool) {
	var parts [3]int
	version = strings.TrimSpace(version)
	if version == "" {
		return parts, false
	}
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		version = version[:i]
	}
	segments := strings.Split(version, ".")
	if len(segments) == 0 || len(segments) > 3 {
		return parts, false
	}
	for i, segment := range segments {
		number, err := strconv.Atoi(segment)
		if err != nil || number < 0 {
			return parts, false
		}
		parts[i] = number
	}
	return parts, true
}

func surfaceLabel(surface string) string {
	if strings.TrimSpace(surface) == "" {
		return "cli/terminal"
	}
	return surface
}
