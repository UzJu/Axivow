package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeSummaryStore struct {
	inventory.Store
	inventory.AssetStore
	summaries        []inventory.EndpointInventorySummary
	stats            inventory.OrgInventoryStats
	products         []inventory.ProductSummary
	next             string
	total            int
	unattributed     []inventory.EndpointAsset
	unattributedNext string
	endpoints        []inventory.Endpoint
	epNext           string
	epTotal          int
	filter           inventory.EndpointFilter
	ids              []string
}

func (f *fakeSummaryStore) EndpointInventorySummaries(_ context.Context, _ string, ids []string) ([]inventory.EndpointInventorySummary, error) {
	f.ids = ids
	return f.summaries, nil
}

func (f *fakeSummaryStore) OrgInventoryStats(_ context.Context, _ string) (inventory.OrgInventoryStats, error) {
	return f.stats, nil
}

func (f *fakeSummaryStore) ListProductSummaries(_ context.Context, _, _ string, _ int, _, _ string) ([]inventory.ProductSummary, string, error) {
	return f.products, f.next, nil
}

func (f *fakeSummaryStore) CountProductSummaries(_ context.Context, _, _, _ string) (int, error) {
	return f.total, nil
}

func (f *fakeSummaryStore) ListUnattributedAssets(_ context.Context, _, _ string, _ int) ([]inventory.EndpointAsset, string, error) {
	return f.unattributed, f.unattributedNext, nil
}

func (f *fakeSummaryStore) ListEndpoints(_ context.Context, _, _ string, _ int, filter inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	f.filter = filter
	return f.endpoints, f.epNext, nil
}

func (f *fakeSummaryStore) CountEndpoints(_ context.Context, _ string, filter inventory.EndpointFilter) (int, error) {
	f.filter = filter
	return f.epTotal, nil
}

func summaryRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

func TestEndpointInventorySummaryBatchesIDs(t *testing.T) {
	store := &fakeSummaryStore{summaries: []inventory.EndpointInventorySummary{{
		EndpointID: "11111111-1111-1111-1111-111111111111",
		Assets:     []inventory.EndpointAsset{{AssetID: "a1", AssetType: inventory.AssetTypeSkill}},
		Coverage:   []inventory.EndpointAsset{},
		Scopes:     []inventory.DiscoveryScope{},
	}}}
	s := &server{assets: store}
	rec := httptest.NewRecorder()

	s.handleEndpointInventorySummary(rec, summaryRequest(t, "/api/v1/endpoints/inventory-summary?endpoint_ids=11111111-1111-1111-1111-111111111111,22222222-2222-2222-2222-222222222222"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(store.ids) != 2 || store.ids[1] != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("endpoint_ids = %v", store.ids)
	}
	var body struct {
		Items []inventory.EndpointInventorySummary `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].EndpointID != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("items = %+v", body.Items)
	}
}

func TestEndpointInventorySummaryRejectsTooManyIDs(t *testing.T) {
	ids := make([]string, maxInventorySummaryIDs+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("11111111-2222-3333-4444-%012x", i+1)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/inventory-summary?endpoint_ids="+strings.Join(ids, ","), nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
	s := &server{assets: &fakeSummaryStore{}}
	rec := httptest.NewRecorder()

	s.handleEndpointInventorySummary(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, 期望 400: %s", rec.Code, rec.Body.String())
	}
}

func TestInventoryStatsServesCounters(t *testing.T) {
	store := &fakeSummaryStore{stats: inventory.OrgInventoryStats{
		Endpoints:      3,
		StatusCounts:   map[string]int{"online": 2, "offline": 1},
		AgentProducts:  []string{"claude-code"},
		Unattributed:   4,
		Components:     map[string]int{"skill": 5},
		ComponentTotal: 5,
		ModelTotal:     2,
		ModelClasses:   map[string]int{"official": 2},
	}}
	s := &server{inventory: store}
	rec := httptest.NewRecorder()

	s.handleInventoryStats(rec, summaryRequest(t, "/api/v1/inventory/stats"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body inventory.OrgInventoryStats
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Endpoints != 3 || body.Unattributed != 4 || body.ComponentTotal != 5 {
		t.Fatalf("stats = %+v", body)
	}
}

func TestListProductsReturnsTotal(t *testing.T) {
	store := &fakeSummaryStore{
		products: []inventory.ProductSummary{{AgentProduct: "claude-code", EndpointCount: 2}},
		total:    1,
	}
	s := &server{assets: store}
	rec := httptest.NewRecorder()

	s.handleListProducts(rec, summaryRequest(t, "/api/v1/inventory/products?q=claude"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []inventory.ProductSummary `json:"items"`
		Total int                        `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 || body.Total != 1 {
		t.Fatalf("body = %+v", body)
	}
}

func TestListEndpointsPassesServerFiltersAndTotal(t *testing.T) {
	store := &fakeSummaryStore{epTotal: 12}
	s := &server{inventory: store}
	rec := httptest.NewRecorder()

	s.handleListEndpoints(rec, summaryRequest(t, "/api/v1/endpoints?q=host&os=darwin&agent_product=codex&status=online&limit=5"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.filter.Query != "host" || store.filter.OS != "darwin" || store.filter.AgentProduct != "codex" || store.filter.Status != inventory.EndpointOnline {
		t.Fatalf("filter = %+v", store.filter)
	}
	var body struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Total != 12 {
		t.Fatalf("total = %d, 期望 12", body.Total)
	}
}
