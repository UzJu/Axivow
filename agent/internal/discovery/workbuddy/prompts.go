package workbuddy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const maxPromptWalkFiles = 2000

var errPromptScanLimit = errors.New("prompt scan limit reached")

// scanUserPrompts 记录数据根下的 SOUL.md/USER.md/MEMORY.md。这些文件只按
// 存在性与大小登记，不读取内容。
func scanUserPrompts(root string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	fingerprint := shortFingerprint(root)
	for _, memory := range []struct {
		name string
		kind string
	}{
		{"SOUL.md", "soul"},
		{"USER.md", "user"},
		{"MEMORY.md", "memory"},
	} {
		path := filepath.Join(root, memory.name)
		key := "workbuddy:prompt:" + fingerprint + "/" + memory.name
		a, found, ok := readSizeOnlyPrompt(path, scopedScope("workbuddy-user-memory", root), key, memory.name, memory.kind)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}
	return assets, complete
}

// scanProjectPrompts 扫描项目级指令文件、rules/commands/agents 与内存文件。
func scanProjectPrompts(ws string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	fingerprint := shortFingerprint(ws)
	scope := scopedScope("workbuddy-project-prompt", ws)

	for _, rel := range []string{
		filepath.Join(".codebuddy", "CODEBUDDY.md"),
		"CODEBUDDY.md",
		"AGENTS.md",
	} {
		key := "workbuddy:prompt:" + fingerprint + "/" + filepath.ToSlash(rel)
		a, found, ok := readPromptAsset(filepath.Join(ws, rel), scope, key, filepath.Base(rel))
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}

	agentsDir := filepath.Join(ws, ".codebuddy", "agents")
	matches, err := filepath.Glob(filepath.Join(agentsDir, "*.md"))
	if err != nil {
		complete = false
	}
	for _, path := range matches {
		rel, relErr := filepath.Rel(ws, path)
		if relErr != nil {
			complete = false
			continue
		}
		key := "workbuddy:prompt:" + fingerprint + "/" + filepath.ToSlash(rel)
		a, found, ok := readPromptAsset(path, scope, key, filepath.Base(path))
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}

	for _, tree := range []struct {
		sub    string
		suffix string
	}{
		{sub: "rules", suffix: ".md"},
		{sub: "commands", suffix: ""},
	} {
		got, ok := scanPromptTree(filepath.Join(ws, ".codebuddy", tree.sub), scope, fingerprint, tree.sub, tree.suffix)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	for _, memory := range []struct {
		name string
		kind string
	}{
		{"SOUL.md", "soul"},
		{"USER.md", "user"},
		{"MEMORY.md", "memory"},
	} {
		path := filepath.Join(ws, memory.name)
		key := "workbuddy:prompt:" + fingerprint + "/" + memory.name
		a, found, ok := readSizeOnlyPrompt(path, scope, key, memory.name, memory.kind)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}
	return assets, complete
}

// scanPromptTree 递归扫描 rules/commands 目录。suffix 为空时接受所有文件。
func scanPromptTree(root, scope, fingerprint, sub, suffix string) ([]inventory.Asset, bool) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenPromptAsset(root, scope, "workbuddy:prompt:root:"+fingerprint+":"+sub, inventory.PermissionDenied, readFailureReason("读取 Prompt 目录", err)),
		}, false
	}
	if !info.IsDir() {
		return []inventory.Asset{
			brokenPromptAsset(root, scope, "workbuddy:prompt:root:"+fingerprint+":"+sub, inventory.PermissionUnsupported, "Prompt 路径不是目录"),
		}, false
	}

	complete := true
	visited := 0
	var assets []inventory.Asset
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			complete = false
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "cache":
				return filepath.SkipDir
			}
			return nil
		}
		visited++
		if visited > maxPromptWalkFiles {
			complete = false
			return errPromptScanLimit
		}
		if suffix != "" && !strings.HasSuffix(strings.ToLower(d.Name()), suffix) {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			complete = false
			return nil
		}
		key := "workbuddy:prompt:" + fingerprint + "/" + sub + "/" + filepath.ToSlash(rel)
		a, found, ok := readPromptAsset(path, scope, key, d.Name())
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

// readPromptAsset 读取单个 Prompt 文件并记录哈希。found 表示是否应产出资产；
// ok 为 false 表示文件存在但不可读（扫描不完整）。
func readPromptAsset(path, scope, key, name string) (asset inventory.Asset, found bool, ok bool) {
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
		a.Metadata = map[string]any{"name": name, "reason": readFailureReason("读取 Prompt 文件", err)}
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hash
	a.Metadata = map[string]any{
		"name":             name,
		"kind":             "prompt",
		"content_uploaded": false,
	}
	return a, true, true
}

// readSizeOnlyPrompt 只 stat 文件，记录大小；绝不读取正文。
func readSizeOnlyPrompt(path, scope, key, name, kind string) (asset inventory.Asset, found bool, ok bool) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory.Asset{}, false, true
		}
		a := brokenPromptAsset(path, scope, key, inventory.PermissionDenied, readFailureReason("读取 "+name, err))
		a.Metadata["name"] = name
		a.Metadata["kind"] = kind
		return a, true, false
	}
	if info.IsDir() {
		a := brokenPromptAsset(path, scope, key, inventory.PermissionUnsupported, name+" 不是文件")
		a.Metadata["name"] = name
		a.Metadata["kind"] = kind
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.Metadata = map[string]any{
		"name":             name,
		"kind":             kind,
		"size_bytes":       info.Size(),
		"content_uploaded": false,
		"content_read":     false,
	}
	return a, true, true
}

func brokenPromptAsset(path, scope, key string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}
