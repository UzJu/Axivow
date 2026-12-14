package app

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
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/discovery"
	"github.com/UzJu/Axivow/agent/internal/discovery/mcpinventory"
	"github.com/UzJu/Axivow/agent/internal/discovery/mcptools"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/internal/inventorywire"
)

// projectScanMu allows at most one filesystem project scan at a time. A walk
// can block inside a protected or slow directory even after its deadline, so a
// timed-out scan keeps the lock until it returns and later runs skip instead of
// leaking another blocked goroutine.
var projectScanMu sync.Mutex

// discoveryLoop scans every registered product and uploads snapshots. Every
// pass takes the daemon ctx so shutdown cancels in-flight Skill uploads and
// retry backoff instead of waiting for an unreachable Backend.
func (a *App) discoveryLoop(ctx context.Context, client *transport.Client) {
	a.runDiscovery(ctx, client)
	ticker := time.NewTicker(time.Duration(a.config.Runtime.DiscoveryIntervalSeconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.runDiscovery(ctx, client)
		case <-a.scanNow:
			a.logger.Info("收到立即扫描命令，开始资产发现")
			a.runDiscovery(ctx, client)
		}
	}
}

// discoveryHomes returns the daemon's own home plus every user home from
// DiscoveryHomes (explicit user_homes_glob, else the platform default when
// enumeration is enabled). The machine service runs as root/SYSTEM, so it must
// enumerate user homes explicitly; it never guesses from cwd. Shared, Guest,
// hidden, system-account and non-directory entries are skipped so a glob such
// as /Users/* only yields real per-user homes.
func (a *App) discoveryHomes() []string {
	homes := DiscoveryHomes(&a.config)
	if a.config.Discovery.UserHomesGlob != "" {
		if _, err := filepath.Glob(a.config.Discovery.UserHomesGlob); err != nil {
			a.logger.Warn("discovery.user_homes_glob 无效", "glob", a.config.Discovery.UserHomesGlob, "error", err)
		}
	}
	return homes
}

