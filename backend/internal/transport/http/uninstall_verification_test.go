package httptransport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func testUninstallVerificationRoute(t *testing.T, store *postgres.Store, server *httptest.Server, admin identity.User, endpoint, installation, org, tokenHash string) {
	ctx := context.Background()
	action, err := store.CreateAction(ctx, org, runtime.Action{Type: "uninstall", TargetType: "endpoint", TargetID: endpoint, Status: runtime.ActionApproved, ApprovalGrantID: org, IdempotencyKey: "verification-route"})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := store.BindUninstallDispatch(ctx, org, action.ID, endpoint, installation, tokenHash)
	if err != nil || !bound {
		t.Fatalf("bind: %v %v", bound, err)
	}
	if err := store.MarkActionDelivered(ctx, org, action.ID); err != nil {
		t.Fatal(err)
	}
	// A report after a lost final Agent receipt still has no machine authority.
	viewer, err := store.CreateUser(ctx, org, identity.CreateUser{Username: "fixture-viewer", Role: identity.RoleViewer, PasswordHash: admin.PasswordHash})
	if err != nil {
		t.Fatal(err)
	}
	const csrf = "verification-csrf"
	for _, user := range []identity.User{admin, viewer} {
		now := time.Now().UTC()
		if err := store.CreateSession(ctx, identity.Session{TokenHash: identity.HashToken(user.ID), UserID: user.ID, OrgID: org, CSRFHash: identity.HashToken(csrf), CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	route := server.URL + "/api/v1/endpoints/" + endpoint + "/uninstall-jobs/" + action.ID + "/verification"
	call := func(path, method, token, csrfHeader string, data any, dst any) int {
		t.Helper()
		var body []byte
		if data != nil {
			body, _ = json.Marshal(data)
		}
		req, err := http.NewRequest(method, path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrfHeader)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if dst != nil && res.StatusCode == http.StatusOK {
			if err := json.NewDecoder(res.Body).Decode(dst); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}
	if got := call(route, http.MethodGet, "", "", nil, nil); got != http.StatusUnauthorized {
		t.Fatalf("anonymous status %d", got)
	}
	if got := call(route, http.MethodGet, viewer.ID, "", nil, nil); got != http.StatusForbidden {
		t.Fatalf("viewer status %d", got)
	}
	var target runtime.UninstallVerificationTarget
	if got := call(route, http.MethodGet, admin.ID, "", nil, &target); got != http.StatusOK || target.InstallationID != installation {
		t.Fatalf("target status %d %+v", got, target)
	}
	report := runtime.UninstallVerification{UninstallVerificationTarget: target, ObservedAt: time.Now().UTC(), Service: "absent", Processes: "absent", Files: "absent", Source: "operator_os_postcheck"}
	if got := call(route, http.MethodPost, admin.ID, "", report, nil); got != http.StatusForbidden {
		t.Fatalf("missing CSRF status %d", got)
	}
	if got := call(route, http.MethodPost, viewer.ID, csrf, report, nil); got != http.StatusForbidden {
		t.Fatalf("viewer report status %d", got)
	}
	missing := report
	missing.Files = ""
	if got := call(route, http.MethodPost, admin.ID, csrf, missing, nil); got != http.StatusBadRequest {
		t.Fatalf("missing field status %d", got)
	}
	var actionAfter runtime.Action
	if got := call(route, http.MethodPost, admin.ID, csrf, report, &actionAfter); got != http.StatusOK || actionAfter.Status != runtime.ActionDispatched {
		t.Fatalf("manual report status %d action %s", got, actionAfter.Status)
	}
	ep, err := store.GetEndpoint(ctx, org, endpoint)
	if err != nil || ep.Status == inventory.EndpointUninstalled {
		t.Fatalf("endpoint changed by report: %s %v", ep.Status, err)
	}
	if _, err := store.GetAgentInstallationByToken(ctx, tokenHash); err != nil {
		t.Fatal(err)
	}
	if got := call(route, http.MethodPost, admin.ID, csrf, report, nil); got != http.StatusOK {
		t.Fatalf("report retry status %d", got)
	}
	report.Files = "pending_reboot"
	report.Service = "running"
	if got := call(route, http.MethodPost, admin.ID, csrf, report, nil); got != http.StatusOK {
		t.Fatalf("adverse report status %d", got)
	}
	details := server.URL + "/api/v1/actions/" + action.ID
	var detail actionIntentJSON
	if got := call(details, http.MethodGet, admin.ID, "", nil, &detail); got != http.StatusOK {
		t.Fatalf("detail status %d", got)
	}
	var reports []actionEventJSON
	for _, event := range detail.Events {
		if event.Outcome == runtime.UninstallOperatorReportEvent {
			reports = append(reports, event)
		}
	}
	if len(reports) != 2 || reports[0].ActorID != admin.ID || reports[0].UninstallEvidence["source"] != "operator_report" || reports[1].UninstallEvidence["report"].(map[string]any)["files"] != "pending_reboot" {
		t.Fatalf("operator report timeline: %+v", reports)
	}
	revoke := server.URL + "/api/v1/endpoints/" + endpoint + "/uninstall-jobs/" + action.ID + "/revoke"
	req := map[string]string{"installation_id": installation}
	if got := call(revoke, http.MethodPost, viewer.ID, csrf, req, nil); got != http.StatusForbidden {
		t.Fatalf("viewer revoke status %d", got)
	}
	if got := call(revoke, http.MethodPost, admin.ID, "", req, nil); got != http.StatusForbidden {
		t.Fatalf("missing revoke CSRF status %d", got)
	}
	var receipt map[string]string
	if got := call(revoke, http.MethodPost, admin.ID, csrf, req, &receipt); got != http.StatusOK || receipt["outcome"] != "revoked" {
		t.Fatalf("revoke status %d %+v", got, receipt)
	}
	if got := call(revoke, http.MethodPost, admin.ID, csrf, req, &receipt); got != http.StatusOK || receipt["outcome"] != "already_revoked" {
		t.Fatalf("revoke retry status %d %+v", got, receipt)
	}
	if _, err := store.GetAgentInstallationByToken(ctx, tokenHash); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("token lookup after revoke: %v", err)
	}
	ep, err = store.GetEndpoint(ctx, org, endpoint)
	if err != nil || ep.Status == inventory.EndpointUninstalled || ep.Status == inventory.EndpointRevoked {
		t.Fatalf("credential revoke changed cleanup status: %s %v", ep.Status, err)
	}
}
