package claudecode

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/discovery/localproxy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	desktop3PEndpoint = "http://127.0.0.1:15721/claude-desktop"
	desktop3PUpstream = "https://desktop-upstream.example.com/claude"
)

// writeDesktop3PProfiles 在 Claude Desktop 3p 配置目录写入合成 profile。
// 返回写入的文件路径（排序后与 Desktop3PConfigPaths 一致）。
func writeDesktop3PProfiles(t *testing.T, home string, profiles map[string]string) []string {
	t.Helper()
	dirs := desktop3PConfigDirs(home)
	if len(dirs) == 0 {
		t.Fatal("desktop3PConfigDirs 为空")
	}
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	// 稳定写入顺序，便于断言。
	sort.Strings(names)
	var paths []string
	for _, name := range names {
		path := filepath.Join(dirs[0], name)
		writeFixture(t, path, profiles[name])
		paths = append(paths, path)
	}
	return paths
}

// TestDesktop3PConfigPathsExcludesMetaAndSorts 验证只枚举 profile 文件、排除
// `_meta.json` 且结果稳定排序。
func TestDesktop3PConfigPathsExcludesMetaAndSorts(t *testing.T) {
	home := t.TempDir()
	dir := desktop3PConfigDirs(home)[0]
	writeFixture(t, filepath.Join(dir, "_meta.json"), `{"active":"gateway"}`)
	writeFixture(t, filepath.Join(dir, "zeta.json"), `{}`)
	writeFixture(t, filepath.Join(dir, "alpha.json"), `{}`)

	paths := Desktop3PConfigPaths(home)
	want := []string{filepath.Join(dir, "alpha.json"), filepath.Join(dir, "zeta.json")}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("Desktop3PConfigPaths = %v，期望 %v", paths, want)
	}
}

// TestDiscoverDesktop3PEndpoint 验证 3p 配置被解析为模型端点资产，元数据正确，
// 且快照绝不包含 inferenceGatewayApiKey 凭证值。
func TestDiscoverDesktop3PEndpoint(t *testing.T) {
	home := t.TempDir()
	config := `{"inferenceGatewayBaseUrl":"http://127.0.0.1:15721/claude-desktop","inferenceProvider":"gateway","inferenceGatewayApiKey":"fake-desktop-secret"}`
	paths := writeDesktop3PProfiles(t, home, map[string]string{"gateway.json": config})
	if got := Desktop3PConfigPaths(home); !reflect.DeepEqual(got, paths) {
		t.Fatalf("Desktop3PConfigPaths = %v，期望 %v", got, paths)
	}

	snapshot := Discover(context.Background(), testOptions(home))

	asset, ok := findModelEndpoint(snapshot, desktop3PEndpoint)
	if !ok {
		t.Fatal("未发现 Claude Desktop 3p 端点资产")
	}
	if asset.SourceScope != scopedScope("desktop-3p", home) {
		t.Errorf("SourceScope = %q", asset.SourceScope)
	}
	if asset.SourcePath != paths[0] {
		t.Errorf("SourcePath = %q，期望 %q", asset.SourcePath, paths[0])
	}
	if asset.SourceHash == "" {
		t.Error("缺少 SourceHash")
	}
	wantMeta := map[string]any{
		"endpoint":         desktop3PEndpoint,
		"source":           "claude-desktop-3p",
		"config_key":       "inferenceGatewayBaseUrl",
		"gateway_provider": "gateway",
		"profile":          "gateway",
		"app_surface":      "desktop",
	}
	for key, want := range wantMeta {
		if got, ok := asset.Metadata[key]; !ok || got != want {
			t.Errorf("metadata[%q] = %v（存在=%v），期望 %v", key, got, ok, want)
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fake-desktop-secret") {
		t.Fatal("快照泄漏了 inferenceGatewayApiKey 凭证值")
	}
	assetData, err := json.Marshal(asset)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(assetData), "fake-desktop-secret") {
		t.Fatal("端点资产泄漏了 inferenceGatewayApiKey 凭证值")
	}
}

// TestDiscoverDesktop3PInvalidConfig 验证解析失败使扫描不完整且不产生占位资产，
// 无效或空地址跳过但不计缺口。
func TestDiscoverDesktop3PInvalidConfig(t *testing.T) {
	t.Run("invalid json", func(t *testing.T) {
		home := t.TempDir()
		writeDesktop3PProfiles(t, home, map[string]string{"broken.json": `{not json`})
		assets, ok := discoverDesktop3PEndpoints(testOptions(home))
		if ok {
			t.Fatal("3p 配置解析失败应标记不完整")
		}
		if len(assets) != 0 {
			t.Fatalf("解析失败不应产生占位资产: %+v", assets)
		}
	})

	t.Run("invalid url is skipped", func(t *testing.T) {
		home := t.TempDir()
		writeDesktop3PProfiles(t, home, map[string]string{
			"empty.json": `{"inferenceGatewayBaseUrl":"   "}`,
			"bad.json":   `{"inferenceGatewayBaseUrl":"not-a-url"}`,
		})
		assets, ok := discoverDesktop3PEndpoints(testOptions(home))
		if !ok {
			t.Fatal("无效地址跳过不应标记不完整")
		}
		if len(assets) != 0 {
			t.Fatalf("无效地址不应产出资产: %+v", assets)
		}
	})
}

