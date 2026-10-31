// Package hermes 实现 Hermes Agent 的只读资产发现：Skills、optional-skills、
// Plugins、Hooks、Cron 任务，以及 config.yaml 中 mcp_servers 的服务器名称。
// 发现过程不发起网络请求；config.yaml 只解析 MCP 键名，绝不读取任何值；
// auth.json、.env、SOUL.md、session transcripts 与凭证值从不读取。
package hermes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "hermes"
	adapterVersion = "0.1.0"
)

// Options 提供发现所需的根目录。Workspaces 保留给通用 adapter 契约，Hermes
// 当前只做用户级发现。
type Options struct {
	Home       string
	Workspaces []string
}

// Discover 扫描 Hermes 资产并返回快照。Complete 按来源汇总：目录或文件不存在
// 属于“成功扫描且没有该资产”；只有存在但读取失败或解析失败才使扫描不完整。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	hermesHome := hermesHomeFor(opts.Home)

	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverSkills(hermesHome, opts.Home) },
		func() ([]inventory.Asset, bool) { return discoverManifests(hermesHome, opts.Home) },
		func() ([]inventory.Asset, bool) { return discoverCron(hermesHome, opts.Home) },
		func() ([]inventory.Asset, bool) { return discoverMCP(hermesHome, opts.Home) },
	}

	complete := true
	var assets []inventory.Asset
	for _, scan := range scans {
		got, ok := scan()
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:      "hermes-" + now.Format("20060102T150405"),
		SourceScope: productID,
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}

// hermesHomeFor 解析 $HERMES_HOME（仅当前用户 home）并回退到平台默认目录。
func hermesHomeFor(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	current, err := os.UserHomeDir()
	if err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if env := strings.TrimSpace(os.Getenv("HERMES_HOME")); env != "" {
			return env
		}
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Local", "hermes")
	}
	return filepath.Join(home, ".hermes")
}

type skillRoot struct {
	path     string
	scope    string
	optional bool
}

// discoverSkills 扫描 ~/.hermes/skills 与 ~/.hermes/optional-skills。Skill 可以
// 位于分类子目录下（例如 skills/apple/imessage/SKILL.md），因此递归查找。
func discoverSkills(hermesHome, home string) ([]inventory.Asset, bool) {
	roots := []skillRoot{
		{path: filepath.Join(hermesHome, "skills"), scope: scopedScope("hermes-user-skills", home)},
		{path: filepath.Join(hermesHome, "optional-skills"), scope: scopedScope("hermes-optional-skills", home), optional: true},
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
			brokenAsset(inventory.AssetSkill, root.scope, "hermes:skill-dir", root.path, inventory.PermissionDenied, "读取 Skill 目录失败："+err.Error()),
		}, false
	}
	if !info.IsDir() {
		return []inventory.Asset{
			brokenAsset(inventory.AssetSkill, root.scope, "hermes:skill-dir", root.path, inventory.PermissionUnsupported, "Skill 路径不是目录"),
		}, false
	}

	complete := true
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
		if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return nil
		}
		relKey := filepath.ToSlash(rel)
		prefix := "hermes:skill:"
		if root.optional {
			prefix = "hermes:optional-skill:"
		}
		a := newAsset(inventory.AssetSkill, root.scope, prefix+relKey)
		a.SourcePath = path
		meta := map[string]any{
			"name":          filepath.Base(filepath.Dir(path)),
			"relative_path": relKey,
			"skill_dir":     filepath.Dir(path),
			"optional":      root.optional,
			"kind":          "skill",
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			meta["reason"] = "读取 SKILL.md 失败：" + readErr.Error()
			a.Metadata = meta
			assets = append(assets, a)
			complete = false
			return nil
		}
		a.ContentHash = hashBytes(data)
		a.ContentState = "pending_upload"
		a.Metadata = meta
		assets = append(assets, a)
		return nil
	})
	return assets, complete
}

