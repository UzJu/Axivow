package workbuddy

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// maxPluginMCPFiles 限制单次发现扫描的插件 MCP 文件数，避免 marketplace 缓存
// 拖长一次扫描；超过上限会把来源标记为不完整。
const maxPluginMCPFiles = 500

// scanMCP 解析一套数据根下的 mcp.json/.mcp.json 与插件根 .mcp.json。
// server 的 env/headers 值绝不采集，只记录键名；args 只记录是否存在。
func scanMCP(root string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, name := range []string{"mcp.json", ".mcp.json"} {
		got, ok := parseMCP(filepath.Join(root, name), scopedScope("workbuddy-user-mcp", root))
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	for _, base := range []string{
		filepath.Join(root, "plugins"),
		filepath.Join(root, "marketplaces"),
	} {
		paths, ok := pluginMCPFiles(base)
		if !ok {
			complete = false
		}
		for _, path := range paths {
			got, parseOK := parseMCP(path, scopedScope("workbuddy-plugin-mcp", filepath.Dir(path)))
			assets = append(assets, got...)
			if !parseOK {
				complete = false
			}
		}
	}
	return assets, complete
}

// scanProjectMCP 解析项目级 .workbuddy/.codebuddy 下的 MCP 配置。
func scanProjectMCP(ws string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, dir := range []string{
		filepath.Join(ws, ".workbuddy"),
		filepath.Join(ws, ".codebuddy"),
	} {
		for _, name := range []string{"mcp.json", ".mcp.json"} {
			got, ok := parseMCP(filepath.Join(dir, name), scopedScope("workbuddy-project-mcp", dir))
			assets = append(assets, got...)
			if !ok {
				complete = false
			}
		}
	}
	return assets, complete
}

func parseMCP(path, scope string) ([]inventory.Asset, bool) {
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenMCPAsset(path, scope, inventory.PermissionDenied, readFailureReason("读取 MCP 配置", err)),
		}, false
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return []inventory.Asset{
			brokenMCPAsset(path, scope, inventory.PermissionUnsupported, "MCP 配置解析失败，可能不是合法 JSON"),
		}, false
	}
	sourceHash := hashBytes(data)
	complete := true
	var assets []inventory.Asset
	for _, name := range sortedMapKeys(root.MCPServers) {
		var server struct {
			Type    string            `json:"type"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			URL     string            `json:"url"`
			Env     map[string]string `json:"env"`
			Headers map[string]string `json:"headers"`
		}
		if err := json.Unmarshal(root.MCPServers[name], &server); err != nil {
			a := newAsset(inventory.AssetMCPServer, scope, "workbuddy:mcp:"+name)
			a.AssetID = assetID(inventory.AssetMCPServer, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.SourceHash = sourceHash
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{"name": name, "reason": "MCP server 定义解析失败"}
			assets = append(assets, a)
			complete = false
			continue
		}
		a := newAsset(inventory.AssetMCPServer, scope, "workbuddy:mcp:"+name)
		a.AssetID = assetID(inventory.AssetMCPServer, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		meta := map[string]any{
			"name":         name,
			"transport":    mcpTransport(server.Type, server.Command, server.URL),
			"command":      server.Command,
			"args_present": len(server.Args) > 0,
			"arg_count":    len(server.Args),
		}
		if endpoint := normalizeEndpoint(server.URL); endpoint != "" {
			meta["endpoint"] = endpoint
		}
		// 只记录 env/headers 键名与存在性，值绝不采集。
		if len(server.Env) > 0 {
			meta["env_keys"] = keyPresence(server.Env)
		}
		if len(server.Headers) > 0 {
			meta["header_keys"] = keyPresence(server.Headers)
		}
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets, complete
}

func mcpTransport(declared, command, endpoint string) string {
	if declared != "" {
		return declared
	}
	if endpoint != "" {
		return "http"
	}
	if command != "" {
		return "stdio"
	}
	return ""
}

func brokenMCPAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "workbuddy:mcp-config")
	a.AssetID = assetID(inventory.AssetMCPServer, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// pluginMCPFiles 只收集插件根目录下的 .mcp.json。插件根以同级 plugin.json
// 或 .codebuddy-plugin/.workbuddy-plugin/.claude-plugin 目录标记识别。
func pluginMCPFiles(base string) ([]string, bool) {
	info, err := os.Stat(base)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	if !info.IsDir() {
		return nil, true
	}
	complete := true
	var paths []string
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
		if d.Name() != ".mcp.json" {
			return nil
		}
		if len(paths) >= maxPluginMCPFiles {
			complete = false
			return nil
		}
		if !isPluginRootDir(filepath.Dir(path)) {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	sort.Strings(paths)
	return paths, complete
}

func isPluginRootDir(dir string) bool {
	if info, err := os.Stat(filepath.Join(dir, "plugin.json")); err == nil && !info.IsDir() {
		return true
	}
	switch filepath.Base(dir) {
	case ".codebuddy-plugin", ".workbuddy-plugin", ".claude-plugin":
		return true
	}
	return false
}

// keyPresence 只返回键名与值是否非空，绝不包含值。
func keyPresence(m map[string]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v != ""
	}
	return out
}

// normalizeEndpoint 归一化为 scheme://host:port/path，去除 query、fragment
// 与 userinfo，避免 URL 中的凭证进入资产。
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
