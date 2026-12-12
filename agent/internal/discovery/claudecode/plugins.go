package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	adapterclaudecode "github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// splitPluginKey 拆分 enabledPlugins 的键：插件名@marketplace。插件名本身
// 含 "@" 的极端情况无法与 marketplace 后缀区分，这是已知限制。
func splitPluginKey(key string) (name, marketplace string) {
	name, marketplace, _ = strings.Cut(key, "@")
	return strings.TrimSpace(name), strings.TrimSpace(marketplace)
}

// parseEnabledPlugins 解析一个 settings 文件中的 enabledPlugins。键可能是
// "name" 或 "name@marketplace"，按插件名聚合启用状态。同一插件名在不同
// marketplace 下启停冲突时标记 ambiguous，调用方不得据此认为插件已启用。
// 非布尔值按“出现即启用”处理，兼容旧写法。
func parseEnabledPlugins(rawPlugins map[string]json.RawMessage) (enabled, ambiguous map[string]bool, marketplaces map[string]string) {
	enabled = make(map[string]bool, len(rawPlugins))
	ambiguous = map[string]bool{}
	marketplaces = map[string]string{}
	keys := make([]string, 0, len(rawPlugins))
	for key := range rawPlugins {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		name, marketplace := splitPluginKey(key)
		if name == "" {
			continue
		}
		value := true
		var parsed bool
		if json.Unmarshal(rawPlugins[key], &parsed) == nil {
			value = parsed
		}
		if previous, ok := enabled[name]; ok && previous != value {
			ambiguous[name] = true
		}
		enabled[name] = value
		if marketplace != "" {
			marketplaces[name] = marketplace
		}
	}
	return enabled, ambiguous, marketplaces
}

// pluginEnablement 是用户 settings 中 enabledPlugins 的聚合结果。
// known=false 表示 settings 无法读取/解析，任何插件都不能据此标记为已启用。
type pluginEnablement struct {
	known     bool
	byName    map[string]bool
	ambiguous map[string]bool
}

// loadPluginEnablement 读取用户 settings.json，并由 settings.local.json 覆盖。
// 两个文件都不存在时按 Claude Code 默认（没有启用任何插件）处理，known=true。
func loadPluginEnablement(home string) pluginEnablement {
	e := pluginEnablement{
		known:     true,
		byName:    map[string]bool{},
		ambiguous: map[string]bool{},
	}
	for _, file := range []string{"settings.json", "settings.local.json"} {
		data, err := fsread.ReadFile(filepath.Join(adapterclaudecode.ConfigDir(home), file))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return pluginEnablement{byName: map[string]bool{}, ambiguous: map[string]bool{}}
		}
		var root struct {
			EnabledPlugins map[string]json.RawMessage `json:"enabledPlugins"`
		}
		if json.Unmarshal(data, &root) != nil {
			return pluginEnablement{byName: map[string]bool{}, ambiguous: map[string]bool{}}
		}
		enabled, ambiguous, _ := parseEnabledPlugins(root.EnabledPlugins)
		for name, value := range enabled {
			e.byName[name] = value
			e.ambiguous[name] = ambiguous[name]
		}
	}
	return e
}

// state 返回插件的启用状态与是否可可靠判定。ambiguous（跨 marketplace 冲突）
// 或 settings 不可读时返回 known=false，调用方不得把该插件当成已启用。
func (e pluginEnablement) state(name string) (enabled, known bool) {
	if !e.known || e.ambiguous[name] {
		return false, false
	}
	value, ok := e.byName[name]
	if !ok {
		// 未在 enabledPlugins 中列出：Claude Code 中即未启用。
		return false, true
	}
	return value, true
}

// discoverPlugins 扫描插件 manifest 与插件内 Skill，并补充项目 npm/npx 供应链
// 依赖版本（只读 package.json/锁文件，不执行 npm/npx）。
func discoverPlugins(opts Options) ([]inventory.Asset, bool) {
	assets, complete := discoverPluginDirs(opts)
	packages, packagesOK := discoverProjectPackages(opts)
	assets = append(assets, packages...)
	if !packagesOK {
		complete = false
	}
	return assets, complete
}

