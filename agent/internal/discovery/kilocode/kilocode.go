// Package kilocode 实现 Kilo Code 只读资产发现：CLI 安装/版本证据、全局与项目
// 配置文件（路径、大小、SHA-256、符号链接标记）、严格 kilo.json 中的 MCP server
// 名称，以及项目级插件文件风险资产。JSONC 永不解析；配置和插件内容不进入快照，
// provider key、env 与 apiKey 等敏感值绝不采集。
package kilocode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	adapterkilocode "github.com/UzJu/Axivow/agent/internal/adapter/kilocode"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "kilocode"
	adapterVersion = "0.1.0"
	// maxParseBytes 限制把配置文件读入内存解析的上限；超过时只保留流式哈希与大小。
	maxParseBytes int64 = 8 << 20
)

var errNotRegular = errors.New("kilocode: 路径不是普通文件")
var errDanglingSymlink = errors.New("kilocode: 符号链接目标不存在")

// globalConfigNames 是已确认的全局 Kilo 配置文件名。JSONC 只记录哈希，不解析。
var globalConfigNames = []string{"kilo.json", "kilo.jsonc", "opencode.json", "opencode.jsonc"}

// projectConfigNames 是已确认的项目级配置文件名；旧版使用 .kilocode 目录。
var projectConfigNames = []string{"kilo.json", "opencode.json"}

// projectPluginDirs 是 Kilo 实际扫描的顶层插件目录（含旧版目录）。
var projectPluginDirs = []string{
	filepath.Join(".kilo", "plugin"),
	filepath.Join(".kilo", "plugins"),
	filepath.Join(".kilocode", "plugin"),
	filepath.Join(".kilocode", "plugins"),
}

// prober 抽象安装探测，测试可注入而不执行本机二进制。
type prober struct {
	lookPath      func(string) (string, error)
	detectVersion func(string) (string, string)
}

// Scan 只读扫描 Kilo 资产并返回快照。文件不存在或未安装 Kilo 属于成功空发现；
// 存在但不可读、严格 JSON 解析失败或版本探测失败才使快照不完整。
func Scan(home string, workspaces []string) inventory.Snapshot {
	return scan(home, workspaces, prober{
		lookPath:      exec.LookPath,
		detectVersion: adapterkilocode.DetectVersion,
	})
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
		p.detectVersion = adapterkilocode.DetectVersion
	}
	now := time.Now().UTC()

	complete := true
	var assets []inventory.Asset
	got, ok := discoverInstall(home, p)
	assets = append(assets, got...)
	if !ok {
		complete = false
	}

	globalScope := scopedScope("kilocode-user-config", home)
	globalAssets, globalOK := discoverConfigs(globalScope, filepath.Join(home, ".config", "kilo"), "", globalConfigNames)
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
// successful empty discovery; a failed version probe is incomplete.
func discoverInstall(home string, p prober) ([]inventory.Asset, bool) {
	path, command, err := resolveBinary(p.lookPath)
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
	version, reason := p.detectVersion(path)
	if version == "" {
		if reason == "" {
			reason = "无法解析 kilo/kilocode --version 输出"
		}
		a.Metadata["version_error"] = reason
		a.Confidence = 0.5
		return []inventory.Asset{a}, false
	}
	a.ProductVersion = version
	return []inventory.Asset{a}, true
}

// resolveBinary returns the first available kilo/kilocode executable. Errors
// other than ErrNotFound are reported so callers can mark the scan incomplete.
func resolveBinary(lookPath func(string) (string, error)) (string, string, error) {
	var checkErr error
	for _, name := range []string{"kilo", "kilocode"} {
		path, err := lookPath(name)
		if err == nil && path != "" {
			return path, name, nil
		}
		if err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil {
			checkErr = err
		}
	}
	if checkErr != nil {
		return "", "", checkErr
	}
	return "", "", exec.ErrNotFound
}

// discoverConfigs records every confirmed config file under rootDir. Only strict
// kilo.json is parsed (MCP server names); JSONC is hashed but never parsed.
// keyPrefix keeps project .kilo and legacy .kilocode sources apart.
func discoverConfigs(scope, rootDir, keyPrefix string, names []string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, name := range names {
		path := filepath.Join(rootDir, name)
		keyName := keyPrefix + name
		format := "json"
		if strings.HasSuffix(name, ".jsonc") {
			format = "jsonc"
		}
		needParse := format == "json" && name == "kilo.json"
		evidence, err := readEvidence(path, needParse)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			assets = append(assets, brokenConfigAsset(scope, keyName, path, format, err))
			complete = false
			continue
		}
		assets = append(assets, configAsset(scope, keyName, path, format, evidence))
		if !needParse {
			continue
		}
		if evidence.tooLarge {
			// 超大文件只保留哈希/大小；解析失败如实标记。
			asset := assets[len(assets)-1]
			asset.Metadata["parse_failed"] = true
			asset.Metadata["too_large_for_parse"] = true
			assets[len(assets)-1] = asset
			complete = false
			continue
		}
		names, parsed := parseMCPNames(evidence.data)
		if !parsed {
			asset := assets[len(assets)-1]
			asset.Metadata["parse_failed"] = true
			assets[len(assets)-1] = asset
			complete = false
			continue
		}
		assets = append(assets, mcpAssets(scope, keyName, path, evidence.hash, names)...)
	}
	return assets, complete
}

