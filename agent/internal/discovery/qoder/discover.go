// Package qoder 实现 Qoder CLI 的只读资产发现：CLI 安装、settings.json
// （hooks 存在性、MCP server、插件）、Skills 与 AGENTS.md。MCP 的 env/header
// 值、oauth 与凭证字段绝不采集。
package qoder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/jsonc"
	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const adapterVersion = "0.1.0"

// Options 提供发现所需的根目录与产品变体。未导出注入点仅供测试使用。
type Options struct {
	Home       string
	Variant    qoderadapter.Variant
	ConfigDir  string // 为空时按变体默认目录解析
	Workspaces []string

	lookPath       func(string) (string, error)
	detectVersion  func(string) (string, string)
	packageVersion func(path string) (string, string)
}

func configDirFor(opts Options) string {
	if opts.ConfigDir != "" {
		return filepath.Clean(opts.ConfigDir)
	}
	return qoderadapter.ConfigDir(opts.Home, "", opts.Variant)
}

// Discover 扫描一个变体的 Qoder 资产并返回快照。缺失文件属于成功的空发现；
// 只有存在但读取/解析失败或版本探测失败才让 Complete=false。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	complete := true
	var assets []inventory.Asset
	for _, scan := range []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverInstall(ctx, opts) },
		func() ([]inventory.Asset, bool) { return discoverSettings(opts) },
		func() ([]inventory.Asset, bool) { return discoverMCP(opts) },
		func() ([]inventory.Asset, bool) { return discoverPlugins(opts) },
		func() ([]inventory.Asset, bool) { return discoverSkills(opts) },
	} {
		got, ok := scan()
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	assets = dedupe(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:       string(opts.Variant.ProductID) + "-" + now.Format("20060102T150405"),
		SourceScope:  string(opts.Variant.ProductID),
		AgentProduct: string(opts.Variant.ProductID),
		Complete:     complete,
		Assets:       assets,
		ObservedAt:   now,
	}
}

func discoverInstall(ctx context.Context, opts Options) ([]inventory.Asset, bool) {
	path, _ := qoderadapter.BinaryPathForHome(opts.Home, opts.Variant)
	if path == "" {
		if opts.lookPath != nil {
			for _, name := range opts.Variant.Commands {
				if p, err := opts.lookPath(name); err == nil && p != "" {
					path = p
					break
				}
			}
		}
		if path == "" {
			return nil, true
		}
	}
	a := newAsset(opts, inventory.AssetAgent, scopedBase(opts, "install"), string(opts.Variant.ProductID)+":install:cli")
	a.SourcePath = path
	a.Metadata = map[string]any{
		"surface":      "cli",
		"commands":     opts.Variant.Commands,
		"install_path": path,
	}
	// 版本优先读取本地包元数据：Qoder CLI 是 Node 脚本，守护进程 PATH 缺少
	// node 时无法执行；~/.qoder/entry/qoder 只是 dispatcher，需要按包名找到
	// @qoder-ai/qodercli 的 package.json。包元数据不可用时才执行 --version。
	readPackageVersion := opts.packageVersion
	if readPackageVersion == nil {
		readPackageVersion = func(path string) (string, string) {
			return installPackageVersion(opts.Home, path, opts.Variant)
		}
	}
	version, reason := readPackageVersion(path)
	if version == "" {
		detect := opts.detectVersion
		if detect == nil {
			detect = func(path string) (string, string) {
				return qoderadapter.VersionFromPath(path, opts.Variant)
			}
		}
		execVersion, execReason := detect(path)
		if execVersion != "" {
			version, reason = execVersion, ""
		} else if execReason != "" {
			if reason != "" {
				reason += "；" + execReason
			} else {
				reason = execReason
			}
		}
	}
	if version == "" {
		if reason == "" {
			reason = "无法从 package.json 或 " + string(opts.Variant.ProductID) + " --version 取得版本"
		}
		a.Metadata["version_error"] = reason
		a.Confidence = 0.5
		return []inventory.Asset{a}, false
	}
	a.ProductVersion = version
	return []inventory.Asset{a}, true
}

// installPackageVersion 从已解析入口向上找 package.json；入口只是 dispatcher
// （例如 ~/.qoder/entry/qoder）时按变体包名查全局 node_modules。
func installPackageVersion(home, path string, v qoderadapter.Variant) (string, string) {
	version, _, reason := packagejson.VersionFromBinary(path)
	if version != "" {
		return version, ""
	}
	if v2, _, why := packagejson.VersionFromNodeModules(home, v.PackageNames...); v2 != "" {
		return v2, ""
	} else if why != "" && reason == "" {
		reason = why
	}
	if reason == "" {
		reason = "未找到 " + string(v.ProductID) + " 的 package.json"
	}
	return "", reason
}

func discoverSettings(opts Options) ([]inventory.Asset, bool) {
	path := qoderadapter.SettingsPath(configDirFor(opts))
	data, err := fsread.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	top, err := jsonc.TopLevel(data)
	if err != nil {
		// 文件存在但无法解析：不产生资产，来源标记不完整。
		return nil, false
	}
	// 只含 Axivow 自有 hook（或为空）的 settings.json 是 Axivow 的接入产物，
	// 不能证明产品存在：旧版本会为未安装的产品创建它。
	if foreign, _ := qoderadapter.SettingsHasForeignContent(path, opts.Variant); !foreign {
		return nil, true
	}
	a := newAsset(opts, inventory.AssetHook, scopedBase(opts, "settings"), string(opts.Variant.ProductID)+":settings")
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	meta := map[string]any{"hooks_present": false}
	if raw, ok := top["hooks"]; ok {
		var hooks map[string]json.RawMessage
		if json.Unmarshal(raw, &hooks) == nil {
			meta["hooks_present"] = true
			meta["hook_events"] = len(hooks)
		}
	}
	a.Metadata = meta
	return []inventory.Asset{a}, true
}

