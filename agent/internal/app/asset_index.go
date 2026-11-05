package app

import (
	"strings"
	"sync"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// assetIndex maps an agent product and Skill name to the asset IDs discovered
// for that name. Discovery replaces one product's entries at a time; event
// conversion reads them concurrently, so every access is guarded.
//
// A name with more than one distinct asset ID is ambiguous: the caller must not
// pick an arbitrary one.
type assetIndex struct {
	mu     sync.RWMutex
	skills map[string]map[string]struct{} // product + "\x00" + name -> asset IDs
}

func newAssetIndex() *assetIndex {
	return &assetIndex{skills: map[string]map[string]struct{}{}}
}

func assetIndexKey(product, name string) string {
	return product + "\x00" + name
}

// replaceProductAssets rebuilds the index entries for one product from a
// discovery snapshot. Entries of other products are left untouched. Only Skill
// assets with a non-empty name and asset ID are indexed.
func (idx *assetIndex) replaceProductAssets(product string, assets []inventory.Asset) {
	if idx == nil {
		return
	}
	replacement := make(map[string]map[string]struct{})
	for _, asset := range assets {
		if asset.AssetType != inventory.AssetSkill || asset.AssetID == "" {
			continue
		}
		name, _ := asset.Metadata["name"].(string)
		if name == "" {
			continue
		}
		key := assetIndexKey(product, name)
		ids := replacement[key]
		if ids == nil {
			ids = map[string]struct{}{}
			replacement[key] = ids
		}
		ids[asset.AssetID] = struct{}{}
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.skills == nil {
		idx.skills = map[string]map[string]struct{}{}
	}
	// Drop only this product's previous entries; names from other products can
	// legitimately have the same spelling.
	prefix := product + "\x00"
	for key := range idx.skills {
		if strings.HasPrefix(key, prefix) {
			delete(idx.skills, key)
		}
	}
	for key, ids := range replacement {
		idx.skills[key] = ids
	}
}

// lookupSkill returns the unique asset ID for a Skill name under a product.
// ambiguous is true when several distinct asset IDs share the name; assetID is
// then empty. A missing name returns ("", false).
func (idx *assetIndex) lookupSkill(product, name string) (assetID string, ambiguous bool) {
	if idx == nil || product == "" || name == "" {
		return "", false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ids := idx.skills[assetIndexKey(product, name)]
	if len(ids) == 0 {
		return "", false
	}
	if len(ids) > 1 {
		return "", true
	}
	for id := range ids {
		return id, false
	}
	return "", false
}
