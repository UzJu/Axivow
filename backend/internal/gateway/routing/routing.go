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
	hosts []hostMatcher
	paths []string
}

type hostMatcher struct {
	exact    string
	suffix   string
	wildcard bool
}

type Router struct {
	routes []compiledRoute
}

func New(routes []Route) (*Router, error) {
	r := &Router{}
	for _, route := range routes {
		if len(route.Hosts) == 0 || len(route.Paths) == 0 {
			return nil, fmt.Errorf("route 必须同时配置 hosts 和 paths")
		}
		if route.AuthMode != "" && route.AuthMode != AuthModeVirtual && route.AuthMode != AuthModePassthrough {
			return nil, fmt.Errorf("route authMode 必须是 virtual 或 passthrough: %s", route.AuthMode)
		}
		cr := compiledRoute{route: route}
		for _, h := range route.Hosts {
			m, err := compileHost(h)
			if err != nil {
				return nil, err
			}
			cr.hosts = append(cr.hosts, m)
		}
		for _, p := range route.Paths {
			if !strings.HasPrefix(p, "/") {
				return nil, fmt.Errorf("path 必须以 / 开头: %s", p)
			}
			cr.paths = append(cr.paths, strings.TrimSuffix(p, "/"))
		}
		r.routes = append(r.routes, cr)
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
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(host, ".")
}

func (m hostMatcher) match(host string) bool {
	if m.wildcard {
		return strings.HasSuffix(host, m.suffix) && len(host) > len(m.suffix)
	}
	return host == m.exact
}

// Match returns the longest matching path route.
func (r *Router) Match(host, path string) (Route, bool) {
	if r == nil {
		return Route{}, false
	}
	host = normalizeHost(host)
	var best Route
	bestLen := -1
	for _, cr := range r.routes {
		hostOK := false
		for _, m := range cr.hosts {
			if m.match(host) {
				hostOK = true
				break
			}
		}
		if !hostOK {
			continue
		}
		for _, p := range cr.paths {
			if pathMatch(p, path) && len(p) > bestLen {
				best = cr.route
				bestLen = len(p)
			}
		}
	}
	return best, bestLen >= 0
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
