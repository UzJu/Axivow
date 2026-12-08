package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// SurfaceInstall 描述一个已安装的 Claude Code 运行表面及其版本证据。
// 同一用户可同时安装 CLI、Desktop 与 VS Code 扩展；能力必须按表面分别上报。
type SurfaceInstall struct {
	Surface       string
	Path          string
	Version       string
	VersionSource string
	VersionReason string
}

// InstalledSurfaces 按 CLI、Desktop、VS Code 的顺序返回已检测到的安装表面。
// 版本读取失败时仍返回该表面，Version 为空并由 VersionReason 说明原因，避免
// 把“已安装但版本未知”误报成“未安装”。
func InstalledSurfaces(home string) []SurfaceInstall {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return installedSurfaces(home, DesktopAppCandidates(home))
}

func installedSurfaces(home string, desktopCandidates []string) []SurfaceInstall {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var out []SurfaceInstall
	if path, err := ResolveBinary(home, nil); err == nil && path != "" {
		version, reason := cliVersion(path)
		out = append(out, SurfaceInstall{
			Surface:       "cli",
			Path:          path,
			Version:       version,
			VersionSource: "claude_version",
			VersionReason: reason,
		})
	}
	if path := firstExistingPath(desktopCandidates); path != "" {
		version, _ := DesktopRuntimeVersion(home)
		source := "runtime_dir"
		reason := ""
		if version == "" {
			source = "unknown"
			reason = "未找到 Desktop 内置 Claude Code 运行时版本"
		}
		out = append(out, SurfaceInstall{
			Surface:       "desktop",
			Path:          path,
			Version:       version,
			VersionSource: source,
			VersionReason: reason,
		})
	}
	if path, version, ok := firstVSCodeExtension(home); ok {
		reason := ""
		if version == "" {
			reason = "未能从 VS Code 扩展 package.json 读取版本"
		}
		out = append(out, SurfaceInstall{
			Surface:       "vs-code",
			Path:          path,
			Version:       version,
			VersionSource: "package_json",
			VersionReason: reason,
		})
	}
	return out
}

// InstallationSurface 选择本用户集成安装与能力上报使用的主表面：
// Hook 进程内已识别出 Desktop/VS Code 时以运行表面为准；否则优先 CLI，
// 其次 Desktop，最后 VS Code。都未检测到时保留原有的 cli 回退。
func InstallationSurface(home string) SurfaceInstall {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	surfaces := InstalledSurfaces(home)
	if env := runtime.DetectSurface(); env != "" && env != "cli" {
		if surface, ok := surfaceByName(surfaces, env); ok {
			return surface
		}
		version, reason := DetectVersion(home)
		return SurfaceInstall{Surface: env, Version: version, VersionReason: reason}
	}
	for _, want := range []string{"cli", "desktop", "vs-code"} {
		if surface, ok := surfaceByName(surfaces, want); ok {
			return surface
		}
	}
	version, reason := DetectVersion(home)
	return SurfaceInstall{Surface: "cli", Version: version, VersionReason: reason}
}

func surfaceByName(surfaces []SurfaceInstall, name string) (SurfaceInstall, bool) {
	for _, surface := range surfaces {
		if surface.Surface == name {
			return surface, true
		}
	}
	return SurfaceInstall{}, false
}

// DesktopAppCandidates 返回 Claude Desktop 的已知安装证据路径。路径存在只表示
// 安装表面存在，不代表版本可读；.desktop 文件没有版本信息。
func DesktopAppCandidates(home string) []string {
	candidates := []string{"/Applications/Claude.app"}
	if home == "" {
		return candidates
	}
	return append(candidates,
		filepath.Join(home, "Applications", "Claude.app"),
		filepath.Join(home, "AppData", "Local", "Programs", "Claude"),
		filepath.Join(home, ".local", "share", "applications", "claude.desktop"),
	)
}

// DesktopVersionFromPath 读取 Claude Desktop 应用自身的版本：macOS 优先读
// app bundle 的 Info.plist，二进制 plist 或缺失时回退 Electron 的
// app/package.json。这是桌面应用版本，不是内置 Claude Code 引擎版本；
// 引擎版本必须用 DesktopRuntimeVersion。
func DesktopVersionFromPath(path string) (version, source string) {
	info := filepath.Join(path, "Contents", "Info.plist")
	if data, err := os.ReadFile(info); err == nil && !bytes.HasPrefix(data, []byte("bplist")) {
		if v := plistStringValue(data, "CFBundleShortVersionString"); v != "" {
			return v, "info_plist"
		}
	}
	for _, candidate := range []string{
		filepath.Join(path, "Contents", "Resources", "app", "package.json"),
		filepath.Join(path, "resources", "app", "package.json"),
	} {
		if v := packageJSONVersion(candidate); v != "" {
			return v, "app_package_json"
		}
	}
	return "", "unknown"
}

// DesktopRuntimeVersion 返回 Desktop 内置 Claude Code 引擎的最高版本及其目录。
// Desktop 的 Code 会话运行在 <support>/claude-code/<version>/<hash>/... 下，
// 版本目录只有在能找到对应可执行文件时才被采信，避免把未完成的下载当成可用。
func DesktopRuntimeVersion(home string) (version, path string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	for _, root := range desktopRuntimeRoots(home) {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			candidate := strings.TrimSpace(entry.Name())
			if _, ok := compareVersions(candidate, "0.0.0"); !ok {
				continue
			}
			dir := filepath.Join(root, candidate)
			if !desktopRuntimeInstalled(dir) {
				continue
			}
			if version == "" {
				version, path = candidate, dir
				continue
			}
			if cmp, ok := compareVersions(candidate, version); ok && cmp > 0 {
				version, path = candidate, dir
			}
		}
	}
	return version, path
}

