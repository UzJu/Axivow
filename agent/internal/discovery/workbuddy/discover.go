// Package workbuddy 实现 WorkBuddy 只读资产发现：安装证据、Settings（权限、
// sandbox 与 Hooks）、MCP、Skill、Plugin、Prompt 与模型端点。凭据值
// （env/header/api_key/token）绝不进入资产；storage/、workbuddy.db 与会话
// transcript 正文不读取，只从 JSONL 首个含 cwd 的记录反推项目根。
package workbuddy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "workbuddy"
	adapterVersion = "0.1.0"
	versionMaxLen  = 64
)

// Options 提供发现所需的根目录。Workspaces 是调用方已知的项目目录；产品
// 自己记录在会话 JSONL 中的项目根会被追加。未导出字段仅供测试注入。
type Options struct {
	Home       string
	Workspaces []string

	// installGlobs 覆盖安装证据路径；非 nil 的空切片表示不扫描宿主安装。
	installGlobs []string
	goos         string
	localAppData string
	// getenv 覆盖第三方产品环境变量的读取；nil 时使用 os.Getenv。这些变量是
	// WorkBuddy 自己的线索，不是 Axivow 配置。
	getenv func(string) string
}

// Discover 扫描 WorkBuddy 资产并返回快照。Complete 按来源汇总：产品/文件
// 不存在属于“成功扫描且没有该资产”；只有存在但读取或解析失败才使扫描不完整，
// 以免 Backend 据此推断资产被移除。AgentProduct 由上层 integration 填写。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	roots := dataRoots(opts.Home)

	recorded, projectsOK := discoverProjectRoots(roots)
	workspaces := mergeWorkspaces(opts.Home, opts.Workspaces, recorded)

	var assets []inventory.Asset
	complete := true
	merge := func(items []inventory.Asset, ok bool) {
		assets = append(assets, items...)
		if !ok {
			complete = false
		}
	}

	merge(scanInstall(ctx, opts))
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			merge(nil, false)
			continue
		}
		if !info.IsDir() {
			// scanInstall 已用 unsupported 资产表达该证据。
			continue
		}
		merge(scanSettings(root))
		merge(scanMCP(root))
		merge(scanSkills(root))
		merge(scanPlugins(root))
		merge(scanUserPrompts(root))
		merge(scanEndpoints(root))
	}
	merge(scanSharedSkills(opts.Home))
	for _, ws := range workspaces {
		merge(scanProjectSettings(ws))
		merge(scanProjectMCP(ws))
		merge(scanProjectSkills(ws))
		merge(scanProjectPrompts(ws))
	}
	merge(nil, projectsOK)

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:      productID + "-" + now.Format("20060102T150405"),
		SourceScope: productID,
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}

// dataRoots 返回 WorkBuddy 国内版与国际版的数据根；两者可同机共存。
func dataRoots(home string) []string {
	return []string{
		filepath.Join(home, ".workbuddy"),
		filepath.Join(home, ".workbuddy-ai"),
	}
}

// dedupeAssets 在同一快照内去重，去重键包含产品，避免与其他 Agent 的同名
// 资产合并。重复项合并缺失的元数据，偏向 observed 状态。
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
	if dst.Version == "" {
		dst.Version = src.Version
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

// sortAssets 使快照内资产顺序确定，便于生成稳定摘要和对比。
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

// newAsset 构建带 workbuddy 产品命名空间的资产；所有 SourceKey 均带
// workbuddy: 前缀，AssetID 也不会与其他产品冲突。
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

// assetID 绑定产品命名空间与来源范围，输出必须是 32 位十六进制：
// Backend 的 assets.id 为 PostgreSQL uuid 列，带前缀会被拒绝。
func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte(productID + "\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

// scopedScope 把 home/项目路径并入来源范围，避免多用户或同机两套数据根
// 的同名资产互相覆盖。
func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

// shortFingerprint 返回路径或身份的短指纹，用于区分同名文件的 source key。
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

// readFailureReason 保留 OS 错误，并为 macOS 追加可操作的 TCC 提示：
// launchd 守护进程读取 Desktop/Documents/Downloads 需要完全磁盘访问权限。
func readFailureReason(action string, err error) string {
	if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin" {
		return fmt.Sprintf("%s失败：macOS 拒绝访问，请在“系统设置 → 隐私与安全性 → 完全磁盘访问权限”中为 Axivow Agent 授权：%v", action, err)
	}
	return fmt.Sprintf("%s失败：%v", action, err)
}

func truncateRunes(value string, max int) string {
	r := []rune(value)
	if len(r) <= max {
		return value
	}
	return string(r[:max])
}

// sortedMapKeys 返回 map 的有序键，保证快照内容稳定。
func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
