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
		var got []inventory.Asset
		var ok bool
		if s.path == claudecode.ConfigJSONPath(opts.Home) {
			// ~/.claude.json holds both user-scope servers (top-level
			// mcpServers) and local-scope servers under projects[*].
			got, ok = parseClaudeConfig(s.path, s.scope)
		} else {
			got, ok = parseMCP(s.path, s.scope)
		}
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
	return mcpAssets(path, scope, root.MCPServers, hashBytes(data))
}

// Claude Code 把 `claude mcp add` 默认创建的 local scope 写在
// ~/.claude.json 的 projects["<绝对路径>"].mcpServers 下；只读顶层
// mcpServers 会漏掉这类 server。以下上限避免一个记录了很多项目的大文件
// 主导整轮资产发现。
const (
	maxLocalMCPProjects = 200
	maxLocalMCPServers  = 1000
)

// parseClaudeConfig 只读取一次 ~/.claude.json，同时产出 user scope（顶层
// mcpServers）和 local scope（projects[*].mcpServers）的 server 资产。
func parseClaudeConfig(path, userScope string) ([]inventory.Asset, bool) {
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenMCPAsset(path, userScope, inventory.PermissionDenied, "读取 MCP 配置失败："+err.Error()),
		}, false
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
		Projects   map[string]struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return []inventory.Asset{
			brokenMCPAsset(path, userScope, inventory.PermissionUnsupported, "MCP 配置解析失败，可能不是合法 JSON"),
		}, false
	}
	sourceHash := hashBytes(data)
	assets, complete := mcpAssets(path, userScope, root.MCPServers, sourceHash)

	projects := make([]string, 0, len(root.Projects))
	for project, entry := range root.Projects {
		if len(entry.MCPServers) > 0 {
			projects = append(projects, project)
		}
	}
	sort.Strings(projects)
	if len(projects) > maxLocalMCPProjects {
		projects = projects[:maxLocalMCPProjects]
		complete = false
	}
	total := 0
	for _, project := range projects {
		servers := root.Projects[project].MCPServers
		if total+len(servers) > maxLocalMCPServers {
			complete = false
			break
		}
		total += len(servers)
		local, ok := mcpAssets(path, scopedScope("local-mcp", project), servers, sourceHash)
		if !ok {
			complete = false
		}
		for i := range local {
			if local[i].Metadata == nil {
				local[i].Metadata = make(map[string]any)
			}
			// 原始 key：连接探测按同一 key 回查 projects 定义。
			local[i].Metadata["project_root"] = project
		}
		assets = append(assets, local...)
	}
	return assets, complete
}

// mcpAssets 把一份 server 名称→定义映射转换为 MCP server 资产。单个 server
// 定义损坏只降级该资产并把 complete 置 false，不丢弃其他 server。
func mcpAssets(path, scope string, servers map[string]json.RawMessage, sourceHash string) ([]inventory.Asset, bool) {
	complete := true
	names := make([]string, 0, len(servers))
	for name := range servers {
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
		if json.Unmarshal(servers[name], &server) != nil {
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