// DiscoveryHomes returns the daemon's own home plus every user home matched by
// discovery.user_homes_glob, or by the platform default glob when the glob is
// empty and discovery.enumerate_user_homes is enabled. It is shared by
// discovery and the per-user hook installer so both cover the same users.
func DiscoveryHomes(cfg *config.Config) []string {
	seen := map[string]bool{}
	var homes []string
	add := func(dir string) {
		if dir == "" || seen[dir] || !isScannableHomeDir(dir) {
			return
		}
		seen[dir] = true
		homes = append(homes, dir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	if cfg != nil {
		if glob := cfg.Discovery.EffectiveUserHomesGlob(runtime.GOOS); glob != "" {
			matches, err := filepath.Glob(glob)
			if err == nil {
				for _, m := range matches {
					add(m)
				}
			}
		}
	}
	sort.Strings(homes)
	return homes
}

// scannableHomeName reports whether a directory basename names a real per-user
// home. Shared/Guest pseudo-homes (macOS), hidden entries, relative or root
// names, Windows pseudo profiles and macOS/BSD system accounts (leading
// underscore, for example _mbsetupuser) are not scannable homes. The
// system-account rule is shared with capability probing via isPseudoUserHome so
// discovery and probing cover the same users.
func scannableHomeName(base string) bool {
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return false
	}
	if strings.HasPrefix(base, ".") {
		return false
	}
	if strings.EqualFold(base, "Shared") || strings.EqualFold(base, "Guest") {
		return false
	}
	return !isPseudoUserHome(base)
}

// isScannableHomeDir combines the name rule with an existence/directory check.
func isScannableHomeDir(dir string) bool {
	if !scannableHomeName(filepath.Base(filepath.Clean(dir))) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// discoverySnapshots builds one snapshot per registered product, scanning every
// home. Completion is tracked per product, and both asset IDs and dedupe keys
// carry the product so shared directories never merge across products.
func (a *App) discoverySnapshots(ctx context.Context, homes []string) []inventory.Snapshot {
	now := time.Now().UTC()
	baseWorkspaces := a.discoveryWorkspacesContext(ctx, homes)
	allWorkspaces := append([]string{}, baseWorkspaces...)
	snapshots := make([]inventory.Snapshot, 0, len(a.adapterList())+1)
	for _, agentAdapter := range a.adapterList() {
		if ctx.Err() != nil {
			return snapshots
		}
		product := agentAdapter.Descriptor().ID
		workspaces := baseWorkspaces
		if provider, ok := agentAdapter.(integration.ProjectRootsProvider); ok {
			extra := make([]string, 0)
			for _, home := range homes {
				for _, root := range provider.ProjectRoots(home) {
					// A product may record the home itself as a project; it is
					// already covered by the home scope.
					if isHomeDir(filepath.Clean(root), homes) {
						continue
					}
					extra = append(extra, root)
				}
			}
			workspaces = mergeWorkspaceRoots(baseWorkspaces, extra)
			allWorkspaces = mergeWorkspaceRoots(allWorkspaces, workspaces)
		}
		snap := inventory.Snapshot{
			ScanID:       string(product) + "-" + now.Format("20060102T150405"),
			SourceScope:  string(product),
			AgentProduct: string(product),
			Complete:     true,
			ObservedAt:   now,
		}
		scopeMetaByKey := map[string]*scopeMeta{}
		var productScopes []inventory.ScopeResult
		for _, home := range homes {
			if ctx.Err() != nil {
				snap.Complete = false
				break
			}
			found := agentAdapter.Discover(ctx, home, workspaces)
			mcpinventory.Collect(ctx, home, &found)
			if !found.Complete {
				snap.Complete = false
			}
			snap.Assets = append(snap.Assets, found.Assets...)
			productScopes = append(productScopes, found.Scopes...)
			addScope(scopeMetaByKey, "home:"+filepath.Clean(home), "home", home, found.Complete)
			for _, workspace := range workspaces {
				addScope(scopeMetaByKey, "project:"+filepath.Clean(workspace), "project", workspace, found.Complete)
			}
		}
		var mcpToolScope *inventory.ScopeResult
		if string(product) == mcptools.ProductID {
			result, baselinePath := a.collectMCPToolAssets(&snap, now)
			if result.Incomplete {
				// 基线读取/解析失败时保守处理：不据此推断任何资产移除。
				snap.Complete = false
			}
			scope := result.ScopeResult(baselinePath)
			mcpToolScope = &scope
		}
		for i := range snap.Assets {
			item := &snap.Assets[i]
			if item.AgentProduct == "" {
				item.AgentProduct = string(product)
			}
			if item.AssetType == inventory.AssetAgent && item.Metadata["canonical_install_path"] == nil && filepath.IsAbs(item.SourcePath) {
				if path, err := filepath.EvalSymlinks(item.SourcePath); err == nil {
					if item.Metadata == nil {
						item.Metadata = make(map[string]any)
					}
					item.Metadata["canonical_install_path"] = path
				}
			}
		}
		if product == "deepseek-harness" || product == "antigravity" {
			found := map[string]bool{}
			for _, item := range snap.Assets {
				if surface, ok := item.Metadata["surface"].(string); ok && item.AssetType == inventory.AssetAgent &&
					item.PermissionState == inventory.PermissionObserved && item.Metadata["install_evidence"] == true {
					found[surface] = true
				}
			}
			assets := snap.Assets[:0]
			missing := map[string]bool{}
			for _, item := range snap.Assets {
				surface, _ := item.Metadata["surface"].(string)
				if item.AssetType == inventory.AssetAgent && item.PermissionState == inventory.PermissionNotFound &&
					strings.HasSuffix(item.SourceKey, ":missing") {
					if found[surface] || missing[surface] {
						continue
					}
					missing[surface] = true
					if a.installationID != "" {
						sum := sha256.Sum256([]byte(a.installationID + "\x00" + item.SourceKey))
						item.AssetID = hex.EncodeToString(sum[:16])
					}
				}
				assets = append(assets, item)
			}
			snap.Assets = assets
		}
		snap.Assets = dedupeAssetIDs(snap.Assets)
		snap.Scopes = mergeScopeResults(buildScopeResults(scopeMetaByKey, snap.Assets), productScopes...)
		if mcpToolScope != nil {
			snap.Scopes = append(snap.Scopes, *mcpToolScope)
		}
		snapshots = append(snapshots, snap)
	}
	if ctx.Err() == nil {
		snapshots = append(snapshots, sharedWorkspaceSnapshot(ctx, allWorkspaces, now))
	}
	// CC Switch 的模型端点按应用归属到各产品快照；没有适配器的产品（例如
	// Gemini、Grok）创建独立快照，确保所有已配置供应商都能上报。
	return a.mergeCCSwitchDiscovery(ctx, homes, snapshots)
}

// collectMCPToolAssets 把端点 tool.describe 基线转换为 mcp_tool 资产并加入
// claude-code 快照。基线由 Mods 被动观测生成；本函数不执行 MCP server，也不
// 主动调用 tools/list。缺少基线或工具未加载时不伪造资产，只在 server 资产
// metadata 与返回结果中标注 coverage=not_observed。
func (a *App) collectMCPToolAssets(snap *inventory.Snapshot, now time.Time) (mcptools.Result, string) {
	baselinePath := a.mcpToolBaselinePath()
	result := mcptools.Collect(mcptools.Options{
		BaselinePath: baselinePath,
		Servers:      mcpServerRefs(snap.Assets),
		Now:          now,
	})
	snap.Assets = append(snap.Assets, result.Assets...)
	markMCPServerToolCoverage(snap.Assets, result)
	return result, baselinePath
}

// mcpToolBaselinePath 返回端点 MCP 工具描述基线路径；spool 目录不可用时为空。
func (a *App) mcpToolBaselinePath() string {
	dir := a.modsBaselineDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, mcptools.BaselineFileName)
}

// mcpServerRefs 从 Claude MCP 配置发现的 server 资产构造关联引用。
func mcpServerRefs(assets []inventory.Asset) []mcptools.ServerRef {
	var refs []mcptools.ServerRef
	for _, asset := range assets {
		if asset.AssetType != inventory.AssetMCPServer || asset.AssetID == "" {
			continue
		}
		name, _ := asset.Metadata["name"].(string)
		if name == "" {
			continue
		}
		refs = append(refs, mcptools.ServerRef{Name: name, AssetID: asset.AssetID})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Name != refs[j].Name {
			return refs[i].Name < refs[j].Name
		}
		return refs[i].AssetID < refs[j].AssetID
	})
	return refs
}

