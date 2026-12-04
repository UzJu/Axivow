package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type uninstallInventoryFixture struct{ inventory.Store }

func (uninstallInventoryFixture) GetEndpoint(_ context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	if orgID == "org-1" && endpointID == "ep-1" {
		return inventory.Endpoint{ID: endpointID, OrganizationID: orgID}, nil
	}
	return inventory.Endpoint{}, inventory.ErrNotFound
}

func TestUninstallEndpointRequestRequiresPermissionAndApproval(t *testing.T) {
	srv, store, approvals := newActionHTTPServer(map[string]string{"agent:uninstall": "supported"})
	srv.inventory = uninstallInventoryFixture{}
	approvals.createFn = func(_ context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
		if requestedBy != "user-1" || in.RequiredApprovals != 2 {
			t.Fatalf("unexpected approval input: %s %+v", requestedBy, in)
		}
		return approval.Request{ID: "req-uninstall", OrganizationID: orgID, Action: in.Action, TargetType: in.TargetType, TargetID: in.TargetID, RequestedBy: requestedBy, RequiredApprovals: in.RequiredApprovals, Status: approval.StatusPending}, nil
	}
	handler := srv.requirePermission(identity.PermEndpointsRevoke, http.HandlerFunc(srv.handleCreateUninstallJob))
	issue := func(role string) *httptest.ResponseRecorder {
		req := actionHTTPRequest(http.MethodPost, "/api/v1/endpoints/ep-1/uninstall-jobs", `{"reason":"retire test endpoint","idempotency_key":"uninstall-test-key"}`, role)
		req.SetPathValue("id", "ep-1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := issue(identity.RoleViewer); rec.Code != http.StatusForbidden || len(store.actions) != 0 {
		t.Fatalf("unauthorized request: %d %s", rec.Code, rec.Body.String())
	}
	rec := issue(identity.RoleEndpointAdmin)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("authorized request: %d %s", rec.Code, rec.Body.String())
	}
	var action runtime.Action
	if err := json.Unmarshal(rec.Body.Bytes(), &action); err != nil || action.Status != runtime.ActionPendingApproval || action.ApprovalRequestID != "req-uninstall" {
		t.Fatalf("action=%+v err=%v", action, err)
	}
}
