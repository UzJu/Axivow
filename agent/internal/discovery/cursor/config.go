package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// discoverHooksFile 只记录用户级 hooks.json 的 schema 版本与事件名；hook 命令
// 正文不进入资产。
func discoverHooksFile(opts Options) ([]inventory.Asset, bool) {
	path := filepath.Join(cursorHomeFor(opts), "hooks.json")
	scope := scopedScope("cursor-user-hooks", opts.Home)
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := brokenHooksAsset(path, scope, inventory.PermissionDenied, "读取 hooks.json 失败："+err.Error())
		return []inventory.Asset{a}, false
	}
	a := newAsset(inventory.AssetHook, scope, "cursor:hooks:hooks.json")
	a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	var root struct {
		Version int                        `json:"version"`
		Hooks   map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{"source": "hooks_json", "configured": true, "reason": "hooks.json 解析失败，可能不是合法 JSON"}
		return []inventory.Asset{a}, false
	}
	events := make([]string, 0, len(root.Hooks))
	for name := range root.Hooks {
		events = append(events, name)
	}
	sort.Strings(events)
	meta := map[string]any{
		"source":         "hooks_json",
		"configured":     true,
		"event_count":    len(events),
		"events":         events,
		"schema_version": root.Version,
	}
	if root.Version == 0 {
		meta["version_missing"] = true
	}
	a.Metadata = meta
	return []inventory.Asset{a}, true
}

func brokenHooksAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetHook, scope, "cursor:hooks:hooks.json")
	a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"source": "hooks_json", "reason": reason}
	return a
}
