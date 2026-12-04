package httptransport

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func testUninstallVerificationRoute(t *testing.T, store *postgres.Store, server *httptest.Server, admin identity.User, endpoint, installation, org string) {
	ctx := context.Background()
	action, err := store.CreateAction(ctx, org, runtime.Action{Type: "uninstall", TargetType: "endpoint", TargetID: endpoint, Status: runtime.ActionApproved, ApprovalGrantID: org, IdempotencyKey: "verification-route"})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := store.BindUninstallDispatch(ctx, org, action.ID, endpoint, installation)
	if err != nil || !bound {
		t.Fatalf("bind: %v %v", bound, err)
	}
	if err := store.MarkActionDelivered(ctx, org, action.ID); err != nil {
		t.Fatal(err)
	}
	// No final Agent report: an operator can still verify the dispatched installation.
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
	call := func(method, token, csrfHeader string, data any, dst any) int {
		t.Helper()
		var body []byte
		if data != nil {
			body, _ = json.Marshal(data)
		}
		req, err := http.NewRequest(method, route, bytes.NewReader(body))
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
	if got := call(http.MethodGet, "", "", nil, nil); got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", got)
	}
	if got := call(http.MethodGet, viewer.ID, "", nil, nil); got != http.StatusForbidden {
		t.Fatalf("viewer status %d", got)
	}
	var target runtime.UninstallVerificationTarget
	if got := call(http.MethodGet, admin.ID, "", nil, &target); got != http.StatusOK || target.InstallationID != installation {
		t.Fatalf("target status %d, %+v", got, target)
	}
	evidence := runtime.UninstallVerification{UninstallVerificationTarget: target, ObservedAt: time.Now().UTC(), Service: "absent", Processes: "absent", Files: "absent", Source: "operator_os_postcheck"}
	if got := call(http.MethodPost, admin.ID, "", evidence, nil); got != http.StatusForbidden {
		t.Fatalf("missing CSRF status %d", got)
	}
	if got := call(http.MethodPost, viewer.ID, csrf, evidence, nil); got != http.StatusForbidden {
		t.Fatalf("viewer submission status %d", got)
	}
	var verified runtime.Action
	if got := call(http.MethodPost, admin.ID, csrf, evidence, &verified); got != http.StatusOK || verified.Status != runtime.ActionVerified {
		t.Fatalf("verification status %d, action %s", got, verified.Status)
	}
	ep, err := store.GetEndpoint(ctx, org, endpoint)
	if err != nil || ep.Status != inventory.EndpointUninstalled {
		t.Fatalf("verified projection: %s %v", ep.Status, err)
	}
	if got := call(http.MethodPost, admin.ID, csrf, evidence, nil); got != http.StatusConflict {
		t.Fatalf("verification replay status %d", got)
	}
}
