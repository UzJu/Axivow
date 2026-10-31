package cline

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// jetbrainsRoots 返回 JetBrains 插件根目录。三条路径是 JetBrains IDE 的固定用户数据
// 位置；具体 IDE 产品目录通过 ReadDir 枚举，插件判定使用 plugins/cline/lib/cline-*.jar。
func jetbrainsRoots(home, goos string) []string {
	switch goos {
	case "windows":
		return []string{filepath.Join(home, "AppData", "Roaming", "JetBrains")}
	case "darwin":
		return []string{filepath.Join(home, "Library", "Application Support", "JetBrains")}
	default:
		return []string{filepath.Join(home, ".local", "share", "JetBrains")}
	}
}

func discoverJetBrainsInstalls(env *environment) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, root := range jetbrainsRoots(env.opts.Home, env.goos) {
		products, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			complete = false
			continue
		}
		for _, product := range products {
			if !product.IsDir() {
				continue
			}
			libDir := filepath.Join(root, product.Name(), "plugins", "cline", "lib")
			entries, err := os.ReadDir(libDir)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				complete = false
				continue
			}
			for _, entry := range entries {
				name := entry.Name()
				if entry.IsDir() || !strings.HasPrefix(name, "cline-") || !strings.HasSuffix(name, ".jar") {
					continue
				}
				jar := filepath.Join(libDir, name)
				version := strings.TrimSuffix(strings.TrimPrefix(name, "cline-"), ".jar")
				key := "cline:install:jetbrains:" + product.Name() + ":" + shortFingerprint(env.opts.Home)
				a := newProductAsset(inventory.AssetAgent, key)
				a.SourcePath = jar
				a.ProductVersion = version
				a.Metadata = map[string]any{
					"surface":        "jetbrains",
					"plugin_id":      "bot.cline",
					"ide":            product.Name(),
					"install_path":   jar,
					"version_source": "jar_filename",
					"installation":   "jetbrains_marketplace",
				}
				if version == "" {
					a.Metadata["version_source"] = "unknown"
					a.Metadata["version_unparsed"] = true
				}
				assets = append(assets, a)
				break
			}
		}
	}
	return assets, complete
}
