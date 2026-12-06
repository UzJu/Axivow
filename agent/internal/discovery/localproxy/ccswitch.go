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

// resolve 实现 Resolve。只读取 CC Switch 的 Claude Code 相关配置，
// 任何失败都通过 Coverage.Reason 表达，不返回错误。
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

	// live-state 决定模式、attached 与主路由供应商。无法解析时不能可靠判断
	// 是否处于代理模式，因此不产生路由，只上报缺口。
	state, statePresent, stateErr := readCCLiveState(livePath)
	if statePresent && stateErr != nil {
		gaps.mark(ccReasonLiveStateInvalid)
		return nil, gaps.coverage()
	}

	mode := ModeDirect
	attached := true
	proxyRoute := ""
	var stack *ccStack
	if statePresent {
		mode = state.mode
		if mode == "" {
			mode = ModeDirect
		}
		attached = state.attached
		proxyRoute = state.proxyRoute
		stack = state.stack
	}

	// settings 提供客户端侧主机覆盖与直连供应商。解析失败只影响这两项，
	// 仍按监听地址与 is_current 继续，但覆盖标记为不完整。
	settings, settingsPresent, settingsErr := readCCSettings(settingsPath)
	if settingsPresent && settingsErr != nil {
		gaps.mark(ccReasonSettingsInvalid)
		settings = ccSettings{}
	}

	if mode != ModeProxy && mode != ModeStack {
		// 直连或 v3 不经过本机代理，没有可还原的路由。
		return nil, gaps.coverage()
	}

	if !ccFileExists(dbPath) {
		gaps.mark(ccReasonProviderMissing)
		return nil, gaps.coverage()
	}

	members, membersUnparsed := ccStackMembers(stack)
	db, dbErr := readCCDB(ctx, dbPath, ccDBQuery{
		proxyRoute:      proxyRoute,
		currentProvider: settings.currentProviderClaude,
		stackEnabled:    stack != nil && stack.enabled,
		stackMembers:    members,
	})
	if dbErr != nil {
		gaps.mark(ccReasonDBUnreadable)
		return nil, gaps.coverage()
	}
	if !db.schemaOK {
		gaps.mark(ccReasonSchemaUnsupported)
		return nil, gaps.coverage()
	}
	if db.proxyMissing || !db.candidateFound {
		gaps.mark(ccReasonProviderMissing)
		return nil, gaps.coverage()
	}
	if membersUnparsed || db.memberMissing {
		gaps.mark(ccReasonStackPartial)
	}

	if db.proxy.listenPort <= 0 {
		gaps.mark(ccReasonDynamicPort)
		return nil, gaps.coverage()
	}

	endpointHost := ccClientHost(settings.proxyClientHost)
	if endpointHost == "" {
		endpointHost = ccListenHost(db.proxy.listenAddress)
	}
	listen := net.JoinHostPort(endpointHost, strconv.Itoa(db.proxy.listenPort))
	endpoint := "http://" + listen

	primaryUpstream := normalizeBase(db.candidate.upstream)
	if primaryUpstream == "" {
		// 官方供应商通常没有第三方上游，这不是覆盖缺口；其他供应商的上游
		// 为空说明无法还原真实端点。
		if db.candidate.official() {
			return nil, gaps.coverage()
		}
		gaps.mark(ccReasonUpstreamMissing)
		return nil, gaps.coverage()
	}

	provenance := []string{"cc-switch/live-state.json", "cc-switch/cc-switch.db"}
	if settingsPresent {
		provenance = append(provenance, "cc-switch/settings.json")
	}

	base := Route{
		App:              AppClaude,
		Mode:             mode,
		Attached:         attached,
		Listen:           listen,
		Endpoint:         endpoint,
		ProviderCategory: db.candidate.category,
		ProxyEnabled:     db.proxy.proxyEnabled,
		SourcePath:       dbPath,
		Provenance:       provenance,
	}

	routes := []Route{ccRouteFor(base, db.candidate, primaryUpstream, RolePrimary)}
	for _, member := range db.members {
		upstream := normalizeBase(member.upstream)
		if upstream == "" {
			continue
		}
		routes = append(routes, ccRouteFor(base, member, upstream, RoleStackMember))
	}
	for _, extra := range db.failover {
		upstream := normalizeBase(extra.upstream)
		if upstream == "" {
			continue
		}
		routes = append(routes, ccRouteFor(base, extra, upstream, RoleFailover))
	}
	return routes, gaps.coverage()
}

// ccRouteFor 复制共享字段并填入单个供应商与角色。
func ccRouteFor(base Route, provider ccProvider, upstream string, role Role) Route {
	route := base
	route.Upstream = upstream
	route.ProviderID = provider.id
	route.ProviderName = provider.name
	route.ProviderCategory = provider.category
	route.Role = role
	return route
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
