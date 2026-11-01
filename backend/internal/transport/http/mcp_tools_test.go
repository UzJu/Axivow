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

type fakeMCPToolStore struct {
	inventory.AssetStore
	orgID  string
	filter inventory.MCPToolFilter
	limit  int
	offset int
	items  []inventory.MCPToolSummary
	total  int64
}

func (f *fakeMCPToolStore) ListMCPTools(_ context.Context, orgID string, filter inventory.MCPToolFilter, limit, offset int) ([]inventory.MCPToolSummary, int64, error) {
	f.orgID = orgID
	f.filter = filter
	f.limit = limit
	f.offset = offset
	return f.items, f.total, nil
}

func TestListMCPToolsParsesFiltersAndScopesByOrganization(t *testing.T) {
	store := &fakeMCPToolStore{
		items: []inventory.MCPToolSummary{{
			AssetID: "asset-1", Server: "filesystem", Tool: "read_file", Scope: "model_visible",
			Hash: "hash-b", PreviousHash: "hash-a", HashVersion: "mcp-tool-v1",
			Truncated: true, Deferred: true, EndpointCount: 2, Products: []string{"claude-code"},
			HashVariants: []inventory.MCPToolHashVariant{{Hash: "hash-b", EndpointCount: 1}},
			Drift:        true, Changed: true,
		}},
		total: 1,
	}
	s := &server{assets: store}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp-tools?q=read&server=filesystem&tool=read_file&scope=model_visible&agent_product=claude-code&endpoint_id=ep-1&endpoint_hostname=host&limit=25&offset=5", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleListMCPTools(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.orgID != "org-1" {
		t.Fatalf("组织 = %q，期望 org-1", store.orgID)
	}
	want := inventory.MCPToolFilter{
		Query: "read", Server: "filesystem", Tool: "read_file", Scope: "model_visible",
		AgentProduct: "claude-code", EndpointID: "ep-1", EndpointHostname: "host",
	}
	if store.filter != want {
		t.Fatalf("filter = %+v，期望 %+v", store.filter, want)
	}
	if store.limit != 25 || store.offset != 5 {
		t.Fatalf("分页 = (%d, %d)", store.limit, store.offset)
	}
	var body struct {
		Items  []inventory.MCPToolSummary `json:"items"`
		Total  int64                      `json:"total"`
		Limit  int                        `json:"limit"`
		Offset int                        `json:"offset"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Hash != "hash-b" || !body.Items[0].Drift {
		t.Fatalf("items = %+v", body.Items)
	}
	if body.Total != 1 || body.Limit != 25 || body.Offset != 5 {
		t.Fatalf("分页响应 = %+v", body)
	}
}

func TestListMCPToolsReturnsEmptyArrayAndNotImplemented(t *testing.T) {
	store := &fakeMCPToolStore{}
	s := &server{assets: store}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp-tools", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleListMCPTools(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []inventory.MCPToolSummary `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.Items == nil {
		t.Fatal("items 应为空数组而不是 null")
	}

	// A store without the reporting port reports 501 instead of hiding the gap.
	rec = httptest.NewRecorder()
	(&server{}).handleListMCPTools(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("无 MCPToolStore 时 status = %d，期望 501", rec.Code)
	}
}
