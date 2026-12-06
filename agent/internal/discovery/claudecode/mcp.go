package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// MCPServerSourceKey 是 MCP server 资产在配置范围内的稳定 source key。
// mcp_tool 资产通过它与生成工具的 server 配置关联；不要在别处复制该格式。
func MCPServerSourceKey(name string) string {
	return "mcp:" + name
}

// discoverMCP 解析 ~/.claude.json、Claude Desktop 的 claude_desktop_config.json
// 与项目 .mcp.json 的 mcpServers。server 的 env/headers 值绝不采集，只记录键名
// 与存在性；args 中明显的凭证参数脱敏。
func discoverMCP(opts Options) ([]inventory.Asset, bool) {
	type source struct {
		path   string
		scope  string
		source string
	}
	sources := []source{{path: claudecode.ConfigJSONPath(opts.Home), scope: scopedScope("user-mcp", opts.Home)}}
	if desktopPath := DesktopMCPConfigPath(opts.Home); desktopPath != "" {
		sources = append(sources, source{
			path:   desktopPath,
			scope:  scopedScope("desktop-mcp", opts.Home),
			source: "desktop-config",
		})
	}
	for _, ws := range opts.Workspaces {
		sources = append(sources, source{path: filepath.Join(ws, ".mcp.json"), scope: scopedScope("project-mcp", ws)})
	}
	complete := true
	var assets []inventory.Asset
	for _, s := range sources {
		got, ok := parseMCP(s.path, s.scope)
		if s.source != "" {
			for i := range got {
				if got[i].Metadata == nil {
					got[i].Metadata = make(map[string]any)
				}
				got[i].Metadata["source"] = s.source
			}
		}
		assets = append(assets, got...)
		if !ok {
			complete = false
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
			brokenMCPAsset(path, scope, inventory.PermissionDenied, "读取 MCP 配置失败："+err.Error()),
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
		if json.Unmarshal(root.MCPServers[name], &server) != nil {
			a := newAsset(inventory.AssetMCPServer, scope, MCPServerSourceKey(name))
			a.AssetID = assetID(inventory.AssetMCPServer, scope+":"+MCPServerSourceKey(name))
			a.SourcePath = path
			a.SourceHash = sourceHash
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{"name": name, "reason": "MCP server 定义解析失败"}
			assets = append(assets, a)
			complete = false
			continue
		}
		a := newAsset(inventory.AssetMCPServer, scope, MCPServerSourceKey(name))
		a.AssetID = assetID(inventory.AssetMCPServer, scope+":"+MCPServerSourceKey(name))
		a.SourcePath = path
		a.SourceHash = sourceHash
		meta := map[string]any{
			"name":      name,
			"transport": server.Type,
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

// brokenMCPAsset 用 MCP server 资产表达“配置文件存在但无法读取/解析”，
// 避免把读取失败当作成功的空扫描。
func brokenMCPAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "mcp-config")
	a.AssetID = assetID(inventory.AssetMCPServer, scope+":mcp-config")
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// keyPresence 只返回键名（值是否非空），绝不包含值。
func keyPresence(m map[string]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v != ""
	}
	return out
}

// sensitiveArgNames 是需要脱敏取值的命令行参数片段（按 -/_/. 拆分后的整段匹配）。
var sensitiveArgNames = map[string]bool{
	"token":         true,
	"token_key":     true,
	"key":           true,
	"apikey":        true,
	"secret":        true,
	"password":      true,
	"passwd":        true,
	"pass":          true,
	"auth":          true,
	"authorization": true,
	"credential":    true,
	"credentials":   true,
}

// sensitiveMarkers 用于识别组合式命名（如 apikey、authtoken、accesskey）。
var sensitiveMarkers = []string{
	"apikey", "apitoken", "authtoken", "accesskey", "secretkey", "privatekey", "password", "token", "secret",
}

// redactArgs 把 MCP 启动参数中明显的凭证值替换为 [已脱敏]，例如
// `--token X`、`--api-key=X`、`-k X`、`Authorization: Bearer X`、`API_KEY=X`。
func redactArgs(args []string) (redacted []string, didRedact bool) {
	if len(args) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(args))
	skipNext := false
	for i, arg := range args {
		if skipNext {
			skipNext = false
			out = append(out, "[已脱敏]")
			didRedact = true
			continue
		}
		if value, ok := redactBearer(arg); ok {
			out = append(out, value)
			didRedact = true
			continue
		}
		if value, ok := redactHeaderAssignment(arg); ok {
			out = append(out, value)
			didRedact = true
			continue
		}
		if eq := strings.Index(arg, "="); eq > 0 && !strings.HasPrefix(arg, "-") {
			// ENV=VALUE 形式的参数，如 API_KEY=xxx。
			if containsSensitiveMarker(arg[:eq]) {
				out = append(out, arg[:eq]+"=[已脱敏]")
				didRedact = true
				continue
			}
		}
		if isSensitiveFlag(arg) {
			if eq := strings.Index(arg, "="); eq >= 0 {
				out = append(out, arg[:eq+1]+"[已脱敏]")
				didRedact = true
				continue
			}
			out = append(out, arg)
			if i+1 < len(args) {
				skipNext = true
				didRedact = true
			}
			continue
		}
		out = append(out, arg)
	}
	return out, didRedact
}

// redactBearer 脱敏 `Bearer <token>` 形式的参数（可能带 Authorization 前缀）。
func redactBearer(arg string) (string, bool) {
	lower := strings.ToLower(arg)
	idx := strings.Index(lower, "bearer ")
	if idx < 0 {
		return "", false
	}
	if strings.TrimSpace(arg[idx+len("bearer "):]) == "" {
		return "", false
	}
	return arg[:idx] + "Bearer [已脱敏]", true
}

// redactHeaderAssignment 脱敏 `Authorization: xxx` / `X-Api-Key: xxx` 形式的参数。
func redactHeaderAssignment(arg string) (string, bool) {
	lower := strings.ToLower(arg)
	for _, name := range []string{"authorization", "proxy-authorization", "x-api-key", "x-auth-token", "api-key"} {
		if !strings.HasPrefix(lower, name) {
			continue
		}
		rest := arg[len(name):]
		if strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "=") {
			if strings.TrimSpace(rest[1:]) == "" {
				return "", false
			}
			return arg[:len(name)] + string(rest[0]) + " [已脱敏]", true
		}
	}
	return "", false
}

// isSensitiveFlag 判断参数是否为携带凭证取值的选项，如 --token、-k、--api-key。
func isSensitiveFlag(arg string) bool {
	if !strings.HasPrefix(arg, "-") || len(arg) < 2 {
		return false
	}
	if arg == "-k" {
		return true
	}
	name := strings.ToLower(strings.TrimLeft(arg, "-"))
	if eq := strings.Index(name, "="); eq >= 0 {
		name = name[:eq]
	}
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	for _, part := range parts {
		if sensitiveArgNames[part] {
			return true
		}
	}
	return containsSensitiveMarker(name)
}

// containsSensitiveMarker 判断名称是否包含组合式凭证标记。
func containsSensitiveMarker(name string) bool {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(name))
	for _, marker := range sensitiveMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}
