package codex

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

type skillRoot struct {
	path   string
	scope  string
	shared bool
}

// discoverSkills 扫描三处 Skill 目录：~/.agents/skills（共享标准）、
// $CODEX_HOME/skills 与项目 .agents/skills。符号链接目录不跟随，
// node_modules/.git/cache 跳过。
func discoverSkills(opts Options) ([]inventory.Asset, bool) {
	codexHome := codexHomeFor(opts)
	roots := []skillRoot{
		{filepath.Join(opts.Home, ".agents", "skills"), scopedScope("codex-shared-skills", opts.Home), true},
		{filepath.Join(codexHome, "skills"), scopedScope("codex-user-skills", opts.Home), false},
	}
	for _, ws := range opts.Workspaces {
		roots = append(roots, skillRoot{filepath.Join(ws, ".agents", "skills"), scopedScope("codex-project-skills", ws), false})
	}
	complete := true
	var assets []inventory.Asset
	for _, root := range roots {
		got, ok := scanSkillRoot(root)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

func scanSkillRoot(root skillRoot) ([]inventory.Asset, bool) {
	info, err := os.Stat(root.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenSkillAsset(root, inventory.PermissionDenied, "读取 Skill 目录失败："+err.Error()),
		}, false
	}
	if !info.IsDir() {
		return []inventory.Asset{
			brokenSkillAsset(root, inventory.PermissionUnsupported, "Skill 路径不是目录"),
		}, false
	}

	complete := true
	seen := map[string]bool{}
	var assets []inventory.Asset
	_ = filepath.WalkDir(root.path, func(path string, d os.DirEntry, walkErr error) error {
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
		if d.Name() != "SKILL.md" {
			return nil
		}
		rel, relErr := filepath.Rel(root.path, filepath.Dir(path))
		if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)+"..") {
			return nil
		}
		key := "codex:skill:" + filepath.ToSlash(rel)
		if seen[key] {
			return nil
		}
		seen[key] = true
		meta := map[string]any{
			"name":            filepath.Base(filepath.Dir(path)),
			"relative_path":   key,
			"skill_dir":       filepath.Dir(path),
			"shared_standard": root.shared,
			"kind":            "skill",
		}
		data, readErr := fsread.ReadFile(path)
		if readErr != nil {
			a := newAsset(inventory.AssetSkill, root.scope, key)
			a.AssetID = assetID(inventory.AssetSkill, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			meta["reason"] = "读取 SKILL.md 失败：" + readErr.Error()
			a.Metadata = meta
			assets = append(assets, a)
			complete = false
			return nil
		}
		applySkillFrontmatter(meta, data)
		a := newAsset(inventory.AssetSkill, root.scope, key)
		a.AssetID = assetID(inventory.AssetSkill, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.ContentHash = hashBytes(data)
		a.ContentState = "pending_upload"
		a.Metadata = meta
		assets = append(assets, a)
		return nil
	})
	return assets, complete
}

func brokenSkillAsset(root skillRoot, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetSkill, root.scope, "codex:skill:root")
	a.AssetID = assetID(inventory.AssetSkill, a.SourceScope+":"+a.SourceKey)
	// 不设置 SourcePath：未确认到具体 Skill 目录，避免误归档上层目录。
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"path":            root.path,
		"shared_standard": root.shared,
		"kind":            "skill",
		"reason":          reason,
	}
	return a
}

// applySkillFrontmatter 只提取 name/description 与字段名清单，避免把整套
// frontmatter 原文写入资产元数据。
func applySkillFrontmatter(meta map[string]any, data []byte) {
	fm := parseFrontmatter(data)
	if len(fm) == 0 {
		return
	}
	name, _ := fm["name"].(string)
	name = strings.TrimSpace(name)
	if name != "" {
		meta["name"] = truncateRunes(name, 200)
	}
	description, _ := fm["description"].(string)
	if description = strings.TrimSpace(description); description != "" {
		meta["description"] = truncateRunes(description, 512)
	}
	fields := make([]string, 0, len(fm))
	for key := range fm {
		fields = append(fields, key)
	}
	sort.Strings(fields)
	meta["frontmatter_fields"] = fields
}

// parseFrontmatter parses a leading YAML frontmatter block. Invalid or absent
// frontmatter is not a discovery failure: SKILL.md only needs to exist.
func parseFrontmatter(data []byte) map[string]any {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimPrefix(text, string(rune(0xFEFF)))
	if !strings.HasPrefix(text, "---\n") {
		return nil
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
		return nil
	}
	return fm
}

