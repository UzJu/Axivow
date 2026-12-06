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
// 真实上游端点，并在没有回环资产（例如 Settings 读不到）时也从代理配置产出
// 上游资产。代理未安装或未启用（没有生效路由）时原样返回 assets。
func applyLocalProxyRoutes(assets []inventory.Asset, routes []localproxy.Route, home string) []inventory.Asset {
	// 只有“有上游且当前生效”的路由才参与替换：代理退出后配置仍保留 proxy
	// 模式，但客户端已写回直连，此时不能把上游算作在用端点。
	active := make([]localproxy.Route, 0, len(routes))
	for _, route := range routes {
		if route.Active() && route.Upstream != "" {
			active = append(active, route)
		}
	}
	if len(active) == 0 {
		return assets
	}

	out := make([]inventory.Asset, 0, len(assets)+len(active))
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
	seen := make(map[string]bool, len(active))
	for _, route := range active {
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
			"env_var":       "ANTHROPIC_BASE_URL",
			"source":        "cc-switch",
			"route":         "local_proxy",
			"proxy_enabled": true,
			"proxy_mode":    string(route.Mode),
			"route_role":    string(route.Role),
			"attached":      true,
			"config_key":    "providers.settings_config.env.ANTHROPIC_BASE_URL",
			"secrets_read":  false,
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
// （settings/进程环境变量来源），这类资产可能只是本机代理的回环地址。
// settings.model 产生的模型声明不是网络端点，不参与替换。
func isProxyVisibleEndpointAsset(a inventory.Asset) bool {
	if a.AssetType != inventory.AssetModelEndpoint {
		return false
	}
	if kind, _ := a.Metadata["kind"].(string); kind == "model_declaration" {
		return false
	}
	source, _ := a.Metadata["source"].(string)
	return source == "settings" || source == "process"
}
