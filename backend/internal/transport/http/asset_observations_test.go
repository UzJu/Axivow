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

type fakeObservationAssets struct {
	inventory.AssetStore
	asset    inventory.Asset
	assetErr error
	obs      []inventory.EndpointAssetObservation
	next     string
	total    int
	listErr  error

	listCalls int
	cursor    string
	limit     int
	state     string
	query     string
}

func (f *fakeObservationAssets) GetAsset(_ context.Context, _, _ string) (inventory.Asset, error) {
	return f.asset, f.assetErr
}

func (f *fakeObservationAssets) GetAssetVersions(_ context.Context, _, _ string) ([]inventory.AssetVersion, error) {
	return nil, nil
}

func (f *fakeObservationAssets) GetAssetRelationships(_ context.Context, _, _ string) ([]inventory.AssetRelationship, error) {
	return nil, nil
}

func (f *fakeObservationAssets) ListAssetObservations(_ context.Context, _, _, cursor string, limit int, filter inventory.AssetObservationFilter) ([]inventory.EndpointAssetObservation, string, error) {
	f.listCalls++
	f.cursor = cursor
	f.limit = limit
	f.state = filter.State
	f.query = filter.Query
	return f.obs, f.next, f.listErr
}

func (f *fakeObservationAssets) CountAssetObservations(_ context.Context, _, _ string, _ inventory.AssetObservationFilter) (int, error) {
	return f.total, nil
}

func observationRequest(t *testing.T, target string, assetID string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.SetPathValue("id", assetID)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

func TestListAssetObservationsPassesFiltersAndReturnsTotal(t *testing.T) {
	store := &fakeObservationAssets{
		asset: inventory.Asset{ID: "a1", AssetType: inventory.AssetTypeSkill},
		obs: []inventory.EndpointAssetObservation{
			{EndpointID: "e1", SourceScope: "user", SourceKey: "k1"},
		},
		next:  "next-token",
		total: 7,
	}
	s := &server{assets: store}
	req := observationRequest(t, "/api/v1/assets/a1/observations?limit=2&state=observed&q=host&agent_product=codex&cursor=c1", "a1")
	rec := httptest.NewRecorder()

	s.handleListAssetObservations(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.limit != 2 || store.cursor != "c1" || store.state != "observed" || store.query != "host" {
		t.Fatalf("过滤器未透传: limit=%d cursor=%q state=%q q=%q", store.limit, store.cursor, store.state, store.query)
	}
	var body struct {
		Items      []inventory.EndpointAssetObservation `json:"items"`
		NextCursor *string                              `json:"next_cursor"`
		Total      int                                  `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Total != 7 {
		t.Fatalf("total = %d, 期望 7", body.Total)
	}
	if body.NextCursor == nil || *body.NextCursor != "next-token" {
		t.Fatalf("next_cursor = %v, 期望 next-token", body.NextCursor)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d, 期望 1", len(body.Items))
	}
}

func TestListAssetObservationsRejectsInvalidCursor(t *testing.T) {
	store := &fakeObservationAssets{
		asset:   inventory.Asset{ID: "a1", AssetType: inventory.AssetTypeSkill},
		listErr: inventory.ErrInvalidCursor,
	}
	s := &server{assets: store}
	req := observationRequest(t, "/api/v1/assets/a1/observations?cursor=broken", "a1")
	rec := httptest.NewRecorder()

	s.handleListAssetObservations(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, 期望 400: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Code != "invalid_cursor" {
		t.Fatalf("code = %q, 期望 invalid_cursor", body.Code)
	}
}

func TestListAssetObservationsRejectsUnknownState(t *testing.T) {
	store := &fakeObservationAssets{asset: inventory.Asset{ID: "a1"}}
	s := &server{assets: store}
	req := observationRequest(t, "/api/v1/assets/a1/observations?state=deleted", "a1")
	rec := httptest.NewRecorder()

	s.handleListAssetObservations(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, 期望 400: %s", rec.Code, rec.Body.String())
	}
	if store.listCalls != 0 {
		t.Fatalf("非法 state 不应触发查询，实际调用 %d 次", store.listCalls)
	}
}

func TestGetAssetEmbedsRecentPageWithTotal(t *testing.T) {
	store := &fakeObservationAssets{
		asset: inventory.Asset{ID: "a1", AssetType: inventory.AssetTypeSkill, Name: "skill"},
		obs: []inventory.EndpointAssetObservation{
			{EndpointID: "e1", SourceScope: "user", SourceKey: "k1"},
			{EndpointID: "e2", SourceScope: "user", SourceKey: "k1"},
		},
		total: 87,
	}
	s := &server{assets: store}
	req := observationRequest(t, "/api/v1/assets/a1", "a1")
	rec := httptest.NewRecorder()

	s.handleGetAsset(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Observations     []inventory.EndpointAssetObservation `json:"observations"`
		ObservationCount int                                  `json:"observation_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Observations) != 2 || body.ObservationCount != 87 {
		t.Fatalf("observations=%d count=%d, 期望 2/87", len(body.Observations), body.ObservationCount)
	}
	if store.limit != detailObservationLimit {
		t.Fatalf("详情观测 limit = %d, 期望 %d", store.limit, detailObservationLimit)
	}
}
