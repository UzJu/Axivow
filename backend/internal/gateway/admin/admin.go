// Package admin implements the gateway control-plane domain in memory.
package admin

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type Revision struct {
	ID        int
	Version   string
	Raw       []byte
	Signature []byte
	CreatedAt time.Time
}

type Store struct {
	mu        sync.RWMutex
	secret    []byte
	routes    []routing.Route
	providers []policy.Provider
	detectors []dlp.Detector
	rules     []inspect.Rule
	keys      map[string]policy.Key
	revisions []Revision
	audit     []audit.Event
	version   int
	pg        *PG
	traces    *trace.PG
}

func (s *Store) SetPG(p *PG) { s.pg = p }

// SetTraces enables the observability and usage views; PostgreSQL holds the
// traces the gateway data plane writes.
func (s *Store) SetTraces(t *trace.PG) { s.traces = t }

func New(secret []byte) *Store {
	return &Store{secret: secret, keys: map[string]policy.Key{}}
}

func (s *Store) SetConfig(routes []routing.Route, providers []policy.Provider, detectors []dlp.Detector, rules []inspect.Rule) error {
	if _, err := routing.New(routes); err != nil {
		return err
	}
	if _, err := inspect.Compile(detectors, rules); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes, s.providers, s.detectors, s.rules = routes, providers, detectors, rules
	return nil
}

// CreateKey returns the key record and the one-time plaintext secret.
func (s *Store) CreateKey(tenantID, appID string, models []string, ttl time.Duration) (policy.Key, string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return policy.Key{}, "", err
	}
	secret := hex.EncodeToString(buf)
	keyID := fmt.Sprintf("k%d", time.Now().UnixNano())
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(secret))
	k := policy.Key{
		KeyID:         keyID,
		TenantID:      tenantID,
		AppID:         appID,
		SecretHash:    hex.EncodeToString(mac.Sum(nil)),
		AllowedModels: models,
	}
	if ttl > 0 {
		k.ExpiresAt = time.Now().Add(ttl)
	}
	s.mu.Lock()
	s.keys[keyID] = k
	s.mu.Unlock()
	return k, "axg_" + keyID + "_" + secret, nil
}

func (s *Store) DisableKey(keyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[keyID]
	if !ok {
		return fmt.Errorf("未知 key: %s", keyID)
	}
	k.Disabled = true
	s.keys[keyID] = k
	return nil
}

// Publish builds, validates and signs a new immutable bundle revision.
func (s *Store) Publish(priv ed25519.PrivateKey, ttl time.Duration) (Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version++
	keys := make([]policy.Key, 0, len(s.keys))
	for _, k := range s.keys {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].KeyID < keys[j].KeyID })
	b := policy.Bundle{
		Version:   fmt.Sprintf("%d", s.version),
		ExpiresAt: time.Now().Add(ttl),
		Routes:    s.routes,
		Providers: s.providers,
		Detectors: s.detectors,
		Rules:     s.rules,
		Keys:      keys,
	}
	raw, err := yaml.Marshal(b)
	if err != nil {
		return Revision{}, err
	}
	if _, err := policy.Parse(raw); err != nil {
		return Revision{}, err
	}
	rev := Revision{
		ID:        s.version,
		Version:   b.Version,
		Raw:       raw,
		Signature: ed25519.Sign(priv, raw),
		CreatedAt: time.Now(),
	}
	s.revisions = append(s.revisions, rev)
	return rev, nil
}

func (s *Store) CurrentRevision() (Revision, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.revisions) == 0 {
		return Revision{}, false
	}
	return s.revisions[len(s.revisions)-1], true
}

func (s *Store) RecordAudit(ev audit.Event) {
	s.mu.Lock()
	s.audit = append(s.audit, ev)
	s.mu.Unlock()
}

func (s *Store) QueryAudit(decision string, from, to time.Time, limit int) []audit.Event {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]audit.Event, 0, limit)
	for i := len(s.audit) - 1; i >= 0 && len(out) < limit; i-- {
		ev := s.audit[i]
		if decision != "" && ev.Decision != decision {
			continue
		}
		if !from.IsZero() && ev.OccurredAt.Before(from) {
			continue
		}
		if !to.IsZero() && ev.OccurredAt.After(to) {
			continue
		}
		out = append(out, ev)
	}
	return out
}
