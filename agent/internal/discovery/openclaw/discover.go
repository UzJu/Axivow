// Package openclaw 实现 OpenClaw 只读资产发现：CLI 安装、agents、channels、
// plugins、MCP、skills、model providers 与 internal hooks。配置通过
// `openclaw config get <path> --json` 读取，避免自行解析 JSON5；凭证值
// （apiKey、token、headers、env、MCP args）绝不进入资产元数据。
package openclaw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	adapteropenclaw "github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "openclaw"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
)

var versionPattern = regexp.MustCompile(`\d{4}\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// Options 提供发现所需的根目录。未导出测试注入点通过可选函数提供。
type Options struct {
	Home         string
	Workspaces   []string
	OpenClawHome string

	LookPath   func(string) (string, error)
	RunVersion func(context.Context, string) ([]byte, error)
	ReadConfig func(context.Context, string, string, string) ([]byte, error)

	// packageVersion 未导出：测试可注入，避免读取宿主机安装。生产默认读取
	// 二进制对应包的 package.json。
	packageVersion func(home, exe string) (string, string)
}

// Discover 扫描 OpenClaw 资产并返回快照。文件/配置路径不存在属于成功的空发现；
// 执行、读取或解析失败才使快照不完整，Backend 不得据此推断资产移除。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Home == "" {
		opts.Home, _ = os.UserHomeDir()
	}
	now := time.Now().UTC()
	complete := true
	var assets []inventory.Asset

	exe, reason := resolveBinary(opts)
	version := ""
	if exe != "" {
		readPackageVersion := opts.packageVersion
		if readPackageVersion == nil {
			readPackageVersion = openClawPackageVersion
		}
		pkgVersion, pkgReason := readPackageVersion(opts.Home, exe)
		verr := ""
		if pkgVersion != "" {
			version = pkgVersion
		} else {
			v, execReason := probeVersion(ctx, opts, exe)
			if v != "" {
				version = v
			} else {
				complete = false
				verr = pkgReason
				if execReason != "" {
					if verr != "" {
						verr += "；" + execReason
					} else {
						verr = execReason
					}
				}
				if verr == "" {
					verr = reason
				}
				if verr == "" {
					verr = "无法从 package.json 或 openclaw --version 取得版本"
				}
			}
		}
		install := newAsset(inventory.AssetAgent, scopedScope("openclaw-install", opts.Home), "openclaw:install:cli")
		install.SourcePath = exe
		install.ProductVersion = version
		install.Metadata = map[string]any{"surface": "gateway", "command": "openclaw", "install_path": exe}
		if version == "" {
			install.Metadata["version_error"] = verr
			install.Confidence = 0.5
		}
		assets = append(assets, install)
	} else if fileExists(adapteropenclaw.ConfigPath(opts.Home)) {
		// OpenClaw 的配置存在但 CLI 不可执行：无法读取资产，标记不完整。
		complete = false
	}

	var cfg productConfig
	cfgComplete := true
	if exe != "" {
		cfg, cfgComplete = loadProductConfig(ctx, exe, opts.Home, opts.ReadConfig)
	}
	if !cfgComplete {
		complete = false
	}
	if exe != "" && len(cfg.present) > 0 {
		cfgAssets, skillsComplete := buildConfigAssets(cfg, opts, version)
		assets = append(assets, cfgAssets...)
		if !skillsComplete {
			complete = false
		}
	}

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:       "openclaw-" + now.Format("20060102T150405"),
		SourceScope:  productID,
		AgentProduct: productID,
		Complete:     complete,
		Assets:       assets,
		ObservedAt:   now,
	}
}

func resolveBinary(opts Options) (string, string) {
	if opts.LookPath != nil {
		// Injected lookup is authoritative; tests must not depend on a host
		// installation.
		if path, err := opts.LookPath("openclaw"); err == nil && path != "" {
			return path, ""
		}
		return "", "未在 PATH 中发现 OpenClaw CLI"
	}
	return adapteropenclaw.ResolveBinary(opts.Home)
}

// openClawPackageVersion 从安装目录的 package.json 读取版本；CLI 入口通常是指向
// 包内文件的符号链接，守护进程 PATH 缺少 node 时仍可读取。包不在入口路径上时
// 再按全局 node_modules 中的 openclaw 包查找。
func openClawPackageVersion(home, exe string) (string, string) {
	version, _, reason := packagejson.VersionFromBinary(exe)
	if version != "" {
		return version, ""
	}
	if v, _, why := packagejson.VersionFromNodeModules(home, "openclaw"); v != "" {
		return v, ""
	} else if why != "" && reason == "" {
		reason = why
	}
	if reason == "" {
		reason = "未找到 openclaw 的 package.json"
	}
	return "", reason
}

// probeVersion 返回版本或失败原因。原因用于 metadata.version_error，不能为空，
// 否则控制台只能看到“版本为空”而无法判断失败阶段。
func probeVersion(ctx context.Context, opts Options, exe string) (string, string) {
	if opts.RunVersion != nil {
		out, err := opts.RunVersion(ctx, exe)
		if err != nil {
			return "", "执行 openclaw --version 失败"
		}
		m := versionPattern.FindString(string(out))
		if m == "" {
			return "", "openclaw --version 输出中没有版本号"
		}
		return m, ""
	}
	cctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, exe, "--version").Output()
	if err != nil {
		return "", "无法执行 openclaw --version（未安装、超时或不可执行）"
	}
	m := versionPattern.FindString(string(out))
	if m == "" {
		return "", "openclaw --version 输出中没有版本号"
	}
	return m, ""
}

func buildConfigAssets(cfg productConfig, opts Options, version string) ([]inventory.Asset, bool) {
	scope := scopedScope("openclaw-config", opts.Home)
	workspace := strings.TrimSpace(cfg.Agents.Defaults.Workspace)
	if workspace == "" {
		workspace = adapteropenclaw.WorkspacePath(opts.Home)
	}
	var assets []inventory.Asset
	complete := true

	// Agents: default "main" exists even when no explicit entries are configured.
	agents := cfg.Agents.Entries
	if len(agents) == 0 {
		agents = map[string]agentEntry{"main": {}}
	}
	for _, id := range sortedKeys(agents) {
		entry := agents[id]
		a := newAsset(inventory.AssetAgent, scope, "openclaw:agent:"+id)
		a.ProductVersion = version
		ws := strings.TrimSpace(entry.Workspace)
		if ws == "" {
			ws = workspace
		}
		// openclaw:agent:<id> 是运行实例，不是安装点；只有 CLI 可执行文件对应
		// 的 AssetAgent 才构成安装表面。
		a.Metadata = map[string]any{
			"agent_id":         id,
			"workspace":        ws,
			"default":          id == "main",
			"install_evidence": false,
		}
		if model, ok := entry.Model.(string); ok && strings.TrimSpace(model) != "" {
			a.Metadata["model"] = model
		}
		assets = append(assets, a)
	}

	for _, id := range sortedKeys(cfg.Channels) {
		channel := cfg.Channels[id]
		a := newAsset(inventory.AssetPlugin, scope, "openclaw:channel:"+id)
		a.Metadata = map[string]any{
			"channel":       id,
			"enabled":       channel.Enabled == nil || *channel.Enabled,
			"account_count": len(channel.Accounts),
			"kind":          "channel",
		}
		assets = append(assets, a)
	}

	for _, id := range sortedKeys(cfg.Plugins.Entries) {
		entry := cfg.Plugins.Entries[id]
		a := newAsset(inventory.AssetPlugin, scope, "openclaw:plugin:"+id)
		a.Metadata = map[string]any{
			"plugin":  id,
			"enabled": entry.Enabled == nil || *entry.Enabled,
			"kind":    "plugin",
			"source":  "entry",
		}
		if entry.Hooks.AllowConversationAccess != nil {
			a.Metadata["allow_conversation_access"] = *entry.Hooks.AllowConversationAccess
		}
		if entry.Hooks.AllowPromptInjection != nil {
			a.Metadata["allow_prompt_injection"] = *entry.Hooks.AllowPromptInjection
		}
		assets = append(assets, a)
	}
	for _, path := range dedupeStrings(cfg.Plugins.Load.Paths) {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		a := newAsset(inventory.AssetPlugin, scope, "openclaw:plugin-path:"+shortFingerprint(path))
		a.SourcePath = path
		a.Metadata = map[string]any{"path": path, "kind": "plugin", "source": "load_path"}
		assets = append(assets, a)
	}

	for _, id := range sortedKeys(cfg.Skills.Entries) {
		entry := cfg.Skills.Entries[id]
		a := newAsset(inventory.AssetSkill, scope, "openclaw:skill:"+id)
		a.Metadata = map[string]any{"skill": id, "enabled": entry.Enabled == nil || *entry.Enabled, "source": "entry"}
		assets = append(assets, a)
	}
	skillDirs := append([]string{}, cfg.Skills.Load.ExtraDirs...)
	skillDirs = append(skillDirs, filepath.Join(workspace, "skills"))
	for _, dir := range dedupeStrings(skillDirs) {
		if dir == "" {
			continue
		}
		got, ok := discoverSkillDir(dir, scope)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	for _, name := range sortedKeys(cfg.MCP.Servers) {
		server := cfg.MCP.Servers[name]
		a := newAsset(inventory.AssetMCPServer, scope, "openclaw:mcp:"+name)
		transport := strings.TrimSpace(server.Transport)
		switch {
		case transport != "":
		case strings.TrimSpace(server.Command) != "":
			transport = "stdio"
		case strings.TrimSpace(server.URL) != "":
			transport = "http"
		default:
			transport = "unknown"
		}
		a.Metadata = map[string]any{
			"server":      name,
			"transport":   transport,
			"tool_filter": len(server.ToolFilter) > 2,
		}
		// 空白 command 没有可执行文件，Fields 会返回空切片；只有确实存在
		// token 时才记录 base name。
		if fields := strings.Fields(server.Command); len(fields) > 0 {
			a.Metadata["command"] = filepath.Base(fields[0])
		}
		if host := baseURLHost(server.URL); host != "" {
			a.Metadata["url_host"] = host
		}
		assets = append(assets, a)
	}

	for _, id := range sortedKeys(cfg.Models.Providers) {
		provider := cfg.Models.Providers[id]
		a := newAsset(inventory.AssetModelEndpoint, scope, "openclaw:model:"+id)
		modelIDs := make([]string, 0, len(provider.Models))
		for _, m := range provider.Models {
			if m.ID != "" {
				modelIDs = append(modelIDs, m.ID)
			}
		}
		sort.Strings(modelIDs)
		a.Metadata = map[string]any{
			"provider":      id,
			"api":           provider.API,
			"base_url_host": baseURLHost(provider.BaseURL),
			"model_ids":     modelIDs,
			"mode":          cfg.Models.Mode,
		}
		assets = append(assets, a)
	}

	for _, id := range sortedKeys(cfg.Hooks.Internal.Entries) {
		entry := cfg.Hooks.Internal.Entries[id]
		a := newAsset(inventory.AssetHook, scope, "openclaw:hook:"+id)
		a.Metadata = map[string]any{
			"hook":             id,
			"enabled":          entry.Enabled == nil || *entry.Enabled,
			"internal_enabled": cfg.Hooks.Internal.Enabled == nil || *cfg.Hooks.Internal.Enabled,
			"source":           "internal",
		}
		assets = append(assets, a)
	}

	return assets, complete
}

// discoverSkillDir records SKILL.md presence and size without reading or
// uploading skill content. Only the configured directory and its immediate
// children are inspected.
func discoverSkillDir(dir, scope string) ([]inventory.Asset, bool) {
	info, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	if !info.IsDir() {
		return nil, true
	}
	var assets []inventory.Asset
	complete := true
	add := func(path string) {
		info, err := os.Stat(path)
		if err != nil {
			complete = false
			return
		}
		a := newAsset(inventory.AssetSkill, scope, "openclaw:skill-dir:"+shortFingerprint(path))
		a.SourcePath = path
		a.Metadata = map[string]any{"skill_md": path, "size": info.Size(), "mtime": info.ModTime().UTC().Format(time.RFC3339)}
		assets = append(assets, a)
	}
	if fileExists(filepath.Join(dir, "SKILL.md")) {
		add(filepath.Join(dir, "SKILL.md"))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return assets, false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(dir, entry.Name(), "SKILL.md")
		if fileExists(candidate) {
			add(candidate)
		}
	}
	return assets, complete
}

func newAsset(assetType inventory.AssetType, sourceScope, sourceKey string) inventory.Asset {
	return inventory.Asset{
		AssetID:         assetID(assetType, sourceScope, sourceKey),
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

// assetID binds the product namespace and source scope so two homes never
// collide. Output is 32 hex characters, matching the Backend uuid column.
func assetID(assetType inventory.AssetType, sourceScope, sourceKey string) string {
	sum := sha256.Sum256([]byte("openclaw\x00" + string(assetType) + "\x00" + sourceScope + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

func shortFingerprint(value string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(value)))
	return hex.EncodeToString(sum[:8])
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dedupeStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func dedupeAssets(assets []inventory.Asset) []inventory.Asset {
	index := make(map[string]int, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		key := a.SourceScope + "\x00" + string(a.AssetType) + "\x00" + a.SourceKey
		if i, ok := index[key]; ok {
			if out[i].SourcePath == "" {
				out[i].SourcePath = a.SourcePath
			}
			continue
		}
		index[key] = len(out)
		out = append(out, a)
	}
	return out
}

func sortAssets(assets []inventory.Asset) {
	sort.SliceStable(assets, func(i, j int) bool {
		a, b := assets[i], assets[j]
		if a.AssetType != b.AssetType {
			return a.AssetType < b.AssetType
		}
		if a.SourceScope != b.SourceScope {
			return a.SourceScope < b.SourceScope
		}
		return a.SourceKey < b.SourceKey
	})
}
