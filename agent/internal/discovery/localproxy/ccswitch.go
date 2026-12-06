package localproxy

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CC Switch v4 的存储固定在 <home>/.cc-switch 下：
//   - live-state.json 记录模式、attached 与主路由供应商；
//   - settings.json    记录客户端侧主机覆盖与直连供应商；
//   - cc-switch.db     记录供应商上游与代理监听配置。
//
// v3（≤3.7）只有 config.json，没有本机代理路由。
const ccSwitchDirName = ".cc-switch"

// Coverage 缺口原因。只用固定值表达，不拼接配置内容。
const (
	ccReasonDBUnreadable      = "db_unreadable"
	ccReasonSchemaUnsupported = "schema_unsupported"
	ccReasonLiveStateInvalid  = "live_state_invalid"
	ccReasonSettingsInvalid   = "settings_invalid"
	ccReasonDynamicPort       = "dynamic_port"
	ccReasonProviderMissing   = "provider_missing"
	ccReasonUpstreamMissing   = "upstream_missing"
	ccReasonStackPartial      = "stack_partial"
)

// ccReasonPriority 决定多个缺口同时存在时上报哪一个（数字越小越优先）。
var ccReasonPriority = map[string]int{
	ccReasonDBUnreadable:      1,
	ccReasonSchemaUnsupported: 2,
	ccReasonLiveStateInvalid:  3,
	ccReasonSettingsInvalid:   4,
	ccReasonDynamicPort:       5,
	ccReasonProviderMissing:   6,
	ccReasonUpstreamMissing:   7,
	ccReasonStackPartial:      8,
}

// ccGaps 汇总解析过程中的覆盖缺口。
type ccGaps struct {
	reason string
}

func (g *ccGaps) mark(reason string) {
	if g.reason == "" || ccReasonPriority[reason] < ccReasonPriority[g.reason] {
		g.reason = reason
	}
}

func (g *ccGaps) coverage() Coverage {
	return Coverage{Installed: true, Complete: g.reason == "", Reason: g.reason}
}

// ccAppInput 是待解析应用的输入：live-state 状态与 settings 中的直连供应商指针。
type ccAppInput struct {
	app             string
	live            ccLiveApp
	currentProvider string
}

// resolve 实现 Resolve。只读取 CC Switch 的 Claude Code 与 Claude Desktop 相关
// 配置，任何失败都通过 Coverage.Reason 表达，不返回错误。两个应用共用代理进程
// 与监听端口，但各自维护模式、供应商与客户端端点路径。无论是否经过本机代理，
// 数据库中的全部已配置供应商都会上报，只有当前供应商标记 InUse。
func resolve(ctx context.Context, home string) ([]Route, Coverage) {
	home = strings.TrimSpace(home)
	if home == "" {
		return nil, Coverage{Complete: true}
	}

	dir := filepath.Join(home, ccSwitchDirName)
	livePath := filepath.Join(dir, "live-state.json")
	settingsPath := filepath.Join(dir, "settings.json")
	legacyPath := filepath.Join(dir, "config.json")
	dbPath := filepath.Join(dir, "cc-switch.db")

	if !ccFileExists(livePath) && !ccFileExists(settingsPath) &&
		!ccFileExists(legacyPath) && !ccFileExists(dbPath) {
		return nil, Coverage{Complete: true}
	}

	gaps := &ccGaps{}

	// live-state 决定每个应用的模式、attached 与主路由供应商。无法解析时不能
	// 可靠判断是否处于代理模式，因此不产生路由，只上报缺口。
	state, statePresent, stateErr := readCCLiveState(livePath)
	if statePresent && stateErr != nil {
		gaps.mark(ccReasonLiveStateInvalid)
		return nil, gaps.coverage()
	}

	// settings 提供客户端侧主机覆盖与各应用的直连供应商。解析失败只影响这两项，
	// 仍按监听地址与 is_current 继续，但覆盖标记为不完整。
	settings, settingsPresent, settingsErr := readCCSettings(settingsPath)
	if settingsPresent && settingsErr != nil {
		gaps.mark(ccReasonSettingsInvalid)
		settings = ccSettings{}
	}

	inputs := []ccAppInput{
		{app: AppClaude, live: state.claude, currentProvider: settings.currentProviderClaude},
		{app: AppClaudeDesktop, live: state.desktop, currentProvider: settings.currentProviderClaudeDesktop},
	}

	hasActive := false
	for _, in := range inputs {
		if in.live.mode == ModeProxy || in.live.mode == ModeStack {
			hasActive = true
			break
		}
	}

	if !ccFileExists(dbPath) {
		// 没有数据库就没有可上报的已配置供应商。代理模式下这意味着无法还原
		// 客户端回环端点，属于覆盖缺口；直连模式只是没有资产。
		if hasActive {
			gaps.mark(ccReasonProviderMissing)
		}
		return nil, gaps.coverage()
	}

	// 两个应用都查询全部供应商行；stack 成员与故障转移按各自 app_type 解析。
	queries := make([]ccAppQuery, 0, len(inputs))
	memberUnparsed := make(map[string]bool, len(inputs))
	for _, in := range inputs {
		members, unparsed := ccStackMembers(in.live.stack)
		memberUnparsed[in.app] = unparsed
		queries = append(queries, ccAppQuery{
			app:             in.app,
			proxyRoute:      in.live.proxyRoute,
			currentProvider: in.currentProvider,
			stackEnabled:    in.live.stack != nil && in.live.stack.enabled,
			stackMembers:    members,
		})
	}

	db, dbErr := readCCDB(ctx, dbPath, queries)
	if dbErr != nil {
		gaps.mark(ccReasonDBUnreadable)
		return nil, gaps.coverage()
	}
	if !db.schemaOK {
		gaps.mark(ccReasonSchemaUnsupported)
		return nil, gaps.coverage()
	}
	if hasActive && db.proxyMissing {
		// 监听地址与 proxy_enabled 来自共享的 app_type='claude' 行；缺失时无法
		// 确定客户端端点。
		gaps.mark(ccReasonProviderMissing)
		return nil, gaps.coverage()
	}
	if hasActive && db.proxy.listenPort <= 0 {
		gaps.mark(ccReasonDynamicPort)
		return nil, gaps.coverage()
	}

	var listen string
	if hasActive {
		endpointHost := ccClientHost(settings.proxyClientHost)
		if endpointHost == "" {
			endpointHost = ccListenHost(db.proxy.listenAddress)
		}
		listen = net.JoinHostPort(endpointHost, strconv.Itoa(db.proxy.listenPort))
	}

	provenance := []string{"cc-switch/live-state.json", "cc-switch/cc-switch.db"}
	if settingsPresent {
		provenance = append(provenance, "cc-switch/settings.json")
	}

	var routes []Route
	for _, in := range inputs {
		appDB := db.apps[in.app]
		if memberUnparsed[in.app] || appDB.memberMissing {
			gaps.mark(ccReasonStackPartial)
		}
		proxied := in.live.mode == ModeProxy || in.live.mode == ModeStack
		switch {
		case !appDB.candidateFound:
			// 代理/Stack 模式缺少当前供应商时无法还原在用端点；直连模式仍可
			// 上报其余已配置供应商。
			if proxied {
				gaps.mark(ccReasonProviderMissing)
			}
		case normalizeBase(appDB.candidate.upstream) == "" &&
			!appDB.candidate.officialFor(in.app):
			// 非官方当前供应商上游为空，无法还原真实端点。
			gaps.mark(ccReasonUpstreamMissing)
		}

		appListen := ""
		endpoint := ""
		if proxied {
			appListen = listen
			endpoint = "http://" + listen
			if in.app == AppClaudeDesktop {
				// Claude Desktop 的 3p 网关入口在共享端口的 /claude-desktop 路径。
				endpoint += "/claude-desktop"
			}
		}

		routes = append(routes, ccRoutesForApp(
			in, appDB, appListen, endpoint, db.proxy.proxyEnabled, dbPath, provenance,
		)...)
	}
	return routes, gaps.coverage()
}

