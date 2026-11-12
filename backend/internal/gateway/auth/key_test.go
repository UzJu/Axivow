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

func TestMiddlewareAcceptsVirtualKeyHeaders(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "k1", AppID: "app", SecretHash: hash(secret, "s3cr3t")},
	}, []byte(secret))
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := FromContext(r.Context())
		if !ok || id.AppID != "app" {
			t.Errorf("identity missing: %+v", id)
		}
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		name string
		set  func(*http.Request)
	}{
		{"authorization bearer", func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer axg_k1_s3cr3t")
		}},
		{"x-api-key raw", func(r *http.Request) {
			r.Header.Set("x-api-key", "axg_k1_s3cr3t")
		}},
		{"api-key raw", func(r *http.Request) {
			r.Header.Set("api-key", "axg_k1_s3cr3t")
		}},
		{"x-api-key bearer", func(r *http.Request) {
			r.Header.Set("X-API-Key", "Bearer axg_k1_s3cr3t")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/chat", nil)
			tc.set(r)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s 被拒绝: code=%d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMiddlewareHeaderPriority(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "k1", AppID: "app", SecretHash: hash(secret, "s3cr3t")},
	}, []byte(secret))
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	// Authorization wins even when a lower-priority header carries a valid key.
	r := httptest.NewRequest(http.MethodPost, "/v1/chat", nil)
	r.Header.Set("Authorization", "Bearer axg_k1_wrong")
	r.Header.Set("x-api-key", "axg_k1_s3cr3t")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("Authorization 应优先于 x-api-key: code=%d", rec.Code)
	}

	// x-api-key wins over api-key.
	r = httptest.NewRequest(http.MethodPost, "/v1/chat", nil)
	r.Header.Set("x-api-key", "axg_k1_s3cr3t")
	r.Header.Set("api-key", "axg_k1_wrong")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("x-api-key 应优先于 api-key: code=%d", rec.Code)
	}
}

func TestMiddlewareRejectsInvalidVirtualKeyHeaders(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "k1", SecretHash: hash(secret, "s3cr3t")},
	}, []byte(secret))
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid key must not reach the handler")
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		name string
		set  func(*http.Request)
	}{
		{"missing", func(r *http.Request) {}},
		{"bad x-api-key", func(r *http.Request) {
			r.Header.Set("x-api-key", "axg_k1_wrong")
		}},
		{"bad api-key", func(r *http.Request) {
			r.Header.Set("api-key", "nope")
		}},
		{"blank authorization falls through to bad x-api-key", func(r *http.Request) {
			r.Header.Set("Authorization", "  ")
			r.Header.Set("x-api-key", "nope")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/chat", nil)
			tc.set(r)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: code=%d", tc.name, rec.Code)
			}
		})
	}
}

func TestMiddlewarePassthroughIgnoresVirtualKeyHeaders(t *testing.T) {
	v := NewVerifier(nil, []byte("secret"))
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); ok {
			t.Error("passthrough must not synthesize an identity")
		}
		w.WriteHeader(http.StatusOK)
	}))
	r := httptest.NewRequest(http.MethodPost, "/v1/chat", nil)
	r.Header.Set("Authorization", "Bearer client-own-key")
	r.Header.Set("x-api-key", "also-client-own")
	r = r.WithContext(routing.WithRoute(r.Context(), routing.Route{AuthMode: routing.AuthModePassthrough}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("passthrough route blocked: code=%d", rec.Code)
	}
}
