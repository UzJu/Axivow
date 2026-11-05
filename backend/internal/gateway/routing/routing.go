// Package routing matches requests to providers by Host and Path.
package routing

import (
	"fmt"
	"net"
	"strings"
)

type Route struct {
	Hosts            []string `yaml:"hosts" json:"hosts"`
	Paths            []string `yaml:"paths" json:"paths"`
	Protocol         string   `yaml:"protocol" json:"protocol"`
	Provider         string   `yaml:"provider" json:"provider"`
	StreamingProfile string   `yaml:"streamingProfile,omitempty" json:"streaming_profile,omitempty"`
	// AuthMode selects how the route authenticates callers:
	//   virtual (default) — require an Axivow virtual key (axg_...) and inject
	//     the provider credential when configured;
	//   passthrough — accept the caller's own headers unchanged (e.g. an
	//     existing corporate gateway) and never inject or strip credentials.
	AuthMode string `yaml:"authMode,omitempty" json:"auth_mode,omitempty"`
}

// AuthModeVirtual and AuthModePassthrough are the supported route auth modes.
const (
	AuthModeVirtual     = "virtual"
	AuthModePassthrough = "passthrough"
)

type compiledRoute struct {
	route Route
	paths []string
	// order is the route's position in the configuration. It only breaks ties
	// between equal-length paths so matching keeps the original "earliest
	// configured route wins" behavior across exact and wildcard hosts.
	order int
}

type hostMatcher struct {
	exact    string
	suffix   string
	wildcard bool
}

type wildcardRoute struct {
	cr      *compiledRoute
	matcher hostMatcher
}

// Router indexes routes for host lookup: exact hosts in a map, wildcard hosts
// in a list scanned only after the exact index misses.
type Router struct {
	exact     map[string][]*compiledRoute
	wildcards []wildcardRoute
}

func New(routes []Route) (*Router, error) {
	r := &Router{exact: make(map[string][]*compiledRoute)}
	for i, route := range routes {
		if len(route.Hosts) == 0 || len(route.Paths) == 0 {
			return nil, fmt.Errorf("route 必须同时配置 hosts 和 paths")
		}
		if route.AuthMode != "" && route.AuthMode != AuthModeVirtual && route.AuthMode != AuthModePassthrough {
			return nil, fmt.Errorf("route authMode 必须是 virtual 或 passthrough: %s", route.AuthMode)
		}
		cr := &compiledRoute{route: route, order: i}
		for _, h := range route.Hosts {
			m, err := compileHost(h)
			if err != nil {
				return nil, err
			}
			if m.wildcard {
				r.wildcards = append(r.wildcards, wildcardRoute{cr: cr, matcher: m})
			} else {
				r.exact[m.exact] = append(r.exact[m.exact], cr)
			}
		}
		for _, p := range route.Paths {
			if !strings.HasPrefix(p, "/") {
				return nil, fmt.Errorf("path 必须以 / 开头: %s", p)
			}
			cr.paths = append(cr.paths, strings.TrimSuffix(p, "/"))
		}
	}
	return r, nil
}

func compileHost(host string) (hostMatcher, error) {
	h := normalizeHost(host)
	if h == "" {
		return hostMatcher{}, fmt.Errorf("host 不能为空")
	}
	if strings.HasPrefix(h, "*.") {
		suffix := strings.TrimPrefix(h, "*")
		if !strings.Contains(suffix, ".") {
			return hostMatcher{}, fmt.Errorf("通配 host 无效: %s", host)
		}
		return hostMatcher{suffix: suffix, wildcard: true}, nil
	}
	if strings.Contains(h, "*") {
		return hostMatcher{}, fmt.Errorf("只支持 *.example.com 形式的通配: %s", host)
	}
	return hostMatcher{exact: h}, nil
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if strings.IndexByte(host, ':') >= 0 {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	return strings.TrimSuffix(host, ".")
}

func (m hostMatcher) match(host string) bool {
	if m.wildcard {
		return strings.HasSuffix(host, m.suffix) && len(host) > len(m.suffix)
	}
	return host == m.exact
}

// Match returns the longest matching path route. Exact-host candidates are
// looked up directly; wildcard hosts are scanned afterwards. Equal-length
// paths keep the earliest-configured route, matching the previous linear scan.
func (r *Router) Match(host, path string) (Route, bool) {
	if r == nil {
		return Route{}, false
	}
	host = normalizeHost(host)
	var (
		best    *compiledRoute
		bestLen = -1
	)
	consider := func(cr *compiledRoute) {
		for _, p := range cr.paths {
			if !pathMatch(p, path) {
				continue
			}
			if len(p) > bestLen || (best != nil && len(p) == bestLen && cr.order < best.order) {
				best = cr
				bestLen = len(p)
			}
		}
	}
	for _, cr := range r.exact[host] {
		consider(cr)
	}
	for _, wr := range r.wildcards {
		if wr.matcher.match(host) {
			consider(wr.cr)
		}
	}
	if best == nil {
		return Route{}, false
	}
	return best.route, true
}

func pathMatch(prefix, path string) bool {
	if prefix == "" {
		return true
	}
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	return len(path) == len(prefix) || path[len(prefix)] == '/'
}

// EffectiveAuthMode returns the route's auth mode, defaulting to virtual.
func (r Route) EffectiveAuthMode() string {
	if r.AuthMode == "" {
		return AuthModeVirtual
	}
	return r.AuthMode
}
