package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeInventoryStore overrides only GetEndpoint; the embedded nil interface is
// never called by the inventory handler test.
type fakeInventoryStore struct {
	inventory.Store
	endpoint inventory.Endpoint
}

func (f *fakeInventoryStore) GetEndpoint(_ context.Context, _, _ string) (inventory.Endpoint, error) {
	return f.endpoint, nil
}

// fakeInventoryAssets records the product filter and returns fixed rows.
type fakeInventoryAssets struct {
	inventory.AssetStore
	product       string
	endpointID    string
	assets        []inventory.EndpointAsset
	coverage      []inventory.EndpointAsset
	products      []inventory.EndpointProduct
	assetsCalls   int
	coverageCalls int
}

func (f *fakeInventoryAssets) EndpointAssets(_ context.Context, _, endpointID, product string) ([]inventory.EndpointAsset, error) {
	f.assetsCalls++
	f.endpointID = endpointID
	f.product = product
	return f.assets, nil
}

func (f *fakeInventoryAssets) EndpointCoverage(_ context.Context, _, _, product string) ([]inventory.EndpointAsset, error) {
	f.coverageCalls++
	f.product = product
	return f.coverage, nil
}

func (f *fakeInventoryAssets) EndpointProducts(_ context.Context, _, _ string) ([]inventory.EndpointProduct, error) {
	return f.products, nil
}

