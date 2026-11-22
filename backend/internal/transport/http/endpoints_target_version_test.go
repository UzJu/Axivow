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

type targetVersionInventory struct {
	inventory.Store
	endpoints []inventory.Endpoint
}

func (f *targetVersionInventory) ListEndpoints(context.Context, string, string, int, inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	return f.endpoints, "", nil
}

func (f *targetVersionInventory) CountEndpoints(context.Context, string, inventory.EndpointFilter) (int, error) {
	return len(f.endpoints), nil
}

func TestListEndpointsExposesTargetAgentVersionJSON(t *testing.T) {
	s := &server{inventory: &targetVersionInventory{endpoints: []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-a", TargetAgentVersion: "0.5.0"},
		{ID: "ep-2", Hostname: "host-b"},
	}}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints", nil)
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: identity.RoleViewer}}
	rec := httptest.NewRecorder()
	s.handleListEndpoints(rec, req.WithContext(withPrincipal(req.Context(), p)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []struct {
			Hostname           string `json:"hostname"`
			TargetAgentVersion string `json:"target_agent_version"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if len(resp.Items) != 2 || resp.Items[0].TargetAgentVersion != "0.5.0" || resp.Items[1].TargetAgentVersion != "" {
		t.Fatalf("items = %+v", resp.Items)
	}
}
