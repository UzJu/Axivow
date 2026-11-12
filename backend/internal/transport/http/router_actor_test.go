package httptransport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/admin"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

// staticSigner satisfies admin.Signer for handlers that publish a bundle.
type staticSigner struct{}

func (staticSigner) Sign([]byte) []byte { return []byte("signature") }

func TestGatewayActorHeadersFromPrincipal(t *testing.T) {
	var got http.Header
	gatewayAdmin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	})
	router := NewRouter(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity: &fakeIdentityStore{user: identity.User{
			ID:             "u1",
			OrganizationID: "org-1",
			Username:       "analyst",
			Role:           identity.RolePlatformAdmin,
		}},
		GatewayAdmin:    gatewayAdmin,
		SessionIdle:     time.Hour,
		SessionAbsolute: time.Hour,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateway/keys", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "test-session"})
	// A client attempt to forge the internal actor headers must be overwritten.
	req.Header.Set(admin.ActorTypeHeader, "user")
	req.Header.Set(admin.ActorIDHeader, "attacker")
	req.Header.Set(admin.ActorNameHeader, "mallory")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("gateway request = %d %s", rec.Code, rec.Body.String())
	}
	if v := got.Get(admin.ActorTypeHeader); v != admin.ActorKindUser {
		t.Fatalf("actor type = %q, 期望 user", v)
	}
	if v := got.Get(admin.ActorIDHeader); v != "u1" {
		t.Fatalf("actor id = %q, 期望 u1", v)
	}
	if v := got.Get(admin.ActorNameHeader); v != "analyst" {
		t.Fatalf("actor name = %q, 期望 analyst", v)
	}
}

func TestWithGatewayActorHeadersRemovesWithoutPrincipal(t *testing.T) {
	var got http.Header
	h := withGatewayActorHeaders(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateway/keys", nil)
	req.Header.Set(admin.ActorTypeHeader, "user")
	req.Header.Set(admin.ActorIDHeader, "attacker")
	req.Header.Set(admin.ActorNameHeader, "mallory")
	h.ServeHTTP(httptest.NewRecorder(), req)

	for _, name := range []string{admin.ActorTypeHeader, admin.ActorIDHeader, admin.ActorNameHeader} {
		if v := got.Get(name); v != "" {
			t.Fatalf("无 principal 时 %s 应被删除，得到 %q", name, v)
		}
	}
}

// TestConsoleGatewayActionAttributesLedger walks the whole chain: router
// authenticates the console user, overwrites the internal actor headers, the
// gateway admin handler records them, and the ledger appender maps them to the
// user actor.
func TestConsoleGatewayActionAttributesLedger(t *testing.T) {
	store := admin.New([]byte("server-secret"))
	var ledgerEvents []admin.ControlAuditEvent
	store.SetLedgerAppender(func(_ context.Context, ev admin.ControlAuditEvent) error {
		ledgerEvents = append(ledgerEvents, ev)
		return nil
	})

	const csrfToken = "csrf-token"
	router := NewRouter(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity: &fakeIdentityStore{
			user: identity.User{
				ID:             "u1",
				OrganizationID: "org-1",
				Username:       "analyst",
				Role:           identity.RolePlatformAdmin,
			},
			csrfHash: identity.HashToken(csrfToken),
		},
		GatewayAdmin:    store.Handler(staticSigner{}),
		SessionIdle:     time.Hour,
		SessionAbsolute: time.Hour,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gateway/keys",
		strings.NewReader(`{"tenant_id":"t1","app_id":"app1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrfToken)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "test-session"})
	req.Header.Set(admin.ActorTypeHeader, "user")
	req.Header.Set(admin.ActorIDHeader, "attacker")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", rec.Code, rec.Body.String())
	}

	var creates []admin.ControlAuditEvent
	for _, ev := range ledgerEvents {
		if ev.Event.Action == admin.ActionKeyCreate {
			creates = append(creates, ev)
		}
	}
	if len(creates) != 1 {
		t.Fatalf("ledger 中 key create 事件 = %d, 期望 1", len(creates))
	}
	if ev := creates[0].Event; ev.ActorType != admin.ActorKindUser || ev.ActorID != "u1" || ev.ActorName != "analyst" {
		t.Fatalf("ledger actor = %q/%q/%q", ev.ActorType, ev.ActorID, ev.ActorName)
	}

	// The gateway_audit record carries the same actor.
	found := false
	for _, ev := range store.QueryAudit("", time.Time{}, time.Time{}, 10) {
		if ev.Action != admin.ActionKeyCreate {
			continue
		}
		found = true
		if ev.ActorType != admin.ActorKindUser || ev.ActorID != "u1" || ev.ActorName != "analyst" {
			t.Fatalf("gateway_audit actor = %q/%q/%q", ev.ActorType, ev.ActorID, ev.ActorName)
		}
	}
	if !found {
		t.Fatal("gateway_audit 中缺少 key create 事件")
	}
}
