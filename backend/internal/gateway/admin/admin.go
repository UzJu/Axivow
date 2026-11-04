// Package admin implements the gateway control-plane domain in memory.
package admin

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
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
	mu          sync.RWMutex
	secret      []byte
	routes      []routing.Route
	providers   []policy.Provider
	detectors   []dlp.Detector
	rules       []inspect.Rule
	keys        map[string]policy.Key
	revisions   []Revision
	audit       []audit.Event
	version     int
	pg          *PG
	traces      TraceStore
	content     ContentStore
	requestLogs RequestLogStore
	events      EventWriter
	orgID       string
	ctlToken    []byte
	kek         []byte
	creds       CredentialStore
	policySrc   func(context.Context) ([]dlp.Detector, []inspect.Rule, error)
}

// Signer signs policy bundle revisions (identity.PolicySigner satisfies it).
type Signer interface {
	Sign(data []byte) []byte
}

// SetControlToken enables GET /bundles bearer authentication for the gateway.
func (s *Store) SetControlToken(token []byte) { s.ctlToken = token }

func (s *Store) SetPG(p *PG) { s.pg = p }

// TraceStore queries persisted traces for the observability and usage views.
type TraceStore interface {
	Write(ctx context.Context, t trace.Trace) error
	Query(ctx context.Context, q trace.Query) (trace.Page, error)
	Health(ctx context.Context, from time.Time) (persist.Health, error)
	Series(ctx context.Context, from time.Time) ([]persist.SeriesPoint, error)
	Models(ctx context.Context, from time.Time) ([]persist.ModelUsage, error)
}

// EventWriter persists gateway findings into runtime events.
type EventWriter interface {
	WriteRuntime(ctx context.Context, orgID string, ev events.Event) error
}

// ContentStore stores sealed (encrypted) redacted bodies for captured traces.
type ContentStore interface {
	PutContent(ctx context.Context, traceID string, at time.Time, payload []byte) error
	GetContent(ctx context.Context, traceID string) ([]byte, bool, error)
}

// SetContentStore enables trace content capture storage.
func (s *Store) SetContentStore(c ContentStore) { s.content = c }

// RequestLogStore stores sealed raw request/response pairs for the request log.
type RequestLogStore interface {
	Put(ctx context.Context, requestID string, at time.Time, sealed []byte) error
	Get(ctx context.Context, requestID string) ([]byte, bool, error)
}

// SetRequestLogStore enables raw request-log capture storage.
func (s *Store) SetRequestLogStore(r RequestLogStore) { s.requestLogs = r }

// SetTraces enables the observability and usage views.
func (s *Store) SetTraces(t TraceStore) { s.traces = t }

// SetEventWriter enables ingest of gateway findings as runtime events.
func (s *Store) SetEventWriter(e EventWriter) { s.events = e }

// CredentialStore persists sealed provider credentials.
type CredentialStore interface {
	SaveCredential(ctx context.Context, providerID string, sealed []byte) error
	GetCredential(ctx context.Context, providerID string) ([]byte, error)
}

// SetCredentialStore enables provider credential management.
func (s *Store) SetCredentialStore(c CredentialStore) { s.creds = c }

// SetKEK enables envelope encryption for provider credentials.
func (s *Store) SetKEK(kek []byte) { s.kek = kek }

// SetOrganizationID binds ingested data to the deployment organization.
func (s *Store) SetOrganizationID(id string) { s.orgID = id }

// SetPolicySource supplies the platform DLP policy used to build bundle rules.
func (s *Store) SetPolicySource(fn func(context.Context) ([]dlp.Detector, []inspect.Rule, error)) {
	s.policySrc = fn
}

// RefreshPolicy reloads detectors and rules from the platform policy source.
func (s *Store) RefreshPolicy(ctx context.Context) error {
	if s.policySrc == nil {
		return nil
	}
	detectors, rules, err := s.policySrc(ctx)
	if err != nil {
		return err
	}
	if _, err := inspect.Compile(detectors, rules); err != nil {
		return err
	}
	s.mu.Lock()
	s.detectors, s.rules = detectors, rules
	s.mu.Unlock()
	return nil
}

// Config returns the current route/provider document.
func (s *Store) Config() ([]routing.Route, []policy.Provider) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]routing.Route(nil), s.routes...), append([]policy.Provider(nil), s.providers...)
}

// SetRoutes validates and replaces the route table.
func (s *Store) SetRoutes(routes []routing.Route) error {
	if _, err := routing.New(routes); err != nil {
		return err
	}
	s.mu.Lock()
	s.routes = routes
	s.mu.Unlock()
	return nil
}

// SetProviders replaces the upstream provider table.
func (s *Store) SetProviders(providers []policy.Provider) error {
	for _, p := range providers {
		if p.ID == "" || p.BaseURL == "" {
			return fmt.Errorf("provider 必须同时配置 id 和 base_url")
		}
	}
	s.mu.Lock()
	s.providers = providers
	s.mu.Unlock()
	return nil
}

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

// LoadKeys hydrates the in-memory key map from PostgreSQL after a restart.
func (s *Store) LoadKeys(ctx context.Context) error {
	if s.pg == nil {
		return nil
	}
	keys, err := s.pg.ListKeys(ctx)
	if err != nil {
		return err
	}
	m := make(map[string]policy.Key, len(keys))
	for _, k := range keys {
		m[k.KeyID] = k
	}
	s.mu.Lock()
	s.keys = m
	s.mu.Unlock()
	return nil
}

// KeyMeta carries optional key classification.
type KeyMeta struct {
	Name  string
	Group string
}

// CreateKey returns the key record and the one-time plaintext secret.
func (s *Store) CreateKey(tenantID, appID string, models []string, ttl time.Duration, meta ...KeyMeta) (policy.Key, string, error) {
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
	if len(meta) > 0 {
		k.Name = strings.TrimSpace(meta[0].Name)
		k.Group = strings.TrimSpace(meta[0].Group)
	}
	s.mu.Lock()
	s.keys[keyID] = k
	s.mu.Unlock()
	return k, "axg_" + keyID + "_" + secret, nil
}

func (s *Store) DisableKey(ctx context.Context, keyID string) error {
	s.mu.Lock()
	k, ok := s.keys[keyID]
	if ok {
		k.Disabled = true
		s.keys[keyID] = k
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("未知 key: %s", keyID)
	}
	if s.pg != nil {
		// Persist so the disabled state survives a restart and bundle rebuilds.
		return s.pg.SaveKey(ctx, k)
	}
	return nil
}

// Publish builds, validates and signs a new immutable bundle revision.
func (s *Store) Publish(sig Signer, ttl time.Duration) (Revision, error) {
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
		Signature: sig.Sign(raw),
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

// recordAuditEvent persists an audit event through PostgreSQL, falling back to
// the in-memory ring when the adapter is absent (unit tests).
func (s *Store) recordAuditEvent(ctx context.Context, ev audit.Event) {
	if s.pg != nil {
		if err := s.pg.RecordAudit(ctx, ev); err != nil {
			slog.Warn("gateway audit write failed", "action", ev.Action, "error", err)
		}
		return
	}
	s.RecordAudit(ev)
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
