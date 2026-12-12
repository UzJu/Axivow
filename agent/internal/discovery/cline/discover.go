// Package cline 实现 Cline 只读资产发现：VS Code 系扩展、CLI、JetBrains 插件与
// macOS Desktop 的安装证据，workspace/全局规则资产，MCP 设置存在性，以及 hook
// 脚本清单（文件名、大小、执行位、mtime）。
//
// 安全边界：不读取 secrets.json / providers.json / remote-config 的凭证值，不读取
// hook 脚本内容，不执行任何 Cline 组件。~/.cline 只作为“使用过 Cline”的活动证据，
// 不构成安装证据。
package cline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "cline"
	adapterVersion = "0.1.0"
)

// Options 提供发现所需的根目录。GOOS 与 lookPath/appDirs/moduleCandidates 未导出，
// 仅供测试注入，避免测试读取宿主机真实安装。
type Options struct {
	Home       string
	Workspaces []string
	// GOOS 覆盖平台路径规则；为空时使用 runtime.GOOS。
	GOOS string

	lookPath         func(string) (string, error)
	appDirs          []string
	moduleCandidates []string
}

// environment 是单次扫描解析后的上下文，避免每个扫描函数重复探测平台路径。
type environment struct {
	opts           Options
	goos           string
	documents      string
	documentsKnown bool
}

// Discover 扫描 Cline 资产并返回快照。文件或目录不存在属于“成功扫描且没有该资产”；
// 只有存在但无法读取/解析时才把 Complete 置为 false，避免 Backend 据此推断资产被移除。
func Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return discoverWith(ctx, Options{Home: home, Workspaces: workspaces})
}

func discoverWith(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	now := time.Now().UTC()
	env := &environment{opts: opts, goos: opts.GOOS}
	env.documents, env.documentsKnown = DocumentsDir(opts.Home, opts.GOOS)

	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverVSCodeInstalls(env) },
		func() ([]inventory.Asset, bool) { return discoverCLIInstall(env) },
		func() ([]inventory.Asset, bool) { return discoverJetBrainsInstalls(env) },
		func() ([]inventory.Asset, bool) { return discoverDesktopInstalls(env) },
		func() ([]inventory.Asset, bool) { return discoverActivityEvidence(env) },
		func() ([]inventory.Asset, bool) { return discoverRules(env) },
		func() ([]inventory.Asset, bool) { return discoverHookInventory(env) },
	}

	complete := ctx.Err() == nil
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

	scopes := make([]inventory.ScopeResult, 0, 2)
	// Cline 的安装或使用证据决定「不适用」还是真实缺口：
	// 未安装时 scope 与产品无关；已安装时无法完整观测才是缺口或平台限制。
	hasEvidence := false
	for _, a := range assets {
		if a.AssetType == inventory.AssetAgent && strings.HasPrefix(a.SourceKey, "cline:") {
			hasEvidence = true
			break
		}
	}
	if !env.documentsKnown {
		outcome := inventory.ScopeOutcomeNotApplicable
		if hasEvidence {
			outcome = inventory.ScopeOutcomePartial
		}
		scopes = append(scopes, inventory.ScopeResult{
			ScopeKey: "cline-documents",
			Kind:     "activity",
			Complete: false,
			Outcome:  outcome,
			Reason:   "无法确定用户 Documents 目录（Windows 下 ~/Documents 与 ~/OneDrive/Documents 均不存在）",
		})
	}
	if opts.GOOS != "darwin" {
		outcome := inventory.ScopeOutcomeNotApplicable
		if hasEvidence {
			outcome = inventory.ScopeOutcomeUnsupported
		}
		scopes = append(scopes, inventory.ScopeResult{
			ScopeKey: "cline-desktop",
			Kind:     "install",
			Complete: false,
			Outcome:  outcome,
			Reason:   "Desktop 安装路径仅在 macOS 核实；" + opts.GOOS + " 标为 unknown",
		})
	}

	return inventory.Snapshot{
		ScanID:       "cline-" + now.Format("20060102T150405"),
		SourceScope:  productID,
		AgentProduct: productID,
		Complete:     complete,
		Assets:       assets,
		Scopes:       scopes,
		ObservedAt:   now,
	}
}

