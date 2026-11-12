package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	adapterclaudecode "github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	// maxMemoryFiles 限制单个记忆根目录扫描的文件数；自动记忆可能随时间增长，
	// 超限时明确标记截断而不是无限遍历。
	maxMemoryFiles = 500
	// maxMemoryFileBytes 限制单个记忆文件的读取大小；只计算哈希，不上传原文。
	maxMemoryFileBytes int64 = 4 << 20
	// maxMemoryRoots 限制自动记忆项目目录数量。
	maxMemoryRoots = 500
)

// discoverMemory 采集 Claude Code 的指令/记忆文件：用户级 CLAUDE.local.md、
// 用户与项目 `.claude/rules/**/*.md`、项目 AGENTS.md，以及自动记忆目录
// `~/.claude/projects/<project>/memory/**`（MEMORY.md 与主题文件）。
// 只记录路径、大小与 SHA-256，正文不上传；文件不存在不算失败。
func discoverMemory(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	watch := loadFileWatchCoverage(opts.Home)

	type source struct {
		path        string
		scope       string
		key         string
		memoryType  string
		projectPath string
	}
	userSources := []source{{
		path:       filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "CLAUDE.local.md"),
		scope:      scopedScope("user-prompt", opts.Home),
		key:        "prompt:CLAUDE.local.md",
		memoryType: "user_local",
	}}
	for _, ws := range opts.Workspaces {
		fp := shortFingerprint(ws)
		userSources = append(userSources, source{
			path:        filepath.Join(ws, "AGENTS.md"),
			scope:       scopedScope("project-prompt", ws),
			key:         "prompt:" + fp + "/AGENTS.md",
			memoryType:  "project_agents",
			projectPath: ws,
		})
	}
	for _, s := range userSources {
		a, found, ok := readMemoryAsset(s.path, s.scope, s.key, s.memoryType, s.projectPath)
		if !ok {
			complete = false
		}
		if found {
			annotateWatchCoverage(&a, watch)
			assets = append(assets, a)
		}
	}

	rulesRoots := []struct {
		path        string
		scope       string
		memoryType  string
		projectPath string
	}{{
		path:       filepath.Join(adapterclaudecode.ConfigDir(opts.Home), "rules"),
		scope:      scopedScope("user-rules", opts.Home),
		memoryType: "user_rules",
	}}
	for _, ws := range opts.Workspaces {
		rulesRoots = append(rulesRoots, struct {
			path        string
			scope       string
			memoryType  string
			projectPath string
		}{
			path:        filepath.Join(ws, ".claude", "rules"),
			scope:       scopedScope("project-rules", ws),
			memoryType:  "project_rules",
			projectPath: ws,
		})
	}
	for _, root := range rulesRoots {
		got, ok := scanRuleRoot(root.path, root.scope, root.memoryType, root.projectPath, watch)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	got, ok := scanAutoMemory(opts.Home, watch)
	assets = append(assets, got...)
	if !ok {
		complete = false
	}
	return assets, complete
}

// scanRuleRoot 扫描一个 `.claude/rules` 目录下的 Markdown 规则文件。
// 目录不存在属于“没有该资产”，不算失败。
func scanRuleRoot(root, scope, memoryType, projectPath string, watch fileWatchCoverage) ([]inventory.Asset, bool) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := newAsset(inventory.AssetPrompt, scope, "prompt:rules/root")
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = root
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":        "memory",
			"memory_type": memoryType,
			"reason":      readFailureReason("读取 rules 目录", err),
		}
		return []inventory.Asset{a}, false
	}
	if !info.IsDir() {
		a := newAsset(inventory.AssetPrompt, scope, "prompt:rules/root")
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = root
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":        "memory",
			"memory_type": memoryType,
			"reason":      "rules 路径不是目录",
		}
		return []inventory.Asset{a}, false
	}

	complete := true
	count := 0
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
		if !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		if count >= maxMemoryFiles {
			complete = false
			return filepath.SkipAll
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			complete = false
			return nil
		}
		count++
		key := "prompt:rules/" + shortFingerprint(root) + "/" + filepath.ToSlash(rel)
		a, found, ok := readMemoryAsset(path, scope, key, memoryType, projectPath)
		if !ok {
			complete = false
		}
		if found {
			annotateWatchCoverage(&a, watch)
			assets = append(assets, a)
		}
		return nil
	})
	return assets, complete
}

// scanAutoMemory 枚举 `~/.claude/projects/*/memory` 目录。只采集实际存在的
// 目录，不猜测或创建路径；项目目录名原样记录，便于 Backend 关联。
func scanAutoMemory(home string, watch fileWatchCoverage) ([]inventory.Asset, bool) {
	root := filepath.Join(adapterclaudecode.ConfigDir(home), "projects")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := newAsset(inventory.AssetPrompt, scopedScope("auto-memory", home), "prompt:memory/root")
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = root
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":        "memory",
			"memory_type": "auto_memory",
			"reason":      readFailureReason("读取自动记忆目录", err),
		}
		return []inventory.Asset{a}, false
	}

	complete := true
	roots := 0
	var assets []inventory.Asset
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if roots >= maxMemoryRoots {
			complete = false
			break
		}
		memoryDir := filepath.Join(root, entry.Name(), "memory")
		info, statErr := os.Stat(memoryDir)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			complete = false
			a := newAsset(inventory.AssetPrompt, scopedScope("auto-memory", home), "prompt:memory/"+entry.Name())
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = memoryDir
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			a.Metadata = map[string]any{
				"kind":        "memory",
				"memory_type": "auto_memory",
				"project_dir": entry.Name(),
				"reason":      readFailureReason("读取自动记忆目录", statErr),
			}
			assets = append(assets, a)
			continue
		}
		if !info.IsDir() {
			continue
		}
		roots++
		got, ok := scanAutoMemoryDir(memoryDir, entry.Name(), home, watch)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

