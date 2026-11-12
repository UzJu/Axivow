package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func modelObservation(endpointID, product, scope, key string, meta map[string]any) inventory.EndpointAssetObservation {
	return inventory.EndpointAssetObservation{
		EndpointID: endpointID, AgentProduct: product, SourceScope: scope, SourceKey: key,
		SourcePath: "/home/.config/model", PermissionState: "observed", Metadata: meta,
	}
}

func TestModelUsageAggregatesTerminalsAndMergesProviderConfig(t *testing.T) {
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
	endpoints := []inventory.Endpoint{first, second}

	version := func(hash string) inventory.AssetVersion {
		return inventory.AssetVersion{Version: "1", ContentHash: hash, ContentState: "pending_upload", ByteSize: 1}
	}
	modelAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000101", AssetType: inventory.AssetTypeModelEndpoint, Name: "codex:model", AgentProduct: "codex", Observed: true}
	providerAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000105", AssetType: inventory.AssetTypeModelEndpoint, Name: "deepseek", AgentProduct: "codex", Observed: true}
	modelMeta := map[string]any{"model": "deepseek-flash", "model_provider": "deepseek"}
	providerMeta := map[string]any{"provider": "deepseek", "name": "deepseek", "base_url": "https://api.deepseek.com"}
	for _, endpoint := range endpoints {
		if err := store.UpsertAssetObservation(ctx, orgID, modelAsset, version("hash-model"),
			modelObservation(endpoint.ID, "codex", "codex-user-config", "codex:model", modelMeta)); err != nil {
			t.Fatalf("Upsert 模型声明: %v", err)
		}
		if err := store.UpsertAssetObservation(ctx, orgID, providerAsset, version("hash-provider"),
			modelObservation(endpoint.ID, "codex", "codex-user-config", "codex:provider:deepseek", providerMeta)); err != nil {
			t.Fatalf("Upsert 提供方配置: %v", err)
		}
	}

	claudeAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000102", AssetType: inventory.AssetTypeModelEndpoint, Name: "ANTHROPIC_BASE_URL", AgentProduct: "claude-code", Observed: true}
	codexAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000103", AssetType: inventory.AssetTypeModelEndpoint, Name: "gateway", AgentProduct: "codex", Observed: true}
	if err := store.UpsertAssetObservation(ctx, orgID, claudeAsset, version("hash-claude"),
		modelObservation(first.ID, "claude-code", "user-settings", "endpoint:ANTHROPIC_BASE_URL",
			map[string]any{"endpoint": "https://gateway.internal/v1"})); err != nil {
		t.Fatalf("Upsert Claude 端点: %v", err)
	}
	if err := store.UpsertAssetObservation(ctx, orgID, codexAsset, version("hash-codex"),
		modelObservation(second.ID, "codex", "codex-user-config", "codex:provider:gateway",
			map[string]any{"provider": "gateway", "base_url": "https://gateway.internal/v1"})); err != nil {
		t.Fatalf("Upsert Codex 端点: %v", err)
	}

	blockedAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000104", AssetType: inventory.AssetTypeModelEndpoint, Name: "codex:provider:blocked", AgentProduct: "codex", Observed: true}
	if err := store.UpsertAssetObservation(ctx, orgID, blockedAsset, version("hash-blocked"),
		modelObservation(first.ID, "codex", "codex-user-config", "codex:provider:blocked",
			map[string]any{"provider": "blocked"})); err != nil {
		t.Fatalf("Upsert 覆盖缺口: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE endpoint_asset_observations SET permission_state = 'permission_denied' WHERE asset_id = $1`, blockedAsset.ID); err != nil {
		t.Fatalf("设置覆盖缺口: %v", err)
	}

	for _, id := range []string{modelAsset.ID, claudeAsset.ID} {
		if _, err := store.ApproveAsset(ctx, orgID, id, true, nil); err != nil {
			t.Fatalf("ApproveAsset: %v", err)
		}
	}

	items, err := store.ListModelUsage(ctx, orgID, inventory.ModelUsageFilter{}, 0, 50)
	if err != nil {
		t.Fatalf("ListModelUsage: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("模型端点行数 = %d，期望 4: %+v", len(items), items)
	}
	byKey := map[string]inventory.ModelEndpointUsage{}
	for _, item := range items {
		byKey[item.Key] = item
	}

	// The declared model and the provider configuration it uses become one row,
	// with the provider's base_url attached as evidence.
	model := byKey["model:deepseek:deepseek-flash"]
	if model.Kind != "model" {
		t.Fatalf("模型行 kind = %q，期望 model", model.Kind)
	}
	if model.EndpointCount != 2 || model.AssetCount != 2 || model.ApprovedCount != 1 {
		t.Fatalf("模型声明聚合 = %+v", model)
	}
	if model.Metadata["base_url"] != "https://api.deepseek.com" {
		t.Fatalf("模型行未合并提供方地址: %+v", model.Metadata)
	}
	if model.Metadata["name"] != "deepseek" {
		t.Fatalf("模型行未合并提供方名称: %+v", model.Metadata)
	}
	if len(model.Addresses) != 1 || model.Addresses[0] != "https://api.deepseek.com" {
		t.Fatalf("模型行未聚合地址证据: %+v", model.Addresses)
	}
	if len(model.Products) != 1 || model.Products[0].EndpointCount != 2 {
		t.Fatalf("模型声明的产品分布 = %+v", model.Products)
	}

	// A bare endpoint stays an endpoint row, and a provider configuration that
	// no declaration references is labeled as a provider, never as a model.
	endpointRow, ok := byKey["url:https://gateway.internal/v1"]
	if !ok {
		t.Fatalf("未找到端点分组，keys = %v", keysOf(byKey))
	}
	if endpointRow.Kind != "endpoint" {
		t.Fatalf("端点行 kind = %q", endpointRow.Kind)
	}
	providerRow, ok := byKey["provider:gateway:https://gateway.internal/v1"]
	if !ok || providerRow.Kind != "provider" {
		t.Fatalf("提供方配置未单独标注: %+v（keys = %v）", providerRow, keysOf(byKey))
	}
	if providerRow.EndpointCount != 1 || providerRow.Products[0].AgentProduct != "codex" {
		t.Fatalf("提供方配置聚合 = %+v", providerRow)
	}

	blocked := byKey["provider:blocked:"]
	if blocked.CoverageCount != 1 || blocked.EndpointCount != 0 {
		t.Fatalf("覆盖缺口未单独汇总 = %+v", blocked)
	}

	summary, err := store.ModelUsageSummary(ctx, orgID, inventory.ModelUsageFilter{})
	if err != nil {
		t.Fatalf("ModelUsageSummary: %v", err)
	}
	if summary.ModelCount != 4 || summary.EndpointCount != 2 || summary.ProductCount != 2 ||
		summary.PendingAssets != 2 || summary.CoverageCount != 1 {
		t.Fatalf("汇总 = %+v", summary)
	}

	observations, obsTotal, err := store.ListModelUsageObservations(ctx, orgID, "model:deepseek:deepseek-flash", "", "", 0, 50)
	if err != nil {
		t.Fatalf("ListModelUsageObservations: %v", err)
	}
	if obsTotal != 2 || len(observations) != 2 {
		t.Fatalf("终端明细 = %d 条，total = %d（提供方配置不重复计为一次使用）", len(observations), obsTotal)
	}
	if observations[0].EndpointHostname == "" {
		t.Fatal("终端明细缺少 hostname")
	}

	filtered, filteredTotal, err := store.ListModelUsageObservations(ctx, orgID, "provider:gateway:https://gateway.internal/v1", "codex", "win", 0, 50)
	if err != nil {
		t.Fatalf("过滤终端明细: %v", err)
	}
	if filteredTotal != 1 || len(filtered) != 1 || filtered[0].AgentProduct != "codex" || filtered[0].EndpointHostname != "win-build" {
		t.Fatalf("过滤结果 = %+v（total %d）", filtered, filteredTotal)
	}

	page, err := store.ListModelUsage(ctx, orgID, inventory.ModelUsageFilter{}, 0, 2)
	if err != nil {
		t.Fatalf("分页 ListModelUsage: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("第一页 = %d 条", len(page))
	}
	page2, err := store.ListModelUsage(ctx, orgID, inventory.ModelUsageFilter{}, 2, 2)
	if err != nil {
		t.Fatalf("第二页 ListModelUsage: %v", err)
	}
	if len(page2) != 2 || page2[0].Key == page[0].Key {
		t.Fatalf("第二页 = %+v", page2)
	}

	narrowed, err := store.ListModelUsage(ctx, orgID,
		inventory.ModelUsageFilter{GroupKeys: []string{"model:deepseek:deepseek-flash"}}, 0, 50)
	if err != nil {
		t.Fatalf("按分类结果收窄 ListModelUsage: %v", err)
	}
	if len(narrowed) != 1 || narrowed[0].Key != "model:deepseek:deepseek-flash" {
		t.Fatalf("收窄结果 = %+v", narrowed)
	}
	empty, err := store.ListModelUsage(ctx, orgID, inventory.ModelUsageFilter{GroupKeys: []string{}}, 0, 50)
	if err != nil {
		t.Fatalf("空匹配 ListModelUsage: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("空匹配应返回 0 行，实际 %d", len(empty))
	}
	narrowedSummary, err := store.ModelUsageSummary(ctx, orgID,
		inventory.ModelUsageFilter{GroupKeys: []string{"model:deepseek:deepseek-flash"}})
	if err != nil {
		t.Fatalf("收窄 ModelUsageSummary: %v", err)
	}
	if narrowedSummary.ModelCount != 1 || narrowedSummary.EndpointCount != 2 ||
		narrowedSummary.ProductCount != 1 || narrowedSummary.PendingAssets != 1 ||
		narrowedSummary.CoverageCount != 0 {
		t.Fatalf("收窄汇总 = %+v", narrowedSummary)
	}
}

// A settings file that declares a model and its endpoint address describes one
// model endpoint. The address must not surface as a second row, and a client
// context-window suffix on the model id must not split the identity.
func TestModelUsageFoldsSettingsEndpointIntoDeclaration(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	host, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "mac-studio", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	other, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "win-build", OS: "windows", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	version := func(hash string) inventory.AssetVersion {
		return inventory.AssetVersion{Version: "1", ContentHash: hash, ContentState: "pending_upload", ByteSize: 1}
	}
	envAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000301", AssetType: inventory.AssetTypeModelEndpoint, Name: "ANTHROPIC_BASE_URL", AgentProduct: "claude-code", Observed: true}
	declAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000302", AssetType: inventory.AssetTypeModelEndpoint, Name: "deepseek-flash[1m]", AgentProduct: "claude-code", Observed: true}
	envMeta := map[string]any{"env_var": "ANTHROPIC_BASE_URL", "endpoint": "https://api.deepseek.com/anthropic", "source": "settings"}
	declMeta := map[string]any{"model": "deepseek-flash[1m]", "source": "settings", "kind": "model_declaration"}
	if err := store.UpsertAssetObservation(ctx, orgID, envAsset, version("hash-env"),
		modelObservation(host.ID, "claude-code", "user-settings", "endpoint:ANTHROPIC_BASE_URL", envMeta)); err != nil {
		t.Fatalf("Upsert 端点环境变量: %v", err)
	}
	if err := store.UpsertAssetObservation(ctx, orgID, declAsset, version("hash-decl"),
		modelObservation(host.ID, "claude-code", "user-settings", "model:user-settings", declMeta)); err != nil {
		t.Fatalf("Upsert 模型声明: %v", err)
	}

	selfHostedAsset := inventory.Asset{ID: "00000000-0000-4000-8000-000000000303", AssetType: inventory.AssetTypeModelEndpoint, Name: "ANTHROPIC_BASE_URL", AgentProduct: "claude-code", Observed: true}
	if err := store.UpsertAssetObservation(ctx, orgID, selfHostedAsset, version("hash-self"),
		modelObservation(other.ID, "claude-code", "user-settings-other", "endpoint:ANTHROPIC_BASE_URL",
			map[string]any{"env_var": "ANTHROPIC_BASE_URL", "endpoint": "http://192.168.1.253:9998", "source": "settings"})); err != nil {
		t.Fatalf("Upsert 自建端点: %v", err)
	}

	items, err := store.ListModelUsage(ctx, orgID, inventory.ModelUsageFilter{}, 0, 50)
	if err != nil {
		t.Fatalf("ListModelUsage: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("模型端点行数 = %d，期望 2（端点地址并入模型声明）: %+v", len(items), items)
	}
	byKey := map[string]inventory.ModelEndpointUsage{}
	for _, item := range items {
		byKey[item.Key] = item
	}

	model, ok := byKey["model::deepseek-flash"]
	if !ok {
		t.Fatalf("未找到归一化的模型行，keys = %v", keysOf(byKey))
	}
	if model.Kind != "model" || model.EndpointCount != 1 || model.AssetCount != 2 {
		t.Fatalf("模型行聚合 = %+v", model)
	}
	if model.Metadata["model"] != "deepseek-flash" {
		t.Fatalf("模型 ID 未去除上下文标注: %+v", model.Metadata)
	}
	if model.Metadata["model_reported"] != "deepseek-flash[1m]" {
		t.Fatalf("原始模型 ID 丢失: %+v", model.Metadata)
	}
	if model.Metadata["base_url"] != "https://api.deepseek.com/anthropic" {
		t.Fatalf("模型行未合并端点地址: %+v", model.Metadata)
	}
	if model.Metadata["env_var"] != "ANTHROPIC_BASE_URL" {
		t.Fatalf("模型行未合并环境变量证据: %+v", model.Metadata)
	}
	if len(model.Addresses) != 1 || model.Addresses[0] != "https://api.deepseek.com/anthropic" {
		t.Fatalf("模型行地址证据 = %+v", model.Addresses)
	}

	observations, obsTotal, err := store.ListModelUsageObservations(ctx, orgID, "model::deepseek-flash", "", "", 0, 50)
	if err != nil {
		t.Fatalf("ListModelUsageObservations: %v", err)
	}
	if obsTotal != 1 || len(observations) != 1 || observations[0].AgentProduct != "claude-code" {
		t.Fatalf("模型终端明细 = %+v（total %d，环境变量证据不应重复计为一次使用）", observations, obsTotal)
	}

	bare, ok := byKey["url:http://192.168.1.253:9998"]
	if !ok || bare.Kind != "endpoint" || bare.EndpointCount != 1 {
		t.Fatalf("无模型声明的地址应保持端点行: %+v（keys = %v）", bare, keysOf(byKey))
	}
}

func TestModelUsageSummaryAppliesQueryFilter(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "query-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	seed := func(assetID, key string, meta map[string]any) {
		asset := inventory.Asset{
			ID: assetID, AssetType: inventory.AssetTypeModelEndpoint,
			Name: key, AgentProduct: "codex", Observed: true,
		}
		version := inventory.AssetVersion{Version: "1", ContentHash: "hash-" + key, ContentState: "pending_upload", ByteSize: 1}
		if err := store.UpsertAssetObservation(ctx, orgID, asset, version,
			modelObservation(endpoint.ID, "codex", "codex-user-config", key, meta)); err != nil {
			t.Fatalf("Upsert %s: %v", key, err)
		}
	}
	seed("00000000-0000-4000-8000-000000000201", "codex:model:deepseek",
		map[string]any{"model": "deepseek-flash", "model_provider": "deepseek"})
	seed("00000000-0000-4000-8000-000000000202", "codex:model:openai",
		map[string]any{"model": "gpt-4o", "model_provider": "openai"})

	filter := inventory.ModelUsageFilter{Query: "deepseek"}

	items, err := store.ListModelUsage(ctx, orgID, filter, 0, 50)
	if err != nil {
		t.Fatalf("ListModelUsage: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("列表命中 = %d，期望 1（keys = %v）", len(items), items)
	}

	summary, err := store.ModelUsageSummary(ctx, orgID, filter)
	if err != nil {
		t.Fatalf("ModelUsageSummary: %v", err)
	}
	if summary.ModelCount != 1 {
		t.Fatalf("汇总模型数 = %d，期望与列表一致为 1", summary.ModelCount)
	}
	if summary.EndpointCount != 1 {
		t.Fatalf("汇总端点/观测数 = %d，期望 1", summary.EndpointCount)
	}
}

func keysOf(items map[string]inventory.ModelEndpointUsage) []string {
	out := make([]string, 0, len(items))
	for key := range items {
		out = append(out, key)
	}
	return out
}
