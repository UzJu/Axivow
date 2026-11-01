package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// dedupeAssets 在同一快照内去重：Skill 按目录、Plugin 按名称、Prompt 按文件路径，
// 其他资产按 (type, scope, source_key)。重复项合并缺失的元数据，偏向 observed 状态。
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
	// 去重键包含产品，避免与 Codex 等其他产品在共享目录中的同名资产合并。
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
		if name := pluginName(a); name != "" {
			return product + "\x00plugin\x00" + name
		}
	case inventory.AssetPrompt:
		if a.SourcePath != "" {
			return product + "\x00prompt\x00" + filepath.Clean(a.SourcePath)
		}
	}
	return product + "\x00" + string(a.AssetType) + "\x00" + a.SourceScope + "\x00" + a.SourceKey
}

func pluginName(a inventory.Asset) string {
	if v, ok := a.Metadata["plugin"].(string); ok && v != "" {
		return v
	}
	if v, ok := a.Metadata["name"].(string); ok && v != "" {
		return v
	}
	return ""
}

// mergeAsset 把重复资产的有用字段合并进保留项，已存在的字段不覆盖。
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
	if dst.SourceScope == "" {
		dst.SourceScope = src.SourceScope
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

// scopedScope 把 home 或 workspace 路径并入来源范围。机器服务可能以 root 扫描
// 多个用户 home，若不区分，不同用户的 CLAUDE.md、settings Hook、Plugin 等会生成
// 相同 AssetID 并在 Backend 互相覆盖。
func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

// pluginAssetID 让 settings.enabledPlugins 与插件 manifest 共享同一个资产 ID，
// 同时按 home 区分不同用户的同名插件。
func pluginAssetID(home, name string) string {
	return assetID(inventory.AssetPlugin, "plugin:"+filepath.ToSlash(filepath.Clean(home))+"/"+name)
}

// shortFingerprint 返回路径的短指纹，用于区分同一工作区中同名 Prompt 的 source key。
func shortFingerprint(value string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(value)))
	return hex.EncodeToString(sum[:4])
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fileHash 返回文件的 SHA-256。文件不存在时返回 os.ErrNotExist。
func fileHash(path string) (string, error) {
	b, err := fsread.ReadFile(path)
	if err != nil {
		return "", err
	}
	return hashBytes(b), nil
}
