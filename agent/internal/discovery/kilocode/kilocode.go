// Package kilocode 实现 Kilo Code 只读资产发现：CLI 安装/版本证据、全局与项目
// 配置文件（路径、大小、SHA-256、符号链接标记）、严格 kilo.json 中的 MCP server
// 名称，以及项目级插件文件风险资产。JSONC 永不解析；配置和插件内容不进入快照，
// provider key、env 与 apiKey 等敏感值绝不采集。
package kilocode

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"

	adapterkilocode "github.com/UzJu/Axivow/agent/internal/adapter/kilocode"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "kilocode"
	adapterVersion = "0.1.0"
)

// prober 抽象安装探测与全局配置目录，测试可注入而不执行本机二进制或依赖
// 平台默认目录。
type prober struct {
	lookPath          func(string) (string, error)
	detectVersion     func(string) (string, string)
	packageVersion    func(home, binaryPath string) (string, string)
	globalConfigDir   func(string) string
	installCandidates func(string) []string
	// binaryPath 对应 integrations.kilocode.binary_path；非空时优先探测。
	binaryPath string
}

// binaryBaseNames 是 PATH 与候选目录中查找的 CLI 名称。
var binaryBaseNames = []string{"kilo", "kilocode"}

// Options 提供扫描根目录与可选的 CLI 覆盖路径。
type Options struct {
	Home       string
	Workspaces []string
	// BinaryPath 是 integrations.kilocode.binary_path。为空时按 PATH 与用户
	// 目录解析；非空时优先使用该路径，保证发现证据与安装配置一致。
	BinaryPath string
}

// Scan 只读扫描 Kilo 资产并返回快照。文件不存在或未安装 Kilo 属于成功空发现；
// 存在但不可读、严格 JSON 解析失败、证据截断或版本探测失败才使快照不完整。
func Scan(home string, workspaces []string) inventory.Snapshot {
	return ScanWithOptions(Options{Home: home, Workspaces: workspaces})
}

// ScanWithOptions 是 Scan 的可配置入口，支持 integrations.kilocode.binary_path。
func ScanWithOptions(opts Options) inventory.Snapshot {
	return scan(opts.Home, opts.Workspaces, prober{
		lookPath:          exec.LookPath,
		detectVersion:     adapterkilocode.DetectVersionAt,
		packageVersion:    installPackageVersion,
		globalConfigDir:   adapterkilocode.GlobalConfigDir,
		installCandidates: installCandidates,
		binaryPath:        opts.BinaryPath,
	})
}

// installPackageVersion 优先读取安装自带的 package.json；Node CLI 在守护进程
// PATH 缺少 node 时无法执行 --version，但包元数据仍可读。二进制不是符号链接时
// 再按已知包名查全局 node_modules。
func installPackageVersion(home, binaryPath string) (string, string) {
	version, _, reason := packagejson.VersionFromBinary(binaryPath)
	if version != "" {
		return version, ""
	}
	if v, _, why := packagejson.VersionFromNodeModules(home, "@kilocode/cli"); v != "" {
		return v, ""
	} else if why != "" && reason == "" {
		reason = why
	}
	if reason == "" {
		reason = "未找到 @kilocode/cli 的 package.json"
	}
	return "", reason
}

func scan(home string, workspaces []string, p prober) inventory.Snapshot {
	if strings.TrimSpace(home) == "" {
		home, _ = os.UserHomeDir()
	}
	home = filepath.Clean(home)
	if p.lookPath == nil {
		p.lookPath = exec.LookPath
	}
	if p.detectVersion == nil {
		p.detectVersion = adapterkilocode.DetectVersionAt
	}
	if p.globalConfigDir == nil {
		p.globalConfigDir = adapterkilocode.GlobalConfigDir
	}
	if p.installCandidates == nil {
		p.installCandidates = installCandidates
	}
	now := time.Now().UTC()

	complete := true
	var assets []inventory.Asset
	got, ok := discoverInstall(home, p)
	assets = append(assets, got...)
	if !ok {
		complete = false
	}

	// 与 adapter 共用同一全局配置根目录：Windows 使用 UserConfigDir()/kilo，
	// macOS/Linux 使用 ~/.config/kilo，避免发现与安装路径分叉。
	globalScope := scopedScope("kilocode-user-config", home)
	globalAssets, globalOK := discoverConfigs(
		globalScope,
		p.globalConfigDir(home),
		"",
		globalConfigNames,
	)
	assets = append(assets, globalAssets...)
	if !globalOK {
		complete = false
	}

	for _, workspace := range dedupeWorkspaces(workspaces) {
		scope := scopedScope("kilocode-project", workspace)
		projectFailed := false
		var projectAssets []inventory.Asset
		for _, dir := range []string{".kilo", ".kilocode"} {
			got, ok := discoverConfigs(scope, filepath.Join(workspace, dir), dir+"/", projectConfigNames)
			projectAssets = append(projectAssets, got...)
			if !ok {
				projectFailed = true
			}
		}
		pluginAssets, pluginOK := discoverProjectPlugins(scope, workspace)
		assets = append(assets, projectAssets...)
		assets = append(assets, pluginAssets...)
		if projectFailed || !pluginOK {
			complete = false
		}
	}

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:       "kilocode-" + now.Format("20060102T150405"),
		SourceScope:  productID,
		AgentProduct: productID,
		Complete:     complete,
		Assets:       assets,
		ObservedAt:   now,
	}
}

