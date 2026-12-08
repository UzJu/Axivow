package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/localproxy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// ccSwitchProductByApp 把 CC Switch 的 app_type 映射为 Axivow 资产归属的
// 产品。Claude Code 与 Claude Desktop 已由 claudecode 发现层处理，不在此列。
var ccSwitchProductByApp = map[string]string{
	localproxy.AppCodex:       "codex",
	localproxy.AppGemini:      "gemini-cli",
	localproxy.AppGrokBuild:   "grokbuild",
	localproxy.AppHermes:      "hermes",
	localproxy.AppOpenClaw:    "openclaw",
	localproxy.AppOpenCode:    "opencode",
	localproxy.AppWorkBuddy:   "workbuddy",
	localproxy.AppDeepSeekDSH: "deepseek-harness",
	localproxy.AppPi:          "pi",
	localproxy.AppMiniMaxCode: "minimax-code",
	localproxy.AppKimiCode:    "kimi-code",
	localproxy.AppAntigravity: "antigravity",
	localproxy.AppOhMyPi:      "oh-my-pi",
	localproxy.AppCopilot:     "copilot-cli",
	localproxy.AppCodeBuddy:   "codebuddy",
	localproxy.AppZCode:       "zcode",
}

// ccSwitchHandledApps 由产品自己的发现层处理，发现层不再重复产出。
var ccSwitchHandledApps = map[string]bool{
	localproxy.AppClaude:        true,
	localproxy.AppClaudeDesktop: true,
}

type ccSwitchHomeRoutes struct {
	home     string
	routes   []localproxy.Route
	coverage localproxy.Coverage
}

// mergeCCSwitchDiscovery 把 CC Switch 中所有应用的全部已配置供应商并入对应
// 产品的发现快照。已有产品快照时追加资产；没有适配器的产品创建独立快照。
// 返回更新后的快照和本轮出现的产品集合，供下一轮回收已消失的产品。
func mergeCCSwitchSnapshots(snapshots []inventory.Snapshot, homes []ccSwitchHomeRoutes, previous map[string]bool, now time.Time) ([]inventory.Snapshot, map[string]bool) {
	assetsByProduct := map[string][]inventory.Asset{}
	activeByProduct := map[string][]localproxy.Route{}
	completeByProduct := map[string]bool{}
	current := map[string]bool{}

	for _, home := range homes {
		for _, route := range home.routes {
			if ccSwitchHandledApps[route.App] || route.Upstream == "" {
				continue
			}
			product := ccSwitchProduct(route.App)
			if product == "" {
				continue
			}
			assetsByProduct[product] = append(assetsByProduct[product],
				ccSwitchRouteAsset(product, home.home, route, now))
			current[product] = true
			if route.Active() {
				activeByProduct[product] = append(activeByProduct[product], route)
			}
			if home.coverage.Installed && !home.coverage.Complete {
				completeByProduct[product] = true
			}
		}
	}

	existing := make(map[string]int, len(snapshots))
	for i := range snapshots {
		existing[snapshots[i].AgentProduct] = i
	}

	products := make([]string, 0, len(assetsByProduct))
	for product := range assetsByProduct {
		products = append(products, product)
	}
	sort.Strings(products)

	for _, product := range products {
		index, ok := existing[product]
		if !ok {
			snapshots = append(snapshots, inventory.Snapshot{
				ScanID:       "cc-switch-" + product + "-" + now.Format("20060102T150405"),
				SourceScope:  "cc-switch",
				AgentProduct: product,
				Complete:     true,
				ObservedAt:   now,
			})
			index = len(snapshots) - 1
			existing[product] = index
		}
		snap := &snapshots[index]
		snap.Assets = ccSwitchReplaceLoopback(snap.Assets, activeByProduct[product])
		snap.Assets = ccSwitchAppendAssets(snap.Assets, assetsByProduct[product])
		if completeByProduct[product] {
			snap.Complete = false
		}
	}

	// 没有适配器快照的产品在供应商全部删除后不会再被枚举；补一条完整的空
	// 快照，让 Backend 回收上一轮的观测。已有产品快照时由该快照自行回收。
	seen := make(map[string]bool, len(previous))
	for product := range previous {
		seen[product] = true
	}
	for product := range current {
		seen[product] = true
	}
	for product := range seen {
		if current[product] {
			continue
		}
		if _, ok := existing[product]; ok {
			continue
		}
		snapshots = append(snapshots, inventory.Snapshot{
			ScanID:       "cc-switch-" + product + "-" + now.Format("20060102T150405"),
			SourceScope:  "cc-switch",
			AgentProduct: product,
			Complete:     true,
			ObservedAt:   now,
		})
	}
	return snapshots, current
}

// ccSwitchProduct 返回应用归属的产品；未知应用使用经过字符和长度限制的
// 原始 app_type，避免把本地配置中的任意文本当作产品标识。
func ccSwitchProduct(app string) string {
	if product, ok := ccSwitchProductByApp[app]; ok {
		return product
	}
	app = strings.TrimSpace(app)
	if app == "" {
		return ""
	}
	if len(app) > 64 {
		app = app[:64]
	}
	for _, r := range app {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '.', r == '_':
		default:
			return "cc-switch-other"
		}
	}
	return app
}

