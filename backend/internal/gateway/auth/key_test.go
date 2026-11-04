package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/quota"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func hash(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerify(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "k1", TenantID: "org", AppID: "app", SecretHash: hash(secret, "s3cr3t")},
	}, []byte(secret))
	id, err := v.Verify("Bearer axg_k1_s3cr3t")
	if err != nil || id.AppID != "app" {
		t.Fatalf("%+v %v", id, err)
	}
}

func TestVerifyRejects(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "disabled", SecretHash: hash(secret, "s"), Disabled: true},
		{KeyID: "expired", SecretHash: hash(secret, "s"), ExpiresAt: time.Now().Add(-time.Hour)},
	}, []byte(secret))
	for _, raw := range []string{"", "bad", "axg_missing_s", "axg_disabled_s", "axg_expired_s", "axg_k1_wrong"} {
		if _, err := v.Verify(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestSetKeys(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier(nil, []byte(secret))
	v.SetKeys([]policy.Key{{KeyID: "k2", SecretHash: hash(secret, "s")}})
	if _, err := v.Verify("axg_k2_s"); err != nil {
		t.Fatal(err)
	}
}

func TestMiddlewareQuota(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "k1", AppID: "app", SecretHash: hash(secret, "s3cr3t")},
	}, []byte(secret))
	v.SetLimiter(quota.NewManager(2, 1_000_000))
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := quota.ReservationFromContext(r.Context()); !ok {
			t.Error("reservation missing")
		}
		w.WriteHeader(200)
	}))
	req := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader("hi"))
		r.Header.Set("Authorization", "Bearer axg_k1_s3cr3t")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if req().Code != 200 || req().Code != 200 {
		t.Fatal("burst should pass")
	}
	if req().Code != http.StatusTooManyRequests {
		t.Fatal("third request should be limited")
	}
}

func TestMiddlewareSkipsVerificationForPassthroughRoute(t *testing.T) {
	v := NewVerifier(nil, []byte("secret"))
	called := false
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(200)
	}))
	req := httptest.NewRequest(http.MethodPost, "/v1/chat", nil)
	req = req.WithContext(routing.WithRoute(req.Context(), routing.Route{AuthMode: routing.AuthModePassthrough}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !called || rec.Code != 200 {
		t.Fatalf("passthrough route blocked: code=%d", rec.Code)
	}
}
