package cursor

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// newAsset builds an asset in the cursor product namespace.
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

// assetID 绑定 cursor 产品命名空间与来源范围，避免与其他产品或其他 home 的
// 同类资产冲突。输出为 32 位十六进制（Backend assets.id 接受无连字符 uuid）。
func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte("cursor\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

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