// discoverInstall records CLI install/version evidence. A missing binary is a
// successful empty discovery; lookup errors and failed version probes are
// incomplete so an absent report is never mistaken for a full inventory.
func discoverInstall(home string, p prober) ([]inventory.Asset, bool) {
	path, command, err := resolveBinary(home, p.binaryPath, p.lookPath, p.installCandidates)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, true
		}
		return nil, false
	}
	scope := scopedScope("kilocode-install", home)
	a := newAsset(inventory.AssetAgent, scope, "kilocode:install:cli")
	a.SourcePath = path
	a.Metadata = map[string]any{
		"surface":      "cli",
		"command":      command,
		"install_path": path,
	}
	version, reason := "", ""
	if p.packageVersion != nil {
		version, reason = p.packageVersion(home, path)
	}
	if version == "" {
		// 包元数据不可用时才执行 --version；执行失败保留明确原因。
		execVersion, execReason := p.detectVersion(path)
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
			reason = "无法从 package.json 或 kilo/kilocode --version 取得版本"
		}
		a.Metadata["version_error"] = reason
		a.Confidence = 0.5
		return []inventory.Asset{a}, false
	}
	a.ProductVersion = version
	return []inventory.Asset{a}, true
}

// resolveBinary first probes the configured integrations.kilocode.binary_path,
// then PATH, then user-local install locations. Machine services (root
// LaunchDaemon/systemd) often run with a PATH that lacks user-specific bin
// directories, so a PATH-only probe would miss real installs.
func resolveBinary(home, binaryPath string, lookPath func(string) (string, error), candidates func(string) []string) (string, string, error) {
	var checkErr error
	if binaryPath = strings.TrimSpace(binaryPath); binaryPath != "" {
		info, err := os.Stat(binaryPath)
		switch {
		case err == nil && isExecutable(info):
			return binaryPath, commandName(binaryPath), nil
		case err != nil:
			checkErr = fmt.Errorf("配置的 kilo 可执行文件不可用：%w", err)
		default:
			checkErr = fmt.Errorf("配置的 kilo 可执行文件不可执行：%s", binaryPath)
		}
	}
	if lookPath != nil {
		for _, name := range binaryBaseNames {
			path, err := lookPath(name)
			if err == nil && path != "" {
				return path, commandName(path), nil
			}
			if err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil {
				checkErr = err
			}
		}
	}
	if candidates != nil {
		for _, candidate := range candidates(home) {
			info, err := os.Stat(candidate)
			switch {
			case err == nil && isExecutable(info):
				return candidate, commandName(candidate), nil
			case err != nil && !os.IsNotExist(err) && checkErr == nil:
				checkErr = err
			}
		}
	}
	if checkErr != nil {
		return "", "", checkErr
	}
	return "", "", exec.ErrNotFound
}

// installCandidates mirrors the Codex discovery fallback list. Only paths that
// exist and are executable are accepted; a missing candidate is not a failure.
func installCandidates(home string) []string {
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/bin",
	}
	names := binaryFileNames()
	candidates := make([]string, 0, len(dirs)*len(names))
	for _, name := range names {
		for _, dir := range dirs {
			candidates = append(candidates, filepath.Join(dir, name))
		}
	}
	return candidates
}

// binaryFileNames appends .exe on Windows for direct path checks; LookPath
// already handles PATHEXT for PATH probes.
func binaryFileNames() []string {
	names := append([]string(nil), binaryBaseNames...)
	if goruntime.GOOS == "windows" {
		for i := range names {
			names[i] += ".exe"
		}
	}
	return names
}

func isExecutable(info os.FileInfo) bool {
	if info == nil || info.IsDir() {
		return false
	}
	if goruntime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func commandName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".exe")
}

func dedupeWorkspaces(workspaces []string) []string {
	seen := make(map[string]bool, len(workspaces))
	out := make([]string, 0, len(workspaces))
	for _, workspace := range workspaces {
		workspace = strings.TrimSpace(workspace)
		if workspace == "" {
			continue
		}
		workspace = filepath.Clean(workspace)
		if seen[workspace] {
			continue
		}
		seen[workspace] = true
		out = append(out, workspace)
	}
	return out
}

// dedupeAssets keeps one asset per (product, type, scope, source_key).
func dedupeAssets(assets []inventory.Asset) []inventory.Asset {
	index := make(map[string]int, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		key := a.AgentProduct + "\x00" + string(a.AssetType) + "\x00" + a.SourceScope + "\x00" + a.SourceKey
		if i, ok := index[key]; ok {
			out[i] = mergeAsset(out[i], a)
			continue
		}
		index[key] = len(out)
		out = append(out, a)
	}
	return out
}

func mergeAsset(dst, src inventory.Asset) inventory.Asset {
	if dst.SourcePath == "" {
		dst.SourcePath = src.SourcePath
	}
	if dst.SourceHash == "" {
		dst.SourceHash = src.SourceHash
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
		AssetID:         assetID(assetType, sourceScope+":"+sourceKey),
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

// assetID 绑定产品命名空间与来源范围，输出 32 位十六进制以满足 Backend 的
// uuid 列；不能加 "kilocode:" 前缀。不同 home/workspace 的同名资产因此不同。
func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte(productID + "\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}
