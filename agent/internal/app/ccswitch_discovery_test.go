package app

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/localproxy"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func ccTestActiveRoute(app, endpoint, upstream, provider string) localproxy.Route {
	return localproxy.Route{
		App:          app,
		Mode:         localproxy.ModeProxy,
		Attached:     true,
		Endpoint:     endpoint,
		Upstream:     upstream,
		ProviderID:   provider,
		ProviderName: provider,
		Role:         localproxy.RolePrimary,
		InUse:        true,
		Configured:   true,
		ProxyEnabled: true,
	}
}

func ccTestConfiguredRoute(app, endpoint, upstream, provider string) localproxy.Route {
	route := ccTestActiveRoute(app, endpoint, upstream, provider)
	route.Role = localproxy.RoleConfigured
	route.InUse = false
	return route
}

func findSnapshot(snapshots []inventory.Snapshot, product string) *inventory.Snapshot {
	for i := range snapshots {
		if snapshots[i].AgentProduct == product {
			return &snapshots[i]
		}
	}
	return nil
}

func assetEndpoints(snap inventory.Snapshot) map[string]bool {
	out := map[string]bool{}
	for _, asset := range snap.Assets {
		if endpoint, _ := asset.Metadata["endpoint"].(string); endpoint != "" {
			out[endpoint] = true
		}
		if endpoint, _ := asset.Metadata["base_url"].(string); endpoint != "" {
			out[endpoint] = true
		}
	}
	return out
}

// TestMergeCCSwitchSnapshotsMergesAndCreates 验证 Codex 快照中的回环 base_url
// 被替换为真实上游，同时没有适配器的 Gemini 产品获得独立快照；所有已配置
// 供应商都进入资产。
func TestMergeCCSwitchSnapshotsMergesAndCreates(t *testing.T) {
	now := time.Now().UTC()
	snapshots := []inventory.Snapshot{{
		ScanID:       "codex-test",
		SourceScope:  "codex",
		AgentProduct: "codex",
		Complete:     true,
		Assets: []inventory.Asset{{
			AssetID:         "loopback",
			AssetType:       inventory.AssetModelEndpoint,
			SourceScope:     "codex-user-config:/home/u",
			SourceKey:       "codex:provider:custom",
			PermissionState: inventory.PermissionObserved,
			AgentProduct:    "codex",
			Metadata: map[string]any{
				"base_url": "http://127.0.0.1:15721/codex/v1",
				"source":   "config_toml",
			},
		}},
	}}

	codexActive := ccTestActiveRoute(localproxy.AppCodex, "http://127.0.0.1:15721/codex/v1", "https://codex.example.com/v1", "c1")
	codexExtra := ccTestConfiguredRoute(localproxy.AppCodex, "http://127.0.0.1:15721/codex/v1", "https://codex-other.example.com/v1", "c2")
	gemini := ccTestActiveRoute(localproxy.AppGemini, "http://127.0.0.1:15721/gemini", "https://gemini.example.com", "g1")

	out, current := mergeCCSwitchSnapshots(snapshots, []ccSwitchHomeRoutes{{
		home:     "/home/u",
		routes:   []localproxy.Route{codexActive, codexExtra, gemini},
		coverage: localproxy.Coverage{Installed: true, Complete: true},
	}}, nil, now)

	codex := findSnapshot(out, "codex")
	if codex == nil {
		t.Fatal("缺少 codex 快照")
	}
	endpoints := assetEndpoints(*codex)
	if endpoints["http://127.0.0.1:15721/codex/v1"] {
		t.Fatal("Codex 回环 base_url 应被替换")
	}
	for _, want := range []string{"https://codex.example.com/v1", "https://codex-other.example.com/v1"} {
		if !endpoints[want] {
			t.Fatalf("Codex 快照缺少供应商 %s: %+v", want, endpoints)
		}
	}

	geminiSnap := findSnapshot(out, "gemini-cli")
	if geminiSnap == nil {
		t.Fatal("缺少 gemini-cli 独立快照")
	}
	if len(geminiSnap.Assets) != 1 {
		t.Fatalf("gemini assets = %+v", geminiSnap.Assets)
	}
	asset := geminiSnap.Assets[0]
	if asset.Metadata["cc_switch_app"] != localproxy.AppGemini || asset.Metadata["in_use"] != true {
		t.Fatalf("gemini metadata = %+v", asset.Metadata)
	}
	if asset.AgentProduct != "gemini-cli" || asset.AssetID == "" {
		t.Fatalf("gemini asset identity = %+v", asset)
	}
	if !current["codex"] || !current["gemini-cli"] {
		t.Fatalf("current products = %v", current)
	}
}

