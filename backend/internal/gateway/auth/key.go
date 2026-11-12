// Package auth verifies gateway virtual keys distributed in the bundle.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/quota"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

var (
	ErrMissingKey = errors.New("missing api key")
	ErrInvalidKey = errors.New("invalid api key")
	ErrDisabled   = errors.New("key disabled")
	ErrExpired    = errors.New("key expired")
)

type Identity struct {
	TenantID      string
	AppID         string
	KeyID         string
	AllowedModels []string
}

type Verifier struct {
	mu      sync.RWMutex
	keys    map[string]policy.Key
	secret  []byte
	now     func() time.Time
	limiter quota.Limiter
}

// SetLimiter enables per-key RPM/TPM enforcement.
func (v *Verifier) SetLimiter(l quota.Limiter) { v.limiter = l }

func NewVerifier(keys []policy.Key, secret []byte) *Verifier {
	m := make(map[string]policy.Key, len(keys))
	for _, k := range keys {
		m[k.KeyID] = k
	}
	return &Verifier{keys: m, secret: secret, now: time.Now}
}

// SetKeys replaces the key map atomically for bundle refreshes.
func (v *Verifier) SetKeys(keys []policy.Key) {
	m := make(map[string]policy.Key, len(keys))
	for _, k := range keys {
		m[k.KeyID] = k
	}
	v.mu.Lock()
	v.keys = m
	v.mu.Unlock()
}

// Verify parses axg_<key_id>_<secret> and compares the HMAC in constant time.
func (v *Verifier) Verify(raw string) (Identity, error) {
	if raw == "" {
		return Identity{}, ErrMissingKey
	}
	raw = strings.TrimPrefix(raw, "Bearer ")
	parts := strings.Split(raw, "_")
	if len(parts) != 3 || parts[0] != "axg" || parts[1] == "" || parts[2] == "" {
		return Identity{}, ErrInvalidKey
	}
	v.mu.RLock()
	k, ok := v.keys[parts[1]]
	v.mu.RUnlock()
	if !ok {
		return Identity{}, ErrInvalidKey
	}
	if k.Disabled {
		return Identity{}, ErrDisabled
	}
	if !k.ExpiresAt.IsZero() && v.now().After(k.ExpiresAt) {
		return Identity{}, ErrExpired
	}
	mac := hmac.New(sha256.New, v.secret)
	mac.Write([]byte(parts[2]))
	want, err := hex.DecodeString(k.SecretHash)
	if err != nil || len(want) == 0 {
		return Identity{}, ErrInvalidKey
	}
	if subtle.ConstantTimeCompare(mac.Sum(nil), want) != 1 {
		return Identity{}, ErrInvalidKey
	}
	return Identity{TenantID: k.TenantID, AppID: k.AppID, KeyID: k.KeyID, AllowedModels: k.AllowedModels}, nil
}

type ctxKey struct{}

func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// virtualKeyFromRequest extracts the caller's virtual key. The standard
// Authorization header wins, then the x-api-key header used by Anthropic-style
// clients, then api-key. Header lookup is case-insensitive (http.Header.Get).
// An empty result lets Verify report a missing key.
func virtualKeyFromRequest(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("Authorization")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.Header.Get("x-api-key")); v != "" {
		return v
	}
	return strings.TrimSpace(r.Header.Get("api-key"))
}

// Middleware enforces a valid virtual key on every request it wraps.
func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Pass-through routes accept the caller's own credentials (for example
		// an existing corporate gateway); no Axivow key is required.
		if route, ok := routing.FromContext(r.Context()); ok && route.EffectiveAuthMode() == routing.AuthModePassthrough {
			next.ServeHTTP(w, r)
			return
		}
		id, err := v.Verify(virtualKeyFromRequest(r))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid_api_key","code":"invalid_api_key"}}`))
			return
		}
		ctx := WithIdentity(r.Context(), id)
		if v.limiter != nil {
			tokens := quota.EstimateTokens(r.ContentLength)
			if !v.limiter.Reserve(id.KeyID, tokens, time.Now()) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"quota_exceeded","code":"quota_exceeded"}}`))
				return
			}
			ctx = quota.WithReservation(ctx, quota.NewReservation(id.KeyID, tokens, v.limiter))
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
