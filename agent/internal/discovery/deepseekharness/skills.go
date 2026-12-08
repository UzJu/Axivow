package deepseekharness

// 静态 Skill 发现。根目录来自上游 skill-filesystem 的默认布局：
//   - <cwd>/.dsh/skills、<cwd>/.agents/skills（项目）
//   - <DSH_HOME>/skills、<DSH_AGENTS_HOME 或 ~/.agents>/skills（用户）
//   - custom 目录与 bundled 目录只在配置里明确出现时才扫描
//
// 目录包读取 SKILL.md，flat 包读取根目录下的 .md。只解析 frontmatter 的
// name/description 元信息与整文件哈希，不执行 Skill、不读取正文进资产字段。
// 磁盘上存在只证明“静态安装”，不证明本次会话已加载或胜出。

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"go.yaml.in/yaml/v3"
)

const (
	maxSkillFileBytes = 4 << 20
	maxSkillEntries   = 4096
	maxFrontmatter    = 64 << 10
)

// skillRoot 是一个扫描根及其来源标签。
type skillRoot struct {
	Path   string
	Source string
	Scope  string
}

// skillRoots 返回用户级与项目级根。项目根按 workspace 展开并按路径去重。
func skillRoots(opts Options) []skillRoot {
	var roots []skillRoot
	seen := map[string]bool{}
	add := func(path, source, scope string) {
		if strings.TrimSpace(path) == "" {
			return
		}
		clean := filepath.Clean(path)
		if seen[clean] {
			return
		}
		seen[clean] = true
		roots = append(roots, skillRoot{Path: clean, Source: source, Scope: scope})
	}
	agentsHome := opts.AgentsHome
	if agentsHome == "" {
		agentsHome = filepath.Join(opts.Home, ".agents")
	}
	add(filepath.Join(opts.HarnessHome, "skills"), "user-dsh", scopedScope("deepseek-harness-skills", opts.HarnessHome))
	add(filepath.Join(agentsHome, "skills"), "user-agents", scopedScope("deepseek-harness-skills", agentsHome))
	for _, workspace := range opts.Workspaces {
		clean := filepath.Clean(workspace)
		add(filepath.Join(clean, ".dsh", "skills"), "project-dsh", scopedScope("deepseek-harness-skills", clean))
		add(filepath.Join(clean, ".agents", "skills"), "project-agents", scopedScope("deepseek-harness-skills", clean))
	}
	for _, custom := range opts.CustomSkillDirs {
		add(custom, "custom", scopedScope("deepseek-harness-skills", custom))
	}
	if opts.BundledSkillDir != "" {
		add(opts.BundledSkillDir, "bundled", scopedScope("deepseek-harness-skills", opts.BundledSkillDir))
	}
	return roots
}