// discoverManifests 扫描 plugins/<name>/plugin.yaml 与 hooks/<name>/HOOK.yaml，
// 只从清单顶层读取 name 与 version；其余键（可能含凭证）从不取值。
func discoverManifests(hermesHome, home string) ([]inventory.Asset, bool) {
	specs := []struct {
		dir      string
		manifest string
		asset    inventory.AssetType
		scope    string
		key      string
	}{
		{"plugins", "plugin.yaml", inventory.AssetPlugin, scopedScope("hermes-user-plugins", home), "hermes:plugin:"},
		{"hooks", "HOOK.yaml", inventory.AssetHook, scopedScope("hermes-user-hooks", home), "hermes:hook:"},
	}
	complete := true
	var assets []inventory.Asset
	for _, spec := range specs {
		got, ok := scanManifestRoot(filepath.Join(hermesHome, spec.dir), spec.manifest, spec.asset, spec.scope, spec.key)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

func scanManifestRoot(root, manifest string, assetType inventory.AssetType, scope, keyPrefix string) ([]inventory.Asset, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenAsset(assetType, scope, keyPrefix+"dir", root, inventory.PermissionDenied, "读取目录失败："+err.Error()),
		}, false
	}

	complete := true
	var assets []inventory.Asset
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name(), manifest)
		info, statErr := os.Stat(path)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				// 目录存在但没有清单：不是有效的 Plugin/Hook 资产。
				continue
			}
			assets = append(assets, brokenAsset(assetType, scope, keyPrefix+entry.Name(), path, inventory.PermissionDenied, "读取清单失败："+statErr.Error()))
			complete = false
			continue
		}
		if info.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			assets = append(assets, brokenAsset(assetType, scope, keyPrefix+entry.Name(), path, inventory.PermissionDenied, "读取清单失败："+readErr.Error()))
			complete = false
			continue
		}
		scalars, parseErr := manifestScalars(data, "name", "version")
		name, version := scalars["name"], scalars["version"]
		a := newAsset(assetType, scope, keyPrefix+entry.Name())
		a.SourcePath = path
		a.SourceHash = hashBytes(data)
		if parseErr != nil {
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{
				"name":     entry.Name(),
				"manifest": manifest,
				"reason":   "清单解析失败，可能不是合法 YAML",
			}
			assets = append(assets, a)
			complete = false
			continue
		}
		if name == "" {
			name = entry.Name()
		}
		a.Version = version
		a.Metadata = map[string]any{
			"name":     name,
			"manifest": manifest,
			"dir":      filepath.Join(root, entry.Name()),
		}
		assets = append(assets, a)
	}
	return assets, complete
}

// manifestScalars 用 yaml.Node 只读取清单顶层的指定标量键，不触碰其他键的值。
func manifestScalars(data []byte, keys ...string) (map[string]string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(keys))
	root := documentRoot(&doc)
	if root == nil || root.Kind != yaml.MappingNode {
		return out, nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		keyNode := root.Content[i]
		for _, wanted := range keys {
			if keyNode.Value == wanted && root.Content[i+1].Kind == yaml.ScalarNode {
				out[wanted] = root.Content[i+1].Value
			}
		}
	}
	return out, nil
}

// discoverCron 读取 cron/jobs.json 的任务 id、名称、调度类型与启用状态。
// 任务 prompt/script 等正文不读取、不入库。
func discoverCron(hermesHome, home string) ([]inventory.Asset, bool) {
	path := filepath.Join(hermesHome, "cron", "jobs.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenAsset(inventory.AssetPrompt, scopedScope("hermes-user-cron", home), "hermes:cron:store", path, inventory.PermissionDenied, "读取 cron jobs.json 失败："+err.Error()),
		}, false
	}
	var store struct {
		Jobs []struct {
			ID       string          `json:"id"`
			Name     string          `json:"name"`
			Enabled  *bool           `json:"enabled"`
			Schedule json.RawMessage `json:"schedule"`
		} `json:"jobs"`
	}
	scope := scopedScope("hermes-user-cron", home)
	if err := json.Unmarshal(data, &store); err != nil {
		return []inventory.Asset{
			brokenAsset(inventory.AssetPrompt, scope, "hermes:cron:store", path, inventory.PermissionUnsupported, "cron jobs.json 解析失败，可能不是合法 JSON"),
		}, false
	}
	sourceHash := hashBytes(data)
	var assets []inventory.Asset
	for _, job := range store.Jobs {
		key := job.ID
		if key == "" {
			key = job.Name
		}
		if key == "" {
			continue
		}
		name := job.Name
		if name == "" {
			name = key
		}
		a := newAsset(inventory.AssetPrompt, scope, "hermes:cron:"+key)
		a.SourcePath = path
		a.SourceHash = sourceHash
		meta := map[string]any{
			"name":          name,
			"job_id":        job.ID,
			"kind":          "cron_job",
			"schedule_kind": scheduleKind(job.Schedule),
		}
		if job.Enabled != nil {
			meta["enabled"] = *job.Enabled
		}
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets, true
}