// discoverPluginDirs 扫描插件目录中的 manifest（`.claude-plugin/plugin.json` 或
// 插件根目录的 `plugin.json`），记录 name/version/components/hash，并把插件内的
// `skills/**/SKILL.md` 作为 Skill 资产。settings.enabledPlugins 的名称仍由
// parseSettings 发现，二者按插件名去重合并。只有已启用插件才产出资产并扫描其
// Skill；未启用（enabledPlugins=false 或未列出）的插件只属于发现覆盖信息。
func discoverPluginDirs(opts Options) ([]inventory.Asset, bool) {
	root := filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "plugins")
	scope := scopedScope("user-plugins", opts.Home)
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := newAsset(inventory.AssetPlugin, scope, "plugins-root")
		a.AssetID = assetID(inventory.AssetPlugin, scope+":plugins-root")
		a.SourcePath = root
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"reason": "读取插件目录失败：" + err.Error()}
		return []inventory.Asset{a}, false
	}
	if !info.IsDir() {
		a := newAsset(inventory.AssetPlugin, scope, "plugins-root")
		a.AssetID = assetID(inventory.AssetPlugin, scope+":plugins-root")
		a.SourcePath = root
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{"reason": "插件路径不是目录"}
		return []inventory.Asset{a}, false
	}

	complete := true
	var manifestPaths []string
	if walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			complete = false
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "plugin.json" {
			return nil
		}
		dir := filepath.Dir(path)
		// 只接受 `.claude-plugin/plugin.json`（任意深度缓存）或插件根目录的 plugin.json。
		if filepath.Base(dir) == ".claude-plugin" || filepath.Dir(dir) == root {
			manifestPaths = append(manifestPaths, path)
		}
		return nil
	}); walkErr != nil {
		complete = false
	}
	// 以斜杠形式排序，避免 Windows 的 "\\" 与 "2" 排序关系改变同名插件
	// 的合并结果；同一份缓存树在三个平台上必须选出同一版本。
	sort.Slice(manifestPaths, func(i, j int) bool {
		return filepath.ToSlash(manifestPaths[i]) < filepath.ToSlash(manifestPaths[j])
	})

	enablement := loadPluginEnablement(opts.Home)
	var assets []inventory.Asset
	for _, path := range manifestPaths {
		got, ok := parsePluginManifest(path, scope, opts.Home, enablement)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

// parsePluginManifest 解析单个插件 manifest，并扫描已启用插件根目录下的 skills。
func parsePluginManifest(path, scope, home string, enablement pluginEnablement) ([]inventory.Asset, bool) {
	root := filepath.Dir(path)
	manifestDir := ""
	if filepath.Base(root) == ".claude-plugin" {
		manifestDir = ".claude-plugin"
		root = filepath.Dir(root)
	}
	fallbackName := filepath.Base(root)

	data, err := fsread.ReadFile(path)
	if err != nil {
		// 无法读取 manifest 时只能按目录名判断启用状态；已确认未启用的插件
		// 不产出错误资产，避免 marketplace 缓存噪声。
		if enabled, known := enablement.state(fallbackName); known && !enabled {
			return nil, true
		}
		a := newPluginAsset(fallbackName, path, scope, home)
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata["reason"] = "读取插件 manifest 失败：" + err.Error()
		return []inventory.Asset{a}, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		if enabled, known := enablement.state(fallbackName); known && !enabled {
			return nil, true
		}
		a := newPluginAsset(fallbackName, path, scope, home)
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata["reason"] = "插件 manifest 解析失败，可能不是合法 JSON"
		return []inventory.Asset{a}, false
	}
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	_ = json.Unmarshal(data, &manifest)
	name := strings.TrimSpace(manifest.Name)
	nameFromManifest := name != ""
	if !nameFromManifest {
		name = fallbackName
	}

	enabled, knownState := enablement.state(name)
	if !nameFromManifest && (!knownState || !enabled) {
		// manifest 未声明名称，只能按目录名匹配；匹配不到已启用项时无法
		// 可靠判定启停状态，输出带标记的资产而不是静默丢弃或当成已启用。
		enabled, knownState = false, false
	}
	if knownState && !enabled {
		// 已确认未启用：不产出插件资产，也不扫描其 Skill。
		return nil, true
	}

	a := newPluginAsset(name, path, scope, home)
	a.SourceHash = hashBytes(data)
	a.Version = manifest.Version
	a.Metadata["plugin_root"] = root
	if manifestDir != "" {
		a.Metadata["manifest"] = manifestDir + "/plugin.json"
	} else {
		a.Metadata["manifest"] = "plugin.json"
	}
	if knownState {
		a.Metadata["enabled"] = enabled
	} else {
		// settings 不可读或同名插件跨 marketplace 启停冲突：无法可靠判定，
		// 明确标记，绝不把未确认的插件当成已启用。
		a.Metadata["enabled"] = false
		a.Metadata["enabled_unknown"] = true
	}
	components := map[string]int{}
	for _, component := range []string{"commands", "agents", "skills", "hooks", "mcpServers"} {
		value, ok := raw[component]
		if !ok || len(value) == 0 || string(value) == "null" {
			continue
		}
		components[component] = componentCount(value)
	}
	if len(components) > 0 {
		a.Metadata["components"] = components
	}
	// 插件目录清单：路径 + 大小 + SHA-256；node_modules/.git/cache 跳过，
	// 二进制与超限文件只计数不读取，供 Backend 做插件内容漂移比对。
	manifestComplete := attachDirectoryManifest(&a, root)
	assets := []inventory.Asset{a}
	if !manifestComplete {
		// 目录清单读取失败作为来源不完整上报，但仍保留已确认的组件资产。
		return assets, false
	}
	if !knownState || !enabled {
		// 只有已启用插件的 Skill 才进入资产清单。
		return assets, true
	}

	// 插件中的 Skill 目录同样作为 Skill 资产，仅出现一次。key 前缀加入插件根目录
	// 指纹，避免同名插件存在多个缓存版本时产生重复的 source key 与 AssetID。
	skillsRoot := filepath.Join(root, "skills")
	keyPrefix := name + "/" + shortFingerprint(root) + "/"
	skillAssets, ok := scanSkillRoot(skillsRoot, scopedScope("plugin-skills", home), keyPrefix)
	assets = append(assets, skillAssets...)
	return assets, ok
}

func newPluginAsset(name, path, scope, home string) inventory.Asset {
	a := newAsset(inventory.AssetPlugin, scope, "plugin:"+name)
	a.AssetID = pluginAssetID(home, name)
	a.SourcePath = path
	a.Metadata = map[string]any{"plugin": name, "source": "manifest"}
	return a
}

// componentCount 返回组件声明的条目数；标量声明返回 0。
func componentCount(raw json.RawMessage) int {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		return len(list)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) == nil {
		return len(object)
	}
	return 0
}