// TestMergeCCSwitchSnapshotsKeepsNonActiveEndpoints 验证 direct/未在用路由不
// 删除客户端端点；同一上游已由产品配置报告时不重复追加。
func TestMergeCCSwitchSnapshotsKeepsNonActiveEndpoints(t *testing.T) {
	now := time.Now().UTC()
	snapshots := []inventory.Snapshot{{
		ScanID:       "codex-test",
		SourceScope:  "codex",
		AgentProduct: "codex",
		Complete:     true,
		Assets: []inventory.Asset{{
			AssetID:      "direct",
			AssetType:    inventory.AssetModelEndpoint,
			SourceScope:  "codex-user-config:/home/u",
			SourceKey:    "codex:provider:custom",
			AgentProduct: "codex",
			Metadata: map[string]any{
				"base_url": "https://codex.example.com/v1",
				"source":   "config_toml",
			},
		}},
	}}
	direct := ccTestActiveRoute(localproxy.AppCodex, "", "https://codex.example.com/v1", "c1")
	direct.Mode = localproxy.ModeDirect
	direct.InUse = true

	out, _ := mergeCCSwitchSnapshots(snapshots, []ccSwitchHomeRoutes{{
		home:     "/home/u",
		routes:   []localproxy.Route{direct},
		coverage: localproxy.Coverage{Installed: true, Complete: true},
	}}, nil, now)

	codex := findSnapshot(out, "codex")
	if codex == nil || len(codex.Assets) != 1 {
		t.Fatalf("direct 模式不应替换或重复追加: %+v", codex)
	}
	if got := codex.Assets[0].Metadata["base_url"]; got != "https://codex.example.com/v1" {
		t.Fatalf("base_url = %v", got)
	}
}

// TestMergeCCSwitchSnapshotsRetiresVanishedProduct 验证上一轮只有 CC Switch
// 来源的产品在供应商全部消失后收到一条完整空快照，用于回收旧观测。
func TestMergeCCSwitchSnapshotsRetiresVanishedProduct(t *testing.T) {
	now := time.Now().UTC()
	out, current := mergeCCSwitchSnapshots(nil, []ccSwitchHomeRoutes{{
		home:     "/home/u",
		coverage: localproxy.Coverage{Installed: true, Complete: true},
	}}, map[string]bool{"gemini-cli": true}, now)

	if len(out) != 1 {
		t.Fatalf("snapshots = %+v", out)
	}
	if out[0].AgentProduct != "gemini-cli" || !out[0].Complete || len(out[0].Assets) != 0 {
		t.Fatalf("retire snapshot = %+v", out[0])
	}
	if current["gemini-cli"] {
		t.Fatalf("current = %v", current)
	}
}

// TestMergeCCSwitchSnapshotsMarksIncomplete 验证 CC Switch 配置读取不全时，
// 接收到资产的产品快照标记为不完整，避免 Backend 推断资产移除。
func TestMergeCCSwitchSnapshotsMarksIncomplete(t *testing.T) {
	now := time.Now().UTC()
	route := ccTestActiveRoute(localproxy.AppGemini, "http://127.0.0.1:15721/gemini", "https://gemini.example.com", "g1")
	out, _ := mergeCCSwitchSnapshots(nil, []ccSwitchHomeRoutes{{
		home:     "/home/u",
		routes:   []localproxy.Route{route},
		coverage: localproxy.Coverage{Installed: true, Complete: false, Reason: "db_unreadable"},
	}}, nil, now)

	snap := findSnapshot(out, "gemini-cli")
	if snap == nil || snap.Complete {
		t.Fatalf("快照应标记不完整: %+v", snap)
	}
}

// TestCCSwitchProductSanitizesUnknownApp 验证未知 app_type 只在字符集和长度
// 受限时作为产品 ID，其他值回退到固定标识。
func TestCCSwitchProductSanitizesUnknownApp(t *testing.T) {
	if got := ccSwitchProduct("custom-agent"); got != "custom-agent" {
		t.Fatalf("known charset product = %q", got)
	}
	for _, app := range []string{"bad app", "bad/app", "\x00evil"} {
		if got := ccSwitchProduct(app); got != "cc-switch-other" {
			t.Fatalf("ccSwitchProduct(%q) = %q", app, got)
		}
	}
}
