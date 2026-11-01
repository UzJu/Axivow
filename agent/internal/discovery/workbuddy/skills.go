package workbuddy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

type skillRoot struct {
	path   string
	scope  string
	shared bool
}

// scanSkills 扫描一套数据根下的 skills 与 connectors/skills。
func scanSkills(root string) ([]inventory.Asset, bool) {
	roots := []skillRoot{
		{path: filepath.Join(root, "skills"), scope: scopedScope("workbuddy-user-skills", root)},
		{path: filepath.Join(root, "connectors", "skills"), scope: scopedScope("workbuddy-connector-skills", root)},
	}
	return scanSkillRoots(roots)
}

// scanSharedSkills 扫描跨 Agent 共享标准目录 ~/.agents/skills。
func scanSharedSkills(home string) ([]inventory.Asset, bool) {
	return scanSkillRoots([]skillRoot{{
		path:   filepath.Join(home, ".agents", "skills"),
		scope:  scopedScope("workbuddy-shared-skills", home),
		shared: true,
	}})
}

// scanProjectSkills 扫描项目级 .codebuddy/skills 与 .workbuddy/skills。
func scanProjectSkills(ws string) ([]inventory.Asset, bool) {
	var roots []skillRoot
	for _, dir := range []string{
		filepath.Join(ws, ".workbuddy"),
		filepath.Join(ws, ".codebuddy"),
	} {
		roots = append(roots, skillRoot{
			path:  filepath.Join(dir, "skills"),
			scope: scopedScope("workbuddy-project-skills", dir),
		})
	}
	return scanSkillRoots(roots)
}

func scanSkillRoots(roots []skillRoot) ([]inventory.Asset, bool) {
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

// scanSkillRoot 递归扫描一个 Skill 根目录下的 SKILL.md。符号链接目录不跟随，
// node_modules/.git/cache 跳过；frontmatter 解析失败不算发现失败。
func scanSkillRoot(root skillRoot) ([]inventory.Asset, bool) {
	info, err := os.Stat(root.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenSkillAsset(root, inventory.PermissionDenied, readFailureReason("读取 Skill 目录", err)),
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
		key := "workbuddy:skill:" + filepath.ToSlash(rel)
		if seen[key] {
			return nil
		}
		seen[key] = true

		meta := map[string]any{
			"name":            filepath.Base(filepath.Dir(path)),
			"relative_path":   key,
			"skill_dir":       filepath.Dir(path),
			"kind":            "skill",
			"shared_standard": root.shared,
		}
		data, readErr := fsread.ReadFile(path)
		if readErr != nil {
			a := newAsset(inventory.AssetSkill, root.scope, key)
			a.AssetID = assetID(inventory.AssetSkill, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			meta["reason"] = readFailureReason("读取 SKILL.md", readErr)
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
	a := newAsset(inventory.AssetSkill, root.scope, "workbuddy:skill:root")
	a.AssetID = assetID(inventory.AssetSkill, a.SourceScope+":"+a.SourceKey)
	// 未确认到具体 Skill 目录，不设置 SourcePath，避免误归档上层目录。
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

// applySkillFrontmatter 只提取需要的字段，避免把整套 frontmatter 原文写入资产。
func applySkillFrontmatter(meta map[string]any, data []byte) {
	fields := parseFrontmatterFields(data)
	if len(fields) == 0 {
		return
	}
	if name := strings.TrimSpace(fields["name"]); name != "" {
		meta["name"] = truncateRunes(name, maxSummaryRunes)
	}
	if description := strings.TrimSpace(fields["description"]); description != "" {
		meta["description"] = truncateRunes(description, 512)
	}
	allowedTools, hasAllowedTools := fields["allowed-tools"]
	if !hasAllowedTools {
		allowedTools, hasAllowedTools = fields["allowed_tools"]
	}
	if hasAllowedTools {
		meta["allowed_tools_present"] = true
		if value := strings.TrimSpace(allowedTools); value != "" {
			meta["allowed_tools"] = truncateRunes(value, 512)
		}
	}
	if _, ok := fields["hooks"]; ok {
		meta["hooks_present"] = true
	}
	if context, ok := fields["context"]; ok {
		if value := strings.TrimSpace(context); value != "" {
			meta["context"] = truncateRunes(value, maxSummaryRunes)
		}
	}
	meta["frontmatter_fields"] = sortedMapKeys(fields)
}

// parseFrontmatterFields 只解析前置 YAML block 的顶层标量键。WorkBuddy Skill
// 的 frontmatter 字段是简单的 key: value；嵌套结构和列表由调用方按需忽略。
// 缺失或非法 frontmatter 不是发现失败。
func parseFrontmatterFields(data []byte) map[string]string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimPrefix(text, string(rune(0xFEFF)))
	if !strings.HasPrefix(text, "---\n") {
		return nil
	}
	lines := strings.Split(text[len("---\n"):], "\n")
	end := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil
	}
	out := map[string]string{}
	for _, line := range lines[:end] {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		colon := strings.Index(line, ":")
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		if key == "" {
			continue
		}
		value := strings.TrimSpace(line[colon+1:])
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if _, exists := out[key]; !exists {
			out[key] = value
		}
	}
	return out
}
