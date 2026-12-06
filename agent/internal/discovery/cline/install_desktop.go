package cline

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// desktopInfo 是 macOS app bundle 中与发现相关的信息。
type desktopInfo struct {
	version       string
	versionSource string
	plistFormat   string
	bundleID      string
}

func appDirs(env *environment) []string {
	if env.opts.appDirs != nil {
		return env.opts.appDirs
	}
	return []string{"/Applications", filepath.Join(env.opts.Home, "Applications")}
}

// discoverDesktopInstalls 只在 macOS 扫描 Desktop app bundle。Windows/Linux 的
// Desktop 安装路径未核实，由 Snapshot.Scopes 标记 unknown，不猜测路径。
func discoverDesktopInstalls(env *environment) ([]inventory.Asset, bool) {
	if env.goos != "darwin" {
		return nil, true
	}
	complete := true
	var assets []inventory.Asset
	for _, root := range appDirs(env) {
		entries, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			complete = false
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".app") ||
				!strings.Contains(strings.ToLower(name), "cline") {
				continue
			}
			bundle := filepath.Join(root, name)
			info, ok := inspectDesktopBundle(bundle)
			if !ok {
				complete = false
			}
			if info.bundleID != "" && info.bundleID != "bot.cline.app" &&
				!strings.Contains(strings.ToLower(info.bundleID), "cline") {
				continue
			}
			key := "cline:install:desktop:" + shortFingerprint(bundle)
			a := newProductAsset(inventory.AssetAgent, key)
			a.SourcePath = bundle
			a.ProductVersion = info.version
			metadata := map[string]any{
				"surface":        "desktop",
				"install_path":   bundle,
				"version_source": info.versionSource,
				"installation":   "desktop_app",
			}
			if info.bundleID != "" {
				metadata["bundle_id"] = info.bundleID
			}
			if info.plistFormat != "" {
				metadata["info_plist_format"] = info.plistFormat
			}
			if info.version == "" {
				metadata["version_unparsed"] = true
			}
			a.Metadata = metadata
			assets = append(assets, a)
		}
	}
	return assets, complete
}

// inspectDesktopBundle 读取 Info.plist 的 CFBundleIdentifier/CFBundleShortVersionString。
// 二进制 plist 不回退解析内容，而是读取 Electron app 的 package.json 版本；
// 两者都不可用时版本留空（unknown）。
func inspectDesktopBundle(bundle string) (desktopInfo, bool) {
	info := desktopInfo{versionSource: "unknown"}
	complete := true
	plistPath := filepath.Join(bundle, "Contents", "Info.plist")
	data, err := fsread.ReadFile(plistPath)
	switch {
	case err == nil:
		if bytes.HasPrefix(data, []byte("bplist")) {
			info.plistFormat = "binary"
		} else {
			info.plistFormat = "xml"
			pairs, parseErr := execpaths.PlistStrings(data)
			if parseErr != nil {
				complete = false
			} else {
				info.bundleID = pairs["CFBundleIdentifier"]
				if version := pairs["CFBundleShortVersionString"]; version != "" {
					info.version = version
					info.versionSource = "info_plist"
				}
			}
		}
	case os.IsNotExist(err):
		// 匹配到 Cline.app 但没有 Info.plist：安装证据不完整。
		complete = false
	default:
		complete = false
	}

	if info.version == "" {
		if version, ok := readAppPackageVersion(bundle); ok {
			info.version = version
			info.versionSource = "app_package_json"
		}
	}
	return info, complete
}

func readAppPackageVersion(bundle string) (string, bool) {
	data, err := fsread.ReadFile(filepath.Join(bundle, "Contents", "Resources", "app", "package.json"))
	if err != nil {
		return "", false
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil || pkg.Version == "" {
		return "", false
	}
	return pkg.Version, true
}
