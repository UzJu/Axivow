package localproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// ccTomlQuote 把 TOML 文本编码为 JSON 字符串字面量，供 settings_config 使用。
func ccTomlQuote(text string) string { return strconv.Quote(text) }

// TestResolveReportsAllConfiguredApps 验证一次 Resolve 返回所有应用的已配置
// 供应商：Codex 从 TOML 提取上游与模型，Gemini/Hermes 读取各自固定字段，
// 每个应用的当前供应商 in_use=true、其余 configured。
func TestResolveReportsAllConfiguredApps(t *testing.T) {
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"direct"},"codex":{"mode":"direct"},"gemini":{"mode":"direct"},"hermes":{"mode":"direct"},"grokbuild":{"mode":"direct"}}}`)
	env.writeFile(t, "settings.json", `{"currentProviderClaude":"p1","currentProviderCodex":"c2"}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)

	ccTestProvider(t, db, "p1", "Claude One", `{"env":{"ANTHROPIC_BASE_URL":"https://claude.example.com/anthropic"}}`, "third_party", 1, 0)
	codexConfig := "model = \"deepseek-v4\"\nmodel_provider = \"custom\"\n[model_providers.custom]\nbase_url = \"https://codex.example.com/v1\"\n"
	ccTestProviderForApp(t, db, AppCodex, "c1", "Codex Backup", fmt.Sprintf(`{"config":%s}`, ccTomlQuote(codexConfig)), "third_party", 0, 0)
	ccTestProviderForApp(t, db, AppCodex, "c2", "Codex Current", fmt.Sprintf(`{"config":%s,"modelCatalog":{"models":[{"model":"deepseek-v4"},{"model":"deepseek-lite"}]}}`, ccTomlQuote(codexConfig)), "third_party", 1, 0)
	ccTestProviderForApp(t, db, AppGemini, "g1", "Gemini One", `{"env":{"GOOGLE_GEMINI_BASE_URL":"https://gemini.example.com","GEMINI_MODEL":"gemini-3-pro"}}`, "third_party", 1, 0)
	ccTestProviderForApp(t, db, AppHermes, "h1", "Hermes One", `{"base_url":"https://hermes.example.com/v1","model":"hermes-model","models":[{"id":"hermes-model"},{"name":"hermes-alt"}]}`, "third_party", 1, 0)
	grokConfig := "base_url = \"https://grok.example.com/v1\"\nmodel = \"grok-5\"\n"
	ccTestProviderForApp(t, db, AppGrokBuild, "gr1", "Grok One", fmt.Sprintf(`{"config":%s}`, ccTomlQuote(grokConfig)), "third_party", 1, 0)

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 6)

	byApp := map[string][]Route{}
	for _, r := range routes {
		byApp[r.App] = append(byApp[r.App], r)
	}
	if len(byApp[AppClaude]) != 1 || len(byApp[AppCodex]) != 2 ||
		len(byApp[AppGemini]) != 1 || len(byApp[AppHermes]) != 1 ||
		len(byApp[AppGrokBuild]) != 1 {
		t.Fatalf("每应用路由数不符合: %+v", byApp)
	}

	claude := byApp[AppClaude][0]
	if !claude.InUse || claude.Upstream != "https://claude.example.com/anthropic" {
		t.Fatalf("claude route: %+v", claude)
	}

	codex := byApp[AppCodex]
	var current, backup Route
	for _, r := range codex {
		if r.ProviderID == "c2" {
			current = r
		} else {
			backup = r
		}
	}
	if !current.InUse || current.Role != RolePrimary || current.Upstream != "https://codex.example.com/v1" {
		t.Fatalf("codex current: %+v", current)
	}
	if backup.InUse || backup.Role != RoleConfigured || backup.Upstream != "https://codex.example.com/v1" {
		t.Fatalf("codex backup: %+v", backup)
	}
	if got := strings.Join(current.Models, ","); got != "deepseek-v4,deepseek-lite" {
		t.Fatalf("codex models = %v", current.Models)
	}
	if current.UpstreamField != "config.model_providers.base_url" {
		t.Fatalf("codex upstream field = %q", current.UpstreamField)
	}

	gemini := byApp[AppGemini][0]
	if gemini.Upstream != "https://gemini.example.com" || !gemini.InUse {
		t.Fatalf("gemini route: %+v", gemini)
	}
	if got := strings.Join(gemini.Models, ","); got != "gemini-3-pro" {
		t.Fatalf("gemini models = %v", gemini.Models)
	}

	hermes := byApp[AppHermes][0]
	if hermes.Upstream != "https://hermes.example.com/v1" || !hermes.InUse {
		t.Fatalf("hermes route: %+v", hermes)
	}
	if got := strings.Join(hermes.Models, ","); got != "hermes-model,hermes-alt" {
		t.Fatalf("hermes models = %v", hermes.Models)
	}

	grok := byApp[AppGrokBuild][0]
	if grok.Upstream != "https://grok.example.com/v1" || !grok.InUse {
		t.Fatalf("grok route: %+v", grok)
	}
	if got := strings.Join(grok.Models, ","); got != "grok-5" {
		t.Fatalf("grok models = %v", grok.Models)
	}
}

