// Package deepseekharness implements read-only DeepSeek Harness asset discovery:
// CLI install, profiles, selected bundles, and the Cordis rows each bundle
// patch inserts. Dynamic `!!js` configuration is never evaluated; such rows are
// reported as unknown instead of being guessed.
//
// Skills, MCP servers, instructions and model endpoints are not declared in a
// stable static location in the inspected baseline. They stay explicitly
// unresolved (Complete=false) rather than being invented from a guessed path.
package deepseekharness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/internal/inventorywire"
	"go.yaml.in/yaml/v3"
)

const (
	productID      = "deepseek-harness"
	adapterVersion = "0.1.0"
)

// Options carries discovery roots and replaceable probes for tests.
type Options struct {
	Home        string
	HarnessHome string
	// AgentsHome is the shared agents root (DSH_AGENTS_HOME or ~/.agents).
	AgentsHome string
	// StateDir holds the per-user Axivow state (default <home>/.axivow). It is
	// where the bundle's runtime inventory cache lives.
	StateDir string
	// CustomSkillDirs/BundledSkillDir come from the profile's own static
	// configuration; empty means the default roots only.
	CustomSkillDirs []string
	BundledSkillDir string
	Profile         string
	BinaryPath      string
	Workspaces      []string

	ReadFile    func(string) ([]byte, error)
	ReadDir     func(string) ([]os.DirEntry, error)
	ResolveDSH  func(string, string) (string, string)
	DetectDSH   func(string, string) (string, string)
	NowFunction func() time.Time
	installs    []installation
}

type profileManifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	DSH     struct {
		Profile struct {
			Bundles []string `json:"bundles"`
		} `json:"profile"`
	} `json:"dsh"`
	Dependencies map[string]string `json:"dependencies"`
}

type bundleManifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	DSH     struct {
		Bundle struct {
			Patch any `json:"patch"`
		} `json:"bundle"`
	} `json:"dsh"`
}