func TestEndpointInventoryFiltersByProductAndExposesTopLevelProduct(t *testing.T) {
	assetsStore := &fakeInventoryAssets{
		assets: []inventory.EndpointAsset{{
			AssetID: "a1", AssetType: inventory.AssetTypeSkill, Name: "Codex Skill",
			AgentProduct: "codex", SourceScope: "user-settings", SourceKey: "skill-1",
		}},
		products: []inventory.EndpointProduct{
			{AgentProduct: "claude-code", AssetCount: 2, CoverageCount: 1},
			{AgentProduct: "codex", AssetCount: 1, CoverageCount: 0},
		},
	}
	s := &server{
		inventory: &fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1", Hostname: "host"}},
		assets:    assetsStore,
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_probes=false&agent_product=codex", nil)
	req.SetPathValue("id", "e1")
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleGetEndpointInventory(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if assetsStore.product != "codex" || assetsStore.endpointID != "e1" {
		t.Fatalf("过滤参数 = (%q, %q)，期望 (codex, e1)", assetsStore.product, assetsStore.endpointID)
	}
	var body struct {
		Assets   []inventory.EndpointAsset   `json:"assets"`
		Coverage []inventory.EndpointAsset   `json:"coverage"`
		Products []inventory.EndpointProduct `json:"products"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Assets) != 1 || body.Assets[0].AgentProduct != "codex" {
		t.Fatalf("assets = %+v，期望顶层 agent_product=codex", body.Assets)
	}
	if body.Coverage == nil || len(body.Coverage) != 0 {
		t.Fatalf("coverage = %+v，期望空数组", body.Coverage)
	}
	if len(body.Products) != 2 || body.Products[0].AgentProduct != "claude-code" {
		t.Fatalf("products = %+v", body.Products)
	}
}

func TestEndpointInventoryClassifiesModelAddresses(t *testing.T) {
	assetsStore := &fakeInventoryAssets{
		assets: []inventory.EndpointAsset{
			{
				AssetID: "m1", AssetType: inventory.AssetTypeModelEndpoint, Name: "OPENAI_BASE_URL",
				AgentProduct: "claude-code", Metadata: map[string]any{"endpoint": "https://api.openai.com/v1"},
			},
			{
				AssetID: "m2", AssetType: inventory.AssetTypeModelEndpoint, Name: "ANTHROPIC_BASE_URL",
				AgentProduct: "claude-code", Metadata: map[string]any{"base_url": "https://relay.example.com/v1"},
			},
			{
				AssetID: "m3", AssetType: inventory.AssetTypeModelEndpoint, Name: "local",
				AgentProduct: "codex", Metadata: map[string]any{"endpoint": "http://192.168.1.9:11434/v1"},
			},
			{AssetID: "s1", AssetType: inventory.AssetTypeSkill, Name: "skill"},
		},
	}
	s := &server{
		inventory: &fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1", Hostname: "host"}},
		assets:    assetsStore,
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_probes=false", nil)
	req.SetPathValue("id", "e1")
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleGetEndpointInventory(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Assets []inventory.EndpointAsset `json:"assets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := map[string]inventory.EndpointAddressClass{}
	for _, asset := range body.Assets {
		got[asset.AssetID] = asset.AddressClass
	}
	if got["m1"] != inventory.EndpointClassOfficial ||
		got["m2"] != inventory.EndpointClassRelay ||
		got["m3"] != inventory.EndpointClassSelfHosted {
		t.Fatalf("地址分类 = %+v", got)
	}
	if got["s1"] != "" {
		t.Fatalf("非模型资产不应带地址分类: %q", got["s1"])
	}
}

func TestEndpointInventoryResolvesDeclarationAddressFromProvider(t *testing.T) {
	assetsStore := &fakeInventoryAssets{
		assets: []inventory.EndpointAsset{
			{
				AssetID: "decl", AssetType: inventory.AssetTypeModelEndpoint, Name: "deepseek-flash",
				AgentProduct: "codex", SourceScope: "codex-user-config:/Users/kye",
				Metadata: map[string]any{"kind": "model_declaration", "model": "deepseek-flash", "model_provider": "custom"},
			},
			{
				AssetID: "prov", AssetType: inventory.AssetTypeModelEndpoint, Name: "deepseek",
				AgentProduct: "codex", SourceScope: "codex-user-config:/Users/kye",
				Metadata: map[string]any{"provider": "custom", "name": "deepseek", "base_url": "https://api.deepseek.com"},
			},
			{
				AssetID: "orphan", AssetType: inventory.AssetTypeModelEndpoint, Name: "orphan-model",
				AgentProduct: "codex", SourceScope: "codex-user-config:/Users/kye",
				Metadata: map[string]any{"model": "orphan-model", "model_provider": "missing"},
			},
		},
	}
	s := &server{
		inventory: &fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1", Hostname: "host"}},
		assets:    assetsStore,
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_probes=false", nil)
	req.SetPathValue("id", "e1")
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleGetEndpointInventory(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Assets []inventory.EndpointAsset `json:"assets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := map[string]inventory.EndpointAsset{}
	for _, asset := range body.Assets {
		got[asset.AssetID] = asset
	}
	if got["decl"].AddressClass != inventory.EndpointClassOfficial {
		t.Fatalf("声明资产地址分类 = %q，期望 official（使用 provider 地址）", got["decl"].AddressClass)
	}
	if got["decl"].Metadata["base_url"] != "https://api.deepseek.com" {
		t.Fatalf("声明资产未合并 provider 地址: %+v", got["decl"].Metadata)
	}
	if got["decl"].ModelIdentity == "" || got["decl"].ModelIdentity != got["prov"].ModelIdentity {
		t.Fatalf("声明与 provider 未共享模型身份: decl=%q prov=%q",
			got["decl"].ModelIdentity, got["prov"].ModelIdentity)
	}
	if got["orphan"].ModelIdentity == "" || got["orphan"].ModelIdentity == got["decl"].ModelIdentity {
		t.Fatalf("孤立声明应有独立模型身份: %q", got["orphan"].ModelIdentity)
	}
	if got["orphan"].AddressClass != inventory.EndpointClassUnknown {
		t.Fatalf("无匹配 provider 的声明 = %q，期望 unknown", got["orphan"].AddressClass)
	}
}

func TestListAssetsPassesProductAndEndpointFilters(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assets?agent_product=codex&endpoint_id=e1", nil)
	filter := assetFilterFromQuery(req)
	if filter.AgentProduct != "codex" || filter.EndpointID != "e1" {
		t.Fatalf("filter = %+v", filter)
	}
}