// markMCPServerToolCoverage 在每个 MCP server 资产上记录工具观测数量。没有
// 工具记录的 server 标记 not_observed，避免把“未加载/未描述”当成“没有工具”。
func markMCPServerToolCoverage(assets []inventory.Asset, result mcptools.Result) {
	observed := make(map[string]int, len(result.Assets))
	for _, asset := range result.Assets {
		server, _ := asset.Metadata["server"].(string)
		if server != "" {
			observed[server]++
		}
	}
	for i := range assets {
		if assets[i].AssetType != inventory.AssetMCPServer {
			continue
		}
		if assets[i].Metadata["mcp_tools_coverage"] == "listed" {
			continue
		}
		name, _ := assets[i].Metadata["name"].(string)
		if name == "" {
			continue
		}
		if assets[i].Metadata == nil {
			assets[i].Metadata = make(map[string]any)
		}
		count := observed[name]
		assets[i].Metadata["mcp_tools_observed"] = count
		if count > 0 {
			assets[i].Metadata["mcp_tools_coverage"] = mcptools.CoverageObserved
			delete(assets[i].Metadata, "mcp_tools_reason")
			continue
		}
		assets[i].Metadata["mcp_tools_coverage"] = mcptools.CoverageNotObserved
		if result.Incomplete {
			assets[i].Metadata["mcp_tools_reason"] = "MCP 工具描述基线不可用，未观测到该 server 的工具；不判定工具不存在"
		} else {
			assets[i].Metadata["mcp_tools_reason"] = "未观测到该 server 的工具描述（未加载或未通过 Mods 描述）；不判定工具不存在"
		}
	}
}

type scopeMeta struct {
	key      string
	kind     string
	path     string
	complete bool
}

func addScope(scopes map[string]*scopeMeta, key, kind, path string, complete bool) {
	if existing, ok := scopes[key]; ok {
		existing.complete = existing.complete && complete
		return
	}
	scopes[key] = &scopeMeta{key: key, kind: kind, path: filepath.Clean(path), complete: complete}
}

