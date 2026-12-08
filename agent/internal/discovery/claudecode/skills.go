package claudecode

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	adapterclaudecode "github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

const maxSkillWalkDepth = 8

// discoverSkills 递归扫描用户级配置目录与项目级 .claude/skills/**/SKILL.md
// （含嵌套目录）。符号链接目录不跟随，node_modules/.git/cache 跳过。
func discoverSkills(opts Options) ([]inventory.Asset, bool) {
	type root struct {
		path  string
		scope string
	}
	roots := []root{{filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "skills"), scopedScope("user-skills", opts.Home)}}
	for _, ws := range opts.Workspaces {
		roots = append(roots, root{filepath.Join(ws, ".claude", "skills"), scopedScope("project-skills", ws)})
	}
	complete := true
	var assets []inventory.Asset
	for _, r := range roots {
		got, ok := scanSkillRoot(r.path, r.scope, "")
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

// scanSkillRoot 扫描一个 Skill 根目录。keyPrefix 用于区分不同插件内的同名 Skill。
// 返回的 complete 为 false 表示目录内存在无法读取的条目，不能据此推断移除。
func scanSkillRoot(root, scope, keyPrefix string) ([]inventory.Asset, bool) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenSkillAsset(root, scope, keyPrefix, inventory.PermissionDenied, "读取 Skill 目录失败："+err.Error()),
		}, false
	}
	if !info.IsDir() {
		return []inventory.Asset{
			brokenSkillAsset(root, scope, keyPrefix, inventory.PermissionUnsupported, "Skill 路径不是目录"),
		}, false
	}

	complete := true
	seen := map[string]bool{}
	var assets []inventory.Asset
	rootPhysical, err := filepath.EvalSymlinks(root)
	if err != nil {
		rootPhysical = filepath.Clean(root)
	}
	visited := map[string]bool{normalizeSkillWalkKey(rootPhysical): true}
	excluder := platform.NewPathExcluder()

	var walk func(logicalDir, physicalDir string, depth int)
	walk = func(logicalDir, physicalDir string, depth int) {
		entries, readErr := os.ReadDir(logicalDir)
		if readErr != nil {
			complete = false
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, d := range entries {
			name := d.Name()
			entryPath := filepath.Join(logicalDir, name)
			isLink := !d.IsDir() && !d.Type().IsRegular()
			if d.IsDir() || isLink {
				if isLink {
					targetInfo, statErr := os.Stat(entryPath)
					if statErr != nil {
						complete = false
						continue
					}
					if !targetInfo.IsDir() {
						// Symlink to a file (e.g., SKILL.md)
						if name == "SKILL.md" && targetInfo.Mode().IsRegular() {
							goto handleSkillFile
						}
						continue
					}
				}
				switch name {
				case "node_modules", ".git", "cache":
					continue
				}
				if depth >= maxSkillWalkDepth {
					complete = false
					continue
				}
				physical := filepath.Join(physicalDir, name)
				if isLink {
					resolved, evalErr := filepath.EvalSymlinks(entryPath)
					if evalErr == nil {
						physical = resolved
					} else if target, rlErr := os.Readlink(entryPath); rlErr == nil && filepath.IsAbs(target) {
						physical = filepath.Clean(target)
					}
				}
				if !isSafeSkillWalkTarget(physical, excluder) {
					complete = false
					continue
				}
				key := normalizeSkillWalkKey(physical)
				if visited[key] {
					continue
				}
				visited[key] = true
				walk(entryPath, physical, depth+1)
				delete(visited, key)
				continue
			}
		handleSkillFile:
			if name != "SKILL.md" {
				continue
			}
			rel, relErr := filepath.Rel(root, logicalDir)
			if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)+"..") {
				continue
			}
			key := keyPrefix + filepath.ToSlash(rel)
			if seen[key] {
				continue
			}
			seen[key] = true
			a := newAsset(inventory.AssetSkill, scope, "skill:"+key)
			a.AssetID = assetID(inventory.AssetSkill, scope+":skill:"+key)
			a.SourcePath = entryPath
			hash, hashErr := fileHash(entryPath)
			if hashErr != nil {
				a.PermissionState = inventory.PermissionDenied
				a.Confidence = 0.5
				a.Metadata = map[string]any{
					"name":          filepath.Base(logicalDir),
					"relative_path": key,
					"reason":        "读取 SKILL.md 失败：" + hashErr.Error(),
				}
				assets = append(assets, a)
				complete = false
				continue
			}
			a.ContentHash = hash
			a.ContentState = "pending_upload"
			a.Metadata = map[string]any{
				"name":          filepath.Base(logicalDir),
				"relative_path": key,
				"skill_dir":     logicalDir,
			}
			// Skill 目录清单：路径 + 大小 + SHA-256，有界且不读取二进制/超限文件，
			// 供 Backend 做内容漂移比对。
			if !attachDirectoryManifest(&a, logicalDir) {
				complete = false
			}
			assets = append(assets, a)
		}
	}
	walk(root, rootPhysical, 0)
	return assets, complete
}

func isSafeSkillWalkTarget(physical string, excluder *platform.PathExcluder) bool {
	clean := filepath.Clean(physical)
	if clean == "" || clean == "." || filepath.Dir(clean) == clean {
		return false
	}
	if excluder != nil && excluder.Excluded(clean) {
		return false
	}
	return true
}

func normalizeSkillWalkKey(path string) string {
	clean := filepath.Clean(path)
	if filepath.Separator == '\\' {
		return strings.ToLower(clean)
	}
	return clean
}

func brokenSkillAsset(root, scope, keyPrefix string, state inventory.PermissionState, reason string) inventory.Asset {
	key := keyPrefix
	if key == "" {
		key = "root"
	} else {
		key = strings.TrimSuffix(key, "/") + "/root"
	}
	a := newAsset(inventory.AssetSkill, scope, "skill:"+key)
	a.AssetID = assetID(inventory.AssetSkill, scope+":skill:"+key)
	// 不设置 SourcePath：调用方会按 SourcePath 的父目录归档，这里并未确认到具体
	// Skill 目录，避免误归档上层目录。
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"path": root, "reason": reason}
	return a
}