func truncateRunes(value string, max int) string {
	r := []rune(value)
	if len(r) <= max {
		return value
	}
	return string(r[:max])
}

// discoverAgentsMD 记录全局 AGENTS.md/AGENTS.override.md：~/.agents（共享标准、
// shared_standard=true）与 $CODEX_HOME；项目根目录的同名文件也按项目范围记录。
func discoverAgentsMD(opts Options) ([]inventory.Asset, bool) {
	codexHome := codexHomeFor(opts)
	type source struct {
		path     string
		scope    string
		key      string
		shared   bool
		override bool
	}
	sources := []source{
		{filepath.Join(opts.Home, ".agents", "AGENTS.md"), scopedScope("codex-shared-agents", opts.Home), "codex:agents:AGENTS.md", true, false},
		{filepath.Join(opts.Home, ".agents", "AGENTS.override.md"), scopedScope("codex-shared-agents", opts.Home), "codex:agents:AGENTS.override.md", true, true},
		{filepath.Join(codexHome, "AGENTS.md"), scopedScope("codex-user-agents", opts.Home), "codex:agents:AGENTS.md", false, false},
		{filepath.Join(codexHome, "AGENTS.override.md"), scopedScope("codex-user-agents", opts.Home), "codex:agents:AGENTS.override.md", false, true},
	}
	for _, ws := range opts.Workspaces {
		fp := shortFingerprint(ws)
		sources = append(sources,
			source{filepath.Join(ws, "AGENTS.md"), scopedScope("codex-project-agents", ws), "codex:agents:" + fp + "/AGENTS.md", false, false},
			source{filepath.Join(ws, "AGENTS.override.md"), scopedScope("codex-project-agents", ws), "codex:agents:" + fp + "/AGENTS.override.md", false, true},
		)
	}
	complete := true
	var assets []inventory.Asset
	for _, s := range sources {
		a, found, ok := readInstructionAsset(s.path, s.scope, s.key, filepath.Base(s.path), s.shared, s.override)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}
	return assets, complete
}

func readInstructionAsset(path, scope, key, name string, shared, override bool) (inventory.Asset, bool, bool) {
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
		a.Metadata = map[string]any{
			"name":            name,
			"kind":            "agents_md",
			"shared_standard": shared,
			"override":        override,
			"reason":          "读取 AGENTS.md 失败：" + err.Error(),
		}
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hash
	a.Metadata = map[string]any{
		"name":             name,
		"kind":             "agents_md",
		"shared_standard":  shared,
		"override":         override,
		"content_uploaded": false,
	}
	return a, true, true
}

// discoverPrompts 扫描已废弃的 legacy prompts（$CODEX_HOME/prompts/**/*.md），
// 只记录元数据与哈希，不读取或上传正文。
func discoverPrompts(opts Options) ([]inventory.Asset, bool) {
	root := filepath.Join(codexHomeFor(opts), "prompts")
	scope := scopedScope("codex-user-prompts", opts.Home)
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := newAsset(inventory.AssetPrompt, scope, "codex:prompt:root")
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = root
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"kind": "legacy_prompt", "deprecated": true, "reason": "读取 prompts 目录失败：" + err.Error()}
		return []inventory.Asset{a}, false
	}
	if !info.IsDir() {
		a := newAsset(inventory.AssetPrompt, scope, "codex:prompt:root")
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = root
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{"kind": "legacy_prompt", "deprecated": true, "reason": "prompts 路径不是目录"}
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
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			complete = false
			return nil
		}
		key := "codex:prompt:" + filepath.ToSlash(rel)
		hash, hashErr := fileHash(path)
		if hashErr != nil {
			a := newAsset(inventory.AssetPrompt, scope, key)
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			a.Metadata = map[string]any{
				"name":       d.Name(),
				"kind":       "legacy_prompt",
				"deprecated": true,
				"legacy":     true,
				"reason":     "读取 Prompt 文件失败：" + hashErr.Error(),
			}
			assets = append(assets, a)
			complete = false
			return nil
		}
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = hash
		a.Metadata = map[string]any{
			"name":             d.Name(),
			"kind":             "legacy_prompt",
			"deprecated":       true,
			"legacy":           true,
			"content_uploaded": false,
		}
		assets = append(assets, a)
		return nil
	})
	return assets, complete
}
