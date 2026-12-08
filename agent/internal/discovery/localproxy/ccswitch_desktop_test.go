package localproxy

import (
	"context"
	"reflect"
	"testing"
)

// ccDesktopProxyEnv 构造同时开启 Claude Code 与 Claude Desktop 代理的 CC Switch
// v4 存储：两个应用各有一个第三方供应商，共用 app_type='claude' 的监听配置。
func ccDesktopProxyEnv(t *testing.T) *ccTestEnv {
	t.Helper()
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"},"claude-desktop":{"mode":"proxy","attached":true,"proxy_route":"desktop-upper"}},"contract":"must-be-ignored"}`)
	env.writeFile(t, "settings.json", `{"proxyClientHost":"","currentProviderClaude":"upper","currentProviderClaudeDesktop":"desktop-upper"}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)
	ccTestProvider(t, db, "upper", "Upper Provider", `{"env":{"ANTHROPIC_BASE_URL":"https://upstream.example.com/anthropic","ANTHROPIC_AUTH_TOKEN":"fake-token"}}`, "third_party", 1, 0)
	ccTestProviderForApp(t, db, AppClaudeDesktop, "desktop-upper", "Desktop Upper", `{"env":{"ANTHROPIC_BASE_URL":"https://desktop-upstream.example.com/claude"}}`, "third_party", 1, 0)
	ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
	return env
}

func routeByApp(t *testing.T, routes []Route, app string) Route {
	t.Helper()
	for _, r := range routes {
		if r.App == app {
			return r
		}
	}
	t.Fatalf("未找到应用 %q 的路由: %+v", app, routes)
	return Route{}
}

// TestResolveClaudeDesktopRoutes 验证一次 Resolve 同时返回 Claude Code 与
// Claude Desktop 路由，端点路径区分且互不匹配。
func TestResolveClaudeDesktopRoutes(t *testing.T) {
	routes, cov := Resolve(context.Background(), ccDesktopProxyEnv(t).home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 2)

	claude := routeByApp(t, routes, AppClaude)
	desktop := routeByApp(t, routes, AppClaudeDesktop)

	if claude.Endpoint != "http://127.0.0.1:15721" {
		t.Fatalf("claude endpoint = %q", claude.Endpoint)
	}
	if claude.Upstream != "https://upstream.example.com/anthropic" {
		t.Fatalf("claude upstream = %q", claude.Upstream)
	}
	if claude.ProviderID != "upper" || claude.Role != RolePrimary {
		t.Fatalf("claude identity: %+v", claude)
	}

	if desktop.Endpoint != "http://127.0.0.1:15721/claude-desktop" {
		t.Fatalf("desktop endpoint = %q", desktop.Endpoint)
	}
	if desktop.Upstream != "https://desktop-upstream.example.com/claude" {
		t.Fatalf("desktop upstream = %q", desktop.Upstream)
	}
	if desktop.ProviderID != "desktop-upper" || desktop.Role != RolePrimary {
		t.Fatalf("desktop identity: %+v", desktop)
	}

	// 路径参与匹配：两个共享端口的应用不得互相替换。
	if !claude.MatchesEndpoint("http://127.0.0.1:15721") {
		t.Fatal("claude 路由应匹配无路径端点")
	}
	if claude.MatchesEndpoint("http://127.0.0.1:15721/claude-desktop") {
		t.Fatal("claude 路由不得匹配 /claude-desktop")
	}
	if !desktop.MatchesEndpoint("http://127.0.0.1:15721/claude-desktop") {
		t.Fatal("desktop 路由应匹配 /claude-desktop")
	}
	if desktop.MatchesEndpoint("http://127.0.0.1:15721") {
		t.Fatal("desktop 路由不得匹配无路径端点")
	}
	// 尾部斜杠归一后视为同一路径。
	if !desktop.MatchesEndpoint("http://127.0.0.1:15721/claude-desktop/") {
		t.Fatal("desktop 路由应匹配带尾部斜杠的路径")
	}
	// 回环别名仍视为同一主机。
	if !claude.MatchesEndpoint("http://localhost:15721/") {
		t.Fatal("claude 路由应匹配回环别名与根路径")
	}
}

// TestResolveClaudeDesktopAttachedFalse 验证 Claude Desktop 未附加到客户端时
// 仍产出路由，但 Active 为 false 且不匹配端点。
func TestResolveClaudeDesktopAttachedFalse(t *testing.T) {
	env := ccDesktopProxyEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"},"claude-desktop":{"mode":"proxy","attached":false,"proxy_route":"desktop-upper"}}}`)

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 2)

	desktop := routeByApp(t, routes, AppClaudeDesktop)
	if desktop.Active() {
		t.Fatal("attached=false 的 desktop 路由不得 Active")
	}
	if desktop.MatchesEndpoint("http://127.0.0.1:15721/claude-desktop") {
		t.Fatal("未生效的 desktop 路由不得匹配端点")
	}
}

// TestResolveClaudeDesktopMissingProviderIsGap 验证 desktop 处于代理模式但
// 供应商缺失时覆盖不完整，同时不阻断 claude 路由。
func TestResolveClaudeDesktopMissingProviderIsGap(t *testing.T) {
	env := ccDesktopProxyEnv(t)
	db := env.openDB(t)
	if _, err := db.Exec(`DELETE FROM providers WHERE app_type = ?`, AppClaudeDesktop); err != nil {
		db.Close()
		t.Fatalf("delete desktop providers: %v", err)
	}
	db.Close()

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, false, ccReasonProviderMissing)
	requireRoutes(t, routes, 1)
	if routes[0].App != AppClaude {
		t.Fatalf("claude 路由应保留，实际 %+v", routes[0])
	}
}