func configAsset(scope, name, path, format string, evidence fileEvidence) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "kilocode:config:"+name)
	a.SourcePath = path
	a.SourceHash = evidence.hash
	a.Metadata = map[string]any{
		"kind":       "config_file",
		"format":     format,
		"size_bytes": evidence.size,
		"sha256":     evidence.hash,
		"symlink":    evidence.symlink,
	}
	return a
}

func brokenConfigAsset(scope, name, path, format string, err error) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "kilocode:config:"+name)
	a.SourcePath = path
	a.PermissionState = inventory.PermissionDenied
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"kind":       "config_file",
		"format":     format,
		"symlink":    filepathIsSymlink(path),
		"read_error": err.Error(),
	}
	return a
}

func filepathIsSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// parseMCPNames extracts only MCP server names from a strict JSON Kilo config.
// Provider blocks, options and env values are intentionally ignored.
func parseMCPNames(data []byte) ([]string, bool) {
	var root struct {
		MCP map[string]json.RawMessage `json:"mcp"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, false
	}
	names := make([]string, 0, len(root.MCP))
	for name := range root.MCP {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, true
}

func mcpAssets(scope, configName, path, sourceHash string, names []string) []inventory.Asset {
	assets := make([]inventory.Asset, 0, len(names))
	for _, name := range names {
		a := newAsset(inventory.AssetMCPServer, scope, "kilocode:mcp:"+name)
		a.SourcePath = path
		a.SourceHash = sourceHash
		a.Metadata = map[string]any{
			"name":   name,
			"kind":   "mcp_server",
			"source": configName,
		}
		assets = append(assets, a)
	}
	return assets
}

// discoverProjectPlugins marks top-level project plugin files as risk assets.
// Only path, size, hash and symlink metadata are recorded; content is never read
// beyond hashing.
func discoverProjectPlugins(scope, workspace string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, pluginDir := range projectPluginDirs {
		dir := filepath.Join(workspace, pluginDir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			complete = false
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if !isPluginFileName(entry.Name()) || !regularOrSymlinkFile(filepath.Join(dir, entry.Name())) {
				continue
			}
			rel := filepath.ToSlash(filepath.Join(pluginDir, entry.Name()))
			path := filepath.Join(dir, entry.Name())
			evidence, err := readEvidence(path, false)
			if err != nil {
				a := newAsset(inventory.AssetPlugin, scope, "kilocode:project_plugin:"+rel)
				a.SourcePath = path
				a.PermissionState = inventory.PermissionDenied
				a.Confidence = 0.5
				a.Metadata = map[string]any{
					"kind":       "project_plugin",
					"risk_asset": true,
					"read_error": err.Error(),
				}
				assets = append(assets, a)
				complete = false
				continue
			}
			a := newAsset(inventory.AssetPlugin, scope, "kilocode:project_plugin:"+rel)
			a.SourcePath = path
			a.SourceHash = evidence.hash
			a.Metadata = map[string]any{
				"kind":       "project_plugin",
				"risk_asset": true,
				"size_bytes": evidence.size,
				"sha256":     evidence.hash,
				"symlink":    evidence.symlink,
			}
			assets = append(assets, a)
		}
	}
	return assets, complete
}

func isPluginFileName(name string) bool {
	return strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".ts")
}

// regularOrSymlinkFile skips directories; symlinks to regular files are kept
// because Kilo follows them and they are still executable plugin sources.
func regularOrSymlinkFile(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Stat(path)
		return err == nil && target.Mode().IsRegular()
	}
	return info.Mode().IsRegular()
}

type fileEvidence struct {
	size     int64
	hash     string
	symlink  bool
	data     []byte
	tooLarge bool
}

// readEvidence hashes the file streamingly and only loads content when parsing
// is requested and the file fits maxParseBytes.
func readEvidence(path string, wantData bool) (fileEvidence, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return fileEvidence{}, err
	}
	symlink := info.Mode()&os.ModeSymlink != 0
	if symlink {
		target, statErr := os.Stat(path)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return fileEvidence{symlink: true}, errDanglingSymlink
			}
			return fileEvidence{symlink: true}, statErr
		}
		info = target
	}
	if !info.Mode().IsRegular() {
		return fileEvidence{symlink: symlink}, errNotRegular
	}
	file, err := os.Open(path)
	if err != nil {
		return fileEvidence{symlink: symlink}, err
	}
	hasher := sha256.New()
	size, copyErr := io.Copy(hasher, file)
	closeErr := file.Close()
	if copyErr != nil {
		return fileEvidence{symlink: symlink}, copyErr
	}
	if closeErr != nil {
		return fileEvidence{symlink: symlink}, closeErr
	}
	evidence := fileEvidence{
		size:    size,
		hash:    hex.EncodeToString(hasher.Sum(nil)),
		symlink: symlink,
	}
	if !wantData {
		return evidence, nil
	}
	if size > maxParseBytes {
		evidence.tooLarge = true
		return evidence, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return evidence, err
	}
	evidence.data = data
	return evidence, nil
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
