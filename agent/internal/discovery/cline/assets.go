package cline

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// discoverActivityEvidence 把 ~/.cline 作为“使用过 Cline”的活动证据记录。
// 它不能证明安装：没有安装资产时它仍然存在（例如卸载后的残留目录）。
func discoverActivityEvidence(env *environment) ([]inventory.Asset, bool) {
	dir := filepath.Join(env.opts.Home, ".cline")
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	a := newProductAsset(inventory.AssetAgent, "cline:activity:"+shortFingerprint(env.opts.Home))
	a.SourcePath = dir
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"evidence":         "usage",
		"install_evidence": false,
		"path":             dir,
		"entry_type":       entryType(info),
	}
	return []inventory.Asset{a}, true
}

// workspaceRule 是 workspace 内需要记录的规则载体。
type workspaceRule struct {
	key  string
	rel  string
	kind string
}

var workspaceRules = []workspaceRule{
	{key: "clinerules", rel: ".clinerules", kind: "clinerules"},
	{key: "cline-rules", rel: filepath.Join(".cline", "rules"), kind: "cline_rules"},
	{key: "agents-md", rel: "AGENTS.md", kind: "agents_md"},
}

// discoverRules 记录 workspace/全局规则载体与 Cline MCP 设置的存在性。
// MCP 设置文件只 Stat，不读取内容（其中可能含 env/token 值）。
func discoverRules(env *environment) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset

	for _, workspace := range env.opts.Workspaces {
		wsfp := workspaceFingerprint(env.opts.Home, workspace)
		for _, rule := range workspaceRules {
			a, found, ok := ruleAsset(
				"cline:rules:workspace:"+rule.key+":"+wsfp,
				filepath.Join(workspace, rule.rel),
				rule.kind,
				"workspace",
				workspace,
			)
			if !ok {
				complete = false
			}
			if found {
				assets = append(assets, a)
			}
		}
	}

	if env.documentsKnown {
		a, found, ok := ruleAsset(
			"cline:rules:global:documents:"+shortFingerprint(env.opts.Home),
			filepath.Join(env.documents, "Cline", "Rules"),
			"cline_rules",
			"user",
			"",
		)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}

	a, found, ok := ruleAsset(
		"cline:rules:global:home:"+shortFingerprint(env.opts.Home),
		filepath.Join(env.opts.Home, ".cline", "rules"),
		"cline_rules",
		"user",
		"",
	)
	if !ok {
		complete = false
	}
	if found {
		assets = append(assets, a)
	}

	mcpPath := filepath.Join(env.opts.Home, ".cline", "data", "settings", "cline_mcp_settings.json")
	if info, err := os.Stat(mcpPath); err == nil {
		asset := newProductAsset(inventory.AssetMCPServer, "cline:mcp:settings:"+shortFingerprint(env.opts.Home))
		asset.SourcePath = mcpPath
		asset.Metadata = map[string]any{
			"kind":         "mcp_settings",
			"path":         mcpPath,
			"content_read": false,
			"size":         info.Size(),
		}
		assets = append(assets, asset)
	} else if !os.IsNotExist(err) {
		complete = false
	}

	return assets, complete
}

func ruleAsset(key, path, kind, scope, workspace string) (inventory.Asset, bool, bool) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory.Asset{}, false, true
		}
		return inventory.Asset{}, false, false
	}
	a := newProductAsset(inventory.AssetPrompt, key)
	a.SourcePath = path
	metadata := map[string]any{
		"kind":       kind,
		"scope":      scope,
		"path":       path,
		"entry_type": entryType(info),
	}
	if workspace != "" {
		metadata["workspace"] = workspace
	}
	a.Metadata = metadata
	return a, true, true
}

// hookDir 是一个需要列出脚本的 hooks 目录。
// scanned_by 记录上游实际扫描该目录的运行表面（事实表：扩展不扫描 ~/.cline/hooks）。
type hookDir struct {
	key       string
	path      string
	scope     string
	scannedBy []string
}

func hookDirs(env *environment) []hookDir {
	var dirs []hookDir
	for _, workspace := range env.opts.Workspaces {
		wsfp := workspaceFingerprint(env.opts.Home, workspace)
		dirs = append(dirs,
			hookDir{
				key:       "cline:hook:workspace-clinerules:" + wsfp,
				path:      filepath.Join(workspace, ".clinerules", "hooks"),
				scope:     "workspace",
				scannedBy: []string{"vs-code", "cli"},
			},
			hookDir{
				key:       "cline:hook:workspace-cline:" + wsfp,
				path:      filepath.Join(workspace, ".cline", "hooks"),
				scope:     "workspace",
				scannedBy: []string{"cli"},
			},
		)
	}
	dirs = append(dirs, hookDir{
		key:       "cline:hook:global-home:" + shortFingerprint(env.opts.Home),
		path:      filepath.Join(env.opts.Home, ".cline", "hooks"),
		scope:     "global",
		scannedBy: []string{"cli"},
	})
	if env.documentsKnown {
		dirs = append(dirs, hookDir{
			key:       "cline:hook:global-documents:" + shortFingerprint(env.opts.Home),
			path:      filepath.Join(env.documents, "Cline", "Hooks"),
			scope:     "global",
			scannedBy: []string{"vs-code", "cli"},
		})
	}
	return dirs
}

// discoverHookInventory 列出 hooks 目录中的脚本属性，不读取脚本内容、不执行。
func discoverHookInventory(env *environment) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, dir := range hookDirs(env) {
		entries, err := os.ReadDir(dir.path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			complete = false
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				complete = false
				continue
			}
			path := filepath.Join(dir.path, entry.Name())
			a := newProductAsset(inventory.AssetHook, dir.key+":"+entry.Name())
			a.SourcePath = path
			a.Metadata = map[string]any{
				"kind":        "hook",
				"hook_name":   entry.Name(),
				"scope":       dir.scope,
				"scanned_by":  append([]string(nil), dir.scannedBy...),
				"size":        info.Size(),
				"executable":  info.Mode()&0o111 != 0,
				"mtime":       info.ModTime().UTC().Format(time.RFC3339),
				"file_format": hookFileFormat(entry.Name()),
				"path":        path,
			}
			assets = append(assets, a)
		}
	}
	return assets, complete
}

// hookFileFormat 按事实表区分 Unix 无扩展名脚本与 Windows .ps1。
func hookFileFormat(name string) string {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".ps1") {
		return "powershell"
	}
	if !strings.Contains(name, ".") {
		return "unix"
	}
	return "other"
}
