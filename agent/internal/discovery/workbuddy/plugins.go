package workbuddy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const maxPluginManifests = 1000

type pluginEnablement struct {
	known     bool
	byName    map[string]bool
	ambiguous map[string]bool
}

type installedPlugin struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	InstallPath      string `json:"installPath"`
	InstallPathSnake string `json:"install_path"`
	Path             string `json:"path"`
}

func (p installedPlugin) effectivePath() string {
	for _, candidate := range []string{p.InstallPath, p.InstallPathSnake, p.Path} {
		if value := strings.TrimSpace(candidate); value != "" {
			return value
		}
	}
	return ""
}

type pluginManifestRef struct {
	path       string
	pluginRoot string
}

type pluginManifest struct {
	name         string
	version      string
	manifestPath string
	pluginRoot   string
	hasHooks     bool
	components   map[string]int
}

type pluginFact struct {
	name        string
	marketplace string
	version     string
	installPath string
	manifest    *pluginManifest
	installed   bool
	enabled     bool
	sources     map[string]bool
}

// scanPlugins 汇总安装事实（installed_plugins.json）、启用事实
// （settings.enabledPlugins）与 marketplace manifest，输出同时区分
// installed 与 enabled 的插件资产。仅已安装或已启用的插件成为资产。
func scanPlugins(root string) ([]inventory.Asset, bool) {
	scope := scopedScope("workbuddy-user-plugins", root)
	complete := true
	var assets []inventory.Asset

	enablement := loadPluginEnablement(root)

	installed := map[string]installedPlugin{}
	installedKnown := false
	installedPath := filepath.Join(root, "plugins", "installed_plugins.json")
	data, err := fsread.ReadFile(installedPath)
	switch {
	case err == nil:
		parsed, ok := parseInstalledPluginsData(data)
		if !ok {
			assets = append(assets, brokenPluginAsset(installedPath, scope, inventory.PermissionUnsupported, "installed_plugins.json 解析失败，可能不是合法 JSON"))
			complete = false
		} else {
			installed = parsed
			installedKnown = true
		}
	case os.IsNotExist(err):
		// 没有安装记录：安装状态未知，但不属于扫描失败。
	default:
		assets = append(assets, brokenPluginAsset(installedPath, scope, inventory.PermissionDenied, readFailureReason("读取 installed_plugins.json", err)))
		complete = false
	}

	refs, ok := collectPluginManifestRefs(root)
	if !ok {
		complete = false
	}
	var manifests []pluginManifest
	for _, ref := range refs {
		manifest, err := readPluginManifest(ref)
		if err != nil {
			assets = append(assets, brokenPluginAsset(ref.path, scopedScope("workbuddy-plugin-manifest", ref.pluginRoot), inventory.PermissionUnsupported, "插件 manifest 读取或解析失败"))
			complete = false
			continue
		}
		manifests = append(manifests, manifest)
	}

	facts := map[string]*pluginFact{}
	factFor := func(name string) *pluginFact {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil
		}
		fact := facts[name]
		if fact == nil {
			fact = &pluginFact{name: name, sources: map[string]bool{}}
			facts[name] = fact
		}
		return fact
	}

	for _, spec := range sortedMapKeys(installed) {
		entry := installed[spec]
		name, marketplace := splitPluginKey(spec)
		if name == "" {
			name = strings.TrimSpace(entry.Name)
		}
		fact := factFor(name)
		if fact == nil {
			continue
		}
		fact.installed = true
		fact.sources["installed_plugins"] = true
		if marketplace != "" {
			fact.marketplace = marketplace
		}
		if entry.Version != "" && fact.version == "" {
			fact.version = entry.Version
		}
		if path := entry.effectivePath(); path != "" && fact.installPath == "" {
			fact.installPath = path
		}
	}
	for _, name := range sortedMapKeys(enablement.byName) {
		fact := factFor(name)
		if fact == nil {
			continue
		}
		fact.enabled = enablement.byName[name]
		fact.sources["settings"] = true
	}
	for _, manifest := range manifests {
		fact := factFor(manifest.name)
		if fact == nil {
			continue
		}
		fact.sources["manifest"] = true
		if fact.manifest == nil {
			copied := manifest
			fact.manifest = &copied
		}
		if fact.version == "" {
			fact.version = manifest.version
		}
	}

	for _, name := range sortedMapKeys(facts) {
		fact := facts[name]
		installedState := fact.installed
		installedStateKnown := installedKnown
		enabledState := fact.enabled
		enabledStateKnown := enablement.known && !enablement.ambiguous[name]
		if !installedState && !enabledState {
			// 没有安装、也没有启用事实的插件（例如仅存在于 marketplace）不是资产。
			continue
		}

		a := newAsset(inventory.AssetPlugin, scope, "workbuddy:plugin:"+name)
		a.AssetID = assetID(inventory.AssetPlugin, "workbuddy:plugin:"+filepath.ToSlash(filepath.Clean(root))+"/"+name)
		if fact.version != "" {
			a.Version = fact.version
		}
		meta := map[string]any{
			"plugin":           name,
			"source":           "plugin_facts",
			"content_uploaded": false,
		}
		if fact.marketplace != "" {
			meta["marketplace"] = fact.marketplace
		}
		if installedStateKnown {
			meta["installed"] = installedState
		} else {
			meta["installed_unknown"] = true
		}
		if enabledStateKnown {
			meta["enabled"] = enabledState
		} else {
			meta["enabled_unknown"] = true
		}
		if fact.installPath != "" {
			meta["install_path"] = fact.installPath
		}
		if fact.manifest != nil {
			meta["manifest_path"] = fact.manifest.manifestPath
			meta["plugin_root"] = fact.manifest.pluginRoot
			meta["has_hooks"] = fact.manifest.hasHooks
			if len(fact.manifest.components) > 0 {
				meta["components"] = fact.manifest.components
			}
			a.SourcePath = fact.manifest.manifestPath
		} else if fact.installPath != "" {
			a.SourcePath = fact.installPath
		}
		meta["sources"] = sortedMapKeys(fact.sources)
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets, complete
}

func brokenPluginAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetPlugin, scope, "workbuddy:plugin:broken:"+shortFingerprint(path))
	a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// splitPluginKey 拆分 enabledPlugins 的键：插件名@marketplace。
func splitPluginKey(key string) (name, marketplace string) {
	name, marketplace, _ = strings.Cut(key, "@")
	return strings.TrimSpace(name), strings.TrimSpace(marketplace)
}

// parseEnabledPlugins 解析 enabledPlugins。非布尔值按“出现即启用”处理；
// 对象形式读取其 enabled 字段。同名插件跨 marketplace 启停冲突时标记 ambiguous。
func parseEnabledPlugins(rawPlugins map[string]json.RawMessage) (enabled, ambiguous map[string]bool, marketplaces map[string]string) {
	enabled = make(map[string]bool, len(rawPlugins))
	ambiguous = map[string]bool{}
	marketplaces = map[string]string{}
	for _, key := range sortedMapKeys(rawPlugins) {
		name, marketplace := splitPluginKey(key)
		if name == "" {
			continue
		}
		value := true
		var parsed bool
		if json.Unmarshal(rawPlugins[key], &parsed) == nil {
			value = parsed
		} else {
			var object struct {
				Enabled *bool `json:"enabled"`
			}
			if json.Unmarshal(rawPlugins[key], &object) == nil && object.Enabled != nil {
				value = *object.Enabled
			}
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

// loadPluginEnablement 读取数据根的 settings.json，并由 settings.local.json 覆盖。
// 两个文件都不存在时按“没有启用任何插件”处理；任一文件不可读/不可解析时
// known=false，调用方不得把未确认的插件当成已启用。
func loadPluginEnablement(root string) pluginEnablement {
	enablement := pluginEnablement{
		known:     true,
		byName:    map[string]bool{},
		ambiguous: map[string]bool{},
	}
	for _, file := range []string{"settings.json", "settings.local.json"} {
		data, err := fsread.ReadFile(filepath.Join(root, file))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return pluginEnablement{byName: map[string]bool{}, ambiguous: map[string]bool{}}
		}
		var settings struct {
			EnabledPlugins map[string]json.RawMessage `json:"enabledPlugins"`
		}
		if json.Unmarshal(data, &settings) != nil {
			return pluginEnablement{byName: map[string]bool{}, ambiguous: map[string]bool{}}
		}
		enabled, ambiguous, _ := parseEnabledPlugins(settings.EnabledPlugins)
		for name, value := range enabled {
			enablement.byName[name] = value
			enablement.ambiguous[name] = ambiguous[name]
		}
	}
	return enablement
}

// parseInstalledPluginsData 兼容两种 installed_plugins.json 形态：
// {"plugins": {spec: entry}} 与直接 {spec: entry}。条目可以是对象或数组。
// 无 plugins 包装时只接受值形如插件条目的键，避免把 version/format 等
// 元数据键当成插件。
func parseInstalledPluginsData(data []byte) (map[string]installedPlugin, bool) {
	var envelope struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(data, &envelope); err == nil && envelope.Plugins != nil {
		return decodeInstalledPlugins(envelope.Plugins), true
	}
	var direct map[string]json.RawMessage
	if err := json.Unmarshal(data, &direct); err != nil {
		return nil, false
	}
	return decodeInstalledPlugins(filterPluginEntries(direct)), true
}

// filterPluginEntries 只保留值形如插件条目（JSON 对象或数组）的键。
func filterPluginEntries(entries map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(entries))
	for spec, raw := range entries {
		if strings.TrimSpace(spec) == "" || !looksLikePluginEntry(raw) {
			continue
		}
		out[spec] = raw
	}
	return out
}

// looksLikePluginEntry 判断原始值是否是插件条目形态：对象或数组。
func looksLikePluginEntry(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return false
	}
	switch trimmed[0] {
	case '{':
		var object map[string]json.RawMessage
		return json.Unmarshal([]byte(trimmed), &object) == nil
	case '[':
		var list []json.RawMessage
		return json.Unmarshal([]byte(trimmed), &list) == nil
	default:
		return false
	}
}