func desktopRuntimeRoots(home string) []string {
	return []string{
		filepath.Join(home, "Library", "Application Support", "Claude-3p", "claude-code"),
		filepath.Join(home, "Library", "Application Support", "Claude", "claude-code"),
		filepath.Join(home, "AppData", "Roaming", "Claude", "claude-code"),
		filepath.Join(home, "AppData", "Roaming", "Claude-3p", "claude-code"),
		filepath.Join(home, "AppData", "Local", "Claude", "claude-code"),
		filepath.Join(home, ".config", "Claude", "claude-code"),
		filepath.Join(home, ".config", "Claude-3p", "claude-code"),
	}
}

func desktopRuntimeInstalled(dir string) bool {
	patterns := []string{
		filepath.Join(dir, "*", "claude.app", "Contents", "MacOS", "claude"),
		filepath.Join(dir, "*", "claude"),
		filepath.Join(dir, "*", "claude.exe"),
	}
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err == nil && len(matches) > 0 {
			return true
		}
	}
	return false
}

// plistStringValue 从 XML plist 中读取顶层 key 对应的字符串值。只用于
// CFBundleShortVersionString，不解析其他字段；二进制 plist 由调用方跳过。
func plistStringValue(data []byte, key string) string {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	pending := false
	for {
		token, err := decoder.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "key":
			pending = false
			var name string
			if decoder.DecodeElement(&name, &start) == nil && strings.TrimSpace(name) == key {
				pending = true
			}
		case "string":
			if !pending {
				continue
			}
			var value string
			if decoder.DecodeElement(&value, &start) == nil {
				return strings.TrimSpace(value)
			}
			pending = false
		default:
			// key 后可能跟 array/bool 等非字符串值；本函数只关心字符串版本号。
			pending = false
		}
	}
}

func packageJSONVersion(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var doc struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	return strings.TrimSpace(doc.Version)
}

// vsCodeExtensionGlobs 与安装发现保持一致：VS Code、Insiders、Cursor、
// Windsurf 与 VSCode OSS。
var vsCodeExtensionGlobs = []string{
	".vscode/extensions/anthropic.claude-code-*",
	".vscode-insiders/extensions/anthropic.claude-code-*",
	".vscode-oss/extensions/anthropic.claude-code-*",
	".cursor/extensions/anthropic.claude-code-*",
	".windsurf/extensions/anthropic.claude-code-*",
}

func firstVSCodeExtension(home string) (path, version string, ok bool) {
	for _, pattern := range vsCodeExtensionGlobs {
		matches, err := filepath.Glob(filepath.Join(home, pattern))
		if err != nil || len(matches) == 0 {
			continue
		}
		sort.Strings(matches)
		for _, match := range matches {
			if info, err := os.Stat(match); err != nil || !info.IsDir() {
				continue
			}
			return match, packageJSONVersion(filepath.Join(match, "package.json")), true
		}
	}
	return "", "", false
}

// cliVersion 执行 `<claude> --version` 并提取语义化版本号。
func cliVersion(path string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := claudeCommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", "无法执行 claude --version（未安装或不可执行）"
	}
	if match := versionPattern.FindString(string(out)); match != "" {
		return match, ""
	}
	return "", "claude --version 输出中没有版本号"
}

func firstExistingPath(candidates []string) string {
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// capabilitiesForInstalls 为每个已安装表面各上报一份能力。Hook 条目在所有
// 表面共享同一份用户 settings，但版本与 Mods 门槛按表面区分。平台探针能力
// 与 Mods 安装状态与表面无关，按 (name, surface) 去重，避免重复上报。
func capabilitiesForInstalls(settingsPath string, installs []SurfaceInstall, axivowStateDir string) []adapter.Capability {
	var all []adapter.Capability
	for _, install := range installs {
		all = append(all, capabilitiesFor(settingsPath, install.Version, install.VersionReason, install.Surface, axivowStateDir)...)
	}
	// Mods 插件按用户安装一次，mods-install.json 只记录安装时的目标表面与版本门槛。
	// 其他表面不继承该表面决定的 Mods 状态，避免把 CLI 门槛下安装的插件声称为
	// VS Code/Desktop 同样支持；这些表面的 Hook 能力仍然照常上报。
	modsSurface := installedModsSurface(axivowStateDir)
	seen := make(map[string]bool, len(all))
	out := all[:0]
	for _, capability := range all {
		if modsSurface != "" && isModsCapability(capability.Name) && capability.Surface != modsSurface {
			continue
		}
		key := capability.Name + "\x00" + capability.Surface
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, capability)
	}
	return out
}

func installedModsSurface(axivowStateDir string) string {
	if axivowStateDir == "" {
		return ""
	}
	status, err := LoadModsStatus(ModsStatusPath(filepath.Join(axivowStateDir, "mods-bridge.json")))
	if err != nil {
		return ""
	}
	return status.Surface
}

func isModsCapability(name string) bool {
	return name == "mods.install" || strings.HasPrefix(name, "mods:")
}
