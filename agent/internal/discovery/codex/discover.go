// Package codex 实现 Codex 只读资产发现：CLI 安装、config.toml（MCP、模型端点、
// plugins、hooks 存在性）、Skills（含 frontmatter）、AGENTS.md/AGENTS.override.md
// 与 legacy prompts。敏感凭证值（env/header/token 值）绝不采集；auth.json、
// sessions 与 history 正文不会被读取。
package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "codex"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// Options 提供发现所需的根目录。Workspace 用于项目级 Skill 与 AGENTS.md。
// 形如 lookPath/runVersion/lookupEnv 的未导出字段仅供测试注入。
type Options struct {
	Home       string
	Workspaces []string
	// CodexHome overrides the Codex configuration directory (tests/containers).
	CodexHome string

	lookPath   func(string) (string, error)
	runVersion func(context.Context, string) ([]byte, error)
	lookupEnv  func(string) (string, bool)
}

// Discover 扫描 Codex 资产并返回快照。Complete 按来源汇总：文件不存在或未安装
// Codex 属于“成功扫描且没有该资产”；只有存在但读取失败、解析失败或版本探测失败
// 才使扫描不完整，以便 Backend 不据此推断资产移除。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()

	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverInstall(ctx, opts) },
		func() ([]inventory.Asset, bool) { return discoverConfig(opts) },
		func() ([]inventory.Asset, bool) { return discoverHooksFile(opts) },
		func() ([]inventory.Asset, bool) { return discoverSkills(opts) },
		func() ([]inventory.Asset, bool) { return discoverAgentsMD(opts) },
		func() ([]inventory.Asset, bool) { return discoverPrompts(opts) },
	}

	complete := true
	var assets []inventory.Asset
	for _, scan := range scans {
		got, ok := scan()
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:      "codex-" + now.Format("20060102T150405"),
		SourceScope: productID,
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}

// codexHomeFor resolves $CODEX_HOME for the current user's home and falls back
// to <home>/.codex. For other users' homes the env var must not leak into their
// scan result.
func codexHomeFor(opts Options) string {
	if opts.CodexHome != "" {
		return opts.CodexHome
	}
	lookup := opts.lookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(current) == filepath.Clean(opts.Home) {
		if value, ok := lookup("CODEX_HOME"); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return filepath.Join(opts.Home, ".codex")
}

// discoverInstall 发现 Codex CLI 安装资产。只记录产品、版本与安装路径；未安装
// 属于成功的空发现，检查失败才使来源不完整。
func discoverInstall(ctx context.Context, opts Options) ([]inventory.Asset, bool) {
	scope := scopedScope("codex-install", opts.Home)
	lookPath := opts.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	path, err := resolveCodexBinary(opts.Home, lookPath)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, true
		}
		return nil, false
	}
	a := newAsset(inventory.AssetAgent, scope, "codex:install:cli")
	a.AssetID = assetID(inventory.AssetAgent, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.Metadata = map[string]any{
		"surface":      "cli",
		"command":      "codex",
		"install_path": path,
	}
	version, verr := runCodexVersion(ctx, opts, path)
	switch {
	case verr != nil:
		a.Metadata["version_error"] = verr.Error()
		return []inventory.Asset{a}, false
	case version == "":
		a.Metadata["version_unparsed"] = true
		return []inventory.Asset{a}, false
	default:
		a.ProductVersion = version
	}
	return []inventory.Asset{a}, true
}

// resolveCodexBinary first uses PATH, then user-local install locations. The
// machine service runs as root, whose PATH lacks user-specific bin dirs.
func resolveCodexBinary(home string, lookPath func(string) (string, error)) (string, error) {
	return resolveCodexBinaryForOS(home, lookPath, runtime.GOOS)
}

// resolveCodexBinaryForOS 是 resolveCodexBinary 的可注入 goos 版本，测试用合成
// 目录覆盖 Windows 安装，不读取宿主机真实安装。
func resolveCodexBinaryForOS(home string, lookPath func(string) (string, error), goos string) (string, error) {
	var checkErr error
	if lookPath != nil {
		if path, err := lookPath("codex"); err == nil && path != "" {
			return path, nil
		} else if err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil {
			checkErr = err
		}
	}
	dirs := append(execpaths.BinDirs(home, goos), filepath.Join(home, ".codex", "bin"))
	for _, dir := range dirs {
		for _, candidate := range execpaths.Candidates(dir, "codex", goos) {
			if execpaths.IsExecutable(candidate, goos) {
				return candidate, nil
			}
			if _, err := os.Stat(candidate); err != nil && !os.IsNotExist(err) && checkErr == nil {
				checkErr = err
			}
		}
	}
	if checkErr != nil {
		return "", checkErr
	}
	return "", exec.ErrNotFound
}

