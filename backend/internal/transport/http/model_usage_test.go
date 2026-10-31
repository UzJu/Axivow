package httptransport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeModelUsage struct {
	inventory.ModelUsageStore
	filter       inventory.ModelUsageFilter
	offset       int
	limit        int
	items        []inventory.ModelEndpointUsage
	summary      inventory.ModelUsageSummary
	groupKey     string
	product      string
	query        string
	observations []inventory.ModelEndpointObservation
	total        int64
}

func (f *fakeModelUsage) ListModelUsage(_ context.Context, _ string, filter inventory.ModelUsageFilter, offset, limit int) ([]inventory.ModelEndpointUsage, error) {
	f.filter = filter
	f.offset = offset
	f.limit = limit
	return f.items, nil
}

func (f *fakeModelUsage) ModelUsageSummary(_ context.Context, _ string, filter inventory.ModelUsageFilter) (inventory.ModelUsageSummary, error) {
	f.filter = filter
	return f.summary, nil
}

func (f *fakeModelUsage) ListModelUsageObservations(_ context.Context, _, groupKey, agentProduct, query string, offset, limit int) ([]inventory.ModelEndpointObservation, int64, error) {
	f.groupKey = groupKey
	f.product = agentProduct
	f.query = query
	f.offset = offset
	f.limit = limit
	return f.observations, f.total, nil
}

func modelUsageRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

func TestListModelUsageEncodesKeysAndReturnsSummary(t *testing.T) {
	fake := &fakeModelUsage{
		items: []inventory.ModelEndpointUsage{{
			Key:           "url:https://api.deepseek.com",
			Name:          "deepseek",
			EndpointCount: 1284,
			AssetCount:    96,
			Products:      []inventory.ModelUsageProduct{{AgentProduct: "codex", EndpointCount: 1284, AssetCount: 96}},
		}},
		summary: inventory.ModelUsageSummary{ModelCount: 87, EndpointCount: 1284, ProductCount: 2, PendingAssets: 3},
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints?query=deep&agent_product=codex&approved=false&page=3&limit=20")
	rec := httptest.NewRecorder()
	s.handleListModelUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.filter.Query != "deep" || fake.filter.AgentProduct != "codex" || fake.filter.Approved == nil || *fake.filter.Approved {
		t.Fatalf("过滤参数 = %+v", fake.filter)
	}
	if fake.limit != 20 || fake.offset != 40 {
		t.Fatalf("分页参数 = offset %d limit %d，期望 40/20", fake.offset, fake.limit)
	}
	var body struct {
		Items   []inventory.ModelEndpointUsage `json:"items"`
		Page    int                            `json:"page"`
		Limit   int                            `json:"limit"`
		Summary inventory.ModelUsageSummary    `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Page != 3 || body.Limit != 20 {
		t.Fatalf("page/limit = %d/%d", body.Page, body.Limit)
	}
	if body.Summary.ModelCount != 87 {
		t.Fatalf("summary = %+v", body.Summary)
	}
	item := body.Items[0]
	decoded, err := base64.RawURLEncoding.DecodeString(item.Key)
	if err != nil || string(decoded) != "url:https://api.deepseek.com" {
		t.Fatalf("编码后的 key = %q，解码失败: %v", item.Key, err)
	}
}

func TestListModelUsageObservationsDecodesKeyAndPassesPaging(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString([]byte("model:deepseek:deepseek-chat:api.deepseek.com"))
	fake := &fakeModelUsage{
		observations: []inventory.ModelEndpointObservation{{
			EndpointID: "e1", EndpointHostname: "mac-studio", AgentProduct: "codex",
			State: "observed", PermissionState: "observed",
		}},
		total: 42,
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/"+token+"/endpoints?agent_product=codex&query=mac&page=2&limit=30")
	req.SetPathValue("key", token)
	rec := httptest.NewRecorder()
	s.handleListModelUsageObservations(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.groupKey != "model:deepseek:deepseek-chat:api.deepseek.com" {
		t.Fatalf("group key = %q", fake.groupKey)
	}
	if fake.product != "codex" || fake.query != "mac" || fake.offset != 30 || fake.limit != 30 {
		t.Fatalf("分页/过滤参数 = %q %q %d %d", fake.product, fake.query, fake.offset, fake.limit)
	}
	var body struct {
		Items []inventory.ModelEndpointObservation `json:"items"`
		Total int64                                `json:"total"`
		Page  int                                  `json:"page"`
		Limit int                                  `json:"limit"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 42 || body.Page != 2 || body.Limit != 30 || body.Items[0].EndpointHostname != "mac-studio" {
		t.Fatalf("响应 = %+v", body)
	}
}

func TestListModelUsageObservationsRejectsBadKey(t *testing.T) {
	s := &server{modelUsage: &fakeModelUsage{}}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/not*base64/endpoints")
	req.SetPathValue("key", "not*base64")
	rec := httptest.NewRecorder()
	s.handleListModelUsageObservations(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400", rec.Code)
	}
}
