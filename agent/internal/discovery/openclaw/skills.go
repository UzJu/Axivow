package openclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	adapteropenclaw "github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const skillsTimeout = 10 * time.Second

// skillList 是 `openclaw skills list --json` 的只读子集。该命令覆盖
// bundled、custodian、plugin 与本地安装的 Skill，是发现清单的权威来源；
// config entries 和目录扫描只用于补充启用状态与 SKILL.md 路径证据。
type skillList struct {
	WorkspaceDir     string      `json:"workspaceDir"`
	ManagedSkillsDir string      `json:"managedSkillsDir"`
	Skills           []skillInfo `json:"skills"`
}

type skillInfo struct {
	Name                 string       `json:"name"`
	Description          string       `json:"description"`
	Eligible             bool         `json:"eligible"`
	Disabled             bool         `json:"disabled"`
	BlockedByAllowlist   bool         `json:"blockedByAllowlist"`
	BlockedByAgentFilter bool         `json:"blockedByAgentFilter"`
	ModelVisible         bool         `json:"modelVisible"`
	UserInvocable        bool         `json:"userInvocable"`
	CommandVisible       bool         `json:"commandVisible"`
	Source               string       `json:"source"`
	Bundled              bool         `json:"bundled"`
	Homepage             string       `json:"homepage"`
	Missing              skillMissing `json:"missing"`
}

// skillMissing 只记录缺失的依赖名称，不包含任何取值。
type skillMissing struct {
	Bins    []string `json:"bins"`
	AnyBins []string `json:"anyBins"`
	Env     []string `json:"env"`
	Config  []string `json:"config"`
	OS      []string `json:"os"`
}

type skillFile struct {
	name  string
	path  string
	size  int64
	mtime string
}

func readSkillsList(ctx context.Context, exe, home string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, skillsTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, "skills", "list", "--json")
	// 守护进程以 root 运行时必须让 CLI 按目标用户 home 解析 workspace 与
	// managed skills 目录，而不是服务账户自己的 HOME。
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"USERPROFILE="+home,
		"OPENCLAW_CONFIG_PATH="+adapteropenclaw.ConfigPath(home),
		"OPENCLAW_STATE_DIR="+adapteropenclaw.OpenClawHome(home),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("openclaw skills list: %w (%s)", err, truncate(stderr.String(), configErrorSample))
	}
	out := stdout.Bytes()
	if errorEnvelope(out) {
		return nil, errors.New("openclaw skills list 返回错误信封")
	}
	return out, nil
}

func loadSkillList(ctx context.Context, exe, home string, run func(context.Context, string, string) ([]byte, error)) (skillList, bool) {
	if run == nil {
		run = readSkillsList
	}
	data, err := run(ctx, exe, home)
	if err != nil {
		return skillList{}, false
	}
	var list skillList
	if err := json.Unmarshal(data, &list); err != nil {
		return skillList{}, false
	}
	return list, true
}

// buildSkillAssets 以 CLI 清单为主、config entries 与 SKILL.md 目录为辅生成
// Skill 资产。清单读取失败会将会话标记为不完整，避免 Backend 误判资产移除。
func buildSkillAssets(ctx context.Context, cfg productConfig, opts Options, exe, version string) ([]inventory.Asset, bool) {
	scope := scopedScope("openclaw-config", opts.Home)
	listed, listOK := loadSkillList(ctx, exe, opts.Home, opts.RunSkills)
	complete := listOK

	var assets []inventory.Asset
	index := map[string]int{}
	add := func(a inventory.Asset, name string) int {
		if i, ok := index[name]; ok {
			return i
		}
		index[name] = len(assets)
		assets = append(assets, a)
		return index[name]
	}

	for _, info := range listed.Skills {
		name := cleanSkillName(info.Name)
		if name == "" {
			continue
		}
		a := newAsset(inventory.AssetSkill, scope, "openclaw:skill:"+name)
		a.ProductVersion = version
		a.Metadata = skillMetadata(name, info)
		add(a, name)
	}

	// 旧版 CLI 可能没有 skills list；config entries 仍需保留为资产证据。
	for _, id := range sortedKeys(cfg.Skills.Entries) {
		entry := cfg.Skills.Entries[id]
		name := cleanSkillName(id)
		if name == "" {
			continue
		}
		enabled := entry.Enabled == nil || *entry.Enabled
		if i, ok := index[name]; ok {
			assets[i].Metadata["enabled"] = enabled
			continue
		}
		a := newAsset(inventory.AssetSkill, scope, "openclaw:skill:"+name)
		a.ProductVersion = version
		a.Metadata = map[string]any{
			"name":    name,
			"skill":   name,
			"enabled": enabled,
			"source":  "entry",
		}
		add(a, name)
	}

	for _, dir := range skillDirs(cfg, opts, listed, exe) {
		files, ok := scanSkillDir(dir)
		if !ok {
			complete = false
		}
		for _, f := range files {
			if i, ok := index[f.name]; ok {
				// 首次命中的目录证据优先：同一 Skill 在多个根（例如本地
				// 覆盖 bundled）出现时保持路径与 skill_md 元数据一致。
				if assets[i].SourcePath == "" {
					assets[i].SourcePath = f.path
					assets[i].Metadata["skill_md"] = f.path
					assets[i].Metadata["size"] = f.size
					assets[i].Metadata["mtime"] = f.mtime
				}
				continue
			}
			a := newAsset(inventory.AssetSkill, scope, "openclaw:skill-dir:"+shortFingerprint(f.path))
			a.SourcePath = f.path
			a.Metadata = map[string]any{
				"name":     f.name,
				"skill":    f.name,
				"skill_md": f.path,
				"size":     f.size,
				"mtime":    f.mtime,
				"source":   "directory",
			}
			add(a, f.name)
		}
	}
	return assets, complete
}