func runCodexVersion(ctx context.Context, opts Options, path string) (string, error) {
	if opts.runVersion != nil {
		out, err := opts.runVersion(ctx, path)
		if err != nil {
			return "", err
		}
		return parseVersionOutput(string(out)), nil
	}
	cctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := execpaths.VersionCommand(cctx, path, runtime.GOOS).Output()
	if err != nil {
		return "", fmt.Errorf("执行 codex --version 失败：%w", err)
	}
	return parseVersionOutput(string(out)), nil
}

// parseVersionOutput 容错解析版本输出：取第一个带点的数字片段，否则返回首行摘要。
func parseVersionOutput(out string) string {
	for _, field := range strings.Fields(out) {
		field = strings.Trim(field, "(),;:[]")
		field = strings.TrimPrefix(field, "v")
		field = strings.TrimPrefix(field, "V")
		if field == "" || field[0] < '0' || field[0] > '9' {
			continue
		}
		if strings.Contains(field, ".") {
			return field
		}
	}
	line := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	return line
}

// dedupeAssets 在同一快照内去重，去重键包含产品，避免与 Claude Code 资产合并。
func dedupeAssets(assets []inventory.Asset) []inventory.Asset {
	index := make(map[string]int, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		key := dedupeKey(a)
		if i, ok := index[key]; ok {
			out[i] = mergeAsset(out[i], a)
			continue
		}
		index[key] = len(out)
		out = append(out, a)
	}
	return out
}

func dedupeKey(a inventory.Asset) string {
	product := a.AgentProduct
	if product == "" {
		product = productID
	}
	switch a.AssetType {
	case inventory.AssetSkill:
		if a.SourcePath != "" {
			return product + "\x00skill\x00" + filepath.Clean(filepath.Dir(a.SourcePath))
		}
	case inventory.AssetPlugin:
		if v, ok := a.Metadata["plugin"].(string); ok && v != "" {
			return product + "\x00plugin\x00" + v
		}
	case inventory.AssetPrompt:
		if a.SourcePath != "" {
			return product + "\x00prompt\x00" + filepath.Clean(a.SourcePath)
		}
	}
	return product + "\x00" + string(a.AssetType) + "\x00" + a.SourceScope + "\x00" + a.SourceKey
}

func mergeAsset(dst, src inventory.Asset) inventory.Asset {
	if dst.SourcePath == "" {
		dst.SourcePath = src.SourcePath
	}
	if dst.SourceHash == "" {
		dst.SourceHash = src.SourceHash
	}
	if dst.ContentHash == "" {
		dst.ContentHash = src.ContentHash
	}
	if dst.ContentState == "" {
		dst.ContentState = src.ContentState
	}
	if dst.ProductVersion == "" {
		dst.ProductVersion = src.ProductVersion
	}
	if dst.Metadata == nil {
		dst.Metadata = make(map[string]any)
	}
	for k, v := range src.Metadata {
		if _, ok := dst.Metadata[k]; !ok {
			dst.Metadata[k] = v
		}
	}
	if src.PermissionState == inventory.PermissionObserved && dst.PermissionState != inventory.PermissionObserved {
		dst.PermissionState = inventory.PermissionObserved
	}
	if src.Confidence > dst.Confidence {
		dst.Confidence = src.Confidence
	}
	return dst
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
		if a.SourceKey != b.SourceKey {
			return a.SourceKey < b.SourceKey
		}
		return a.AssetID < b.AssetID
	})
}

// newAsset builds an asset with the codex product namespace. Every source key
// carries the codex: prefix so asset IDs never collide with another product.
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

// assetID 绑定产品命名空间与来源范围（scope），使不同用户 home 的同名资产
// 获得不同 ID，且不会与 Claude Code 等其他产品的哈希 ID 冲突。
// 输出必须是 32 位十六进制（PostgreSQL uuid 接受无连字符形式）；不能加
// "codex:" 之类前缀，否则 Backend 的 assets.id uuid 列会拒绝整份快照。
func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte("codex\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

// scopedScope 把 home 或 workspace 路径并入来源范围，避免多用户同名资产互相覆盖。
func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

func shortFingerprint(value string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(value)))
	return hex.EncodeToString(sum[:4])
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
