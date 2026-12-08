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

func listEndpointCaps(t *testing.T, s *server, query string) []map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints"+query, nil)
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: identity.RoleViewer}}
	rec := httptest.NewRecorder()
	s.handleListEndpoints(rec, req.WithContext(withPrincipal(req.Context(), p)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	return resp.Items
}

type capsFallbackInventory struct {
	inventory.Store
	endpoints []inventory.Endpoint
}

func (f *capsFallbackInventory) ListEndpoints(context.Context, string, string, int, inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	out := make([]inventory.Endpoint, len(f.endpoints))
	copy(out, f.endpoints)
	return out, "", nil
}

func (f *capsFallbackInventory) CountEndpoints(context.Context, string, inventory.EndpointFilter) (int, error) {
	return len(f.endpoints), nil
}

// 列表接口默认不下发能力矩阵；显式 include_capabilities=true 时才下发。
func TestListEndpointsOmitsCapabilitiesByDefault(t *testing.T) {
	store := &capsFallbackInventory{endpoints: []inventory.Endpoint{{
		ID:       "ep-1",
		Hostname: "host-a",
		Status:   inventory.EndpointOnline,
		Capabilities: []inventory.Capability{
			{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PreToolUse", State: "supported"},
		},
	}}}

	s := &server{inventory: store}
	items := listEndpointCaps(t, s, "")
	if len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
	if _, ok := items[0]["capabilities"]; ok {
		t.Fatalf("默认列表不应包含 capabilities: %v", items[0])
	}
	if items[0]["hostname"] != "host-a" {
		t.Fatalf("列表行字段丢失: %v", items[0])
	}

	items = listEndpointCaps(t, s, "?include_capabilities=true")
	if caps, ok := items[0]["capabilities"].([]any); !ok || len(caps) != 1 {
		t.Fatalf("include_capabilities=true 应返回能力矩阵: %v", items[0])
	}
}

// 实现 EndpointSummaryStore 的存储走汇总查询，不经过 ListEndpoints。
type capsSummaryInventory struct {
	inventory.Store
	fullCalls    int
	summaryCalls int
}

func (f *capsSummaryInventory) ListEndpoints(context.Context, string, string, int, inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	f.fullCalls++
	return []inventory.Endpoint{{ID: "ep-1", Hostname: "full",
		Capabilities: []inventory.Capability{{Capability: "hook:PreToolUse", State: "supported"}}}}, "", nil
}

func (f *capsSummaryInventory) ListEndpointSummaries(context.Context, string, string, int, inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	f.summaryCalls++
	return []inventory.Endpoint{{ID: "ep-1", Hostname: "summary"}}, "", nil
}

func (f *capsSummaryInventory) CountEndpoints(context.Context, string, inventory.EndpointFilter) (int, error) {
	return 1, nil
}

func TestListEndpointsUsesSummaryStore(t *testing.T) {
	store := &capsSummaryInventory{}
	s := &server{inventory: store}
	items := listEndpointCaps(t, s, "")
	if store.summaryCalls != 1 || store.fullCalls != 0 {
		t.Fatalf("默认应调用 ListEndpointSummaries，summary=%d full=%d", store.summaryCalls, store.fullCalls)
	}
	if items[0]["hostname"] != "summary" {
		t.Fatalf("items = %v", items)
	}

	items = listEndpointCaps(t, s, "?include_capabilities=true")
	if store.fullCalls != 1 {
		t.Fatalf("include_capabilities=true 应调用 ListEndpoints，full=%d", store.fullCalls)
	}
	if items[0]["hostname"] != "full" {
		t.Fatalf("items = %v", items)
	}
}
