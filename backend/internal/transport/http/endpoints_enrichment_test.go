package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const (
	skillAssetID   = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	promptAssetID  = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	firstEndpoint  = "11111111-1111-1111-1111-111111111111"
	secondEndpoint = "22222222-2222-2222-2222-222222222222"
)

type fakeEnrichedStore struct {
	fakeSummaryStore
	summaryIDs []string
	summaryErr error
	riskItems  []inventory.AssetRiskSummary
	riskIDs    []string
	riskCalls  int
	riskErr    error
	inferred   map[string][]inventory.AssetRiskSourceSummary
}

func (f *fakeEnrichedStore) EndpointInventorySummaries(_ context.Context, _ string, ids []string) ([]inventory.EndpointInventorySummary, error) {
	f.summaryIDs = append([]string{}, ids...)
	if f.summaryErr != nil {
		return nil, f.summaryErr
	}
	return f.summaries, nil
}

func (f *fakeEnrichedStore) ListAssetRiskSummaries(_ context.Context, _ string, assetIDs []string) ([]inventory.AssetRiskSummary, error) {
	f.riskCalls++
	f.riskIDs = append(f.riskIDs, assetIDs...)
	return f.riskItems, f.riskErr
}

func (f *fakeEnrichedStore) ListInferredAssetRisks(_ context.Context, _ string, _ []string) (map[string][]inventory.AssetRiskSourceSummary, error) {
	return f.inferred, nil
}

func enrichedStoreFixture() *fakeEnrichedStore {
	store := &fakeEnrichedStore{}
	store.endpoints = []inventory.Endpoint{
		{ID: firstEndpoint, Hostname: "mac-1"},
		{ID: secondEndpoint, Hostname: "win-1"},
	}
	store.epTotal = 2
	store.summaries = []inventory.EndpointInventorySummary{
		{
			EndpointID: firstEndpoint,
			Assets: []inventory.EndpointAsset{{
				AssetID:   skillAssetID,
				AssetType: inventory.AssetTypeSkill,
				Name:      "deploy",
			}},
			Coverage: []inventory.EndpointAsset{},
			Scopes:   []inventory.DiscoveryScope{},
		},
		{
			EndpointID: secondEndpoint,
			Assets: []inventory.EndpointAsset{{
				AssetID:   promptAssetID,
				AssetType: inventory.AssetTypePrompt,
				Name:      "AGENTS.md",
			}},
			Coverage: []inventory.EndpointAsset{},
			Scopes:   []inventory.DiscoveryScope{},
		},
	}
	store.riskItems = []inventory.AssetRiskSummary{{
		AssetID:   skillAssetID,
		AssetType: inventory.AssetTypeSkill,
		RiskState: inventory.RiskStateAssessed,
		RiskLevel: inventory.RiskLevelHigh,
		Sources: []inventory.AssetRiskSourceSummary{{
			Source:          inventory.RiskSourceSkillFindings,
			RiskLevel:       inventory.RiskLevelHigh,
			AssessmentState: inventory.AssessmentStateCompleted,
			LinkBasis:       inventory.RiskLinkAssetID,
		}},
	}}
	store.inferred = map[string][]inventory.AssetRiskSourceSummary{}
	return store
}

func endpointListRequest(t *testing.T, target string, permissions ...string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User:        identity.User{OrganizationID: "org-1"},
		Permissions: permissions,
	}))
}

type decodedEndpointRow struct {
	inventory.Endpoint
	Inventory *endpointRowInventory        `json:"inventory"`
	Risk      []inventory.AssetRiskSummary `json:"risk"`
}

type decodedEndpointList struct {
	Items          []decodedEndpointRow `json:"items"`
	Total          int                  `json:"total"`
	InventoryError string               `json:"inventory_error"`
	RiskError      string               `json:"risk_error"`
	RiskDenied     bool                 `json:"risk_denied"`
}

func decodeEndpointList(t *testing.T, rec *httptest.ResponseRecorder) decodedEndpointList {
	t.Helper()
	var body decodedEndpointList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v: %s", err, rec.Body.String())
	}
	return body
}

func TestListEndpointsIncludesInventoryAndRiskInOneResponse(t *testing.T) {
	store := enrichedStoreFixture()
	s := &server{inventory: store, assets: store}
	rec := httptest.NewRecorder()

	s.handleListEndpoints(rec, endpointListRequest(t,
		"/api/v1/endpoints?include_inventory=true&include_risk=true",
		identity.PermEndpointsRead, identity.PermAssetsRead, identity.PermFindingsRead))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeEndpointList(t, rec)
	if len(body.Items) != 2 {
		t.Fatalf("items = %+v", body.Items)
	}
	first := body.Items[0]
	if first.Inventory == nil || len(first.Inventory.Assets) != 1 || first.Inventory.Assets[0].AssetID != skillAssetID {
		t.Fatalf("inventory = %+v", first.Inventory)
	}
	if len(first.Risk) != 1 || first.Risk[0].AssetID != skillAssetID {
		t.Fatalf("risk = %+v", first.Risk)
	}
	// 只有能携带风险来源的资产才查询风险；prompt 资产不产生风险行。
	second := body.Items[1]
	if second.Inventory == nil {
		t.Fatalf("第二行应带 inventory")
	}
	if len(second.Risk) != 0 {
		t.Fatalf("prompt 资产不应有风险行: %+v", second.Risk)
	}
	if len(store.summaryIDs) != 2 {
		t.Fatalf("摘要查询 IDs = %v", store.summaryIDs)
	}
	if len(store.riskIDs) != 1 || store.riskIDs[0] != skillAssetID {
		t.Fatalf("风险查询 IDs = %v", store.riskIDs)
	}
	if body.InventoryError != "" || body.RiskError != "" || body.RiskDenied {
		t.Fatalf("不应有错误标记: %+v", body)
	}
}

