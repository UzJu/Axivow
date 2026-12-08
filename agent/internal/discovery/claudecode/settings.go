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

// discoverSettings 解析用户级与项目级 settings.json 及 settings.local.json。
func discoverSettings(opts Options) ([]inventory.Asset, bool) {
	enablement := loadPluginEnablement(opts.Home)
	type source struct {
		path  string
		scope string
		// userSettings 表示该文件是用户级 settings，插件启停应以用户
		// enabledPlugins 的最终状态为准（settings.local.json 覆盖 settings.json）。
		userSettings bool
	}
	sources := []source{
		{filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "settings.json"), scopedScope("user-settings", opts.Home), true},
		{filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "settings.local.json"), scopedScope("user-settings-local", opts.Home), true},
	}
	for _, ws := range opts.Workspaces {
		sources = append(sources,
			source{filepath.Join(ws, ".claude", "settings.json"), scopedScope("project-settings", ws), false},
			source{filepath.Join(ws, ".claude", "settings.local.json"), scopedScope("project-settings-local", ws), false},
		)
	}
	complete := true
	var assets []inventory.Asset
	for _, s := range sources {
		got, ok := parseSettings(s.path, s.scope, opts.Home, enablement, s.userSettings)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

// parseSettings 解析单个 Settings 文件：Hook、Plugin 与模型端点。
// env/header/token 字段只记录键名与“存在”，值绝不采集。
func parseSettings(path, scope, home string, enablement pluginEnablement, userSettings bool) ([]inventory.Asset, bool) {
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, false
	}
	sourceHash := hashBytes(data)
	var assets []inventory.Asset

	// Hooks：只记录包含用户自建 Hook 的事件；安装器写入的 Axivow Hook
	// （command 含 AXIVOW_MANAGED_HOOK=1）不计入资产。
	if raw, ok := root["hooks"]; ok {
		var hooks map[string][]json.RawMessage
		if json.Unmarshal(raw, &hooks) != nil {
			return assets, false
		}
		events := make([]string, 0, len(hooks))
		for event := range hooks {
			events = append(events, event)
		}
		sort.Strings(events)
		for _, event := range events {
			userHooks := userHookCount(hooks[event])
			if userHooks == 0 {
				continue
			}
			a := newAsset(inventory.AssetHook, scope, "hook:"+event)
			a.AssetID = assetID(inventory.AssetHook, scope+":hook:"+event)
			a.SourcePath = path
			a.SourceHash = sourceHash
			a.Metadata = map[string]any{"event": event, "user_hook_count": userHooks}
			assets = append(assets, a)
		}
	}

	// Plugins：只记录已启用的插件；未启用或启停状态无法可靠判定的条目
	// 不属于资产，manifest 详情由 discoverPlugins 补充。
	if raw, ok := root["enabledPlugins"]; ok {
		var plugins map[string]json.RawMessage
		if json.Unmarshal(raw, &plugins) != nil {
			return assets, false
		}
		enabledPlugins, ambiguous, marketplaces := parseEnabledPlugins(plugins)
		names := make([]string, 0, len(enabledPlugins))
		for name := range enabledPlugins {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if !enabledPlugins[name] || ambiguous[name] {
				continue
			}
			// 用户级 settings 以最终生效的启停状态为准（settings.local.json
			// 覆盖 settings.json），避免已被禁用的插件因早期文件而残留资产。
			if userSettings {
				if effective, known := enablement.state(name); !known || !effective {
					continue
				}
			}
			a := newAsset(inventory.AssetPlugin, scope, "plugin:"+name)
			a.AssetID = pluginAssetID(home, name)
			a.SourcePath = path
			a.SourceHash = sourceHash
			meta := map[string]any{"plugin": name, "source": "settings", "enabled": true}
			if marketplace := marketplaces[name]; marketplace != "" {
				meta["marketplace"] = marketplace
			}
			a.Metadata = meta
			assets = append(assets, a)
		}
	}

	// 模型端点：只采集地址类变量，credentials 变量一律忽略。
	if raw, ok := root["env"]; ok {
		var env map[string]string
		if json.Unmarshal(raw, &env) != nil {
			return assets, false
		}
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !isEndpointEnv(k) {
				continue
			}
			norm := normalizeEndpoint(env[k])
			if norm == "" {
				continue
			}
			a := newAsset(inventory.AssetModelEndpoint, scope, "endpoint:"+k)
			a.AssetID = assetID(inventory.AssetModelEndpoint, scope+":endpoint:"+k)
			a.SourcePath = path
			a.SourceHash = sourceHash
			a.Metadata = map[string]any{"env_var": k, "endpoint": norm, "source": "settings"}
			assets = append(assets, a)
		}
	}

	// settings.model 是声明的模型证据，不是网络端点，单独记录。
	if raw, ok := root["model"]; ok {
		var model string
		if json.Unmarshal(raw, &model) == nil {
			model = strings.TrimSpace(model)
			if model != "" {
				a := newAsset(inventory.AssetModelEndpoint, scope, "model:"+scope)
				a.AssetID = assetID(inventory.AssetModelEndpoint, scope+":model")
				a.SourcePath = path
				a.SourceHash = sourceHash
				a.Metadata = map[string]any{
					"model":  model,
					"source": "settings",
					"kind":   "model_declaration",
				}
				assets = append(assets, a)
			}
		}
	}
	return assets, true
}

// axivowManagedHookMarker 是 Axivow 安装器写入 Hook 命令的标记。Windows
// 安装改用 `--managed-by axivow`，两种都识别，避免升级前的旧 Hook 被误算成
// 用户自建 Hook。
const axivowManagedHookMarker = "AXIVOW_MANAGED_HOOK=1"

// isAxivowManagedHookCommand 判断 Hook 命令是否由 Axivow 安装器注册。
func isAxivowManagedHookCommand(command string) bool {
	return strings.Contains(command, axivowManagedHookMarker) ||
		strings.Contains(command, "--managed-by axivow")
}

// userHookCount 返回一个事件下由用户自建的 Hook 数量。只有 command 类型
// （或无法解析的分组）才算潜在用户 Hook；Axivow 自注册命令不计入。
func userHookCount(groups []json.RawMessage) int {
	count := 0
	for _, raw := range groups {
		var group struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		}
		if json.Unmarshal(raw, &group) != nil {
			// 无法解析的分组仍可能包含用户 Hook，按用户 Hook 计，避免静默漏报。
			count++
			continue
		}
		for _, h := range group.Hooks {
			if h.Command == "" {
				if h.Type != "" && h.Type != "command" {
					count++
				}
				continue
			}
			if !isAxivowManagedHookCommand(h.Command) {
				count++
			}
		}
	}
	return count
}