func discoverMCP(opts Options) ([]inventory.Asset, bool) {
	path := qoderadapter.SettingsPath(configDirFor(opts))
	data, err := fsread.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	top, err := jsonc.TopLevel(data)
	if err != nil {
		return nil, false
	}
	raw, ok := top["mcpServers"]
	if !ok {
		return nil, true
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &servers); err != nil {
		return nil, false
	}
	var out []inventory.Asset
	for name, body := range servers {
		var cfg struct {
			Type     string `json:"type"`
			Command  string `json:"command"`
			URL      string `json:"url"`
			Disabled bool   `json:"disabled"`
		}
		_ = json.Unmarshal(body, &cfg)
		a := newAsset(opts, inventory.AssetMCPServer, scopedBase(opts, "mcp"), string(opts.Variant.ProductID)+":mcp:"+name)
		a.SourcePath = path
		meta := map[string]any{"name": name, "disabled": cfg.Disabled}
		if cfg.Type != "" {
			meta["transport"] = cfg.Type
		}
		if cfg.Command != "" {
			meta["command"] = filepath.Base(cfg.Command)
		}
		if cfg.URL != "" {
			// 只记录 host，不记录可能带 token 的完整 URL。
			meta["url_host"] = hostOf(cfg.URL)
		}
		a.Metadata = meta
		out = append(out, a)
	}
	return out, true
}

func discoverPlugins(opts Options) ([]inventory.Asset, bool) {
	path := qoderadapter.SettingsPath(configDirFor(opts))
	data, err := fsread.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	top, err := jsonc.TopLevel(data)
	if err != nil {
		return nil, false
	}
	raw, ok := top["enabledPlugins"]
	if !ok {
		return nil, true
	}
	var plugins map[string]json.RawMessage
	if err := json.Unmarshal(raw, &plugins); err != nil {
		return nil, false
	}
	var out []inventory.Asset
	for name := range plugins {
		a := newAsset(opts, inventory.AssetPlugin, scopedBase(opts, "plugin"), string(opts.Variant.ProductID)+":plugin:"+name)
		a.SourcePath = path
		a.Metadata = map[string]any{"name": name}
		out = append(out, a)
	}
	return out, true
}

func discoverSkills(opts Options) ([]inventory.Asset, bool) {
	dir := filepath.Join(configDirFor(opts), "skills")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	var out []inventory.Asset
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(dir, entry.Name(), "SKILL.md")
		if _, err := os.Stat(skillFile); err != nil {
			continue
		}
		a := newAsset(opts, inventory.AssetSkill, scopedBase(opts, "skill"), string(opts.Variant.ProductID)+":skill:"+entry.Name())
		a.SourcePath = skillFile
		if hash, err := fileHash(skillFile); err == nil {
			a.ContentHash = hash
			a.ContentState = "hashed"
		}
		a.Metadata = map[string]any{"name": entry.Name()}
		out = append(out, a)
	}
	return out, true
}

func scopedBase(opts Options, suffix string) string {
	return string(opts.Variant.ProductID) + "-" + suffix
}

func newAsset(opts Options, assetType inventory.AssetType, scopeBase, key string) inventory.Asset {
	scope := scopeBase + ":" + filepath.ToSlash(filepath.Clean(opts.Home))
	return inventory.Asset{
		AssetType:       assetType,
		SourceScope:     scope,
		SourceKey:       key,
		PermissionState: inventory.PermissionObserved,
		AgentProduct:    string(opts.Variant.ProductID),
		AdapterVersion:  adapterVersion,
		ObservedAt:      time.Now().UTC(),
		Confidence:      1,
		AssetID:         assetID(string(opts.Variant.ProductID), assetType, scope, key),
	}
}

func assetID(product string, assetType inventory.AssetType, scope, key string) string {
	sum := sha256.Sum256([]byte(product + "\x00" + string(assetType) + "\x00" + scope + "\x00" + key))
	return hex.EncodeToString(sum[:16])
}

func dedupe(assets []inventory.Asset) []inventory.Asset {
	seen := map[string]bool{}
	out := assets[:0]
	for _, a := range assets {
		if seen[a.AssetID] {
			continue
		}
		seen[a.AssetID] = true
		out = append(out, a)
	}
	return out
}

func sortAssets(assets []inventory.Asset) {
	sort.SliceStable(assets, func(i, j int) bool {
		if assets[i].AssetType != assets[j].AssetType {
			return assets[i].AssetType < assets[j].AssetType
		}
		if assets[i].SourceScope != assets[j].SourceScope {
			return assets[i].SourceScope < assets[j].SourceScope
		}
		return assets[i].SourceKey < assets[j].SourceKey
	})
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func fileHash(path string) (string, error) {
	b, err := fsread.ReadFile(path)
	if err != nil {
		return "", err
	}
	return hashBytes(b), nil
}

func hostOf(raw string) string {
	// 只保留 URL 的 host 部分；解析失败时返回空，避免原样泄露 query/token。
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	return ""
}
