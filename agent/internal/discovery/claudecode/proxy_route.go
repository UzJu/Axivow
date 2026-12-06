package claudecode

import (
	"context"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/localproxy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// resolveLocalProxyRoutes 解析当前 home 下的本机代理路由（当前为 CC Switch）。
// 测试通过 Options.resolveLocalProxy 注入合成路由；home 为空时不解析。
func resolveLocalProxyRoutes(ctx context.Context, opts Options) ([]localproxy.Route, localproxy.Coverage) {
	if opts.Home == "" {
		return nil, localproxy.Coverage{}
	}
	resolve := opts.resolveLocalProxy
	if resolve == nil {
		resolve = localproxy.Resolve
	}
	return resolve(ctx, opts.Home)
}

// applyLocalProxyRoutes 把客户端可见的本机代理回环端点资产替换为代理配置里的
// 真实上游端点，并为所有带上游的路由（包括已配置但未生效的供应商）产出端点
// 资产。只有 Active 路由参与回环资产替换；代理未安装或没有可上报路由时原样
// 返回 assets。
func applyLocalProxyRoutes(assets []inventory.Asset, routes []localproxy.Route, home string) []inventory.Asset {
	// 只有带上游的路由才能产出端点资产。Active 表示流量确实经本地代理转发，
	// 只有这类路由会替换客户端回环端点；direct 模式或已配置未生效的供应商
	// 仍然上报，但不替换。
	var active, reportable []localproxy.Route
	for _, route := range routes {
		// 本包只负责 Claude Code 与 Claude Desktop；其他应用的供应商由发现层
		// 按各自产品上报。
		if route.App != localproxy.AppClaude && route.App != localproxy.AppClaudeDesktop {
			continue
		}
		if route.Upstream == "" {
			continue
		}
		reportable = append(reportable, route)
		if route.Active() {
			active = append(active, route)
		}
	}
	if len(reportable) == 0 {
		return assets
	}

	out := make([]inventory.Asset, 0, len(assets)+len(reportable))
	for _, a := range assets {
		if !isProxyVisibleEndpointAsset(a) {
			out = append(out, a)
			continue
		}
		endpoint, _ := a.Metadata["endpoint"].(string)
		replaced := false
		for _, route := range active {
			if route.MatchesEndpoint(endpoint) {
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, a)
		}
	}

	scope := scopedScope("cc-switch", home)
	seen := make(map[string]bool, len(reportable))
	for _, route := range reportable {
		upstream := normalizeEndpoint(route.Upstream)
		if upstream == "" {
			continue
		}
		providerID := strings.TrimSpace(route.ProviderID)
		keyPart := providerID
		if keyPart == "" {
			keyPart = upstream
		}
		sourceKey := "endpoint:ANTHROPIC_BASE_URL:upstream:" + keyPart
		if seen[sourceKey] {
			continue
		}
		seen[sourceKey] = true

		a := newAsset(inventory.AssetModelEndpoint, scope, sourceKey)
		a.AssetID = assetID(inventory.AssetModelEndpoint, scope+":"+sourceKey)
		a.SourcePath = route.SourcePath
		meta := map[string]any{
			"endpoint":      upstream,
			"source":        "cc-switch",
			"route":         "local_proxy",
			"proxy_enabled": route.ProxyEnabled,
			"proxy_mode":    string(route.Mode),
			"route_role":    string(route.Role),
			"attached":      route.Attached,
			"in_use":        route.InUse,
			"config_key":    "providers.settings_config.env.ANTHROPIC_BASE_URL",
			"secrets_read":  false,
		}
		if len(route.Models) > 0 {
			meta["models"] = route.Models
		}
		// 客户端配置键按应用区分：Claude Code 通过 ANTHROPIC_BASE_URL 指向代理，
		// Claude Desktop 通过 3p profile 的 inferenceGatewayBaseUrl 指向代理。
		if route.App == localproxy.AppClaude {
			meta["env_var"] = "ANTHROPIC_BASE_URL"
		}
		if route.App == localproxy.AppClaudeDesktop {
			meta["client_config_key"] = "inferenceGatewayBaseUrl"
		}
		if route.Endpoint != "" {
			meta["proxy_endpoint"] = route.Endpoint
		}
		if route.Listen != "" {
			meta["proxy_listen"] = route.Listen
		}
		// 供应商身份字段使用显式键名：provider_id/provider_label/provider_category，
		// 不使用 provider/name，避免 Backend 把端点资产误判为 provider 资产。
		if providerID != "" {
			meta["provider_id"] = providerID
		}
		if route.ProviderName != "" {
			meta["provider_label"] = route.ProviderName
		}
		if route.ProviderCategory != "" {
			meta["provider_category"] = route.ProviderCategory
		}
		if len(route.Provenance) > 0 {
			meta["provenance"] = route.Provenance
		}
		a.Metadata = meta
		out = append(out, a)
	}
	return out
}

// isProxyVisibleEndpointAsset 判断资产是否是客户端配置中可见的模型端点
// （settings/进程环境变量/Claude Desktop 3p profile 来源），这类资产可能只是
// 本机代理的回环地址。settings.model 产生的模型声明不是网络端点，不参与替换。
func isProxyVisibleEndpointAsset(a inventory.Asset) bool {
	if a.AssetType != inventory.AssetModelEndpoint {
		return false
	}
	if kind, _ := a.Metadata["kind"].(string); kind == "model_declaration" {
		return false
	}
	source, _ := a.Metadata["source"].(string)
	return source == "settings" || source == "process" || source == "claude-desktop-3p"
}