func TestListEndpointsMarksRiskDeniedWithoutAssetsRead(t *testing.T) {
	store := enrichedStoreFixture()
	s := &server{inventory: store, assets: store}
	rec := httptest.NewRecorder()

	s.handleListEndpoints(rec, endpointListRequest(t,
		"/api/v1/endpoints?include_inventory=true&include_risk=true",
		identity.PermEndpointsRead))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeEndpointList(t, rec)
	if !body.RiskDenied {
		t.Fatalf("risk_denied 应为 true: %+v", body)
	}
	if body.RiskError != "" {
		t.Fatalf("无权不是错误: %q", body.RiskError)
	}
	if len(body.Items) != 2 || body.Items[0].Risk != nil {
		t.Fatalf("无权时不应返回风险行: %+v", body.Items)
	}
	if len(store.riskIDs) != 0 || store.riskCalls != 0 {
		t.Fatalf("无权时不应查询风险存储: %v", store.riskIDs)
	}
	// 无权风险不影响清单聚合。
	if body.Items[0].Inventory == nil {
		t.Fatalf("include_inventory 仍应生效")
	}
}

func TestListEndpointsRiskFailureDegradesWithoutDroppingRows(t *testing.T) {
	store := enrichedStoreFixture()
	store.riskErr = errors.New("boom")
	s := &server{inventory: store, assets: store}
	rec := httptest.NewRecorder()

	s.handleListEndpoints(rec, endpointListRequest(t,
		"/api/v1/endpoints?include_inventory=true&include_risk=true",
		identity.PermEndpointsRead, identity.PermAssetsRead, identity.PermFindingsRead))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeEndpointList(t, rec)
	if body.RiskError == "" {
		t.Fatalf("risk_error 应报告失败")
	}
	if len(body.Items) != 2 || body.Items[0].Inventory == nil {
		t.Fatalf("风险失败不应丢弃列表或清单: %+v", body.Items)
	}
	if body.Items[0].Risk != nil {
		t.Fatalf("风险失败时不应返回半成品风险行: %+v", body.Items[0].Risk)
	}
}

func TestListEndpointsInventoryFailureDegradesWithoutDroppingRows(t *testing.T) {
	store := enrichedStoreFixture()
	store.summaryErr = errors.New("boom")
	s := &server{inventory: store, assets: store}
	rec := httptest.NewRecorder()

	s.handleListEndpoints(rec, endpointListRequest(t,
		"/api/v1/endpoints?include_inventory=true&include_risk=true",
		identity.PermEndpointsRead, identity.PermAssetsRead, identity.PermFindingsRead))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeEndpointList(t, rec)
	if body.InventoryError == "" {
		t.Fatalf("inventory_error 应报告失败")
	}
	if len(body.Items) != 2 || body.Items[0].Inventory != nil {
		t.Fatalf("清单失败不应丢弃列表或伪造清单: %+v", body.Items)
	}
	// 没有清单就无法解析风险资产；必须显式报告，不能当作无风险。
	if body.RiskError == "" {
		t.Fatalf("risk_error 应复述清单失败")
	}
	if store.riskCalls != 0 {
		t.Fatalf("清单失败时不应查询风险存储")
	}
}

func TestListEndpointsWithoutIncludeFlagsStaysLean(t *testing.T) {
	store := enrichedStoreFixture()
	s := &server{inventory: store, assets: store}
	rec := httptest.NewRecorder()

	s.handleListEndpoints(rec, endpointListRequest(t,
		"/api/v1/endpoints", identity.PermEndpointsRead, identity.PermAssetsRead))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(body.Items) != 2 {
		t.Fatalf("items = %d", len(body.Items))
	}
	if _, ok := body.Items[0]["inventory"]; ok {
		t.Fatalf("未请求时不应返回 inventory")
	}
	if _, ok := body.Items[0]["risk"]; ok {
		t.Fatalf("未请求时不应返回 risk")
	}
	if len(store.summaryIDs) != 0 || store.riskCalls != 0 {
		t.Fatalf("未请求时不应执行聚合查询: summaries=%v risk=%d", store.summaryIDs, store.riskCalls)
	}
}

func TestAssetRiskSummariesChunksAssetIDs(t *testing.T) {
	store := enrichedStoreFixture()
	store.riskItems = nil
	s := &server{assets: store}
	ids := make([]string, maxRiskSummaryAssetIDs+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%032x", i)
	}

	if _, _, err := s.assetRiskSummariesFor(context.Background(), principal{
		Permissions: []string{identity.PermAssetsRead},
	}, riskSourceOrder, ids); err != nil {
		t.Fatalf("汇总失败: %v", err)
	}
	if store.riskCalls != 2 {
		t.Fatalf("风险查询次数 = %d，期望按 200 分块为 2 次", store.riskCalls)
	}
	if len(store.riskIDs) != len(ids) {
		t.Fatalf("风险查询 IDs = %d，期望 %d", len(store.riskIDs), len(ids))
	}
}
