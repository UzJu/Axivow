package localproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestResolveCCSwitch(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) string
		check func(t *testing.T, routes []Route, cov Coverage)
	}{
		{
			name: "proxy primary route",
			setup: func(t *testing.T) string {
				return ccStandardProxyEnv(t).home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				r := routes[0]
				if r.App != AppClaude || r.Mode != ModeProxy || r.Role != RolePrimary {
					t.Fatalf("unexpected route identity: %+v", r)
				}
				if r.Endpoint != "http://127.0.0.1:15721" || r.Listen != "127.0.0.1:15721" {
					t.Fatalf("endpoint/listen = %q/%q", r.Endpoint, r.Listen)
				}
				if r.Upstream != "https://upstream.example.com/anthropic" {
					t.Fatalf("upstream = %q", r.Upstream)
				}
				if r.ProviderID != "upper" || r.ProviderName != "Upper Provider" || r.ProviderCategory != "third_party" {
					t.Fatalf("provider fields: %+v", r)
				}
				if !r.Active() || !r.MatchesEndpoint("http://127.0.0.1:15721") {
					t.Fatalf("route should be active and match its endpoint")
				}
			},
		},
		{
			name: "other local port is not matched",
			setup: func(t *testing.T) string {
				env := ccStandardProxyEnv(t)
				db := env.openDB(t)
				defer db.Close()
				ccTestProxyConfig(t, db, "codex", 1, "127.0.0.1", 9998, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				if routes[0].MatchesEndpoint("http://127.0.0.1:9998") {
					t.Fatalf("must not match another app's proxy port")
				}
				if routes[0].MatchesEndpoint("http://localhost:15721") != true {
					t.Fatalf("loopback alias should match the same port")
				}
			},
		},
		{
			name: "detached proxy config is inactive",
			setup: func(t *testing.T) string {
				env := ccStandardProxyEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":false,"proxy_route":"upper"}}}`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				r := routes[0]
				if r.Active() {
					t.Fatalf("detached route must be inactive")
				}
				if r.MatchesEndpoint("http://127.0.0.1:15721") {
					t.Fatalf("inactive route must not match endpoints")
				}
			},
		},
		{
			name: "direct mode yields no routes",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"direct","attached":true}}}`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "missing directory is not installed",
			setup: func(t *testing.T) string {
				return t.TempDir()
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, false, true, "")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "v3 config only is installed with complete coverage",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "config.json", `{"providers":{}}`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "missing attached defaults to true",
			setup: func(t *testing.T) string {
				env := ccStandardProxyEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","proxy_route":"upper"}}}`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				if !routes[0].Active() {
					t.Fatalf("missing attached should default to true")
				}
			},
		},
		{
			name: "corrupt db is unreadable",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				env.writeFile(t, "settings.json", `{"currentProviderClaude":"upper"}`)
				env.writeFile(t, "cc-switch.db", "this is not a sqlite database")
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "db_unreadable")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "schema without providers is unsupported",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				db := env.openDB(t)
				defer db.Close()
				if _, err := db.Exec(`CREATE TABLE unrelated (x INTEGER)`); err != nil {
					t.Fatalf("create table: %v", err)
				}
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "schema_unsupported")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "settings_config token never leaks",
			setup: func(t *testing.T) string {
				return ccStandardProxyEnv(t).home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				encoded, err := json.Marshal(routes)
				if err != nil {
					t.Fatalf("marshal routes: %v", err)
				}
				for _, rendered := range []string{
					fmt.Sprintf("%v", routes),
					fmt.Sprintf("%+v", routes),
					string(encoded),
				} {
					if strings.Contains(rendered, "fake-token") || strings.Contains(rendered, "ANTHROPIC_AUTH_TOKEN") {
						t.Fatalf("routes leaked settings_config credentials: %s", rendered)
					}
				}
			},
		},
		{
			name: "proxyClientHost overrides endpoint host",
			setup: func(t *testing.T) string {
				env := ccStandardProxyEnv(t)
				env.writeFile(t, "settings.json", `{"proxyClientHost":"192.168.1.5","currentProviderClaude":"upper"}`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				if routes[0].Endpoint != "http://192.168.1.5:15721" || routes[0].Listen != "192.168.1.5:15721" {
					t.Fatalf("endpoint/listen = %q/%q", routes[0].Endpoint, routes[0].Listen)
				}
			},
		},
		{
			name: "wildcard listen address maps to loopback",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				env.writeFile(t, "settings.json", `{"currentProviderClaude":"upper"}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "upper", "Upper", `{"env":{"ANTHROPIC_BASE_URL":"https://upstream.example.com"}}`, "third_party", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "0.0.0.0", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				if routes[0].Endpoint != "http://127.0.0.1:15721" {
					t.Fatalf("endpoint = %q", routes[0].Endpoint)
				}
			},
		},
		{
			name: "ipv6 wildcard listen address maps to loopback",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				env.writeFile(t, "settings.json", `{"currentProviderClaude":"upper"}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "upper", "Upper", `{"env":{"ANTHROPIC_BASE_URL":"https://upstream.example.com"}}`, "third_party", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "::", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				if routes[0].Endpoint != "http://[::1]:15721" || routes[0].Listen != "[::1]:15721" {
					t.Fatalf("endpoint/listen = %q/%q", routes[0].Endpoint, routes[0].Listen)
				}
			},
		},
		{
			name: "dynamic port reports upstream without endpoint",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "upper", "Upper", `{"env":{"ANTHROPIC_BASE_URL":"https://upstream.example.com"}}`, "third_party", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 0, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "dynamic_port")
				requireRoutes(t, routes, 1)
				if routes[0].Endpoint != "" || routes[0].Active() {
					t.Fatalf("系统分配端口不得虚构端点: %+v", routes[0])
				}
				if routes[0].Upstream != "https://upstream.example.com" || !routes[0].InUse {
					t.Fatalf("已配置供应商仍应上报: %+v", routes[0])
				}
			},
		},
		{
			name: "missing provider is reported",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"ghost"}}}`)
				env.writeFile(t, "settings.json", `{"currentProviderClaude":"ghost-2"}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "provider_missing")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "empty upstream on third-party provider is reported",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "upper", "Upper", `{"env":{"ANTHROPIC_AUTH_TOKEN":"fake-token"}}`, "third_party", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "upstream_missing")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "official provider without upstream is not a gap",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"claude-official"}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "claude-official", "Official", ``, "official", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "upstream falls back to base_url",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "upper", "Upper", `{"base_url":"https://fallback.example.com/v1/"}`, "third_party", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 1)
				if routes[0].Upstream != "https://fallback.example.com/v1" {
					t.Fatalf("upstream = %q", routes[0].Upstream)
				}
			},
		},
		{
			name: "invalid live state is reported",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{not json`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "live_state_invalid")
				requireRoutes(t, routes, 0)
			},
		},
		{
			name: "invalid settings keeps route but reports gap",
			setup: func(t *testing.T) string {
				env := ccStandardProxyEnv(t)
				env.writeFile(t, "settings.json", `{not json`)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "settings_invalid")
				requireRoutes(t, routes, 1)
				if routes[0].Endpoint != "http://127.0.0.1:15721" {
					t.Fatalf("endpoint = %q", routes[0].Endpoint)
				}
			},
		},
		{
			name: "stack members become extra routes",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"stack","attached":true,"proxy_route":"primary","stack":{"enabled":true,"members":["string-member",{"id":"object-member"},{"provider_id":"provider-id-member"}]}}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "primary", "Primary", `{"env":{"ANTHROPIC_BASE_URL":"https://primary.example.com"}}`, "third_party", 1, 0)
				ccTestProvider(t, db, "string-member", "String", `{"env":{"ANTHROPIC_BASE_URL":"https://string.example.com"}}`, "third_party", 0, 0)
				ccTestProvider(t, db, "object-member", "Object", `{"env":{"ANTHROPIC_BASE_URL":"https://object.example.com"}}`, "third_party", 0, 0)
				ccTestProvider(t, db, "provider-id-member", "ProviderID", `{"env":{"ANTHROPIC_BASE_URL":"https://provider-id.example.com"}}`, "third_party", 0, 0)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 4)
				roles := map[Role]int{}
				for _, r := range routes {
					roles[r.Role]++
					if r.Mode != ModeStack || r.Endpoint != "http://127.0.0.1:15721" {
						t.Fatalf("stack route fields: %+v", r)
					}
				}
				if roles[RolePrimary] != 1 || roles[RoleStackMember] != 3 {
					t.Fatalf("roles = %v", roles)
				}
			},
		},
		{
			name: "unresolvable stack member marks partial",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"stack","attached":true,"proxy_route":"primary","stack":{"enabled":true,"members":["missing",{"nope":true}]}}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "primary", "Primary", `{"env":{"ANTHROPIC_BASE_URL":"https://primary.example.com"}}`, "third_party", 1, 0)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, false, "stack_partial")
				requireRoutes(t, routes, 1)
				if routes[0].Role != RolePrimary {
					t.Fatalf("role = %q", routes[0].Role)
				}
			},
		},
		{
			name: "failover queue becomes extra routes",
			setup: func(t *testing.T) string {
				env := newCCTestEnv(t)
				env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"primary"}}}`)
				db := env.openDB(t)
				defer db.Close()
				ccTestSchema(t, db)
				ccTestProvider(t, db, "primary", "Primary", `{"env":{"ANTHROPIC_BASE_URL":"https://primary.example.com"}}`, "third_party", 1, 0)
				ccTestProvider(t, db, "backup", "Backup", `{"env":{"ANTHROPIC_BASE_URL":"https://backup.example.com"}}`, "third_party", 0, 1)
				ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 1)
				return env.home
			},
			check: func(t *testing.T, routes []Route, cov Coverage) {
				requireCoverage(t, cov, true, true, "")
				requireRoutes(t, routes, 2)
				if routes[0].Role != RolePrimary || routes[1].Role != RoleFailover {
					t.Fatalf("roles = %q, %q", routes[0].Role, routes[1].Role)
				}
				if routes[1].Upstream != "https://backup.example.com" {
					t.Fatalf("failover upstream = %q", routes[1].Upstream)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := tc.setup(t)
			routes, cov := Resolve(context.Background(), home)
			tc.check(t, routes, cov)
		})
	}
}
