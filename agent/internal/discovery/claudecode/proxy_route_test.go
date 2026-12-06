package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/discovery/localproxy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	testProxyEndpoint = "http://127.0.0.1:15721"
	testProxyUpstream = "https://upstream.example.com/anthropic"
)

// writeProxySettings 写入只含模型端点与一个凭证值的用户级 settings.json，
// 用于验证回环端点替换且凭证值绝不进入快照。
func writeProxySettings(t *testing.T, home, endpoint string) {
	t.Helper()
	settings := fmt.Sprintf(
		`{"env":{"ANTHROPIC_BASE_URL":%q,"ANTHROPIC_AUTH_TOKEN":"sk-must-not-leak"}}`,
		endpoint,
	)
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), settings)
}

// activeProxyRoute 返回一条当前生效、带真实上游的 CC Switch 路由。
func activeProxyRoute() localproxy.Route {
	return localproxy.Route{
		App:              localproxy.AppClaude,
		Mode:             localproxy.ModeProxy,
		Attached:         true,
		ProxyEnabled:     true,
		Listen:           "127.0.0.1:15721",
		Endpoint:         testProxyEndpoint,
		Upstream:         testProxyUpstream,
		ProviderID:       "p1",
		ProviderName:     "DeepSeek",
		ProviderCategory: "cn_official",
		Role:             localproxy.RolePrimary,
		InUse:            true,
		Configured:       true,
		SourcePath:       "/tmp/cc-switch/config.json",
		Provenance:       []string{"providers"},
	}
}

// withProxyRoutes 在测试选项上注入合成代理路由。
func withProxyRoutes(opts Options, routes []localproxy.Route, coverage localproxy.Coverage) Options {
	opts.resolveLocalProxy = func(context.Context, string) ([]localproxy.Route, localproxy.Coverage) {
		return routes, coverage
	}
	return opts
}

// findModelEndpoint 按 metadata.endpoint 查找模型端点资产。
func findModelEndpoint(snapshot inventory.Snapshot, endpoint string) (inventory.Asset, bool) {
	for _, a := range snapshot.Assets {
		if a.AssetType != inventory.AssetModelEndpoint {
			continue
		}
		if ep, _ := a.Metadata["endpoint"].(string); ep == endpoint {
			return a, true
		}
	}
	return inventory.Asset{}, false
}