// Discover returns one snapshot for a user home. Missing paths are a successful
// empty discovery; unreadable or unparsable files make the snapshot incomplete.
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	opts = withDefaults(opts)
	now := opts.NowFunction()
	complete := true
	var assets []inventory.Asset
	var scopes []inventory.ScopeResult

	installs, reason := discoverInstallations(opts)
	opts.installs = installs
	version := ""
	exe := ""
	seenInstalls := map[string]bool{}
	for _, install := range opts.installs {
		if seenInstalls[install.key] {
			continue
		}
		seenInstalls[install.key] = true
		assets = append(assets, installAsset(install))
		if install.surface == "cli" {
			if exe == "" {
				exe = install.path
			}
			if version == "" {
				version = install.version
			}
		}
	}
	if !seenSurface(opts.installs, "cli") && strings.TrimSpace(opts.BinaryPath) != "" {
		install := newAsset(inventory.AssetAgent, scopedScope("deepseek-harness-install", opts.Home), "deepseek-harness:install:cli")
		install.PermissionState = inventory.PermissionNotFound
		install.Metadata = map[string]any{"command": "dsh", "surface": "cli", "reason": reason}
		assets = append(assets, install)
	}

	// 静态 Skill/指令目录（含工作区 AGENTS.md/CLAUDE.md）不是产品存在的证据：
	// 工作区里的 CLAUDE.md 属于配置该工作区的任意 Agent 产品。只有解析到 CLI、
	// 显式配置了 binary_path，或存在 DSH 自己的 home / 项目 .dsh 目录时，才把
	// 这些候选归属到 deepseek-harness；否则产品视为未安装，不产生任何资产。
	if !dshPresent(opts, exe) {
		return inventory.Snapshot{
			ScanID:       "deepseek-harness-" + now.Format("20060102T150405"),
			SourceScope:  productID,
			AgentProduct: productID,
			Complete:     true,
			Assets:       []inventory.Asset{},
			ObservedAt:   now,
		}
	}

	profilesDir := filepath.Join(opts.HarnessHome, "profiles")
	var profileNames []string
	entries, err := opts.ReadDir(profilesDir)
	switch {
	case os.IsNotExist(err):
		scopes = append(scopes, inventory.ScopeResult{ScopeKey: scopedScope("deepseek-harness-profiles", profilesDir), Kind: "profiles", Path: profilesDir, Complete: true, Reason: "uninitialized"})
	case err != nil:
		scopes = append(scopes, inventory.ScopeResult{ScopeKey: scopedScope("deepseek-harness-profiles", profilesDir), Kind: "profiles", Path: profilesDir, Reason: readFailure(err, "profiles_unreadable")})
		complete = false
	default:
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			profileNames = append(profileNames, entry.Name())
			profileAssets, profileComplete, rows := discoverProfile(opts, entry.Name(), version)
			addSkillRoots(&opts, rows)
			assets = append(assets, profileAssets...)
			dir := filepath.Join(profilesDir, entry.Name())
			scope := inventory.ScopeResult{ScopeKey: scopedScope("deepseek-harness-profile", dir), Kind: "profile",
				Path: dir, Complete: profileComplete, AssetCount: len(profileAssets)}
			if len(profileAssets) > 0 {
				scope.Reason, _ = profileAssets[0].Metadata["reason"].(string)
				if scope.Reason == "" && !profileComplete {
					for _, asset := range profileAssets[1:] {
						if reason, ok := asset.Metadata["reason"].(string); ok {
							scope.Reason = reason
							break
						}
					}
					if scope.Reason == "" {
						scope.Reason = "config_patch_incomplete"
					}
				}
			}
			scopes = append(scopes, scope)
			if !profileComplete {
				complete = false
			}
		}
	}

	if data, err := opts.ReadFile(filepath.Join(opts.HarnessHome, "cordis.patch.yml")); err == nil {
		patch := newAsset(inventory.AssetPlugin, scopedScope("deepseek-harness-home", opts.HarnessHome), "deepseek-harness:home-patch")
		patch.SourcePath = filepath.Join(opts.HarnessHome, "cordis.patch.yml")
		patch.SourceHash = sha256Hex(data)
		patch.Metadata = map[string]any{"kind": "home_patch", "dynamic": hasJSTag(data)}
		assets = append(assets, patch)
	} else if !os.IsNotExist(err) {
		complete = false
	}

	// 静态 Skill 与指令文件是机器级资产，与 profile 无关，只扫描一次。
	skillAssets, skillsComplete, skillCoverage := discoverSkills(opts, now)
	if !skillsComplete {
		complete = false
	}
	assets = append(assets, skillAssets...)
	instructionAssets, instructionsComplete, instructionCoverage := discoverInstructions(opts, now)
	if !instructionsComplete {
		complete = false
	}
	assets = append(assets, instructionAssets...)

	// 静态 Skill/指令的覆盖结论属于机器级扫描，挂到每个 profile 的
	// surface_coverage 上；局部根失败只说明该表面不完整，不删除其他资产。
	// 运行时观察的合并必须发生在静态 Skill 入列之后：同一路径的静态条目
	// 补 runtime_visible，而不是生成第二个同名资产。
	runtimeCoverageByProfile := map[string]string{}
	for _, profile := range profileNames {
		merged, runtimeComplete, runtimeCoverage := discoverRuntimeInventory(opts, profile, assets, now)
		assets = merged
		if !runtimeComplete {
			complete = false
		}
		runtimeCoverageByProfile[profile] = runtimeCoverage
	}

	staticCoverage := map[string]any{
		"skills":       coverageLabel(skillCoverage["skills"], "observed"),
		"instructions": coverageLabel(instructionCoverage["instructions"], "observed"),
	}
	for i := range assets {
		if assets[i].AssetType != inventory.AssetAgent || !strings.HasPrefix(assets[i].SourceKey, "deepseek-harness:profile:") {
			continue
		}
		if assets[i].Metadata == nil {
			assets[i].Metadata = map[string]any{}
		}
		surfaces, _ := assets[i].Metadata["surface_coverage"].(map[string]any)
		if surfaces == nil {
			surfaces = map[string]any{}
		}
		for key, value := range staticCoverage {
			surfaces[key] = value
		}
		profileName, _ := assets[i].Metadata["profile"].(string)
		if runtimeCoverage := runtimeCoverageByProfile[profileName]; runtimeCoverage != "" {
			surfaces["runtime_inventory"] = runtimeCoverage
		}
		assets[i].Metadata["surface_coverage"] = surfaces
	}

	clean := assets[:0]
	for _, asset := range assets {
		_, err := inventorywire.MetadataJSON(asset.Metadata)
		if err != nil || !inventorywire.ValidText(asset.SourceKey, asset.SourceScope, asset.SourcePath, asset.Version, asset.ProductVersion) {
			complete = false
			scopes = append(scopes, inventory.ScopeResult{ScopeKey: "deepseek-harness-invalid-asset", Kind: "inventory", Reason: "invalid_asset_text"})
			continue
		}
		clean = append(clean, asset)
	}
	assets = dedupeAssets(clean)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:       "deepseek-harness-" + now.Format("20060102T150405"),
		SourceScope:  productID,
		AgentProduct: productID,
		Complete:     complete,
		Assets:       assets,
		Scopes:       scopes,
		ObservedAt:   now,
	}
}