func skillMetadata(name string, info skillInfo) map[string]any {
	meta := map[string]any{
		"name":                    name,
		"skill":                   name,
		"source":                  strings.TrimSpace(info.Source),
		"bundled":                 info.Bundled,
		"eligible":                info.Eligible,
		"disabled":                info.Disabled,
		"enabled":                 !info.Disabled,
		"blocked_by_allowlist":    info.BlockedByAllowlist,
		"blocked_by_agent_filter": info.BlockedByAgentFilter,
		"model_visible":           info.ModelVisible,
		"user_invocable":          info.UserInvocable,
		"command_visible":         info.CommandVisible,
	}
	if desc := strings.TrimSpace(info.Description); desc != "" {
		meta["description"] = desc
	}
	if host := baseURLHost(info.Homepage); host != "" {
		meta["homepage_host"] = host
	}
	putMissing := func(key string, values []string) {
		if len(values) > 0 {
			meta[key] = values
		}
	}
	putMissing("missing_bins", info.Missing.Bins)
	putMissing("missing_any_bins", info.Missing.AnyBins)
	putMissing("missing_env", info.Missing.Env)
	putMissing("missing_config", info.Missing.Config)
	putMissing("missing_os", info.Missing.OS)
	return meta
}

func skillDirs(cfg productConfig, opts Options, listed skillList, exe string) []string {
	workspace := strings.TrimSpace(cfg.Agents.Defaults.Workspace)
	if workspace == "" {
		workspace = adapteropenclaw.WorkspacePath(opts.Home)
	}
	managed := strings.TrimSpace(listed.ManagedSkillsDir)
	if managed == "" {
		managed = filepath.Join(adapteropenclaw.OpenClawHome(opts.Home), "skills")
	}
	dirs := append([]string{}, cfg.Skills.Load.ExtraDirs...)
	dirs = append(dirs,
		filepath.Join(workspace, "skills"),
		managed,
		// 守护进程以 root 运行时 CLI 可能按自身 HOME 解析清单目录；显式补充
		// 目标用户 home 下的默认路径，避免漏扫本地安装的 Skill。
		filepath.Join(adapteropenclaw.OpenClawHome(opts.Home), "skills"),
		filepath.Join(adapteropenclaw.OpenClawHome(opts.Home), "plugin-skills"),
	)
	dirs = append(dirs, packageSkillDirs(opts.Home, exe)...)
	return dedupeStrings(dirs)
}

// packageSkillDirs 返回 OpenClaw 安装包自带的 Skill 目录。bundled、custodian
// 与扩展 Skill 的 SKILL.md 位于包内，`skills list --json` 只给名称不给路径；
// 不补充扫描这些目录时资产没有 SourcePath，内容也就永远不会被上传。
func packageSkillDirs(home, exe string) []string {
	var roots []string
	if exe != "" {
		if dir, _ := packagejson.DirFromBinary(exe); dir != "" {
			roots = append(roots, dir)
		}
	}
	if dir, _ := packagejson.DirFromNodeModules(home, "openclaw"); dir != "" {
		roots = append(roots, dir)
	}
	var dirs []string
	resolved := make([]string, 0, len(roots))
	for _, root := range roots {
		// 同一包可能经符号链接与真实路径各命中一次，统一到真实路径后再扫描。
		if real, err := filepath.EvalSymlinks(root); err == nil && real != "" {
			root = real
		}
		resolved = append(resolved, root)
	}
	for _, root := range dedupeStrings(resolved) {
		dirs = append(dirs, filepath.Join(root, "skills"), filepath.Join(root, "custodian-skills"))
		if matches, err := filepath.Glob(filepath.Join(root, "dist", "extensions", "*", "skills")); err == nil {
			dirs = append(dirs, matches...)
		}
	}
	return dirs
}

// scanSkillDir records SKILL.md presence and size without reading or uploading
// content. Only the directory itself and its immediate children are inspected.
func scanSkillDir(dir string) ([]skillFile, bool) {
	info, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	if !info.IsDir() {
		return nil, true
	}
	var files []skillFile
	complete := true
	add := func(name, path string) {
		info, err := os.Stat(path)
		if err != nil {
			complete = false
			return
		}
		files = append(files, skillFile{
			name:  cleanSkillName(name),
			path:  path,
			size:  info.Size(),
			mtime: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	if fileExists(filepath.Join(dir, "SKILL.md")) {
		add(filepath.Base(dir), filepath.Join(dir, "SKILL.md"))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return files, false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(dir, entry.Name(), "SKILL.md")
		if fileExists(candidate) {
			add(entry.Name(), candidate)
		}
	}
	out := make([]skillFile, 0, len(files))
	for _, f := range files {
		if f.name != "" {
			out = append(out, f)
		}
	}
	return out, complete
}

// cleanSkillName rejects values that cannot be a single skill identity, so a
// CLI or directory name cannot forge scope separators in SourceKey.
func cleanSkillName(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 200 || strings.ContainsAny(name, "/\\\x00\r\n") {
		return ""
	}
	return name
}