// DocumentsDir 解析 Cline 全局 Hooks/Rules 所在的 Documents 目录；ok=false
// 表示无法确定（Windows 两个候选目录都不存在）。Linux 复刻 Cline 的
// getDocumentsPath()：先 `which xdg-user-dir`，存在时执行 `xdg-user-dir
// DOCUMENTS`——未配置 XDG_DOCUMENTS_DIR 时该命令输出 $HOME，因此全局 Hook
// 目录是 $HOME/Cline/Hooks（2026-12-11 Cline 4.1.28 + VS Code 1.150.0
// 实测）；xdg-user-dir 或 which 不存在时 Cline 回退 ~/Documents，Axivow 同样
// 回退。实现直接读取目标用户的 ~/.config/user-dirs.dirs，不以服务进程的
// XDG 环境为准，保证 root 服务为其他用户安装时仍按目标 home 解析。
func DocumentsDir(home, goos string) (string, bool) {
	return DocumentsDirFor(home, goos, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	})
}

// xdgUserDirLookup 报告 Cline 运行 `which xdg-user-dir` 是否会成功；测试可替换。
var xdgUserDirLookup = func() bool {
	if _, err := exec.LookPath("which"); err != nil {
		return false
	}
	if _, err := exec.LookPath("xdg-user-dir"); err != nil {
		return false
	}
	return true
}

// DocumentsDirFor 是 DocumentsDir 的可注入版本：目录探测由调用方给出，
// 测试不需要真实 Windows 主机。
func DocumentsDirFor(home, goos string, isDirectory func(string) bool) (string, bool) {
	switch goos {
	case "windows":
		for _, candidate := range []string{
			filepath.Join(home, "Documents"),
			filepath.Join(home, "OneDrive", "Documents"),
		} {
			if isDirectory(candidate) {
				return candidate, true
			}
		}
		return "", false
	case "darwin":
		return filepath.Join(home, "Documents"), true
	default:
		return linuxDocumentsDir(home), true
	}
}

// linuxDocumentsDir 复刻 Cline 在 Linux 上的 Documents 解析。
func linuxDocumentsDir(home string) string {
	if !xdgUserDirLookup() {
		// Cline 的 getDocumentsPath() 在 xdg-user-dir 不可用时回退 ~/Documents。
		return filepath.Join(home, "Documents")
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs"))
	if err == nil {
		if dir, ok := parseXDGDocumentsDir(string(data), home); ok {
			return dir
		}
	}
	// xdg-user-dir DOCUMENTS 在文件或键缺失、值为相对路径时输出 $HOME。
	return home
}

// parseXDGDocumentsDir 提取绝对的 XDG_DOCUMENTS_DIR，展开 $HOME/${HOME}。
func parseXDGDocumentsDir(content, home string) (string, bool) {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		value, ok := strings.CutPrefix(line, "XDG_DOCUMENTS_DIR=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		value = strings.ReplaceAll(value, "${HOME}", home)
		value = strings.ReplaceAll(value, "$HOME", home)
		if value == "" || !filepath.IsAbs(value) {
			return "", false
		}
		return filepath.Clean(value), true
	}
	return "", false
}

func entryType(info os.FileInfo) string {
	if info.IsDir() {
		return "directory"
	}
	return "file"
}

// dedupeAssets 在同一快照内去重；键包含产品，避免与其他产品合并。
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

// newProductAsset 使用 cline 命名空间创建资产：SourceScope 固定为 cline，
// SourceKey 带 cline: 前缀并包含 home/workspace 指纹。
func newProductAsset(assetType inventory.AssetType, sourceKey string) inventory.Asset {
	a := newAsset(assetType, productID, sourceKey)
	a.AssetID = assetID(assetType, sourceKey)
	return a
}

// assetID 绑定产品、类型与来源范围：sha256("cline\0"+type+"\0"+scope) 的前 16 字节。
// 输出为 32 位十六进制，兼容 Backend 的 PostgreSQL uuid 列。
func assetID(assetType inventory.AssetType, scope string) string {
	sum := sha256.Sum256([]byte(productID + "\x00" + string(assetType) + "\x00" + scope))
	return hex.EncodeToString(sum[:16])
}

// shortFingerprint 返回路径的短指纹，用于在 SourceKey 中区分不同 home/workspace。
func shortFingerprint(value string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(value)))
	return hex.EncodeToString(sum[:4])
}

func workspaceFingerprint(home, workspace string) string {
	return shortFingerprint(home + "|" + filepath.Clean(workspace))
}
