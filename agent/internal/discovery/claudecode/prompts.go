package claudecode

import (
	"os"
	"path/filepath"

	adapterclaudecode "github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// discoverPrompts 扫描指令文件与 legacy commands。只记录元数据与哈希，
// 非 Skill Prompt 正文默认不上传。
func discoverPrompts(opts Options) ([]inventory.Asset, bool) {
	type source struct {
		path  string
		scope string
		key   string
		name  string
	}
	sources := []source{{
		path:  filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "CLAUDE.md"),
		scope: scopedScope("user-prompt", opts.Home),
		key:   "prompt:CLAUDE.md",
		name:  "CLAUDE.md",
	}}
	for _, ws := range opts.Workspaces {
		fp := shortFingerprint(ws)
		for _, rel := range []string{"CLAUDE.md", "CLAUDE.local.md", filepath.Join(".claude", "CLAUDE.md")} {
			sources = append(sources, source{
				path:  filepath.Join(ws, rel),
				scope: scopedScope("project-prompt", ws),
				key:   "prompt:" + fp + "/" + filepath.ToSlash(rel),
				name:  filepath.Base(rel),
			})
		}
	}

	complete := true
	watch := loadFileWatchCoverage(opts.Home)
	var assets []inventory.Asset
	for _, s := range sources {
		a, found, ok := readPromptAsset(s.path, s.scope, s.key, s.name, false)
		if !ok {
			complete = false
		}
		if found {
			// CLAUDE.md / CLAUDE.local.md 的文内变更只有 FileChanged matcher
			// 覆盖时才会被 Hook 观察；未覆盖的文件显式标记 not_observed。
			annotateWatchCoverage(&a, watch)
			assets = append(assets, a)
		}
	}

	legacy, ok := scanLegacyCommands(filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "commands"), scopedScope("legacy-commands", opts.Home))
	assets = append(assets, legacy...)
	if !ok {
		complete = false
	}
	memory, ok := discoverMemory(opts)
	assets = append(assets, memory...)
	if !ok {
		complete = false
	}
	return assets, complete
}

// readPromptAsset 读取单个 Prompt 文件。found 表示是否应产出资产；
// ok 为 false 表示文件存在但不可读（扫描不完整）。
func readPromptAsset(path, scope, key, name string, legacy bool) (asset inventory.Asset, found bool, ok bool) {
	hash, err := fileHash(path)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory.Asset{}, false, true
		}
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, scope+":"+key)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"name": name, "legacy": legacy, "reason": readFailureReason("读取 Prompt 文件", err)}
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, scope+":"+key)
	a.SourcePath = path
	a.SourceHash = hash
	a.Metadata = map[string]any{
		"name":             name,
		"legacy":           legacy,
		"content_uploaded": false,
	}
	return a, true, true
}

// scanLegacyCommands 扫描 legacy `~/.claude/commands/**`，只记录元数据与哈希。
func scanLegacyCommands(root, scope string) ([]inventory.Asset, bool) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := newAsset(inventory.AssetPrompt, scope, "command:root")
		a.AssetID = assetID(inventory.AssetPrompt, scope+":command:root")
		a.SourcePath = root
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"legacy": true, "reason": readFailureReason("读取 legacy commands 目录", err)}
		return []inventory.Asset{a}, false
	}
	if !info.IsDir() {
		a := newAsset(inventory.AssetPrompt, scope, "command:root")
		a.AssetID = assetID(inventory.AssetPrompt, scope+":command:root")
		a.SourcePath = root
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{"legacy": true, "reason": "legacy commands 路径不是目录"}
		return []inventory.Asset{a}, false
	}

	complete := true
	var assets []inventory.Asset
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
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
		key := "command:" + filepath.ToSlash(rel)
		a, found, ok := readPromptAsset(path, scope, key, filepath.Base(path), true)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
		return nil
	})
	return assets, complete
}