// ccSwitchRouteAsset 把一条路由转为模型端点资产。资产只包含固定元数据，
// 不含供应商配置原文或凭据。
func ccSwitchRouteAsset(product, home string, route localproxy.Route, now time.Time) inventory.Asset {
	scope := "cc-switch:" + filepath.ToSlash(filepath.Clean(home))
	keyPart := strings.TrimSpace(route.ProviderID)
	if keyPart == "" {
		keyPart = route.Upstream
	}
	sourceKey := "endpoint:" + route.App + ":upstream:" + keyPart
	assetID := ccSwitchAssetID(product, inventory.AssetModelEndpoint, scope+":"+sourceKey)

	meta := map[string]any{
		"endpoint":      route.Upstream,
		"source":        "cc-switch",
		"route":         "local_proxy",
		"cc_switch_app": route.App,
		"proxy_mode":    string(route.Mode),
		"route_role":    string(route.Role),
		"attached":      route.Attached,
		"in_use":        route.InUse,
		"configured":    route.Configured,
		"proxy_enabled": route.ProxyEnabled,
		"secrets_read":  false,
	}
	if route.UpstreamField != "" {
		meta["config_key"] = "providers.settings_config." + route.UpstreamField
	}
	if route.Endpoint != "" {
		meta["proxy_endpoint"] = route.Endpoint
	}
	if route.Listen != "" {
		meta["proxy_listen"] = route.Listen
	}
	if route.ProviderID != "" {
		meta["provider_id"] = route.ProviderID
	}
	if route.ProviderName != "" {
		meta["provider_label"] = route.ProviderName
	}
	if route.ProviderCategory != "" {
		meta["provider_category"] = route.ProviderCategory
	}
	if len(route.Models) > 0 {
		meta["models"] = route.Models
	}
	if len(route.Provenance) > 0 {
		meta["provenance"] = route.Provenance
	}

	return inventory.Asset{
		AssetID:         assetID,
		AssetType:       inventory.AssetModelEndpoint,
		SourceScope:     scope,
		SourceKey:       sourceKey,
		SourcePath:      route.SourcePath,
		PermissionState: inventory.PermissionObserved,
		AgentProduct:    product,
		ObservedAt:      now,
		Confidence:      1,
		Metadata:        meta,
	}
}

func ccSwitchAssetID(product string, assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte(product + "\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

// ccSwitchReplaceLoopback 删除被 Active 路由命中的回环模型端点资产。只比较
// 主机与端口：不同应用的客户端路径由各自产品决定，不能要求完全一致。
// 只处理固定元数据键，不读取资产正文。
func ccSwitchReplaceLoopback(assets []inventory.Asset, active []localproxy.Route) []inventory.Asset {
	if len(active) == 0 || len(assets) == 0 {
		return assets
	}
	out := assets[:0]
	for _, asset := range assets {
		if asset.AssetType != inventory.AssetModelEndpoint {
			out = append(out, asset)
			continue
		}
		endpoint := ccSwitchAssetEndpoint(asset)
		replaced := false
		for _, route := range active {
			if endpoint != "" && route.MatchesEndpointHost(endpoint) {
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, asset)
		}
	}
	return out
}

// ccSwitchAppendAssets 追加 CC Switch 资产。只对“当前在用”路由按端点去重：
// 产品自己的配置已经报告同一上游时（例如 Codex config.toml），不再重复添加
// 当前供应商。已配置但未在用的供应商即使共用同一上游也必须保留，因为不同
// 供应商可能声明了不同模型。
func ccSwitchAppendAssets(assets []inventory.Asset, extra []inventory.Asset) []inventory.Asset {
	existing := make(map[string]bool, len(assets))
	for _, asset := range assets {
		if endpoint := ccSwitchAssetEndpoint(asset); endpoint != "" {
			existing[endpoint] = true
		}
	}
	for _, asset := range extra {
		endpoint, _ := asset.Metadata["endpoint"].(string)
		inUse, _ := asset.Metadata["in_use"].(bool)
		if inUse && endpoint != "" && existing[endpoint] {
			continue
		}
		assets = append(assets, asset)
	}
	return assets
}

func ccSwitchAssetEndpoint(asset inventory.Asset) string {
	for _, key := range []string{"endpoint", "base_url"} {
		if value, ok := asset.Metadata[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// mergeCCSwitchDiscovery 解析每个 home 的 CC Switch 配置并合并到本轮快照。
func (a *App) mergeCCSwitchDiscovery(ctx context.Context, homes []string, snapshots []inventory.Snapshot) []inventory.Snapshot {
	inputs := make([]ccSwitchHomeRoutes, 0, len(homes))
	for _, home := range homes {
		if ctx.Err() != nil {
			break
		}
		if strings.TrimSpace(home) == "" {
			continue
		}
		routes, coverage := localproxy.Resolve(ctx, home)
		if len(routes) == 0 && !coverage.Installed {
			continue
		}
		inputs = append(inputs, ccSwitchHomeRoutes{home: home, routes: routes, coverage: coverage})
	}
	if len(inputs) == 0 {
		return snapshots
	}

	a.ccSwitchMu.Lock()
	previous := make(map[string]bool, len(a.ccSwitchVirtualProducts))
	for product := range a.ccSwitchVirtualProducts {
		previous[product] = true
	}
	a.ccSwitchMu.Unlock()

	if len(inputs) == 0 {
		// CC Switch 已移除或没有可读配置：上一轮仅由它产生的产品需要一条完整
		// 空快照来回收；已有适配器快照的产品由适配器自行回收。
		if len(previous) == 0 {
			return snapshots
		}
		out, _ := mergeCCSwitchSnapshots(snapshots, nil, previous, time.Now().UTC())
		a.ccSwitchMu.Lock()
		a.ccSwitchVirtualProducts = nil
		a.ccSwitchMu.Unlock()
		return out
	}

	out, current := mergeCCSwitchSnapshots(snapshots, inputs, previous, time.Now().UTC())

	a.ccSwitchMu.Lock()
	a.ccSwitchVirtualProducts = current
	a.ccSwitchMu.Unlock()
	return out
}