func buildScopeResults(scopes map[string]*scopeMeta, assets []inventory.Asset) []inventory.ScopeResult {
	out := make([]inventory.ScopeResult, 0, len(scopes))
	for _, meta := range scopes {
		result := inventory.ScopeResult{
			ScopeKey:   meta.key,
			Kind:       meta.kind,
			Path:       meta.path,
			Complete:   meta.complete,
			AssetCount: countScopeAssets(assets, meta.path, meta.kind == "project"),
		}
		if !meta.complete {
			result.Reason = scopeReason(assets, result)
		}
		out = append(out, result)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// scopeReason 把一个不完整 scope 的原因定位到具体来源。只统计该 scope 路径下
// 权限不足/不支持的资产，最多列 3 条，避免把整份快照变成日志。
func scopeReason(assets []inventory.Asset, scope inventory.ScopeResult) string {
	if scope.Complete {
		return ""
	}
	root := filepath.Clean(scope.Path)
	prefix := root + string(filepath.Separator)
	var parts []string
	for _, asset := range assets {
		if asset.PermissionState == "" || asset.PermissionState == inventory.PermissionObserved {
			continue
		}
		path := filepath.Clean(asset.SourcePath)
		if path == "." || path == "" || (path != root && !strings.HasPrefix(path, prefix)) {
			continue
		}
		parts = append(parts, string(asset.PermissionState)+" "+path)
		if len(parts) == 3 {
			break
		}
	}
	if len(parts) == 0 {
		return "来源不完整：部分文件读取失败或格式不支持，未产出可定位条目"
	}
	return "不可读来源：" + strings.Join(parts, "；")
}

// mergeScopeResults 合并 app 层构造的 home/project scope 与产品自带的 scope。
// 同名 scope 以产品上报为准：产品更清楚自己的表面是否完整。
func mergeScopeResults(base []inventory.ScopeResult, extra ...inventory.ScopeResult) []inventory.ScopeResult {
	byKey := make(map[string]inventory.ScopeResult, len(base)+len(extra))
	order := make([]string, 0, len(base)+len(extra))
	add := func(scope inventory.ScopeResult) {
		if scope.ScopeKey == "" {
			return
		}
		if _, ok := byKey[scope.ScopeKey]; !ok {
			order = append(order, scope.ScopeKey)
		}
		byKey[scope.ScopeKey] = scope
	}
	for _, scope := range base {
		add(scope)
	}
	for _, scope := range extra {
		add(scope)
	}
	out := make([]inventory.ScopeResult, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}

// countScopeAssets attributes assets to a home or project root. Home counts
// only user-level scopes (`...:<home>`); project counts workspace scopes and
// source files under the workspace.
func countScopeAssets(assets []inventory.Asset, root string, project bool) int {
	root = filepath.Clean(root)
	prefix := root + string(filepath.Separator)
	count := 0
	for _, asset := range assets {
		scope := filepath.Clean(asset.SourceScope)
		if strings.HasSuffix(scope, ":"+root) {
			count++
			continue
		}
		if project && asset.SourcePath != "" {
			path := filepath.Clean(asset.SourcePath)
			if path == root || strings.HasPrefix(path, prefix) {
				count++
			}
		}
	}
	return count
}

// discoveryWorkspaces merges configured workspace roots with project folders
// found by a bounded scan for .claude/.agents/.mcp.json. Homes are excluded:
// user-level configuration is already scanned as the home itself, and adding it
// as a project would duplicate assets under a project scope.
func (a *App) discoveryWorkspaces(homes []string) []string {
	return a.discoveryWorkspacesContext(context.Background(), homes)
}

// discoveryWorkspacesContext is discoveryWorkspaces bound to the caller's ctx
// so the bounded project walk gives up promptly during shutdown.
func (a *App) discoveryWorkspacesContext(ctx context.Context, homes []string) []string {
	roots := append([]string{}, a.config.Discovery.WorkspaceRoots...)
	roots = append(roots, homes...)
	depth := 0
	if a.config.Discovery.ProjectScanDepth != nil {
		depth = *a.config.Discovery.ProjectScanDepth
	}
	scanned := a.scanProjectWorkspaces(ctx, roots, discovery.ProjectScanOptions{
		Depth:   depth,
		MaxDirs: a.config.Discovery.ProjectScanMaxDirs,
		Timeout: 10 * time.Second,
	})
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		path = filepath.Clean(path)
		if path == "" || seen[path] || isHomeDir(path, homes) {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	for _, root := range a.config.Discovery.WorkspaceRoots {
		add(root)
	}
	for _, root := range scanned {
		add(root)
	}
	sort.Strings(out)
	return out
}

// scanProjectWorkspaces runs the bounded filesystem walk without letting a
// blocked directory syscall stall product discovery. A timed-out walk keeps the
// mutex until it returns, so later ticks skip rather than spawning more scans.
// Cancellation returns immediately; the walk keeps the mutex only until it
// finishes on its own, and process shutdown does not wait for it here.
func (a *App) scanProjectWorkspaces(ctx context.Context, roots []string, opts discovery.ProjectScanOptions) []string {
	if opts.Depth <= 0 || len(roots) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !projectScanMu.TryLock() {
		a.logger.Warn("项目工作区扫描仍在进行，跳过本次扫描")
		return nil
	}
	done := make(chan []string, 1)
	go func() {
		defer projectScanMu.Unlock()
		done <- discovery.ScanProjectWorkspaces(roots, opts)
	}()
	wait := opts.Timeout
	if wait <= 0 {
		wait = 10 * time.Second
	}
	timer := time.NewTimer(wait + time.Second)
	defer timer.Stop()
	select {
	case found := <-done:
		return found
	case <-ctx.Done():
		a.logger.Warn("项目工作区扫描被取消，先继续产品发现")
		return nil
	case <-timer.C:
		a.logger.Warn("项目工作区扫描超时，先继续产品发现", "roots", len(roots))
		return nil
	}
}

func isHomeDir(path string, homes []string) bool {
	for _, home := range homes {
		if filepath.Clean(home) == path {
			return true
		}
	}
	return false
}

// mergeWorkspaceRoots unions configured/scanned roots with product-recorded
// project directories, dropping duplicates before scanning.
func mergeWorkspaceRoots(base, extra []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, root := range append(append([]string{}, base...), extra...) {
		root = filepath.Clean(root)
		if root == "" || root == "." || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, root)
	}
	sort.Strings(out)
	return out
}

func (a *App) runDiscovery(ctx context.Context, client *transport.Client, opts ...skillUploadOptions) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	homes := a.discoveryHomes()
	if len(homes) == 0 {
		a.logger.Warn("没有可扫描的用户主目录，跳过发现")
		return
	}
	for _, snap := range a.discoverySnapshots(ctx, homes) {
		if ctx.Err() != nil {
			return
		}
		// 先用本次成功构建的快照更新 Skill 名称索引，事件转换才能把运行时
		// Skill 调用关联到已发现的资产。部分失败（complete=false）的扫描不
		// 清空已有索引，避免因临时读失败丢失已知关联。
		a.updateAssetIndex(snap)
		if client != nil {
			uploaded := a.uploadSkillArchives(ctx, snap.Assets, opts...)
			if ctx.Err() != nil {
				return
			}
			protoSnap := toProtoSnapshot(snap)
			a.rememberSnapshot(protoSnap)
			client.SendAssetSnapshot(protoSnap)
			a.logger.Info("已完成资产发现并上报", "product", snap.AgentProduct, "homes", len(homes), "assets", len(snap.Assets), "skills_uploaded", uploaded)
			continue
		}
		path := filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "assets-snapshot-"+snap.AgentProduct+".json")
		data, err := json.MarshalIndent(snap, "", "  ")
		if err != nil {
			a.logger.Warn("序列化离线资产快照失败", "product", snap.AgentProduct, "error", err)
			continue
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			a.logger.Warn("写入离线资产快照失败", "path", path, "error", err)
			continue
		}
		a.logger.Info("离线资产快照已写入", "path", path, "product", snap.AgentProduct, "homes", len(homes), "assets", len(snap.Assets))
	}
	// 每轮发现后比较能力指纹，变化才中途重报（首次上报由 app.Run 负责）。
	a.reportCapabilities(client)
	// 出口策略在连接建立时下发，早于第一轮发现；只在上报策略应用时发送
	// EgressReport 会让控制台在每次 Agent 重启后长期停留在"未上报"。发现完成
	// 后补发一次，让新发现的地址立即带上执行与探测证据（离线模式由
	// sendEgressReport 自行跳过）。
	a.sendEgressReport()
}

// updateAssetIndex replaces one product's Skill-name index from a completed
// snapshot. Partial snapshots (complete=false) may be missing assets only
// because a source was unreadable, so they must not clear known entries.
func (a *App) updateAssetIndex(snap inventory.Snapshot) {
	if !snap.Complete || a.assetIndex == nil {
		return
	}
	a.assetIndex.replaceProductAssets(snap.AgentProduct, snap.Assets)
}

// uploadSkillArchives archives and uploads each discovered Skill, replacing the
// asset's content hash with the archive hash so backend assessment can locate
// the stored content. Unchanged Skill directories are skipped using the local
// fingerprint cache (skill-upload-cache.json); failures stay pending_upload for
// the next scan and are never recorded as confirmed.
func (a *App) uploadSkillArchives(ctx context.Context, assets []inventory.Asset, opts ...skillUploadOptions) int {
	opt := skillUploadOptions{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	uploader := opt.uploader
	if uploader == nil {
		uploader = a.defaultUploader()
	}
	cache := opt.cache
	saveCache := false
	if cache == nil {
		path := a.skillUploadCachePath()
		if path == "" {
			return a.uploadSkillArchivesUncached(ctx, assets, uploader)
		}
		loaded, err := loadSkillUploadCache(path, maintenanceSkillUploadMaxEntries)
		if err != nil {
			a.logger.Warn("加载 Skill 上传缓存失败，本轮全量上传", "error", err)
			return a.uploadSkillArchivesUncached(ctx, assets, uploader)
		}
		cache = loaded
		saveCache = true
	}
	uploaded := a.uploadSkillArchivesCached(ctx, assets, uploader, cache)
	// 取消时不写盘：退出路径不再做额外 IO，缓存留待下一轮重建。
	if saveCache && ctx.Err() == nil {
		if err := cache.Save(); err != nil {
			a.logger.Warn("保存 Skill 上传缓存失败", "error", err)
		}
	}
	return uploaded
}

// dedupeAssetIDs keeps the first occurrence of each (product, AssetID). Empty
// IDs are kept because the discovery layer should always set one; dropping them
// here would hide a bug instead of surfacing it. The product is part of the key
// so shared directories (for example ~/.agents) never merge across products.
func dedupeAssetIDs(assets []inventory.Asset) []inventory.Asset {
	seen := make(map[string]bool, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		if a.AssetID != "" {
			key := a.AgentProduct + "\x00" + a.AssetID
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, a)
	}
	return out
}

func toProtoSnapshot(snap inventory.Snapshot) *agentv1.AssetSnapshot {
	out := &agentv1.AssetSnapshot{
		ScanId:             snap.ScanID,
		SourceScope:        snap.SourceScope,
		AgentProduct:       snap.AgentProduct,
		Complete:           snap.Complete,
		ObservedAtUnixNano: snap.ObservedAt.UnixNano(),
	}
	rejectedScopes := map[string]bool{}
	reject := func(scope string) {
		out.Complete = false
		if inventorywire.ValidText(scope) {
			rejectedScopes[scope] = true
		}
	}
	for _, item := range snap.Assets {
		if !inventorywire.ValidText(item.AssetID, string(item.AssetType), item.SourceScope, item.SourceKey,
			item.SourcePath, item.SourceHash, item.ContentHash, item.Version, item.AgentProduct,
			item.ProductVersion, item.AdapterVersion) {
			reject(item.SourceScope)
			continue
		}
		if _, err := inventorywire.MetadataJSON(item.Metadata); err != nil {
			reject(item.SourceScope)
			continue
		}
		meta := metadataStruct(item.Metadata)
		// Version is the asset's own content/source-derived version. The AI
		// product version travels separately in ProductVersion; conflating them
		// made install assets look like versioned content.
		version := item.Version
		out.Items = append(out.Items, &agentv1.AssetItem{
			AssetId:            item.AssetID,
			AssetType:          assetTypeProto(item.AssetType),
			Version:            version,
			ContentHash:        item.ContentHash,
			ContentState:       contentStateProto(item.ContentState),
			SourceScope:        item.SourceScope,
			SourcePath:         item.SourcePath,
			SourceKey:          item.SourceKey,
			SourceHash:         item.SourceHash,
			PermissionState:    permissionStateProto(item.PermissionState),
			Confidence:         float32(item.Confidence),
			AgentProduct:       item.AgentProduct,
			ProductVersion:     item.ProductVersion,
			AdapterVersion:     item.AdapterVersion,
			Metadata:           meta,
			ObservedAtUnixNano: item.ObservedAt.UnixNano(),
		})
	}
	for _, scope := range snap.Scopes {
		if !inventorywire.ValidText(scope.ScopeKey, scope.Kind, scope.Path, scope.Reason) {
			out.Complete = false
			continue
		}
		if rejectedScopes[scope.ScopeKey] {
			scope.Complete = false
			scope.Reason = "invalid_asset_text"
			delete(rejectedScopes, scope.ScopeKey)
		}
		out.Scopes = append(out.Scopes, &agentv1.ScanScope{
			ScopeKey:   scope.ScopeKey,
			Kind:       scope.Kind,
			Path:       scope.Path,
			Complete:   scope.Complete,
			AssetCount: int64(scope.AssetCount),
			Reason:     scope.Reason,
			Outcome:    scopeOutcomeProto(scope.Outcome, scope.Complete),
		})
	}
	for scope := range rejectedScopes {
		if scope != "" {
			out.Scopes = append(out.Scopes, &agentv1.ScanScope{ScopeKey: scope, Kind: "inventory", Reason: "invalid_asset_text"})
		}
	}
	return out
}

func scopeOutcomeProto(outcome inventory.ScopeOutcome, complete bool) agentv1.ScanScopeOutcome {
	switch outcome {
	case inventory.ScopeOutcomeComplete:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE
	case inventory.ScopeOutcomePartial:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL
	case inventory.ScopeOutcomeUnsupported:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED
	case inventory.ScopeOutcomeNotApplicable:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE
	}
	// Older reporters leave Outcome empty; derive it from Complete.
	if complete {
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE
	}
	return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL
}

func assetTypeProto(t inventory.AssetType) agentv1.AssetType {
	switch t {
	case inventory.AssetSkill:
		return agentv1.AssetType_ASSET_TYPE_SKILL
	case inventory.AssetMCPServer:
		return agentv1.AssetType_ASSET_TYPE_MCP_SERVER
	case inventory.AssetPlugin:
		return agentv1.AssetType_ASSET_TYPE_PLUGIN
	case inventory.AssetPrompt:
		return agentv1.AssetType_ASSET_TYPE_PROMPT
	case inventory.AssetModelEndpoint:
		return agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT
	case inventory.AssetHook:
		return agentv1.AssetType_ASSET_TYPE_HOOK
	case inventory.AssetMCPTool:
		return agentv1.AssetType_ASSET_TYPE_MCP_TOOL
	default:
		return agentv1.AssetType_ASSET_TYPE_AGENT
	}
}

func contentStateProto(s string) agentv1.AssetContentState {
	switch s {
	case "pending_upload":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_PENDING_UPLOAD
	case "uploaded":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_UPLOADED
	case "scanning":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNING
	case "scanned":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNED
	case "failed":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_FAILED
	case "too_large":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_TOO_LARGE
	default:
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_UNSPECIFIED
	}
}

func permissionStateProto(s inventory.PermissionState) agentv1.PermissionState {
	switch s {
	case inventory.PermissionDenied:
		return agentv1.PermissionState_PERMISSION_STATE_PERMISSION_DENIED
	case inventory.PermissionNotFound:
		return agentv1.PermissionState_PERMISSION_STATE_NOT_FOUND
	case inventory.PermissionUnsupported:
		return agentv1.PermissionState_PERMISSION_STATE_UNSUPPORTED
	default:
		return agentv1.PermissionState_PERMISSION_STATE_OBSERVED
	}
}
