package cursor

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

// discoverMCP 解析用户级 ~/.cursor/mcp.json 与项目 .cursor/mcp.json。
func discoverMCP(opts Options) ([]inventory.Asset, bool) {
	type source struct {
		path      string
		scope     string
		keyPrefix string
	}
	sources := []source{{
		path:      filepath.Join(cursorHomeFor(opts), "mcp.json"),
		scope:     scopedScope("cursor-user-mcp", opts.Home),
		keyPrefix: "cursor:mcp:",
	}}
	for _, ws := range opts.Workspaces {
		sources = append(sources, source{
			path:      filepath.Join(ws, ".cursor", "mcp.json"),
			scope:     scopedScope("cursor-project-mcp", ws),
			keyPrefix: "cursor:mcp:" + shortFingerprint(ws) + "/",
		})
	}
	complete := true
	var assets []inventory.Asset
	for _, s := range sources {
		got, ok := parseMCP(s.path, s.scope, s.keyPrefix)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

func parseMCP(path, scope, keyPrefix string) ([]inventory.Asset, bool) {
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{brokenMCPAsset(path, scope, inventory.PermissionDenied, "读取 MCP 配置失败："+err.Error())}, false
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return []inventory.Asset{brokenMCPAsset(path, scope, inventory.PermissionUnsupported, "MCP 配置解析失败，可能不是合法 JSON")}, false
	}
	sourceHash := hashBytes(data)
	complete := true
	names := make([]string, 0, len(root.MCPServers))
	for name := range root.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	var assets []inventory.Asset
	for _, name := range names {
		var server struct {
			Type    string            `json:"type"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			URL     string            `json:"url"`
			Env     map[string]string `json:"env"`
			Headers map[string]string `json:"headers"`
		}
		a := newAsset(inventory.AssetMCPServer, scope, keyPrefix+name)
		a.AssetID = assetID(inventory.AssetMCPServer, scope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		if json.Unmarshal(root.MCPServers[name], &server) != nil {
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{"name": name, "reason": "MCP server 定义解析失败"}
			assets = append(assets, a)
			complete = false
			continue
		}
		meta := map[string]any{
			"name":      name,
			"transport": mcpTransport(server.Type, server.URL),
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

// mcpTransport only reports an explicitly declared type as evidence. A URL
// without an explicit type does not prove SSE or streamable HTTP, so it is
// reported as unknown instead of guessing.
func mcpTransport(kind, endpoint string) string {
	if kind != "" {
		return kind
	}
	if endpoint != "" {
		return "unknown"
	}
	return "stdio"
}

func brokenMCPAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "cursor:mcp-config")
	a.AssetID = assetID(inventory.AssetMCPServer, scope+":cursor:mcp-config")
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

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