// discoverSkills 扫描全部根。单个根读取失败只把该 scope 标为不完整，不删除
// 其他根已发现的资产。
func discoverSkills(opts Options, now time.Time) ([]inventory.Asset, bool, map[string]string) {
	roots := skillRoots(opts)
	assets := []inventory.Asset{}
	complete := true
	coverage := map[string]string{}
	total := 0
	for _, root := range roots {
		if total >= maxSkillEntries {
			complete = false
			coverage["skills"] = "部分根未扫描：条目数超过上限"
			break
		}
		entries, err := opts.ReadDir(root.Path)
		if err != nil {
			if !os.IsNotExist(err) {
				complete = false
				coverage["skills"] = "部分 Skill 根不可读：" + root.Path
			}
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if total >= maxSkillEntries {
				complete = false
				coverage["skills"] = "部分 Skill 未扫描：条目数超过上限"
				break
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			candidates := []string{}
			entryPath := filepath.Join(root.Path, name)
			isDir := entry.IsDir()
			if !isDir && !entry.Type().IsRegular() {
				if info, statErr := os.Stat(entryPath); statErr == nil && info.IsDir() {
					if _, evalErr := filepath.EvalSymlinks(entryPath); evalErr == nil {
						isDir = true
					}
				}
			}
			if isDir {
				candidates = append(candidates, filepath.Join(entryPath, "SKILL.md"))
			} else if strings.HasSuffix(strings.ToLower(name), ".md") {
				candidates = append(candidates, entryPath)
			}
			for _, path := range candidates {
				asset, ok, err := readSkillAsset(opts, root, path, now)
				if err != nil {
					complete = false
					coverage["skills"] = "部分 Skill 无法解析：" + path
					continue
				}
				if ok {
					assets = append(assets, asset)
					total++
				}
			}
		}
	}
	return assets, complete, coverage
}

func readSkillAsset(opts Options, root skillRoot, path string, now time.Time) (inventory.Asset, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return inventory.Asset{}, false, err
	}
	if info.IsDir() || info.Size() > maxSkillFileBytes {
		return inventory.Asset{}, false, nil
	}
	data, err := opts.ReadFile(path)
	if err != nil {
		return inventory.Asset{}, false, err
	}
	meta, ok := parseSkillFrontmatter(data)
	if !ok {
		return inventory.Asset{}, false, nil
	}
	asset := newAsset(inventory.AssetSkill, root.Scope, "deepseek-harness:skill:"+filepath.ToSlash(path))
	asset.SourcePath = path
	asset.SourceHash = sha256Hex(data)
	asset.ContentHash = asset.SourceHash
	asset.ContentState = "pending_upload"
	asset.Metadata = map[string]any{
		"kind":                "skill",
		"name":                meta.name,
		"description_present": meta.descriptionPresent,
		"source":              root.Source,
		"provider":            "filesystem",
		"loaded":              false,
	}
	if meta.modelInvocable != nil {
		asset.Metadata["model_invocable"] = *meta.modelInvocable
	}
	if meta.userInvocable != nil {
		asset.Metadata["user_invocable"] = *meta.userInvocable
	}
	asset.ObservedAt = now
	return asset, true, nil
}

type skillMeta struct {
	name               string
	descriptionPresent bool
	modelInvocable     *bool
	userInvocable      *bool
}

// parseSkillFrontmatter 只读取 YAML frontmatter。缺少 name/description 的文件
// 与上游一致地忽略；解析失败按无效条目处理，不猜测内容。
func parseSkillFrontmatter(data []byte) (skillMeta, bool) {
	if len(data) > maxFrontmatter {
		data = data[:maxFrontmatter]
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return skillMeta{}, false
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return skillMeta{}, false
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(rest[:end]), &doc); err != nil {
		return skillMeta{}, false
	}
	name, _ := doc["name"].(string)
	description, _ := doc["description"].(string)
	if strings.TrimSpace(name) == "" || strings.TrimSpace(description) == "" {
		return skillMeta{}, false
	}
	meta := skillMeta{name: strings.TrimSpace(name), descriptionPresent: true}
	if value, ok := doc["disable-model-invocation"].(bool); ok {
		model := !value
		meta.modelInvocable = &model
	}
	if value, ok := doc["user-invocable"].(bool); ok {
		meta.userInvocable = &value
	}
	return meta, true
}

// Configured static roots may point into a user, workspace, or discovered
// installation. Expressions are never evaluated to derive additional roots.
func addSkillRoots(opts *Options, rows []configRow) {
	var allowed []string
	allowed = append(allowed, opts.Home, opts.HarnessHome)
	allowed = append(allowed, opts.Workspaces...)
	for _, install := range opts.installs {
		if install.anchor != "" {
			allowed = append(allowed, filepath.Dir(install.anchor))
		}
	}
	for _, row := range rows {
		if row.Disabled || row.Name != "@deepseek-ai/dsh-skill-filesystem" {
			continue
		}
		for _, path := range append(append([]string(nil), row.SkillDirs...), row.BundledSkillDir) {
			if !filepath.IsAbs(path) {
				continue
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				continue
			}
			for _, root := range allowed {
				physical, err := filepath.EvalSymlinks(root)
				if err != nil || !deepseekharness.Within(physical, resolved) {
					continue
				}
				if path == row.BundledSkillDir && opts.BundledSkillDir == "" {
					opts.BundledSkillDir = resolved
				} else if path != row.BundledSkillDir {
					opts.CustomSkillDirs = append(opts.CustomSkillDirs, resolved)
				}
				break
			}
		}
	}
}
