package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// discoverExtensions 只列出 ~/.cursor/extensions 下的扩展目录与 package.json
// 清单字段；扩展源码不读取、不上传。
func discoverExtensions(opts Options) ([]inventory.Asset, bool) {
	root := filepath.Join(cursorHomeFor(opts), "extensions")
	scope := scopedScope("cursor-user-extensions", opts.Home)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{brokenExtensionAsset(root, scope, inventory.PermissionDenied, "读取 Cursor extensions 目录失败："+err.Error())}, false
	}
	complete := true
	var assets []inventory.Asset
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		manifestPath := filepath.Join(dir, "package.json")
		a := newAsset(inventory.AssetPlugin, scope, "cursor:extension:"+entry.Name())
		a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = manifestPath
		meta := map[string]any{
			"extension_id":     entry.Name(),
			"manifest":         "package.json",
			"content_uploaded": false,
		}
		data, readErr := fsread.ReadFile(manifestPath)
		if readErr != nil {
			a.Metadata = meta
			if os.IsNotExist(readErr) {
				a.PermissionState = inventory.PermissionUnsupported
				meta["reason"] = "扩展目录缺少 package.json 清单"
			} else {
				a.PermissionState = inventory.PermissionDenied
				meta["reason"] = "读取扩展清单失败：" + readErr.Error()
			}
			a.Confidence = 0.5
			assets = append(assets, a)
			complete = false
			continue
		}
		var manifest struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
			Publisher   string `json:"publisher"`
			Version     string `json:"version"`
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			meta["reason"] = "扩展清单解析失败，可能不是合法 JSON"
			a.Metadata = meta
			assets = append(assets, a)
			complete = false
			continue
		}
		a.SourceHash = hashBytes(data)
		a.Version = manifest.Version
		meta["name"] = manifest.Name
		meta["display_name"] = manifest.DisplayName
		meta["publisher"] = manifest.Publisher
		meta["version"] = manifest.Version
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets, complete
}

func brokenExtensionAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetPlugin, scope, "cursor:extension:root")
	a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// discoverRules 扫描每个项目 .cursor/rules/** 下的规则文件，只记录哈希与
// 元数据，不上传规则正文。
func discoverRules(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, ws := range opts.Workspaces {
		root := filepath.Join(ws, ".cursor", "rules")
		scope := scopedScope("cursor-project-rules", ws)
		fp := shortFingerprint(ws)
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			a := newAsset(inventory.AssetPrompt, scope, "cursor:rule:"+fp+"/root")
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = root
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			a.Metadata = map[string]any{"kind": "cursor_rule", "reason": "读取 rules 目录失败：" + err.Error()}
			assets = append(assets, a)
			complete = false
			continue
		}
		if !info.IsDir() {
			a := newAsset(inventory.AssetPrompt, scope, "cursor:rule:"+fp+"/root")
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = root
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{"kind": "cursor_rule", "reason": "rules 路径不是目录"}
			assets = append(assets, a)
			complete = false
			continue
		}
		walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				complete = false
				return nil
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".git", "cache":
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				complete = false
				return nil
			}
			key := "cursor:rule:" + fp + "/" + filepath.ToSlash(rel)
			a := newAsset(inventory.AssetPrompt, scope, key)
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.Metadata = map[string]any{
				"name":             d.Name(),
				"relative_path":    filepath.ToSlash(rel),
				"kind":             "cursor_rule",
				"content_uploaded": false,
			}
			hash, hashErr := fileHash(path)
			if hashErr != nil {
				a.PermissionState = inventory.PermissionDenied
				a.Confidence = 0.5
				a.Metadata["reason"] = "读取规则文件失败：" + hashErr.Error()
				assets = append(assets, a)
				complete = false
				return nil
			}
			a.SourceHash = hash
			assets = append(assets, a)
			return nil
		})
		// A callback error is always nil here, so WalkDir only returns an I/O
		// error for the root itself; treat it as an incomplete scan instead of
		// silently discarding it.
		if walkErr != nil {
			complete = false
		}
	}
	return assets, complete
}

// discoverAgentsMD 记录项目根目录 AGENTS.md，只保留哈希与元数据。
func discoverAgentsMD(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, ws := range opts.Workspaces {
		path := filepath.Join(ws, "AGENTS.md")
		scope := scopedScope("cursor-project-agents", ws)
		key := "cursor:agents:" + shortFingerprint(ws) + "/AGENTS.md"
		a, found, ok := readInstructionAsset(path, scope, key)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}
	return assets, complete
}

func readInstructionAsset(path, scope, key string) (inventory.Asset, bool, bool) {
	hash, err := fileHash(path)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory.Asset{}, false, true
		}
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"name": "AGENTS.md", "kind": "agents_md", "reason": "读取 AGENTS.md 失败：" + err.Error()}
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hash
	a.Metadata = map[string]any{
		"name":             "AGENTS.md",
		"kind":             "agents_md",
		"content_uploaded": false,
	}
	return a, true, true
}
