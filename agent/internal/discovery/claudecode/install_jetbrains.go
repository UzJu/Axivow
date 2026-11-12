package claudecode

import (
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// jetbrainsRootDirs 是 JetBrains IDE 用户数据目录相对 home 的固定位置。
// 具体 IDE 产品目录通过 ReadDir 枚举，不做名称白名单。
var jetbrainsRootDirs = map[string][]string{
	"darwin":  {"Library/Application Support/JetBrains"},
	"windows": {"AppData/Roaming/JetBrains"},
	"linux":   {".local/share/JetBrains"},
}

// jetbrainsRoots 返回当前 OS 下 JetBrains 用户数据根目录的绝对路径。
// 未知/其他 OS 沿用 Linux 位置，与 Cline 等其他适配器的约定一致。
func jetbrainsRoots(home, goos string) []string {
	rels, ok := jetbrainsRootDirs[goos]
	if !ok {
		rels = jetbrainsRootDirs["linux"]
	}
	roots := make([]string, 0, len(rels))
	for _, rel := range rels {
		roots = append(roots, filepath.Join(home, filepath.FromSlash(rel)))
	}
	return roots
}

// jetbrainsPluginVersion 从插件目录名中提取 semver 形式版本。JetBrains 插件目录
// 通常以插件 ID 命名而不带版本，此时返回空字符串，由调用方标记 version_unparsed。
var jetbrainsPluginVersion = regexp.MustCompile(`\d+\.\d+\.\d+`)

// discoverJetBrainsInstalls 在 <root>/<Product>/plugins/ 下查找名称含 claude 的
// 插件目录，作为 JetBrains 运行表面的安装证据。只记录目录与可解析的版本，
// 不读取插件内容或认证数据；根目录/插件目录不存在属于“没有该资产”，
// 读取失败（权限等）使来源不完整。
func discoverJetBrainsInstalls(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	scope := scopedScope("install", opts.Home)
	roots := opts.jetbrainsRoots
	if roots == nil {
		roots = jetbrainsRoots(opts.Home, goruntime.GOOS)
	}
	for _, root := range roots {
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
			pluginsDir := filepath.Join(root, product.Name(), "plugins")
			entries, err := os.ReadDir(pluginsDir)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				complete = false
				continue
			}
			for _, entry := range entries {
				if !entry.IsDir() || !strings.Contains(strings.ToLower(entry.Name()), "claude") {
					continue
				}
				pluginDir := filepath.Join(pluginsDir, entry.Name())
				version := jetbrainsPluginVersion.FindString(entry.Name())
				a := newAgentAsset(scope, "claude:jetbrains:"+product.Name()+"/"+entry.Name())
				a.SourcePath = pluginDir
				a.ProductVersion = version
				a.Metadata = map[string]any{
					"surface":      "jetbrains",
					"ide":          product.Name(),
					"plugin":       entry.Name(),
					"install_path": pluginDir,
				}
				if version == "" {
					a.Metadata["version_unparsed"] = true
				} else {
					a.Metadata["version_source"] = "plugin_directory"
				}
				assets = append(assets, a)
			}
		}
	}
	return assets, complete
}