func decodeInstalledPlugins(entries map[string]json.RawMessage) map[string]installedPlugin {
	out := make(map[string]installedPlugin, len(entries))
	for spec, raw := range entries {
		entry := installedPlugin{}
		var list []installedPlugin
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			entry = list[0]
		} else {
			_ = json.Unmarshal(raw, &entry)
		}
		out[spec] = entry
	}
	return out
}

// collectPluginManifestRefs 扫描 plugins 与 marketplaces 下的 plugin.json。
// 同一插件根只保留一个 manifest；超过上限时来源不完整。
func collectPluginManifestRefs(root string) ([]pluginManifestRef, bool) {
	complete := true
	seen := map[string]bool{}
	var refs []pluginManifestRef
	for _, base := range []string{
		filepath.Join(root, "plugins"),
		filepath.Join(root, "marketplaces"),
	} {
		info, err := os.Stat(base)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			complete = false
			continue
		}
		if !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(base, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				complete = false
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".git", "cache":
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() != "plugin.json" {
				return nil
			}
			if len(refs) >= maxPluginManifests {
				complete = false
				return nil
			}
			dir := filepath.Dir(path)
			pluginRoot := dir
			switch filepath.Base(dir) {
			case ".codebuddy-plugin", ".workbuddy-plugin", ".claude-plugin":
				pluginRoot = filepath.Dir(dir)
			}
			if seen[pluginRoot] {
				return nil
			}
			seen[pluginRoot] = true
			refs = append(refs, pluginManifestRef{path: path, pluginRoot: pluginRoot})
			return nil
		})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].path < refs[j].path })
	return refs, complete
}

func readPluginManifest(ref pluginManifestRef) (pluginManifest, error) {
	data, err := fsread.ReadFile(ref.path)
	if err != nil {
		return pluginManifest{}, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return pluginManifest{}, err
	}
	manifest := pluginManifest{
		name:         firstJSONString(raw, "name"),
		version:      firstJSONString(raw, "version"),
		manifestPath: ref.path,
		pluginRoot:   ref.pluginRoot,
	}
	if manifest.name == "" {
		manifest.name = filepath.Base(ref.pluginRoot)
	}
	for _, component := range []string{"commands", "agents", "skills", "hooks", "mcpServers"} {
		value, ok := raw[component]
		if !ok || isJSONNull(value) {
			continue
		}
		if manifest.components == nil {
			manifest.components = map[string]int{}
		}
		manifest.components[component] = componentCount(value)
		if component == "hooks" {
			manifest.hasHooks = true
		}
	}
	return manifest, nil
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

// firstJSONString 返回第一个非空字符串字段值，未知字段不做解析。
func firstJSONString(object map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		raw, ok := object[key]
		if !ok {
			continue
		}
		var value string
		if json.Unmarshal(raw, &value) != nil {
			continue
		}
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