// TestResolveClaudeDesktopOfficialProvider 验证 claude-desktop-official 空上游
// 不计为缺口。
func TestResolveClaudeDesktopOfficialProvider(t *testing.T) {
	env := ccDesktopProxyEnv(t)
	db := env.openDB(t)
	if _, err := db.Exec(`UPDATE providers SET settings_config = '{}', category = 'official' WHERE app_type = ? AND id = ?`, AppClaudeDesktop, "desktop-upper"); err != nil {
		db.Close()
		t.Fatalf("update desktop provider: %v", err)
	}
	db.Close()

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 1)
	if routes[0].App != AppClaude {
		t.Fatalf("只剩 claude 路由，实际 %+v", routes[0])
	}
}

// ccMultiProviderEnv 构造一个 claude 代理模式、含三个已配置供应商的存储。
func ccMultiProviderEnv(t *testing.T) *ccTestEnv {
	t.Helper()
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"p1"}}}`)
	env.writeFile(t, "settings.json", `{"currentProviderClaude":"p1"}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)
	ccTestProvider(t, db, "p1", "Primary", `{"env":{"ANTHROPIC_BASE_URL":"https://p1.example.com","ANTHROPIC_MODEL":"claude-opus-4","ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-4"}}`, "third_party", 1, 0)
	ccTestProvider(t, db, "p2", "Backup", `{"env":{"ANTHROPIC_BASE_URL":"https://p2.example.com"}}`, "third_party", 0, 0)
	ccTestProvider(t, db, "p3", "Spare", `{"env":{"ANTHROPIC_BASE_URL":"https://p3.example.com"}}`, "third_party", 0, 0)
	ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
	return env
}

// TestResolveReportsAllConfiguredProviders 验证三个已配置供应商全部上报：当前
// 在用项 in_use=true 且 role=primary，其余 role=configured 且 in_use=false；
// 模型名元数据从固定字段提取。
func TestResolveReportsAllConfiguredProviders(t *testing.T) {
	routes, cov := Resolve(context.Background(), ccMultiProviderEnv(t).home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 3)

	byID := make(map[string]Route, len(routes))
	for _, r := range routes {
		byID[r.ProviderID] = r
		if r.App != AppClaude || r.Endpoint != "http://127.0.0.1:15721" {
			t.Fatalf("route fields: %+v", r)
		}
		if !r.Configured {
			t.Fatalf("supplier %s 应标记 Configured", r.ProviderID)
		}
	}
	primary := byID["p1"]
	if !primary.InUse || primary.Role != RolePrimary || !primary.Active() {
		t.Fatalf("p1 应为当前在用 primary: %+v", primary)
	}
	if got, want := primary.Models, []string{"claude-opus-4", "claude-haiku-4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("p1 models = %v，期望 %v", got, want)
	}
	for _, id := range []string{"p2", "p3"} {
		r := byID[id]
		if r.InUse {
			t.Fatalf("%s 不应 InUse", id)
		}
		if r.Role != RoleConfigured {
			t.Fatalf("%s role = %q，期望 %q", id, r.Role, RoleConfigured)
		}
		if r.Active() {
			t.Fatalf("%s 未在用，不应 Active", id)
		}
	}
}

// TestResolveDirectModeReportsConfiguredProviders 验证 direct 模式下全部供应商
// 仍上报，当前供应商 InUse=true 但不产生 Endpoint 且不 Active。
func TestResolveDirectModeReportsConfiguredProviders(t *testing.T) {
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"direct","attached":true}}}`)
	env.writeFile(t, "settings.json", `{"currentProviderClaude":"p1"}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)
	ccTestProvider(t, db, "p1", "Primary", `{"env":{"ANTHROPIC_BASE_URL":"https://p1.example.com"}}`, "third_party", 1, 0)
	ccTestProvider(t, db, "p2", "Backup", `{"env":{"ANTHROPIC_BASE_URL":"https://p2.example.com"}}`, "third_party", 0, 0)
	ccTestProvider(t, db, "p3", "Spare", `{"env":{"ANTHROPIC_BASE_URL":"https://p3.example.com"}}`, "third_party", 0, 0)

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 3)

	byID := make(map[string]Route, len(routes))
	for _, r := range routes {
		byID[r.ProviderID] = r
		if r.Mode != ModeDirect {
			t.Fatalf("mode = %q", r.Mode)
		}
		if r.Endpoint != "" || r.Listen != "" {
			t.Fatalf("direct 模式不应产生 Endpoint/Listen: %+v", r)
		}
		if r.Active() {
			t.Fatalf("direct 模式不应 Active: %+v", r)
		}
	}
	if !byID["p1"].InUse || byID["p1"].Role != RolePrimary {
		t.Fatalf("direct 当前供应商应为 InUse primary: %+v", byID["p1"])
	}
	for _, id := range []string{"p2", "p3"} {
		if byID[id].InUse {
			t.Fatalf("%s 不应 InUse", id)
		}
	}
}
