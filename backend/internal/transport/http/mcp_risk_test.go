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

type fakeMCPRiskStore struct {
	inventory.AssetStore
	orgID   string
	assetID string
	filter  inventory.MCPServerFilter
	limit   int
	offset  int
	items   []inventory.MCPServerRisk
	total   int64
	risk    inventory.MCPServerRisk
	err     error
}

func (f *fakeMCPRiskStore) ListMCPServerRisks(_ context.Context, orgID string, filter inventory.MCPServerFilter, limit, offset int) ([]inventory.MCPServerRisk, int64, error) {
	f.orgID = orgID
	f.filter = filter
	f.limit = limit
	f.offset = offset
	return f.items, f.total, f.err
}

func (f *fakeMCPRiskStore) GetMCPServerRisk(_ context.Context, orgID, assetID string) (inventory.MCPServerRisk, error) {
	f.orgID = orgID
	f.assetID = assetID
	return f.risk, f.err
}

func riskPrincipalRequest(target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

func TestListMCPServerRisksParsesFiltersAndScopesByOrganization(t *testing.T) {
	store := &fakeMCPRiskStore{
		items: []inventory.MCPServerRisk{{
			AssetID:       "asset-1",
			Name:          "github",
			Transport:     "http",
			RiskLevel:     inventory.MCPSeverityMedium,
			ToolInventory: inventory.MCPToolInventoryObserved,
			Findings: []inventory.MCPFinding{{
				RuleID:      inventory.RuleMCPServerRemoteTransport,
				Title:       "MCP Server 使用远程传输",
				Severity:    inventory.MCPSeverityMedium,
				Evidence:    map[string]string{"transport": "http"},
				Rationale:   "remote",
				Limitations: "config only",
			}},
		}},
		total: 1,
	}
	s := &server{assets: store}
	req := riskPrincipalRequest("/api/v1/mcp-servers/risk?q=git&agent_product=claude-code&endpoint_id=ep-1&endpoint_hostname=host&limit=25&offset=5")
	rec := httptest.NewRecorder()
	s.handleListMCPServerRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.orgID != "org-1" {
		t.Fatalf("组织 = %q，期望 org-1", store.orgID)
	}
	want := inventory.MCPServerFilter{
		Query: "git", AgentProduct: "claude-code", EndpointID: "ep-1", EndpointHostname: "host",
	}
	if store.filter != want {
		t.Fatalf("filter = %+v，期望 %+v", store.filter, want)
	}
	if store.limit != 25 || store.offset != 5 {
		t.Fatalf("分页 = (%d, %d)", store.limit, store.offset)
	}
	var body struct {
		Items  []inventory.MCPServerRisk `json:"items"`
		Total  int64                     `json:"total"`
		Limit  int                       `json:"limit"`
		Offset int                       `json:"offset"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].RiskLevel != inventory.MCPSeverityMedium {
		t.Fatalf("items = %+v", body.Items)
	}
	if body.Items[0].Findings[0].RuleID != inventory.RuleMCPServerRemoteTransport ||
		body.Items[0].Findings[0].Evidence["transport"] != "http" {
		t.Fatalf("findings = %+v", body.Items[0].Findings)
	}
	if body.Total != 1 || body.Limit != 25 || body.Offset != 5 {
		t.Fatalf("分页响应 = %+v", body)
	}
}

func TestListMCPServerRisksReturnsEmptyArrayAndNotImplemented(t *testing.T) {
	store := &fakeMCPRiskStore{}
	s := &server{assets: store}
	req := riskPrincipalRequest("/api/v1/mcp-servers/risk")
	rec := httptest.NewRecorder()
	s.handleListMCPServerRisks(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []inventory.MCPServerRisk `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.Items == nil {
		t.Fatal("items 应为空数组而不是 null")
	}

	rec = httptest.NewRecorder()
	(&server{}).handleListMCPServerRisks(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("无 MCPServerRiskStore 时 status = %d，期望 501", rec.Code)
	}
}

func TestGetMCPServerRiskScopesByOrganizationAndPathID(t *testing.T) {
	store := &fakeMCPRiskStore{risk: inventory.MCPServerRisk{
		AssetID:       "asset-1",
		Name:          "github",
		RiskLevel:     inventory.MCPRiskNone,
		ToolInventory: inventory.MCPToolInventoryNotObserved,
		Findings:      []inventory.MCPFinding{},
	}}
	s := &server{assets: store}
	req := riskPrincipalRequest("/api/v1/mcp-servers/asset-1/risk")
	req.SetPathValue("id", "asset-1")
	rec := httptest.NewRecorder()
	s.handleGetMCPServerRisk(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.orgID != "org-1" || store.assetID != "asset-1" {
		t.Fatalf("调用参数 = (%q, %q)", store.orgID, store.assetID)
	}
	var body inventory.MCPServerRisk
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.ToolInventory != inventory.MCPToolInventoryNotObserved {
		t.Fatalf("tool_inventory = %q", body.ToolInventory)
	}
}

func TestGetMCPServerRiskNotFoundAndNotImplemented(t *testing.T) {
	store := &fakeMCPRiskStore{err: inventory.ErrNotFound}
	s := &server{assets: store}
	req := riskPrincipalRequest("/api/v1/mcp-servers/missing/risk")
	req.SetPathValue("id", "missing")
	rec := httptest.NewRecorder()
	s.handleGetMCPServerRisk(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d，期望 404", rec.Code)
	}

	rec = httptest.NewRecorder()
	(&server{}).handleGetMCPServerRisk(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("无 MCPServerRiskStore 时 status = %d，期望 501", rec.Code)
	}
}
