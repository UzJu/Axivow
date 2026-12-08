package localproxy

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CC Switch v4 的存储固定在 <home>/.cc-switch 下：
//   - live-state.json 记录各应用模式、attached 与主路由供应商；
//   - settings.json    记录客户端侧主机覆盖与各应用直连供应商；
//   - cc-switch.db     记录供应商上游、模型与代理监听配置。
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

// resolve 实现 Resolve。只读取 CC Switch 的相关配置，任何失败都通过
// Coverage.Reason 表达，不返回错误。数据库中的每个应用都会解析：无论是否
// 经过本机代理，全部已配置供应商都会上报，只有当前供应商标记 InUse。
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
	if state.apps == nil {
		state.apps = map[string]ccLiveApp{}
	}

	// settings 提供客户端侧主机覆盖与各应用的直连供应商。解析失败只影响这两项，
	// 仍按监听地址与 is_current 继续，但覆盖标记为不完整。
	settings, settingsPresent, settingsErr := readCCSettings(settingsPath)
	if settingsPresent && settingsErr != nil {
		gaps.mark(ccReasonSettingsInvalid)
		settings = ccSettings{currentProviders: map[string]string{}}
	}
	if settings.currentProviders == nil {
		settings.currentProviders = map[string]string{}
	}

	seeds := ccAppSeeds(state, settings)

	if !ccFileExists(dbPath) {
		// 没有数据库就没有可上报的已配置供应商。代理模式下这意味着无法还原
		// 客户端回环端点，属于覆盖缺口；直连模式只是没有资产。
		if ccAnyProxied(seeds) {
			gaps.mark(ccReasonProviderMissing)
		}
		return nil, gaps.coverage()
	}

	// 数据库按 app_type 枚举全部供应商；seed 提供各应用的模式与当前指针。
	db, dbErr := readCCDB(ctx, dbPath, seeds)
	if dbErr != nil {
		gaps.mark(ccReasonDBUnreadable)
		return nil, gaps.coverage()
	}
	if !db.schemaOK {
		gaps.mark(ccReasonSchemaUnsupported)
		return nil, gaps.coverage()
	}

	provenance := []string{"cc-switch/live-state.json", "cc-switch/cc-switch.db"}
	if settingsPresent {
		provenance = append(provenance, "cc-switch/settings.json")
	}

	apps := make([]string, 0, len(db.apps))
	for app := range db.apps {
		apps = append(apps, app)
	}
	sort.Strings(apps)

	var routes []Route
	for _, app := range apps {
		live := state.app(app)
		appDB := db.apps[app]
		proxied := live.mode == ModeProxy || live.mode == ModeStack
		if appDB.memberMissing {
			gaps.mark(ccReasonStackPartial)
		}
		if _, unparsed := ccStackMembers(live.stack); unparsed {
			gaps.mark(ccReasonStackPartial)
		}
		if proxied && !appDB.candidateFound {
			// 代理/Stack 模式缺少当前供应商时无法还原在用端点。
			gaps.mark(ccReasonProviderMissing)
		} else if appDB.candidateFound &&
			normalizeBase(appDB.candidate.upstream) == "" &&
			!appDB.candidate.officialFor(app) {
			// 非官方当前供应商上游为空，无法还原真实端点。
			gaps.mark(ccReasonUpstreamMissing)
		}

		listen := ""
		endpoint := ""
		proxyEnabled := false
		if proxied {
			proxy, ok := db.proxyFor(app)
			switch {
			case !ok:
				// 无法确定该应用的监听地址；仍不虚构端点。
				gaps.mark(ccReasonProviderMissing)
			case proxy.listenPort <= 0:
				// 系统分配端口不记录实际值，无法可靠匹配客户端地址。
				gaps.mark(ccReasonDynamicPort)
			default:
				host := ccClientHost(settings.proxyClientHost)
				if host == "" {
					host = ccListenHost(proxy.listenAddress)
				}
				listen = net.JoinHostPort(host, strconv.Itoa(proxy.listenPort))
				endpoint = "http://" + listen + ccClientPath(app)
				proxyEnabled = proxy.proxyEnabled
			}
		}

		routes = append(routes, ccRoutesForApp(
			app, live, appDB, listen, endpoint, proxyEnabled, dbPath, provenance,
		)...)
	}
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].App < routes[j].App })
	return routes, gaps.coverage()
}

// ccAppSeeds 合并 live-state 与 settings 中出现的应用，作为数据库枚举之外
// 的输入；数据库中的其他应用由 readCCDB 补充。
func ccAppSeeds(state ccLiveState, settings ccSettings) []ccAppSeed {
	set := map[string]bool{}
	for _, app := range state.names() {
		set[app] = true
	}
	for app := range settings.currentProviders {
		set[app] = true
	}
	apps := make([]string, 0, len(set))
	for app := range set {
		apps = append(apps, app)
	}
	sort.Strings(apps)
	seeds := make([]ccAppSeed, 0, len(apps))
	for _, app := range apps {
		seeds = append(seeds, ccAppSeed{
			app:             app,
			live:            state.app(app),
			currentProvider: settings.currentProviders[app],
		})
	}
	return seeds
}

func ccAnyProxied(seeds []ccAppSeed) bool {
	for _, seed := range seeds {
		if seed.live.mode == ModeProxy || seed.live.mode == ModeStack {
			return true
		}
	}
	return false
}

// ccClientPath 返回各应用在共享代理端口上的客户端路径。路径来自 CC Switch
// 的路由表；未知应用不追加路径，只上报主机端口。
func ccClientPath(app string) string {
	switch app {
	case AppClaudeDesktop:
		return "/claude-desktop"
	case AppCodex:
		return "/codex/v1"
	case AppGemini:
		return "/gemini"
	case AppGrokBuild:
		return "/grokbuild/v1"
	case AppAntigravity:
		return "/agy"
	default:
		return ""
	}
}

// ccRoutesForApp 为一个应用产出全部供应商路由：当前供应商为 primary/InUse，
// stack 成员与故障转移保持各自角色，其余有上游的已配置供应商为 configured。
// 同一供应商 id 只产出一条路由，按 primary → stack_member → failover →
// configured 的顺序保留第一个角色。
func ccRoutesForApp(app string, live ccLiveApp, appDB ccAppState, listen, endpoint string, proxyEnabled bool, sourcePath string, provenance []string) []Route {
	base := Route{
		App:          app,
		Mode:         live.mode,
		Attached:     live.attached,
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
		route.UpstreamField = provider.upstreamField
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