// TestDiscoverDesktop3PModels 验证只提取字符串型的 id/name/model 或字符串条目，
// 忽略非字符串值。
func TestDiscoverDesktop3PModels(t *testing.T) {
	home := t.TempDir()
	config := `{"inferenceGatewayBaseUrl":"https://gateway.example.com/v1","inferenceModels":[{"id":"m1","name":"Model One","model":"m1-model","weight":3},"m2",{"model":42},{"id":123}]}`
	writeDesktop3PProfiles(t, home, map[string]string{"multi.json": config})

	assets, ok := discoverDesktop3PEndpoints(testOptions(home))
	if !ok {
		t.Fatal("解析 3p 模型不应标记不完整")
	}
	if len(assets) != 1 {
		t.Fatalf("assets = %d，期望 1", len(assets))
	}
	models, _ := assets[0].Metadata["models"].([]string)
	want := []string{"m1", "Model One", "m1-model", "m2"}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("models = %v，期望 %v", models, want)
	}
}

// TestDiscoverDesktop3PRouteReplacesLoopback 验证注入 claude-desktop 假路由后，
// 指向代理的 3p 回环资产被替换为真实上游；上游资产不带 env_var，改为
// client_config_key，且回环端点不再保留。
func TestDiscoverDesktop3PRouteReplacesLoopback(t *testing.T) {
	home := t.TempDir()
	config := `{"inferenceGatewayBaseUrl":"http://127.0.0.1:15721/claude-desktop","inferenceProvider":"gateway","inferenceGatewayApiKey":"fake-desktop-secret"}`
	writeDesktop3PProfiles(t, home, map[string]string{"gateway.json": config})

	route := localproxy.Route{
		App:              localproxy.AppClaudeDesktop,
		Mode:             localproxy.ModeProxy,
		Attached:         true,
		ProxyEnabled:     true,
		Listen:           "127.0.0.1:15721",
		Endpoint:         desktop3PEndpoint,
		Upstream:         desktop3PUpstream,
		ProviderID:       "desktop-p1",
		ProviderName:     "Desktop Gateway",
		ProviderCategory: "third_party",
		Role:             localproxy.RolePrimary,
		InUse:            true,
		Configured:       true,
		SourcePath:       "/tmp/cc-switch/cc-switch.db",
		Provenance:       []string{"cc-switch/live-state.json"},
	}
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{route},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)

	upstream, ok := findModelEndpoint(snapshot, desktop3PUpstream)
	if !ok {
		t.Fatal("未产出 claude-desktop 上游端点资产")
	}
	if _, ok := findModelEndpoint(snapshot, desktop3PEndpoint); ok {
		t.Fatal("代理生效时不应保留 3p 回环端点资产")
	}
	if _, ok := upstream.Metadata["env_var"]; ok {
		t.Fatal("claude-desktop 上游资产不应带 env_var")
	}
	if got := upstream.Metadata["client_config_key"]; got != "inferenceGatewayBaseUrl" {
		t.Errorf("client_config_key = %v", got)
	}
	wantMeta := map[string]any{
		"endpoint":       desktop3PUpstream,
		"source":         "cc-switch",
		"route":          "local_proxy",
		"proxy_endpoint": desktop3PEndpoint,
		"proxy_listen":   "127.0.0.1:15721",
		"route_role":     "primary",
		"provider_id":    "desktop-p1",
		"secrets_read":   false,
	}
	for key, want := range wantMeta {
		if got, ok := upstream.Metadata[key]; !ok || got != want {
			t.Errorf("metadata[%q] = %v（存在=%v），期望 %v", key, got, ok, want)
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fake-desktop-secret") {
		t.Fatal("快照泄漏了 inferenceGatewayApiKey 凭证值")
	}
	// 该端口上的非 3p 端点（例如 settings 直连）不属于 desktop 路由，必须保留。
	for _, a := range snapshot.Assets {
		if a.AssetType == inventory.AssetModelEndpoint {
			if source, _ := a.Metadata["source"].(string); source == "claude-desktop-3p" {
				t.Fatalf("命中的 3p 资产应被替换，仍存在 %s", a.SourceKey)
			}
		}
	}
}

// TestDiscoverDesktop3PNonLoopbackAssetKept 验证 3p 配置指向非代理地址时不被
// 删除（即使存在一条 claude-desktop 路由）。
func TestDiscoverDesktop3PNonLoopbackAssetKept(t *testing.T) {
	home := t.TempDir()
	const directEndpoint = "https://gateway.example.com/v1"
	config := `{"inferenceGatewayBaseUrl":"https://gateway.example.com/v1","inferenceProvider":"gateway"}`
	writeDesktop3PProfiles(t, home, map[string]string{"direct.json": config})

	route := localproxy.Route{
		App:          localproxy.AppClaudeDesktop,
		Mode:         localproxy.ModeProxy,
		Attached:     true,
		ProxyEnabled: true,
		Listen:       "127.0.0.1:15721",
		Endpoint:     desktop3PEndpoint,
		Upstream:     desktop3PUpstream,
		ProviderID:   "desktop-p1",
		Role:         localproxy.RolePrimary,
		InUse:        true,
		Configured:   true,
	}
	opts := withProxyRoutes(testOptions(home), []localproxy.Route{route},
		localproxy.Coverage{Installed: true, Complete: true})

	snapshot := Discover(context.Background(), opts)
	if _, ok := findModelEndpoint(snapshot, directEndpoint); !ok {
		t.Fatal("非回环 3p 资产不应被删除")
	}
}