// dshPresent reports whether the endpoint holds DeepSeek Harness-specific
// evidence. A workspace AGENTS.md/CLAUDE.md is shared convention, not evidence
// that this product is installed.
func dshPresent(opts Options, exe string) bool {
	if exe != "" || strings.TrimSpace(opts.BinaryPath) != "" {
		return true
	}
	if info, err := os.Stat(opts.HarnessHome); err == nil && info.IsDir() {
		return true
	}
	for _, workspace := range opts.Workspaces {
		if info, err := os.Stat(filepath.Join(workspace, ".dsh")); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func withDefaults(opts Options) Options {
	if opts.Home == "" {
		opts.Home, _ = os.UserHomeDir()
	}
	if opts.HarnessHome == "" {
		opts.HarnessHome = deepseekharness.HarnessHome(opts.Home)
	}
	if opts.AgentsHome == "" {
		opts.AgentsHome = deepseekharness.AgentsHome(opts.Home)
	}
	if opts.StateDir == "" {
		opts.StateDir = filepath.Join(opts.Home, ".axivow")
	}
	if opts.ReadFile == nil {
		opts.ReadFile = func(path string) ([]byte, error) { return fsread.ReadFileLimit(path, 4<<20) }
	}
	if opts.ReadDir == nil {
		opts.ReadDir = os.ReadDir
	}
	if opts.NowFunction == nil {
		opts.NowFunction = func() time.Time { return time.Now().UTC() }
	}
	return opts
}

func discoverProfile(opts Options, profile, version string) ([]inventory.Asset, bool, []configRow) {
	profileDir := filepath.Join(opts.HarnessHome, "profiles", profile)
	scope := scopedScope("deepseek-harness-profile", profileDir)
	data, err := opts.ReadFile(filepath.Join(profileDir, "package.json"))
	var manifest profileManifest
	reason := ""
	switch {
	case os.IsNotExist(err):
		reason = "profile_uninitialized"
	case err != nil:
		reason = readFailure(err, "profile_unreadable")
	case json.Unmarshal(data, &manifest) != nil:
		reason = "invalid_profile_manifest"
	}
	if reason != "" {
		asset := newAsset(inventory.AssetAgent, scope, "deepseek-harness:profile:"+profile)
		asset.SourcePath = profileDir
		asset.PermissionState = reasonPermission(reason)
		asset.Metadata = map[string]any{"profile": profile, "reason": reason, "install_evidence": false}
		return []inventory.Asset{asset}, reason == "profile_uninitialized", nil
	}
	complete := true
	selected := map[string]bool{}

	profileAsset := newAsset(inventory.AssetAgent, scope, "deepseek-harness:profile:"+profile)
	profileAsset.SourcePath = profileDir
	profileAsset.ProductVersion = version
	profileAsset.Metadata = map[string]any{
		"profile":          profile,
		"manifest_name":    manifest.Name,
		"manifest_ver":     manifest.Version,
		"bundles":          len(manifest.DSH.Profile.Bundles),
		"install_evidence": false,
	}
	assets := []inventory.Asset{profileAsset}

	var configs []configRow
	var unresolved []string
	for _, name := range manifest.DSH.Profile.Bundles {
		name = strings.TrimSpace(name)
		if selected[name] {
			continue
		}
		selected[name] = true
		if !safePackageName(name) {
			// A bundle name is user-controlled package data; it must not be able
			// to escape the profile's node_modules when joined into a path.
			asset := newAsset(inventory.AssetPlugin, scope, "deepseek-harness:bundle:"+name)
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata = map[string]any{"kind": "bundle", "bundle": name, "selected": true, "reason": "invalid_bundle_name"}
			assets = append(assets, asset)
			complete = false
			continue
		}
		bundle, rows, reason := readBundle(opts, profileDir, name, profile)
		asset := newAsset(inventory.AssetPlugin, scope, "deepseek-harness:bundle:"+name)
		asset.Metadata = map[string]any{
			"kind":     "bundle",
			"bundle":   name,
			"selected": true,
		}
		if reason != "" {
			asset.PermissionState = reasonPermission(reason)
			asset.Metadata["reason"] = reason
			asset.SourcePath = firstPath(bundle.Dir, profileDir)
			asset.Confidence = 0.7
			assets = append(assets, asset)
			complete = false
			continue
		}
		asset.Version = bundle.Version
		asset.SourcePath = bundle.Dir
		asset.Metadata["patch_layer_count"] = len(bundle.Layers)
		asset.Metadata["row_count"] = len(rows)
		if bundle.Dynamic {
			asset.Metadata["dynamic_config"] = true
		}
		assets = append(assets, asset)
		configs = append(configs, bundle.Layers...)
	}

	configRows, unresolved := profileConfigRows(opts, profileDir, configs)
	complete = complete && len(unresolved) == 0
	for _, row := range configRows {
		key := "deepseek-harness:plugin:" + keyOfRow(row)
		rowAsset := newAsset(inventory.AssetPlugin, scope, key)
		rowAsset.SourcePath = row.SourcePath
		rowAsset.Metadata = map[string]any{
			"kind": "plugin_row", "name": row.Name, "bundle": row.Bundle, "plugin_id": row.ID,
			"profile": row.Profile, "config_keys": row.ConfigKeys, "dynamic_config": row.Dynamic,
			"disabled": row.Disabled,
		}
		assets = append(assets, rowAsset)
	}
	mcpAssets, mcpCoverage := discoverMCPServers(configRows, opts.NowFunction())
	modelAssets, modelCoverage := discoverModelEndpoints(configRows, opts.NowFunction())
	assets = append(assets, mcpAssets...)
	assets = append(assets, modelAssets...)

	// 运行时注册表观察（工具/Skill 可见性）。缓存缺失不是失败：它说明该
	// profile 尚未在启用 Axivow bundle 的 Harness 里运行过。
	surfaceCoverage := map[string]any{}
	if len(mcpAssets) == 0 {
		surfaceCoverage["mcp_servers"] = coverageLabel(mcpCoverage["mcp_servers"], "not_found")
	} else {
		surfaceCoverage["mcp_servers"] = "observed"
	}
	if len(modelAssets) == 0 {
		surfaceCoverage["model_endpoints"] = coverageLabel(modelCoverage["model_endpoints"], "not_found")
	} else {
		surfaceCoverage["model_endpoints"] = "observed"
	}
	if len(unresolved) > 0 {
		profileAsset.Metadata["config_unresolved"] = unresolved
	}
	profileAsset.Metadata["surface_coverage"] = surfaceCoverage
	return assets, complete, configRows
}

func coverageLabel(reason, fallback string) string {
	if strings.TrimSpace(reason) != "" {
		return reason
	}
	return fallback
}

type bundleInfo struct {
	Dir       string
	Version   string
	PatchPath string
	Dynamic   bool
	Layers    []configRow
}

type patchRow struct {
	ID         string
	Name       string
	Inject     []string
	Disabled   bool
	ConfigKeys []string
	Dynamic    bool
}

func readBundle(opts Options, profileDir, name, profile string) (bundleInfo, []patchRow, string) {
	var info bundleInfo
	var data []byte
	var err error
	for _, root := range bundleRoots(opts, profileDir, profile) {
		info.Dir = filepath.Join(root, filepath.FromSlash(name))
		data, err = opts.ReadFile(filepath.Join(info.Dir, "package.json"))
		if !os.IsNotExist(err) {
			break
		}
	}
	if err != nil {
		if os.IsNotExist(err) {
			return info, nil, "missing_bundle"
		}
		return info, nil, readFailure(err, "bundle_unreadable")
	}
	var manifest bundleManifest
	if json.Unmarshal(data, &manifest) != nil || (manifest.Name != "" && manifest.Name != name) {
		return info, nil, "invalid_bundle_manifest"
	}
	info.Version = manifest.Version
	paths := patchPaths(manifest.DSH.Bundle.Patch)
	if len(paths) == 0 {
		return info, nil, "invalid_patch_declaration"
	}
	var all []patchRow
	for _, patch := range paths {
		if !safeRelativePath(patch) {
			return info, nil, "invalid_patch_path"
		}
		path := filepath.Join(info.Dir, filepath.FromSlash(patch))
		patchData, err := opts.ReadFile(path)
		if err != nil {
			return info, nil, readFailure(err, "patch_unreadable")
		}
		rows, dynamic, err := parsePatch(patchData)
		layer, layerErr := readConfigLayer(patchData, path, name)
		if err != nil || layerErr != nil {
			return info, nil, "patch_parse_failed"
		}
		info.PatchPath = path
		info.Dynamic = info.Dynamic || dynamic
		info.Layers = append(info.Layers, layer...)
		all = append(all, rows...)
	}
	return info, all, ""
}

func patchPaths(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{strings.TrimSpace(v)}
	case []any:
		paths := make([]string, 0, len(v))
		for _, item := range v {
			path, ok := item.(string)
			if !ok {
				return nil
			}
			paths = append(paths, strings.TrimSpace(path))
		}
		return paths
	}
	return nil
}

func bundleRoots(opts Options, profileDir, profile string) []string {
	var roots []string
	preferred := "cli"
	if profile == "desktop" {
		preferred = "desktop"
	}
	for _, surface := range []string{preferred, map[string]string{"cli": "desktop", "desktop": "cli"}[preferred]} {
		for _, install := range opts.installs {
			if install.anchor == "" || install.surface != surface {
				continue
			}
			for dir := filepath.Dir(install.anchor); ; dir = filepath.Dir(dir) {
				roots = append(roots, filepath.Join(dir, "node_modules"))
				if filepath.Base(dir) == "node_modules" || filepath.Dir(dir) == dir {
					break
				}
			}
		}
	}
	return append(roots, filepath.Join(profileDir, "node_modules"), filepath.Join(filepath.Dir(profileDir), "node_modules"))
}

func seenSurface(installs []installation, surface string) bool {
	for _, item := range installs {
		if item.surface == surface {
			return true
		}
	}
	return false
}

func readFailure(err error, fallback string) string {
	if os.IsPermission(err) {
		return "permission_denied"
	}
	return fallback
}
func reasonPermission(reason string) inventory.PermissionState {
	switch reason {
	case "permission_denied":
		return inventory.PermissionDenied
	case "profile_uninitialized", "missing_bundle":
		return inventory.PermissionNotFound
	default:
		return inventory.PermissionUnsupported
	}
}
func firstPath(path, fallback string) string {
	if path != "" {
		return path
	}
	return fallback
}

// parsePatch reads only the structure of a bundle layer: inserted row ids,
// module names, inject lists and config key names. Values are never decoded, so
// `!!js` expressions cannot execute and cannot leak into metadata.
func parsePatch(data []byte) ([]patchRow, bool, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, hasJSTag(data), err
	}
	dynamic := nodeHasJSTag(&root)
	var rows []patchRow
	if len(root.Content) == 0 {
		return rows, dynamic, nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.SequenceNode {
		return rows, dynamic, nil
	}
	for _, op := range doc.Content {
		if op.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(op.Content); i += 2 {
			if op.Content[i].Value != "insert" {
				continue
			}
			list := op.Content[i+1]
			if list.Kind != yaml.SequenceNode {
				continue
			}
			for _, item := range list.Content {
				if row, ok := parseRow(item); ok {
					rows = append(rows, row)
				}
			}
		}
	}
	return rows, dynamic, nil
}

func parseRow(node *yaml.Node) (patchRow, bool) {
	if node.Kind != yaml.MappingNode {
		return patchRow{}, false
	}
	row := patchRow{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		switch key {
		case "id":
			row.ID = strings.TrimSpace(value.Value)
		case "name":
			row.Name = strings.TrimSpace(value.Value)
		case "inject":
			if value.Kind == yaml.SequenceNode {
				for _, item := range value.Content {
					if item.Value != "" {
						row.Inject = append(row.Inject, item.Value)
					}
				}
			}
		case "disabled":
			row.Disabled = value.Value == "true"
		case "config":
			if value.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(value.Content); j += 2 {
					row.ConfigKeys = append(row.ConfigKeys, value.Content[j].Value)
				}
			}
			row.Dynamic = nodeHasJSTag(value)
		}
	}
	if row.ID == "" {
		return patchRow{}, false
	}
	return row, true
}