// ccRoutesForApp 为一个应用产出全部供应商路由：当前供应商为 primary/InUse，
// stack 成员与故障转移保持各自角色，其余有上游的已配置供应商为 configured。
// 同一供应商 id 只产出一条路由，按 primary → stack_member → failover →
// configured 的顺序保留第一个角色。
func ccRoutesForApp(in ccAppInput, appDB ccAppState, listen, endpoint string, proxyEnabled bool, sourcePath string, provenance []string) []Route {
	base := Route{
		App:          in.app,
		Mode:         in.live.mode,
		Attached:     in.live.attached,
		Listen:       listen,
		Endpoint:     endpoint,
		ProxyEnabled: proxyEnabled,
		SourcePath:   sourcePath,
		Provenance:   provenance,
	}

	seen := make(map[string]bool, len(appDB.all))
	var routes []Route
	add := func(provider ccProvider, role Role, inUse bool) {
		if provider.id != "" {
			if seen[provider.id] {
				return
			}
			seen[provider.id] = true
		}
		upstream := normalizeBase(provider.upstream)
		if upstream == "" {
			return
		}
		route := base
		route.Upstream = upstream
		route.ProviderID = provider.id
		route.ProviderName = provider.name
		route.ProviderCategory = provider.category
		route.Role = role
		route.InUse = inUse
		route.Configured = true
		route.Models = append([]string(nil), provider.models...)
		routes = append(routes, route)
	}

	if appDB.candidateFound {
		add(appDB.candidate, RolePrimary, true)
	}
	for _, member := range appDB.members {
		add(member, RoleStackMember, false)
	}
	for _, extra := range appDB.failover {
		add(extra, RoleFailover, false)
	}
	for _, provider := range appDB.all {
		add(provider, RoleConfigured, false)
	}
	return routes
}

func ccFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// ccClientHost 校验 settings.proxyClientHost。合法值为主机名或 IP，
// 不接受带 scheme、路径、查询、用户信息或端口的值。
func ccClientHost(raw string) string {
	host := strings.TrimSpace(raw)
	if host == "" {
		return ""
	}
	if strings.ContainsAny(host, " \t\r\n/?#@") {
		return ""
	}
	if strings.HasPrefix(host, "[") {
		if !strings.HasSuffix(host, "]") {
			return ""
		}
		inner := host[1 : len(host)-1]
		if net.ParseIP(inner) == nil {
			return ""
		}
		return inner
	}
	if net.ParseIP(host) != nil {
		return host
	}
	if ccValidHostname(host) {
		return host
	}
	return ""
}

// ccListenHost 把代理监听地址归一为客户端可达的主机。通配地址映射到回环，
// 空值回退 127.0.0.1；兼容误写成 host:port 的值。
func ccListenHost(raw string) string {
	host := strings.TrimSpace(raw)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if host != "" && strings.Count(host, ":") == 1 {
		if inner, _, err := net.SplitHostPort(host); err == nil {
			host = strings.Trim(inner, "[]")
		}
	}
	switch host {
	case "", "0.0.0.0":
		return "127.0.0.1"
	case "::":
		return "::1"
	}
	if net.ParseIP(host) != nil || ccValidHostname(host) {
		return host
	}
	return "127.0.0.1"
}

func ccValidHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}
