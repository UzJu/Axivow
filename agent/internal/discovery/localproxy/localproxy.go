// Package localproxy 解析端点上的本机模型代理路由（当前为 CC Switch）。
//
// 客户端（如 Claude Code）在开启本机代理后，settings 里的模型端点是回环
// 地址（如 http://127.0.0.1:15721），真实上游只记录在代理自身的配置里。
// 本包把“客户端看到的回环地址 → 代理当前使用的真实上游”还原出来，供发现层
// 用上游资产替换回环资产。只读访问代理配置，绝不读取或上报凭证值。
package localproxy

import (
	"context"
	"net/url"
	"strings"
)

// CC Switch 的 app_type。解析器对所有应用一视同仁；调用方按应用决定资产
// 归属的产品。
const (
	// AppClaude 是 Claude Code 在 CC Switch 中的应用标识。
	AppClaude = "claude"
	// AppClaudeDesktop 是 Claude Desktop 的应用标识。它与 Claude Code 共用
	// 代理监听端口，客户端端点路径为 /claude-desktop。
	AppClaudeDesktop = "claude-desktop"
	AppCodex         = "codex"
	AppGemini        = "gemini"
	AppGrokBuild     = "grokbuild"
	AppHermes        = "hermes"
	AppOpenClaw      = "openclaw"
	AppOpenCode      = "opencode"
	AppWorkBuddy     = "workbuddy"
	AppDeepSeekDSH   = "dsh"
	AppPi            = "pi"
	AppMiniMaxCode   = "mcode"
	AppKimiCode      = "kimi"
	AppAntigravity   = "agy"
	AppOhMyPi        = "omp"
	AppCopilot       = "copilot"
	AppCodeBuddy     = "codebuddy"
	AppZCode         = "zcode"
)

// Mode 是本机代理对某个应用的运行模式。
type Mode string

const (
	ModeDirect Mode = "direct"
	ModeProxy  Mode = "proxy"
	ModeStack  Mode = "stack"
)

// Role 是一条路由在该应用实际流量中的角色。Stack 与故障转移可能同时存在
// 多个候选上游，主路由之外的上游以 stack_member / failover 上报；其余已配置
// 但未生效的供应商以 configured 上报。
type Role string

const (
	RolePrimary     Role = "primary"
	RoleStackMember Role = "stack_member"
	RoleFailover    Role = "failover"
	RoleConfigured  Role = "configured"
)

// Route 是一条本机代理路由。Endpoint 是客户端配置中可见的本地代理基地址，
// Upstream 是该路由对应的真实上游基地址。
//
// InUse 表示该供应商当前是否承载该应用流量（direct 模式下也成立）；Configured
// 表示该供应商在代理配置中存在。一个应用会为每个有上游的已配置供应商产出一条
// Route，而 Active() 只对真正经本地代理转发的在用途由成立。
type Route struct {
	App              string
	Mode             Mode
	Attached         bool
	Listen           string
	Endpoint         string
	Upstream         string
	ProviderID       string
	ProviderName     string
	ProviderCategory string
	Role             Role
	InUse            bool
	Configured       bool
	Models           []string
	// UpstreamField 记录真实上游来自 settings_config 的哪个字段，例如
	// env.ANTHROPIC_BASE_URL；仅用于证据元数据，不含字段值以外的配置内容。
	UpstreamField string
	ProxyEnabled  bool
	SourcePath    string
	Provenance    []string
}

// Active 表示该路由当前确实承载应用流量且经过本地代理。只有 Active 路由参与
// 客户端回环端点资产替换；已配置但未生效的供应商仍然上报资产，但不会替换
// 客户端配置。代理退出后配置仍保留 proxy 模式，但客户端文件已写回直连，此时
// attached 为 false，不能把上游算作在用端点。
func (r Route) Active() bool {
	if !r.InUse {
		return false
	}
	if r.Endpoint == "" {
		return false
	}
	if r.Mode != ModeProxy && r.Mode != ModeStack {
		return false
	}
	return r.Attached && r.ProxyEnabled
}

// MatchesEndpoint 判断客户端配置中的端点是否指向这条路由的本地代理地址。
// 回环别名（localhost/127.0.0.1/::1）视为同一主机；路径在归一化尾部斜杠后
// 精确比较。Claude Code 与 Claude Desktop 共用监听端口但路径不同（后者为
// /claude-desktop），因此路径必须参与比较，避免两个应用互相替换。
func (r Route) MatchesEndpoint(endpoint string) bool {
	if !r.Active() {
		return false
	}
	return sameEndpoint(r.Endpoint, endpoint)
}

// MatchesEndpointHost 只比较 scheme、主机与端口，忽略路径。用于没有多个
// 应用共享同一端口的场景（例如 Codex 的 config.toml base_url 路径由客户端
// 决定），避免因客户端拼接路径差异漏掉回环端点替换。
func (r Route) MatchesEndpointHost(endpoint string) bool {
	if !r.Active() {
		return false
	}
	ua, ok := parseBase(r.Endpoint)
	if !ok {
		return false
	}
	ub, ok := parseBase(endpoint)
	if !ok {
		return false
	}
	return ua.scheme == ub.scheme &&
		canonicalHost(ua.host) == canonicalHost(ub.host) &&
		ua.port == ub.port
}

// Coverage 描述代理配置的读取覆盖情况。产品未安装不算缺口（Complete 为 true）；
// 已安装但配置读不出、schema 不认识或路由指向缺失的供应商时 Complete 为 false，
// 避免 Backend 把“没读到”当成“资产已移除”。
type Coverage struct {
	Installed bool
	Complete  bool
	Reason    string
}

// Resolve 只读解析指定 home 下的本机代理路由。没有安装代理时返回空路由与
// Installed=false；解析过程中不返回错误，覆盖缺口通过 Coverage.Reason 表达。
func Resolve(ctx context.Context, home string) ([]Route, Coverage) {
	if ctx == nil {
		ctx = context.Background()
	}
	return resolve(ctx, home)
}

// sameEndpoint 比较两个端点的 scheme、主机、端口与路径。主机比较前做回环
// 别名归一；路径去除尾部斜杠后精确比较（无路径与 "/" 等价）。
func sameEndpoint(a, b string) bool {
	ua, ok := parseBase(a)
	if !ok {
		return false
	}
	ub, ok := parseBase(b)
	if !ok {
		return false
	}
	return ua.scheme == ub.scheme &&
		canonicalHost(ua.host) == canonicalHost(ub.host) &&
		ua.port == ub.port &&
		ua.path == ub.path
}

type baseURL struct {
	scheme string
	host   string
	port   string
	path   string
}

// parseBase 解析端点，补齐 scheme 默认端口，路径去除尾部斜杠。只接受 http/https。
func parseBase(raw string) (baseURL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return baseURL{}, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return baseURL{}, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return baseURL{}, false
	}
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return baseURL{
		scheme: scheme,
		host:   u.Hostname(),
		port:   port,
		path:   strings.TrimRight(u.Path, "/"),
	}, true
}

// canonicalHost 把回环别名归一到 127.0.0.1，其余主机转小写并去掉 IPv6 方括号。
func canonicalHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return "127.0.0.1"
	}
	return host
}

// normalizeBase 把上游地址归一化为 scheme://host[:port]/path，去除 userinfo、
// query、fragment 与尾部斜杠。非 http/https 或缺少主机的值返回空。
func normalizeBase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	u.Scheme = scheme
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String()
}
