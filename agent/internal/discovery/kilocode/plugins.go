package kilocode

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// projectPluginDirs 是 Kilo 实际扫描的顶层插件目录（含旧版目录）。
var projectPluginDirs = []string{
	filepath.Join(".kilo", "plugin"),
	filepath.Join(".kilo", "plugins"),
	filepath.Join(".kilocode", "plugin"),
	filepath.Join(".kilocode", "plugins"),
}

// discoverProjectPlugins marks top-level project plugin files as risk assets.
// Only path, size, hash, symlink and read-error evidence are recorded; content
// is never read beyond hashing.
func discoverProjectPlugins(scope, workspace string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, pluginDir := range projectPluginDirs {
		dir := filepath.Join(workspace, pluginDir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			assets = append(assets, brokenPluginDirAsset(scope, pluginDir, dir, err))
			complete = false
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if !isPluginFileName(entry.Name()) {
				continue
			}
			rel := filepath.ToSlash(filepath.Join(pluginDir, entry.Name()))
			path := filepath.Join(dir, entry.Name())
			info, err := os.Lstat(path)
			if err != nil {
				assets = append(assets, brokenPluginAsset(scope, rel, path, false, err))
				complete = false
				continue
			}
			symlink := info.Mode()&os.ModeSymlink != 0
			if symlink {
				target, statErr := os.Stat(path)
				if statErr != nil {
					assets = append(assets, brokenPluginAsset(scope, rel, path, true, statErr))
					complete = false
					continue
				}
				info = target
			}
			if !info.Mode().IsRegular() {
				continue
			}
			evidence, err := readEvidence(path, false)
			if err != nil {
				assets = append(assets, brokenPluginAsset(scope, rel, path, symlink, err))
				complete = false
				continue
			}
			a := newAsset(inventory.AssetPlugin, scope, "kilocode:project_plugin:"+rel)
			a.SourcePath = path
			a.SourceHash = evidence.hash
			a.Metadata = map[string]any{
				"kind":       "project_plugin",
				"risk_asset": true,
				"size_bytes": evidence.size,
				"sha256":     evidence.hash,
				"symlink":    evidence.symlink,
			}
			if evidence.truncated {
				a.Metadata["truncated"] = true
				complete = false
			}
			assets = append(assets, a)
		}
	}
	return assets, complete
}

func brokenPluginAsset(scope, rel, path string, symlink bool, err error) inventory.Asset {
	a := newAsset(inventory.AssetPlugin, scope, "kilocode:project_plugin:"+rel)
	a.SourcePath = path
	a.PermissionState = inventory.PermissionUnsupported
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"kind":       "project_plugin",
		"risk_asset": true,
		"symlink":    symlink,
		"read_error": err.Error(),
	}
	return a
}

func brokenPluginDirAsset(scope, pluginDir, dir string, err error) inventory.Asset {
	key := filepath.ToSlash(filepath.Clean(pluginDir))
	a := newAsset(inventory.AssetPlugin, scope, "kilocode:project_plugin_dir:"+key)
	a.SourcePath = dir
	a.PermissionState = inventory.PermissionDenied
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"kind":       "project_plugin_dir",
		"risk_asset": true,
		"read_error": err.Error(),
	}
	return a
}

func isPluginFileName(name string) bool {
	return strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".ts")
}