func nodeHasJSTag(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	if strings.HasPrefix(node.Tag, "!!js") {
		return true
	}
	for _, child := range node.Content {
		if nodeHasJSTag(child) {
			return true
		}
	}
	return false
}

// hasJSTag is the byte-level fallback used when a document cannot be parsed.
func hasJSTag(data []byte) bool {
	return strings.Contains(string(data), "!!js")
}

// safePackageName accepts one npm package name shape: "name" or "@scope/name".
// Anything that could escape the profile's node_modules is rejected.
func safePackageName(name string) bool {
	if name == "" || strings.ContainsAny(name, `\:`) {
		return false
	}
	parts := strings.Split(name, "/")
	switch len(parts) {
	case 1:
		return safePathSegment(parts[0])
	case 2:
		return strings.HasPrefix(parts[0], "@") && len(parts[0]) > 1 &&
			safePathSegment(parts[0][1:]) && safePathSegment(parts[1])
	default:
		return false
	}
}

func safePathSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	for _, r := range segment {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-' || r == '@':
		default:
			return false
		}
	}
	return true
}

// safeRelativePath accepts a relative patch path that cannot climb out of the
// bundle directory or name a drive/absolute path.
func safeRelativePath(path string) bool {
	path = strings.ReplaceAll(path, "\\", "/")
	if path == "" || strings.HasPrefix(path, "/") || path == ".." {
		return false
	}
	if len(path) >= 2 && path[1] == ':' {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func newAsset(assetType inventory.AssetType, sourceScope, sourceKey string) inventory.Asset {
	return inventory.Asset{
		AssetID:         assetID(assetType, sourceScope, sourceKey),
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

func assetID(assetType inventory.AssetType, sourceScope, sourceKey string) string {
	sum := sha256.Sum256([]byte(productID + "\x00" + string(assetType) + "\x00" + sourceScope + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func dedupeAssets(assets []inventory.Asset) []inventory.Asset {
	index := make(map[string]int, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		key := a.SourceScope + "\x00" + string(a.AssetType) + "\x00" + a.SourceKey
		if i, ok := index[key]; ok {
			if out[i].SourcePath == "" {
				out[i].SourcePath = a.SourcePath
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
		return a.SourceKey < b.SourceKey
	})
}
