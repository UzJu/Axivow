package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestListModelAddressesAggregatesAndPagesInSQL(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	first, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "mac-studio", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	second, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "win-build", OS: "windows", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	seed := func(assetID, product, model, endpointID, key, rawAddress string) {
		asset := inventory.Asset{
			ID: assetID, AssetType: inventory.AssetTypeModelEndpoint,
			Name: model, AgentProduct: product, Observed: true,
		}
		version := inventory.AssetVersion{Version: "1", ContentHash: "hash-" + key, ContentState: "pending_upload", ByteSize: 1}
		meta := map[string]any{"model": model, "endpoint": rawAddress}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version,
			modelObservation(endpointID, product, "settings", key, meta)); err != nil {
			t.Fatalf("Upsert %s: %v", key, err)
		}
	}
	// The first address exercises the SQL parser: uppercase scheme and host, a
	// trailing dot on the host, an explicit default port and a trailing path
	// slash must all fold into https://api.deepseek.com:443/v1.
	seed("00000000-0000-4000-8000-000000000501", "codex", "deepseek-flash", first.ID, "model:deepseek-flash",
		"HTTPS://API.DeepSeek.COM.:443/v1/")
	seed("00000000-0000-4000-8000-000000000502", "codex", "deepseek-chat", second.ID, "model:deepseek-chat",
		"https://api.deepseek.com/v2")
	seed("00000000-0000-4000-8000-000000000503", "claudecode", "gpt-4o", first.ID, "model:gpt-4o",
		"https://api.openai.com/v1")
	seed("00000000-0000-4000-8000-000000000504", "codex", "local-llm", second.ID, "model:local-llm",
		"HTTP://LocalHost:8080/API/")

	page, err := store.ListModelAddresses(ctx, orgID, "", 0, 2)
	if err != nil {
		t.Fatalf("ListModelAddresses: %v", err)
	}
	if page.Total != 3 || page.ScannedModels != 4 {
		t.Fatalf("total/scanned = %d/%d，期望 3/4", page.Total, page.ScannedModels)
	}
	if len(page.Items) != 2 {
		t.Fatalf("第一页行数 = %d，期望 2: %+v", len(page.Items), page.Items)
	}
	deepseek := page.Items[0]
	if deepseek.Host != "api.deepseek.com" || deepseek.Port != 443 {
		t.Fatalf("首行 host:port = %s:%d", deepseek.Host, deepseek.Port)
	}
	if deepseek.ModelCount != 2 {
		t.Fatalf("关联模型数 = %d，期望 2", deepseek.ModelCount)
	}
	if len(deepseek.Models) != 2 || deepseek.Models[0] != "deepseek-chat" || deepseek.Models[1] != "deepseek-flash" {
		t.Fatalf("模型样本 = %v", deepseek.Models)
	}
	if len(deepseek.Products) != 1 || deepseek.Products[0] != "codex" {
		t.Fatalf("产品 = %v", deepseek.Products)
	}
	if deepseek.AddressClass != inventory.EndpointClassOfficial {
		t.Fatalf("地址分类 = %q", deepseek.AddressClass)
	}
	if deepseek.Address != "https://api.deepseek.com:443/v2" {
		t.Fatalf("样本地址 = %q，期望使用最高优先级身份的地址", deepseek.Address)
	}
	wantKeys := []string{"https://api.deepseek.com:443/v1", "https://api.deepseek.com:443/v2"}
	if len(deepseek.Keys) != len(wantKeys) {
		t.Fatalf("规范化 key = %v", deepseek.Keys)
	}
	for i := range wantKeys {
		if deepseek.Keys[i] != wantKeys[i] {
			t.Fatalf("规范化 key = %v，期望 %v", deepseek.Keys, wantKeys)
		}
	}
	if page.Items[1].Host != "api.openai.com" || page.Items[1].Port != 443 {
		t.Fatalf("第二行 = %+v", page.Items[1])
	}

	// The second page is reachable and keeps the same exact total.
	last, err := store.ListModelAddresses(ctx, orgID, "", 2, 2)
	if err != nil {
		t.Fatalf("ListModelAddresses 第二页: %v", err)
	}
	if last.Total != 3 || len(last.Items) != 1 {
		t.Fatalf("第二页 = total %d rows %d", last.Total, len(last.Items))
	}
	local := last.Items[0]
	if local.Host != "localhost" || local.Port != 8080 {
		t.Fatalf("本地地址 = %s:%d", local.Host, local.Port)
	}
	if local.Address != "http://localhost:8080/API" {
		t.Fatalf("本地规范化地址 = %q", local.Address)
	}
	if local.AddressClass != inventory.EndpointClassSelfHosted {
		t.Fatalf("本地地址分类 = %q", local.AddressClass)
	}

	// A page past the end still reports the exact totals and no rows.
	empty, err := store.ListModelAddresses(ctx, orgID, "", 10, 2)
	if err != nil {
		t.Fatalf("越过末页: %v", err)
	}
	if empty.Total != 3 || empty.ScannedModels != 4 || len(empty.Items) != 0 {
		t.Fatalf("越过末页 = total %d scanned %d rows %d", empty.Total, empty.ScannedModels, len(empty.Items))
	}
}

func TestListModelAddressesFiltersByHostModelAndProduct(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "mac-studio", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	seed := func(assetID, product, model, key, rawAddress string) {
		asset := inventory.Asset{
			ID: assetID, AssetType: inventory.AssetTypeModelEndpoint,
			Name: model, AgentProduct: product, Observed: true,
		}
		version := inventory.AssetVersion{Version: "1", ContentHash: "hash-" + key, ContentState: "pending_upload", ByteSize: 1}
		meta := map[string]any{"model": model, "endpoint": rawAddress}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version,
			modelObservation(endpoint.ID, product, "settings", key, meta)); err != nil {
			t.Fatalf("Upsert %s: %v", key, err)
		}
	}
	seed("00000000-0000-4000-8000-000000000511", "codex", "deepseek-flash", "model:deepseek-flash",
		"https://api.deepseek.com/v1")
	seed("00000000-0000-4000-8000-000000000512", "claudecode", "gpt-4o", "model:gpt-4o",
		"https://relay.example.com:8443/v1")

	cases := []struct {
		query string
		total int
		host  string
	}{
		{"CLAUDE", 1, "relay.example.com"},
		{"deepseek", 1, "api.deepseek.com"},
		{"relay.example", 1, "relay.example.com"},
		{"codex", 1, "api.deepseek.com"},
		{"missing", 0, ""},
		// LIKE wildcards in user input match literally, like the previous
		// in-memory strings.Contains filter.
		{"%", 0, ""},
	}
	for _, tc := range cases {
		page, err := store.ListModelAddresses(ctx, orgID, tc.query, 0, 50)
		if err != nil {
			t.Fatalf("query %q: %v", tc.query, err)
		}
		if page.Total != tc.total {
			t.Fatalf("query %q total = %d，期望 %d", tc.query, page.Total, tc.total)
		}
		if tc.total > 0 && (len(page.Items) != 1 || page.Items[0].Host != tc.host) {
			t.Fatalf("query %q rows = %+v", tc.query, page.Items)
		}
		if page.ScannedModels != 2 {
			t.Fatalf("query %q scanned = %d，期望 2", tc.query, page.ScannedModels)
		}
	}
}
