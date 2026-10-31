package claudecode

import (
	"net/url"
	"os"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// knownEndpointEnvs 是允许作为模型端点证据读取的已知环境变量名。
// 只读取这些地址类变量，绝不读取 token、key、secret 等凭证变量。
var knownEndpointEnvs = []string{
	"ANTHROPIC_BASE_URL",
	"ANTHROPIC_API_URL",
	"ANTHROPIC_BEDROCK_BASE_URL",
	"ANTHROPIC_VERTEX_BASE_URL",
}

// discoverProcessEndpoints 只读取已知的第三方端点环境变量名和值作为资产证据。
// 这不属于 Axivow 自身配置读取，也绝不读取凭证变量。
func discoverProcessEndpoints(opts Options) ([]inventory.Asset, bool) {
	lookup := opts.lookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	var assets []inventory.Asset
	for _, name := range knownEndpointEnvs {
		value, ok := lookup(name)
		if !ok {
			continue
		}
		norm := normalizeEndpoint(value)
		if norm == "" {
			continue
		}
		a := newAsset(inventory.AssetModelEndpoint, "process-env", "endpoint:"+name)
		a.AssetID = assetID(inventory.AssetModelEndpoint, "process-env:endpoint:"+name)
		a.Metadata = map[string]any{"env_var": name, "endpoint": norm, "source": "process"}
		assets = append(assets, a)
	}
	return assets, true
}

// isEndpointEnv 判断环境变量是否为模型端点地址（而非凭证）。
func isEndpointEnv(name string) bool {
	upper := strings.ToUpper(name)
	// 凭证类变量即使名称含 URL 也不采集值。
	if strings.Contains(upper, "TOKEN") || strings.Contains(upper, "KEY") ||
		strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASSWORD") {
		return false
	}
	if strings.Contains(upper, "URL") {
		return true
	}
	for _, known := range knownEndpointEnvs {
		if upper == known {
			return true
		}
	}
	return false
}

// normalizeEndpoint 将端点地址归一化为 scheme://host:port/path，去除 query、fragment 与 userinfo。
func normalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