// scheduleKind 提取调度类型字符串或对象中的 kind，不读取调度中的其他字段。
func scheduleKind(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var obj struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Kind)
	}
	return ""
}

// discoverMCP 只通过 yaml.Node 读取 config.yaml 中 mcp_servers 下的服务器键名，
// 不读取任何 server 定义或凭证值。同时兼容 mcp_servers 下的 mcpServers 包装。
func discoverMCP(hermesHome, home string) ([]inventory.Asset, bool) {
	path := filepath.Join(hermesHome, "config.yaml")
	scope := scopedScope("hermes-user-config", home)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenAsset(inventory.AssetMCPServer, scope, "hermes:mcp-config", path, inventory.PermissionDenied, "读取 Hermes config.yaml 失败："+err.Error()),
		}, false
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return []inventory.Asset{
			brokenAsset(inventory.AssetMCPServer, scope, "hermes:mcp-config", path, inventory.PermissionUnsupported, "Hermes config.yaml 解析失败，可能不是合法 YAML"),
		}, false
	}
	root := documentRoot(&doc)
	mcpNode := mappingValue(root, "mcp_servers")
	names := mappingKeys(mcpNode)
	if nested := mappingValue(mcpNode, "mcpServers"); nested != nil {
		names = append(names, mappingKeys(nested)...)
	}
	sort.Strings(names)

	sourceHash := hashBytes(data)
	var assets []inventory.Asset
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		a := newAsset(inventory.AssetMCPServer, scope, "hermes:mcp:"+name)
		a.SourcePath = path
		a.SourceHash = sourceHash
		a.Metadata = map[string]any{
			"name":   name,
			"source": "config.yaml",
			"kind":   "mcp_server",
		}
		assets = append(assets, a)
	}
	return assets, true
}

// documentRoot 返回 YAML 文档节点下的根映射节点。
func documentRoot(doc *yaml.Node) *yaml.Node {
	if doc == nil {
		return nil
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil
		}
		return doc.Content[0]
	}
	return doc
}

// mappingValue 返回映射节点中 key 对应的值节点；不解析值内容。
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// mappingKeys 返回映射节点的键名列表；值节点保持未读取状态。
func mappingKeys(node *yaml.Node) []string {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	keys := make([]string, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		keys = append(keys, node.Content[i].Value)
	}
	return keys
}

// brokenAsset 用资产表达“来源存在但无法读取/解析”，避免把失败当作成功的空扫描。
func brokenAsset(assetType inventory.AssetType, scope, sourceKey, path string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(assetType, scope, sourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// dedupeAssets 在同一快照内按产品 + 类型 + 来源去重。
func dedupeAssets(assets []inventory.Asset) []inventory.Asset {
	index := make(map[string]int, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		key := a.AgentProduct + "\x00" + string(a.AssetType) + "\x00" + a.SourceScope + "\x00" + a.SourceKey
		if i, ok := index[key]; ok {
			if a.PermissionState == inventory.PermissionObserved && out[i].PermissionState != inventory.PermissionObserved {
				out[i].PermissionState = inventory.PermissionObserved
			}
			continue
		}
		index[key] = len(out)
		out = append(out, a)
	}
	return out
}

func sortAssets(assets []inventory.Asset) {
	sort.SliceStable(assets, func(i, j int) bool {
		a, b := assets[i], assets[j]
		if a.AssetType != b.AssetType {
			return a.AssetType < b.AssetType
		}
		if a.SourceScope != b.SourceScope {
			return a.SourceScope < b.SourceScope
		}
		if a.SourceKey != b.SourceKey {
			return a.SourceKey < b.SourceKey
		}
		return a.AssetID < b.AssetID
	})
}

// newAsset 构建带 hermes 产品命名空间的资产。
func newAsset(assetType inventory.AssetType, sourceScope, sourceKey string) inventory.Asset {
	return inventory.Asset{
		AssetID:         assetID(assetType, sourceScope+":"+sourceKey),
		AssetType:       assetType,
		SourceScope:     sourceScope,
		SourceKey:       sourceKey,
		PermissionState: inventory.PermissionObserved,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		ObservedAt:      time.Now().UTC(),
		Confidence:      1,
	}
}

// assetID 绑定产品命名空间与来源范围，输出 32 位十六进制（PostgreSQL uuid
// 接受无连字符形式），不会与其他产品冲突。
func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte("hermes\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

// scopedScope 把 home 路径并入来源范围，避免多用户同名资产互相覆盖。
func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