// scanAutoMemoryDir 扫描一个项目自动记忆目录中的 MEMORY.md 与主题文件。
func scanAutoMemoryDir(dir, projectDir, home string, watch fileWatchCoverage) ([]inventory.Asset, bool) {
	scope := scopedScope("auto-memory", home)
	complete := true
	count := 0
	var assets []inventory.Asset
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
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
		if count >= maxMemoryFiles {
			complete = false
			return filepath.SkipAll
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			complete = false
			return nil
		}
		count++
		key := "prompt:memory/" + projectDir + "/" + filepath.ToSlash(rel)
		a, found, ok := readMemoryAsset(path, scope, key, "auto_memory", "")
		if !ok {
			complete = false
		}
		if found {
			a.Metadata["project_dir"] = projectDir
			a.Metadata["memory_name"] = filepath.Base(path)
			annotateWatchCoverage(&a, watch)
			assets = append(assets, a)
		}
		return nil
	})
	return assets, complete
}

// readMemoryAsset 读取单个记忆/指令文件，只保留元数据与 SHA-256。
// found=false 表示文件不存在；ok=false 表示文件存在但不可读/超限。
func readMemoryAsset(path, scope, key, memoryType, projectPath string) (asset inventory.Asset, found bool, ok bool) {
	info, err := os.Stat(path)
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
			"kind":        "memory",
			"memory_type": memoryType,
			"name":        filepath.Base(path),
			"reason":      readFailureReason("读取记忆文件", err),
		}
		return a, true, false
	}
	if info.IsDir() {
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":        "memory",
			"memory_type": memoryType,
			"name":        filepath.Base(path),
			"reason":      "记忆路径不是普通文件",
		}
		return a, true, false
	}
	if info.Size() > maxMemoryFileBytes {
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":        "memory",
			"memory_type": memoryType,
			"name":        filepath.Base(path),
			"size":        info.Size(),
			"reason":      "记忆文件超过读取上限，未计算内容哈希",
		}
		return a, true, false
	}
	data, readErr := fsread.ReadFileLimit(path, maxMemoryFileBytes)
	if readErr != nil {
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":        "memory",
			"memory_type": memoryType,
			"name":        filepath.Base(path),
			"reason":      readFailureReason("读取记忆文件", readErr),
		}
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	a.Metadata = map[string]any{
		"kind":             "memory",
		"memory_type":      memoryType,
		"name":             filepath.Base(path),
		"size":             int64(len(data)),
		"content_uploaded": false,
	}
	if projectPath != "" {
		a.Metadata["project_path"] = projectPath
	}
	return a, true, true
}

// fileWatchCoverage 记录当前 Axivow 管理的 FileChanged Hook matcher 覆盖。
// Claude Code 的 FileChanged matcher 只接受字面文件名；未被 matcher 覆盖的
// 记忆文件不会被 Hook 观察，必须显式标记 not_observed。
type fileWatchCoverage struct {
	known   bool
	matcher string
	names   map[string]bool
}

// loadFileWatchCoverage 只读用户 settings 中的 FileChanged Hook 定义，绝不修改。
func loadFileWatchCoverage(home string) fileWatchCoverage {
	coverage := fileWatchCoverage{names: map[string]bool{}}
	var matchers []string
	for _, file := range []string{"settings.json", "settings.local.json"} {
		data, err := fsread.ReadFile(filepath.Join(adapterclaudecode.ConfigDir(home), file))
		if err != nil {
			continue
		}
		var root struct {
			Hooks map[string][]struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"hooks"`
		}
		if json.Unmarshal(data, &root) != nil {
			continue
		}
		for _, group := range root.Hooks["FileChanged"] {
			managed := false
			for _, handler := range group.Hooks {
				if isAxivowManagedHookCommand(handler.Command) {
					managed = true
					break
				}
			}
			if !managed {
				continue
			}
			coverage.known = true
			matchers = append(matchers, strings.TrimSpace(group.Matcher))
		}
	}
	sort.Strings(matchers)
	if len(matchers) > 0 {
		coverage.matcher = strings.Join(matchers, "|")
	}
	for _, matcher := range matchers {
		for _, name := range strings.Split(matcher, "|") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if name == "*" {
				coverage.names["*"] = true
				continue
			}
			coverage.names[name] = true
		}
	}
	return coverage
}

// entry 返回某个记忆文件的 FileChanged 观察覆盖元数据。
func (c fileWatchCoverage) entry(path string) map[string]any {
	name := filepath.Base(path)
	watched := c.known && (c.names["*"] || c.names[name])
	entry := map[string]any{
		"matcher": c.matcher,
		"known":   c.known,
		"watched": watched,
		"state":   "observed",
	}
	if !watched {
		entry["state"] = "not_observed"
		switch {
		case !c.known:
			entry["reason"] = "未在 settings 中发现 Axivow 管理的 FileChanged Hook，该文件变更不会被 Hook 观察"
		default:
			entry["reason"] = "FileChanged matcher 只接受字面文件名，未覆盖 " + name
		}
	}
	return entry
}

// annotateWatchCoverage 给记忆/指令资产补充 FileChanged 观察覆盖证据。
func annotateWatchCoverage(a *inventory.Asset, coverage fileWatchCoverage) {
	if a.Metadata == nil {
		a.Metadata = map[string]any{}
	}
	if _, ok := a.Metadata["file_changed_watch"]; ok {
		return
	}
	if a.SourcePath == "" {
		return
	}
	a.Metadata["file_changed_watch"] = coverage.entry(a.SourcePath)
}