// TestResolveCodexProxyActive 验证 Codex 代理模式的客户端端点路径与 host/port
// 匹配，以及所有已配置供应商都会上报。
func TestResolveCodexProxyActive(t *testing.T) {
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"codex":{"mode":"proxy","attached":true,"proxy_route":"c1"}}}`)
	env.writeFile(t, "settings.json", `{"currentProviderCodex":"c1"}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)

	codexConfig := "model_provider = \"custom\"\n[model_providers.custom]\nbase_url = \"https://codex.example.com/v1\"\n"
	ccTestProviderForApp(t, db, AppCodex, "c1", "Codex Current", fmt.Sprintf(`{"config":%s}`, ccTomlQuote(codexConfig)), "third_party", 1, 0)
	ccTestProviderForApp(t, db, AppCodex, "c2", "Codex Other", `{"base_url":"https://codex-other.example.com/v1"}`, "third_party", 0, 0)
	ccTestProxyConfig(t, db, AppCodex, 1, "127.0.0.1", 15721, 0)

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 2)
	for _, r := range routes {
		if r.App != AppCodex || r.Endpoint != "http://127.0.0.1:15721/codex/v1" {
			t.Fatalf("codex proxy route: %+v", r)
		}
		if r.MatchesEndpoint("http://127.0.0.1:15721/codex/v1") != r.Active() {
			t.Fatalf("只有在用路由应匹配客户端端点: %+v", r)
		}
		if r.InUse {
			if !r.Active() || !r.MatchesEndpointHost("http://127.0.0.1:15721/any/client/path") {
				t.Fatal("在用 codex 路由应按 host/port 匹配客户端 base_url")
			}
		}
	}
}

// TestResolveGeminiProxyActive 验证 Gemini 代理路径与当前供应商上报。
func TestResolveGeminiProxyActive(t *testing.T) {
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"gemini":{"mode":"proxy","attached":true,"proxy_route":"g1"}}}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)
	ccTestProviderForApp(t, db, AppGemini, "g1", "Gemini One", `{"env":{"GOOGLE_GEMINI_BASE_URL":"https://gemini.example.com"}}`, "third_party", 1, 0)
	ccTestProxyConfig(t, db, AppGemini, 1, "127.0.0.1", 15721, 0)

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 1)
	if routes[0].Endpoint != "http://127.0.0.1:15721/gemini" || !routes[0].Active() {
		t.Fatalf("gemini route: %+v", routes[0])
	}
}

// TestResolveDoesNotLeakProviderConfig 验证 TOML config 中的凭证字段不会进入
// 路由或 JSON 输出。
func TestResolveDoesNotLeakProviderConfig(t *testing.T) {
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"codex":{"mode":"direct"}}}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)
	codexConfig := "model_provider = \"custom\"\n[model_providers.custom]\nbase_url = \"https://codex.example.com/v1\"\napi_key = \"sk-must-not-leak\"\n"
	ccTestProviderForApp(t, db, AppCodex, "c1", "Codex", fmt.Sprintf(`{"config":%s,"auth":{"OPENAI_API_KEY":"sk-auth-secret"}}`, ccTomlQuote(codexConfig)), "third_party", 1, 0)

	routes, cov := Resolve(context.Background(), env.home)
	requireCoverage(t, cov, true, true, "")
	requireRoutes(t, routes, 1)
	rendered, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{fmt.Sprintf("%v", routes), fmt.Sprintf("%+v", routes), string(rendered)} {
		if strings.Contains(text, "sk-must-not-leak") || strings.Contains(text, "sk-auth-secret") {
			t.Fatalf("routes 泄漏供应商配置: %s", text)
		}
	}
}