// TestDiscoverReplacesLocalProxyEndpointWithUpstream 验证 settings 指向生效的
// 本机代理路由时，回环端点被真实上游替换，且凭证值不进入快照。
func TestDiscoverReplacesLocalProxyEndpointWithUpstream(t *testing.T) {
	home := t.TempDir()
	writeProxySettings(t, home, testProxyEndpoint)
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{activeProxyRoute()},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	upstream, ok := findModelEndpoint(snapshot, testProxyUpstream)
	if !ok {
		t.Fatal("未产出本机代理的真实上游端点资产")
	}
	if _, ok := findModelEndpoint(snapshot, testProxyEndpoint); ok {
		t.Fatal("代理生效时不应保留回环端点资产")
	}

	scope := scopedScope("cc-switch", home)
	wantKey := "endpoint:ANTHROPIC_BASE_URL:upstream:p1"
	if upstream.SourceScope != scope {
		t.Errorf("SourceScope = %q，期望 %q", upstream.SourceScope, scope)
	}
	if upstream.SourceKey != wantKey {
		t.Errorf("SourceKey = %q，期望 %q", upstream.SourceKey, wantKey)
	}
	if upstream.AssetID != assetID(inventory.AssetModelEndpoint, scope+":"+wantKey) {
		t.Error("上游资产 AssetID 与 scope+sourceKey 不一致")
	}
	if upstream.SourcePath != "/tmp/cc-switch/config.json" {
		t.Errorf("SourcePath = %q", upstream.SourcePath)
	}

	wantMeta := map[string]any{
		"endpoint":          testProxyUpstream,
		"env_var":           "ANTHROPIC_BASE_URL",
		"source":            "cc-switch",
		"route":             "local_proxy",
		"proxy_endpoint":    testProxyEndpoint,
		"proxy_listen":      "127.0.0.1:15721",
		"proxy_enabled":     true,
		"proxy_mode":        "proxy",
		"provider_id":       "p1",
		"provider_label":    "DeepSeek",
		"provider_category": "cn_official",
		"route_role":        "primary",
		"attached":          true,
		"config_key":        "providers.settings_config.env.ANTHROPIC_BASE_URL",
		"secrets_read":      false,
	}
	for key, want := range wantMeta {
		if got, ok := upstream.Metadata[key]; !ok || got != want {
			t.Errorf("metadata[%q] = %v（存在=%v），期望 %v", key, got, ok, want)
		}
	}
	if _, ok := upstream.Metadata["provenance"]; !ok {
		t.Error("缺少 metadata.provenance")
	}
	// 后端会把 provider/name 键误判为 provider 资产，不得出现。
	for _, forbidden := range []string{"provider", "name"} {
		if _, ok := upstream.Metadata[forbidden]; ok {
			t.Errorf("不应使用 metadata[%q]", forbidden)
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sk-must-not-leak") {
		t.Fatal("快照泄漏了 settings 中的凭证值")
	}
}

// TestDiscoverKeepsEndpointWhenProxyPortDoesNotMatch 验证 settings 指向的端口
// 与代理路由不匹配时，回环资产保留，同时仍从代理配置产出上游资产。
func TestDiscoverKeepsEndpointWhenProxyPortDoesNotMatch(t *testing.T) {
	home := t.TempDir()
	const directEndpoint = "http://127.0.0.1:9998"
	writeProxySettings(t, home, directEndpoint)
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{activeProxyRoute()},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	if _, ok := findModelEndpoint(snapshot, directEndpoint); !ok {
		t.Fatal("与代理路由不匹配的回环端点资产不应被删除")
	}
	if _, ok := findModelEndpoint(snapshot, testProxyUpstream); !ok {
		t.Fatal("代理配置中的上游资产仍应产出")
	}
}

// TestDiscoverDetachedProxyRouteDoesNotReplaceLoopback 验证代理未附加到客户端
// （attached=false）时：已配置供应商仍作为上游资产上报（in_use=true），但不会
// 替换客户端回环端点。
func TestDiscoverDetachedProxyRouteDoesNotReplaceLoopback(t *testing.T) {
	home := t.TempDir()
	writeProxySettings(t, home, testProxyEndpoint)
	detached := activeProxyRoute()
	detached.Attached = false
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{detached},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	if _, ok := findModelEndpoint(snapshot, testProxyEndpoint); !ok {
		t.Fatal("代理未生效时回环端点资产应保留")
	}
	upstream, ok := findModelEndpoint(snapshot, testProxyUpstream)
	if !ok {
		t.Fatal("已配置供应商仍应产出上游资产")
	}
	if got := upstream.Metadata["in_use"]; got != true {
		t.Errorf("in_use = %v，期望 true", got)
	}
	if !snapshot.Complete {
		t.Fatal("代理未生效且覆盖完整时不应标记 incomplete")
	}
}

// TestDiscoverProxyCoverageAffectsComplete 验证代理已安装但配置不全使快照
// incomplete；未安装代理不影响 Complete。
func TestDiscoverProxyCoverageAffectsComplete(t *testing.T) {
	t.Run("installed incomplete", func(t *testing.T) {
		home := t.TempDir()
		opts := withProxyRoutes(testOptions(home), nil,
			localproxy.Coverage{Installed: true, Complete: false, Reason: "schema unknown"})
		snapshot := Discover(context.Background(), opts)
		if snapshot.Complete {
			t.Fatal("代理已安装但配置读取不全时应标记 incomplete")
		}
	})

	t.Run("not installed", func(t *testing.T) {
		home := t.TempDir()
		opts := withProxyRoutes(testOptions(home), nil,
			localproxy.Coverage{Installed: false, Complete: false})
		snapshot := Discover(context.Background(), opts)
		if !snapshot.Complete {
			t.Fatal("代理未安装不应影响 Complete")
		}
	})
}

// TestDiscoverProxyRouteWithoutUpstream 验证没有上游地址的路由不产出资产，
// 回环端点资产保留。
func TestDiscoverProxyRouteWithoutUpstream(t *testing.T) {
	home := t.TempDir()
	writeProxySettings(t, home, testProxyEndpoint)
	route := activeProxyRoute()
	route.Upstream = ""
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{route},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	if _, ok := findModelEndpoint(snapshot, testProxyEndpoint); !ok {
		t.Fatal("路由缺少上游时回环端点资产应保留")
	}
	for _, a := range snapshot.Assets {
		if source, _ := a.Metadata["source"].(string); source == "cc-switch" {
			t.Fatalf("路由缺少上游时不应产出 cc-switch 资产：%s", a.SourceKey)
		}
	}
}

// TestDiscoverProxyRoutesDedupeByProvider 验证同一供应商的多条生效路由只产出
// 一条上游资产，且 providerID 为空时回退使用归一化上游做 source key。
func TestDiscoverProxyRoutesDedupeByProvider(t *testing.T) {
	home := t.TempDir()
	writeProxySettings(t, home, testProxyEndpoint)
	second := activeProxyRoute()
	second.Role = localproxy.RoleStackMember
	third := activeProxyRoute()
	third.ProviderID = ""
	third.ProviderName = ""
	opts := withProxyRoutes(testOptions(home),
		[]localproxy.Route{activeProxyRoute(), second, third},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	count := 0
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetModelEndpoint {
			if source, _ := a.Metadata["source"].(string); source == "cc-switch" {
				count++
			}
		}
	}
	if count != 2 {
		t.Fatalf("期望按 source key 去重后 2 条上游资产（p1 与空 providerID），实际 %d", count)
	}
	if _, ok := findModelEndpoint(snapshot, testProxyUpstream); !ok {
		t.Fatal("缺少上游资产")
	}
}

// desktopProxyRoute 返回一条当前生效的 Claude Desktop 路由，端点带
// /claude-desktop 路径，与 Claude Code 共用端口。
func desktopProxyRoute() localproxy.Route {
	return localproxy.Route{
		App:              localproxy.AppClaudeDesktop,
		Mode:             localproxy.ModeProxy,
		Attached:         true,
		ProxyEnabled:     true,
		Listen:           "127.0.0.1:15721",
		Endpoint:         testProxyEndpoint + "/claude-desktop",
		Upstream:         "https://desktop-upstream.example.com/claude",
		ProviderID:       "desktop-p1",
		ProviderName:     "Desktop Gateway",
		ProviderCategory: "third_party",
		Role:             localproxy.RolePrimary,
		InUse:            true,
		Configured:       true,
		SourcePath:       "/tmp/cc-switch/cc-switch.db",
		Provenance:       []string{"cc-switch/live-state.json"},
	}
}

// TestDiscoverClaudeRouteDoesNotMatchDesktopPath 验证 Claude Code 路由不匹配
// /claude-desktop 端点，两个共享端口的应用不会互相替换。
func TestDiscoverClaudeRouteDoesNotMatchDesktopPath(t *testing.T) {
	home := t.TempDir()
	const desktopSettingsEndpoint = testProxyEndpoint + "/claude-desktop"
	writeProxySettings(t, home, desktopSettingsEndpoint)
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{activeProxyRoute()},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	if _, ok := findModelEndpoint(snapshot, desktopSettingsEndpoint); !ok {
		t.Fatal("Claude Code 路由不应删除 /claude-desktop 端点资产")
	}
}

// TestDiscoverConfiguredRouteDoesNotReplaceLoopback 验证已配置但未在用
// （in_use=false）的路由仍上报上游资产，但不替换客户端回环端点。
func TestDiscoverConfiguredRouteDoesNotReplaceLoopback(t *testing.T) {
	home := t.TempDir()
	writeProxySettings(t, home, testProxyEndpoint)
	configured := activeProxyRoute()
	configured.InUse = false
	configured.Role = localproxy.RoleConfigured
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{configured},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	if _, ok := findModelEndpoint(snapshot, testProxyEndpoint); !ok {
		t.Fatal("非在用路由不应删除回环端点资产")
	}
	upstream, ok := findModelEndpoint(snapshot, testProxyUpstream)
	if !ok {
		t.Fatal("已配置供应商仍应产出上游资产")
	}
	if got := upstream.Metadata["in_use"]; got != false {
		t.Errorf("in_use = %v，期望 false", got)
	}
	if got := upstream.Metadata["route_role"]; got != string(localproxy.RoleConfigured) {
		t.Errorf("route_role = %v", got)
	}
}

// TestDiscoverDesktopRouteReplacesDesktopPath 验证 Claude Desktop 路由只替换
// 带 /claude-desktop 路径的端点，且上游资产不带 env_var。
func TestDiscoverDesktopRouteReplacesDesktopPath(t *testing.T) {
	home := t.TempDir()
	const desktopSettingsEndpoint = testProxyEndpoint + "/claude-desktop"
	writeProxySettings(t, home, desktopSettingsEndpoint)
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{desktopProxyRoute()},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	upstream, ok := findModelEndpoint(snapshot, "https://desktop-upstream.example.com/claude")
	if !ok {
		t.Fatal("未产出 Claude Desktop 上游资产")
	}
	if _, ok := findModelEndpoint(snapshot, desktopSettingsEndpoint); ok {
		t.Fatal("Claude Desktop 路由应删除 /claude-desktop 端点资产")
	}
	if _, ok := upstream.Metadata["env_var"]; ok {
		t.Fatal("Claude Desktop 上游资产不应带 env_var")
	}
	if got := upstream.Metadata["client_config_key"]; got != "inferenceGatewayBaseUrl" {
		t.Errorf("client_config_key = %v", got)
	}
}
