package codex

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// codexConfig 只声明 Axivow 需要读取的 Codex 配置字段；其余第三方字段被忽略。
type codexConfig struct {
	Model          string                        `toml:"model"`
	ModelProvider  string                        `toml:"model_provider"`
	MCPServers     map[string]codexMCPServer     `toml:"mcp_servers"`
	ModelProviders map[string]codexModelProvider `toml:"model_providers"`
	Plugins        map[string]codexPlugin        `toml:"plugins"`
	Hooks          map[string]any                `toml:"hooks"`
}

// codexMCPServer 的 env/header 值只用于判断存在性，绝不写入资产。
type codexMCPServer struct {
	Command           string            `toml:"command"`
	Args              []string          `toml:"args"`
	URL               string            `toml:"url"`
	Env               map[string]string `toml:"env"`
	EnvVars           []string          `toml:"env_vars"`
	HTTPHeaders       map[string]string `toml:"http_headers"`
	EnvHTTPHeaders    map[string]string `toml:"env_http_headers"`
	BearerTokenEnvVar string            `toml:"bearer_token_env_var"`
}

type codexModelProvider struct {
	Name    string `toml:"name"`
	BaseURL string `toml:"base_url"`
	EnvKey  string `toml:"env_key"`
	WireAPI string `toml:"wire_api"`
}

type codexPlugin struct {
	Enabled *bool `toml:"enabled"`
}

// discoverConfig 解析 config.toml：MCP servers、模型端点、plugins 与 hooks。
func discoverConfig(opts Options) ([]inventory.Asset, bool) {
	codexHome := codexHomeFor(opts)
	path := filepath.Join(codexHome, "config.toml")
	scope := scopedScope("codex-user-config", opts.Home)

	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenConfigAsset(path, scope, inventory.PermissionDenied, "读取 Codex config.toml 失败："+err.Error()),
		}, false
	}
	var cfg codexConfig
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return []inventory.Asset{
			brokenConfigAsset(path, scope, inventory.PermissionUnsupported, "Codex config.toml 解析失败，可能不是合法 TOML"),
		}, false
	}
	sourceHash := hashBytes(data)
	var assets []inventory.Asset
	assets = append(assets, mcpAssets(cfg.MCPServers, path, scope, sourceHash)...)
	assets = append(assets, modelProviderAssets(cfg, path, scope, sourceHash)...)
	assets = append(assets, pluginAssets(cfg.Plugins, path, scope, sourceHash)...)
	if len(cfg.Hooks) > 0 {
		a := newAsset(inventory.AssetHook, scope, "codex:hooks:config")
		a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		events := make([]string, 0, len(cfg.Hooks))
		for name := range cfg.Hooks {
			events = append(events, name)
		}
		sort.Strings(events)
		a.Metadata = map[string]any{
			"source":      "config_toml",
			"event_count": len(events),
			"events":      events,
		}
		assets = append(assets, a)
	}
	return assets, true
}

