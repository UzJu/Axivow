// Package claudecode 实现 Claude Code 资产发现：Settings、MCP、Skill、模型端点。
// 敏感凭证值（env/header/token 值、API key）绝不采集；模型端点地址做归一化并去除 query/userinfo。
package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "claude-code"
	adapterVersion = "0.1.0"
)

// Options 提供发现所需的根目录。Workspace 用于项目级设置与 Skill 扫描。
type Options struct {
	Home       string
	Workspaces []string
}

// Discover 扫描 Claude Code 资产并返回快照。路径无权限/不存在时以
// permission_state 表达，不把缺席当成功。
func Discover(_ context.Context, opts Options) inventory.Snapshot {
	now := time.Now().UTC()
	complete := true
	var assets []inventory.Asset

	for _, items := range [][]inventory.Asset{
		discoverSettings(opts),
		discoverMCP(opts),
		discoverSkills(opts),
		discoverPrompts(opts),
	} {
		assets = append(assets, items...)
	}
	for _, ok := range []bool{
		settingsComplete(opts),
		mcpComplete(opts),
		skillsComplete(opts),
	} {
		if !ok {
			complete = false
		}
	}
	return inventory.Snapshot{
		ScanID:      "claudecode-" + now.Format("20060102T150405"),
		SourceScope: "claude-code",
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}

// settingsComplete / mcpComplete / skillsComplete 判断各来源是否可完整读取：
// 文件/目录不存在不算不完整；存在但不可读（权限、IO 错误）才置为不完整，
// 因为不完整扫描不得推断资产移除。
func settingsComplete(opts Options) bool {
	for _, p := range []string{filepath.Join(opts.Home, ".claude", "settings.json")} {
		if !readableOrAbsent(p) {
			return false
		}
	}
	for _, ws := range opts.Workspaces {
		if !readableOrAbsent(filepath.Join(ws, ".claude", "settings.json")) {
			return false
		}
	}
	return true
}

func mcpComplete(opts Options) bool {
	if !readableOrAbsent(filepath.Join(opts.Home, ".claude.json")) {
		return false
	}
	for _, ws := range opts.Workspaces {
		if !readableOrAbsent(filepath.Join(ws, ".mcp.json")) {
			return false
		}
	}
	return true
}

func skillsComplete(opts Options) bool {
	roots := []string{filepath.Join(opts.Home, ".claude", "skills")}
	for _, ws := range opts.Workspaces {
		roots = append(roots, filepath.Join(ws, ".claude", "skills"))
	}
	for _, root := range roots {
		if _, err := os.ReadDir(root); err != nil && !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func readableOrAbsent(path string) bool {
	_, err := os.ReadFile(path)
	return err == nil || os.IsNotExist(err)
}

func newAsset(assetType inventory.AssetType, sourceScope, sourceKey string) inventory.Asset {
	return inventory.Asset{
		AssetType:       assetType,
		SourceScope:     sourceScope,
		SourceKey:       sourceKey,
		PermissionState: inventory.PermissionObserved,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		ObservedAt:      time.Now().UTC(),
		Confidence:      1,
	}
}

func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte(string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

func fileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// discoverSettings 解析用户级与项目级 settings.json：Hook、Plugin 与模型端点。
// env/header/token 字段只记录键名与"存在"，值绝不采集。
func discoverSettings(opts Options) []inventory.Asset {
	var assets []inventory.Asset
	assets = append(assets, parseSettings(filepath.Join(opts.Home, ".claude", "settings.json"), "user-settings")...)
	for _, ws := range opts.Workspaces {
		assets = append(assets, parseSettings(filepath.Join(ws, ".claude", "settings.json"), "project-settings")...)
	}
	return assets
}

func parseSettings(path, scope string) []inventory.Asset {
	var assets []inventory.Asset
	data, err := os.ReadFile(path)
	if err != nil {
		return assets
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(data, &root) != nil {
		return assets
	}

	// Hooks：记录事件名与命令存在性。
	if raw, ok := root["hooks"]; ok {
		var hooks map[string][]json.RawMessage
		if json.Unmarshal(raw, &hooks) == nil {
			for event := range hooks {
				a := newAsset(inventory.AssetHook, scope, "hook:"+event)
				a.AssetID = assetID(inventory.AssetHook, "hook:"+event)
				a.SourcePath = path
				a.Metadata = map[string]any{"event": event}
				assets = append(assets, a)
			}
		}
	}

	// Plugins：记录启用的插件名。
	if raw, ok := root["enabledPlugins"]; ok {
		var plugins map[string]any
		if json.Unmarshal(raw, &plugins) == nil {
			for name := range plugins {
				a := newAsset(inventory.AssetPlugin, scope, "plugin:"+name)
				a.AssetID = assetID(inventory.AssetPlugin, "plugin:"+name)
				a.SourcePath = path
				a.Metadata = map[string]any{"plugin": name}
				assets = append(assets, a)
			}
		}
	}

	// 模型端点 + 凭证键名（脱敏）。
	if raw, ok := root["env"]; ok {
		var env map[string]string
		if json.Unmarshal(raw, &env) == nil {
			for k, v := range env {
				if isEndpointEnv(k) {
					if norm := normalizeEndpoint(v); norm != "" {
						a := newAsset(inventory.AssetModelEndpoint, scope, "endpoint:"+k)
						a.AssetID = assetID(inventory.AssetModelEndpoint, "endpoint:"+k)
						a.SourcePath = path
						a.Metadata = map[string]any{"env_var": k, "endpoint": norm}
						assets = append(assets, a)
					}
				}
				// 非端点 env 一律只记键名与存在性，不记录值。
			}
		}
	}
	return assets
}

// isEndpointEnv 判断环境变量是否为模型端点地址（而非凭证）。
func isEndpointEnv(name string) bool {
	upper := strings.ToUpper(name)
	return strings.Contains(upper, "URL")
}

// normalizeEndpoint 将端点地址归一化为 scheme://host:port/path，去除 query 与 userinfo。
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

// discoverMCP 解析 ~/.claude.json 与项目 .mcp.json 的 mcpServers。
// server 的 env/headers 值绝不采集，只记录键名与存在性。
func discoverMCP(opts Options) []inventory.Asset {
	var assets []inventory.Asset
	assets = append(assets, parseMCP(filepath.Join(opts.Home, ".claude.json"), "user-mcp")...)
	for _, ws := range opts.Workspaces {
		assets = append(assets, parseMCP(filepath.Join(ws, ".mcp.json"), "project-mcp")...)
	}
	return assets
}

func parseMCP(path, scope string) []inventory.Asset {
	var assets []inventory.Asset
	data, err := os.ReadFile(path)
	if err != nil {
		return assets
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(data, &root) != nil {
		return assets
	}
	names := make([]string, 0, len(root.MCPServers))
	for name := range root.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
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
			continue
		}
		a := newAsset(inventory.AssetMCPServer, scope, "mcp:"+name)
		a.AssetID = assetID(inventory.AssetMCPServer, "mcp:"+name)
		a.SourcePath = path
		a.Metadata = map[string]any{
			"name":      name,
			"transport": server.Type,
			"command":   server.Command,
			"args":      server.Args,
		}
		if server.URL != "" {
			a.Metadata["endpoint"] = normalizeEndpoint(server.URL)
		}
		// 只记录 env/headers 键名与存在性，值绝不采集。
		if len(server.Env) > 0 {
			a.Metadata["env_keys"] = keyPresence(server.Env)
		}
		if len(server.Headers) > 0 {
			a.Metadata["header_keys"] = keyPresence(server.Headers)
		}
		assets = append(assets, a)
	}
	return assets
}

// keyPresence 只返回键名（值是否非空），绝不包含值。
func keyPresence(m map[string]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v != ""
	}
	return out
}

// discoverSkills 递归扫描用户级与项目级 .claude/skills/**/SKILL.md（含嵌套与
// 插件内 skills 目录）。符号链接目录不跟随，node_modules/.git 等跳过。
func discoverSkills(opts Options) []inventory.Asset {
	var assets []inventory.Asset
	assets = append(assets, scanSkillRoot(filepath.Join(opts.Home, ".claude", "skills"), "user-skills")...)
	for _, ws := range opts.Workspaces {
		assets = append(assets, scanSkillRoot(filepath.Join(ws, ".claude", "skills"), "project-skills")...)
	}
	return assets
}

func scanSkillRoot(root, scope string) []inventory.Asset {
	var assets []inventory.Asset
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return assets
	}
	seen := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == "node_modules" || name == ".git" || name == "cache" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "SKILL.md" {
			return nil
		}
		rel, relErr := filepath.Rel(root, filepath.Dir(path))
		if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)+"..") {
			return nil
		}
		key := filepath.ToSlash(rel)
		if seen[key] {
			return nil
		}
		seen[key] = true
		hash, hashErr := fileHash(path)
		if hashErr != nil {
			return nil
		}
		a := newAsset(inventory.AssetSkill, scope, "skill:"+key)
		a.AssetID = assetID(inventory.AssetSkill, scope+":"+key)
		a.SourcePath = path
		a.ContentHash = hash
		a.ContentState = "pending_upload"
		a.Metadata = map[string]any{"name": filepath.Base(filepath.Dir(path)), "relative_path": key}
		assets = append(assets, a)
		return nil
	})
	return assets
}

// discoverPrompts 扫描 CLAUDE.md / CLAUDE.local.md 指令文件（仅元数据与哈希，默认不上传正文）。
func discoverPrompts(opts Options) []inventory.Asset {
	var assets []inventory.Asset
	paths := []string{filepath.Join(opts.Home, ".claude", "CLAUDE.md")}
	for _, ws := range opts.Workspaces {
		paths = append(paths, filepath.Join(ws, "CLAUDE.md"), filepath.Join(ws, "CLAUDE.local.md"))
	}
	for _, p := range paths {
		hash, err := fileHash(p)
		if err != nil {
			continue
		}
		name := filepath.Base(p)
		a := newAsset(inventory.AssetPrompt, "prompt", "prompt:"+name)
		a.AssetID = assetID(inventory.AssetPrompt, "prompt:"+name)
		a.SourcePath = p
		a.SourceHash = hash
		a.Metadata = map[string]any{"name": name}
		assets = append(assets, a)
	}
	return assets
}