// brokenConfigAsset 用资产表达“配置存在但不可读/不可解析”，避免把失败当作空扫描。
func brokenConfigAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "codex:config")
	a.AssetID = assetID(inventory.AssetMCPServer, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

func mcpAssets(servers map[string]codexMCPServer, path, scope, sourceHash string) []inventory.Asset {
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	assets := make([]inventory.Asset, 0, len(names))
	for _, name := range names {
		server := servers[name]
		a := newAsset(inventory.AssetMCPServer, scope, "codex:mcp:"+name)
		a.AssetID = assetID(inventory.AssetMCPServer, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		transport := server.Type()
		meta := map[string]any{
			"name":      name,
			"transport": transport,
			"command":   server.Command,
		}
		if redacted, didRedact := redactArgs(server.Args); len(redacted) > 0 {
			meta["args"] = redacted
			if didRedact {
				meta["args_redacted"] = true
			}
		}
		if server.URL != "" {
			meta["endpoint"] = normalizeEndpoint(server.URL)
		}
		// 只记录键名与存在性；env/header 的值绝不进入资产。
		if len(server.Env) > 0 {
			meta["env_keys"] = keyPresence(server.Env)
		}
		if len(server.EnvVars) > 0 {
			names := make([]string, 0, len(server.EnvVars))
			for _, name := range server.EnvVars {
				if name = strings.TrimSpace(name); name != "" {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			meta["env_var_names"] = names
		}
		if len(server.HTTPHeaders) > 0 {
			meta["header_keys"] = keyPresence(server.HTTPHeaders)
		}
		if len(server.EnvHTTPHeaders) > 0 {
			meta["env_http_header_keys"] = keyPresence(server.EnvHTTPHeaders)
		}
		if server.BearerTokenEnvVar != "" {
			// 变量名不是值；只记录名称。
			meta["bearer_token_env_var"] = server.BearerTokenEnvVar
		}
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets
}

// Type reports the transport implied by the server definition.
func (s codexMCPServer) Type() string {
	if s.URL != "" {
		return "streamable-http"
	}
	return "stdio"
}

func modelProviderAssets(cfg codexConfig, path, scope, sourceHash string) []inventory.Asset {
	var assets []inventory.Asset
	if model := strings.TrimSpace(cfg.Model); model != "" {
		a := newAsset(inventory.AssetModelEndpoint, scope, "codex:model")
		a.AssetID = assetID(inventory.AssetModelEndpoint, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		a.Metadata = map[string]any{
			"model":          model,
			"model_provider": cfg.ModelProvider,
			"kind":           "model_declaration",
			"source":         "config_toml",
		}
		assets = append(assets, a)
	}
	ids := make([]string, 0, len(cfg.ModelProviders))
	for id := range cfg.ModelProviders {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		provider := cfg.ModelProviders[id]
		meta := map[string]any{
			"provider": id,
			"name":     provider.Name,
			"env_key":  provider.EnvKey,
			"wire_api": provider.WireAPI,
			"source":   "config_toml",
		}
		if endpoint := normalizeEndpoint(provider.BaseURL); endpoint != "" {
			meta["base_url"] = endpoint
		} else {
			// 未配置 base_url 的 provider 仍记录，但不虚构地址。
			meta["base_url_configured"] = strings.TrimSpace(provider.BaseURL) != ""
		}
		a := newAsset(inventory.AssetModelEndpoint, scope, "codex:provider:"+id)
		a.AssetID = assetID(inventory.AssetModelEndpoint, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets
}

func pluginAssets(plugins map[string]codexPlugin, path, scope, sourceHash string) []inventory.Asset {
	specs := make([]string, 0, len(plugins))
	for spec := range plugins {
		specs = append(specs, spec)
	}
	sort.Strings(specs)
	var assets []inventory.Asset
	for _, spec := range specs {
		entry := plugins[spec]
		name, marketplace, _ := strings.Cut(spec, "@")
		name = strings.TrimSpace(name)
		if name == "" {
			name = strings.TrimSpace(spec)
		}
		enabled := true
		unknown := false
		if entry.Enabled != nil {
			enabled = *entry.Enabled
		} else {
			unknown = true
		}
		if !enabled {
			// 明确禁用的插件不产出资产（与 Claude Code 发现口径一致）。
			continue
		}
		a := newAsset(inventory.AssetPlugin, scope, "codex:plugin:"+spec)
		a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		meta := map[string]any{
			"plugin":  name,
			"spec":    spec,
			"enabled": enabled,
			"source":  "config_toml",
		}
		if marketplace = strings.TrimSpace(marketplace); marketplace != "" {
			meta["marketplace"] = marketplace
		}
		if unknown {
			meta["enabled_unknown"] = true
		}
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets
}

// discoverHooksFile reports whether ~/.codex/hooks.json exists. Only event key
// names are recorded; hook command bodies are not read into assets.
func discoverHooksFile(opts Options) ([]inventory.Asset, bool) {
	path := filepath.Join(codexHomeFor(opts), "hooks.json")
	scope := scopedScope("codex-user-hooks", opts.Home)
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := newAsset(inventory.AssetHook, scope, "codex:hooks:hooks.json")
		a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"source": "hooks_json", "reason": "读取 hooks.json 失败：" + err.Error()}
		return []inventory.Asset{a}, false
	}
	a := newAsset(inventory.AssetHook, scope, "codex:hooks:hooks.json")
	a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	meta := map[string]any{"source": "hooks_json", "configured": true}
	var hooks map[string]json.RawMessage
	if err := json.Unmarshal(data, &hooks); err != nil {
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		meta["reason"] = "hooks.json 解析失败，可能不是合法 JSON"
		a.Metadata = meta
		return []inventory.Asset{a}, false
	}
	events := make([]string, 0, len(hooks))
	for name := range hooks {
		events = append(events, name)
	}
	sort.Strings(events)
	meta["event_count"] = len(events)
	meta["events"] = events
	a.Metadata = meta
	return []inventory.Asset{a}, true
}

// keyPresence 只返回键名与值是否非空，绝不包含值。
func keyPresence(m map[string]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v != ""
	}
	return out
}

// normalizeEndpoint 归一化为 scheme://host:port/path，去除 query、fragment 与 userinfo。
func normalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
