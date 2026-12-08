// Package admin implements the gateway control-plane domain in memory.
package admin

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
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
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

type Revision struct {
	ID        int
	Version   string
	Raw       []byte
	Signature []byte
	CreatedAt time.Time
}

// revisionStore persists published bundle revisions. *PG implements it; tests
// inject a fake to exercise persistence failures.
type revisionStore interface {
	SaveRevision(ctx context.Context, rev Revision) error
}

// PublishStatus reports which bundle revision the data plane can fetch and
// whether the in-memory configuration has changes that are not published yet.
type PublishStatus struct {
	Version     string  `json:"version"`
	PublishedAt *string `json:"published_at"`
	Dirty       bool    `json:"dirty"`
}

type Store struct {
	mu sync.RWMutex
	// configMu serializes UpdateRoutes/UpdateProviders so a concurrent PUT
	// cannot persist a document built from a stale counterpart.
	configMu sync.Mutex
	// versionRestored records that the revision counter was reconciled with
	// PostgreSQL after a restart, so a new publish never reuses a version that
	// is already persisted.
	versionRestored bool
	secret          []byte
	routes          []routing.Route
	providers       []policy.Provider
	detectors       []dlp.Detector
	rules           []inspect.Rule
	keys            map[string]policy.Key
	revisions       []Revision
	audit           []audit.Event
	version         int
	published       string
	publishedAt     time.Time
	dirty           bool
	pg              *PG
	revs            revisionStore
	traces          TraceStore
	content         ContentStore
	requestLogs     RequestLogStore
	requestLogKeep  time.Duration
	events          EventWriter
	orgID           string
	keysPending     bool
	ctlToken        []byte
	bundleToken     []byte
	credentialToken []byte
	ingestToken     []byte
	kek             []byte
	previousKEKs    [][]byte
	creds           CredentialStore
	policySrc       func(context.Context) ([]dlp.Detector, []inspect.Rule, error)
	// ledger mirrors control-plane and sensitive-read audit events into the
	// platform audit ledger (hash chain). Request-path ingest audits never use
	// it; nil means "not configured".
	ledger LedgerAppender
}

// Signer signs policy bundle revisions (identity.PolicySigner satisfies it).
type Signer interface {
	Sign(data []byte) []byte
}

var (
	// ErrSigningKeyMissing reports that no bundle signer is configured.
	ErrSigningKeyMissing = errors.New("signing_key_missing")
	// ErrUnknownKey reports that a key id is not known to the store.
	ErrUnknownKey = errors.New("unknown key")
	// ErrOrganizationNotSet reports that a multi-tenant persistence call was
	// made before the deployment organization was bound. Callers must never
	// fall back to reading or writing across organizations.
	ErrOrganizationNotSet = errors.New("organization not set")
	// ErrOrganizationMismatch reports that a write targeted a record owned by a
	// different organization.
	ErrOrganizationMismatch = errors.New("organization mismatch")
	// ErrBlockRequiresStrictStreaming reports a bundle whose response block
	// rules cannot be enforced because at least one route streams without the
	// strict buffering profile.
	ErrBlockRequiresStrictStreaming = errors.New("block rule requires strict streamingProfile on all routes")
)

// OrganizationScoped is implemented by persistence adapters that keep
// per-organization state. The store forwards the deployment organization to
// each registered adapter when it becomes known.
type OrganizationScoped interface {
	SetOrganizationID(string)
}

// SetControlToken enables GET /bundles bearer authentication for the gateway.
// It is also the fallback for every scoped service token that is not
// configured, so single-token deployments keep their existing behavior.
func (s *Store) SetControlToken(token []byte) { s.ctlToken = token }

// tokenScope selects the service token that authenticates a control endpoint.
type tokenScope int

const (
	// scopeControl is the main control token (fallback for all scopes).
	scopeControl tokenScope = iota
	scopeBundle
	scopeCredential
	scopeIngest
)

// SetScopeTokens configures per-endpoint service tokens. An empty token means
// "not configured" and falls back to the main control token from
// SetControlToken. Callers must read the referenced Secret files first; a
// configured-but-missing token must never fall back silently.
func (s *Store) SetScopeTokens(bundle, credential, ingest []byte) {
	s.bundleToken = bundle
	s.credentialToken = credential
	s.ingestToken = ingest
}

// tokenFor returns the effective token for scope, falling back to the main
// control token when the scoped token is not configured.
func (s *Store) tokenFor(scope tokenScope) []byte {
	var token []byte
	switch scope {
	case scopeBundle:
		token = s.bundleToken
	case scopeCredential:
		token = s.credentialToken
	case scopeIngest:
		token = s.ingestToken
	default:
		token = s.ctlToken
	}
	if len(token) == 0 {
		return s.ctlToken
	}
	return token
}

func (s *Store) SetPG(p *PG) {
	s.pg = p
	s.applyOrganization(p)
}

// setRevisionStore overrides where published revisions are persisted. It is
// used by tests to exercise revision-write failures; production wires *PG.
func (s *Store) setRevisionStore(r revisionStore) { s.revs = r }

func (s *Store) revisionStoreForWrite() revisionStore {
	if s.revs != nil {
		return s.revs
	}
	if s.pg != nil {
		return s.pg
	}
	return nil
}

// TraceStore queries persisted traces for the observability and usage views.
type TraceStore interface {
	Write(ctx context.Context, t trace.Trace) error
	Query(ctx context.Context, q trace.Query) (trace.Page, error)
	Health(ctx context.Context, from time.Time) (persist.Health, error)
	HealthFiltered(ctx context.Context, from time.Time, f persist.UsageFilter) (persist.Health, error)
	Series(ctx context.Context, from time.Time) ([]persist.SeriesPoint, error)
	SeriesFiltered(ctx context.Context, from time.Time, f persist.UsageFilter) ([]persist.SeriesPoint, error)
	Models(ctx context.Context, from time.Time) ([]persist.ModelUsage, error)
	ModelsFiltered(ctx context.Context, from time.Time, f persist.UsageFilter) ([]persist.ModelUsage, error)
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
func (s *Store) SetContentStore(c ContentStore) {
	s.content = c
	s.applyOrganization(c)
}

// RequestLogStore stores sealed raw request/response pairs for the request log.
type RequestLogStore interface {
	Put(ctx context.Context, requestID string, at time.Time, sealed []byte) error
	Get(ctx context.Context, requestID string) ([]byte, bool, error)
}

// SetRequestLogStore enables raw request-log capture storage.
func (s *Store) SetRequestLogStore(r RequestLogStore) {
	s.requestLogs = r
	s.applyOrganization(r)
}

// DefaultRequestLogRetention is the request-log retention assumed when the
// deployment does not configure one, matching gateway.request_log_retention_days.
const DefaultRequestLogRetention = 7 * 24 * time.Hour

// SetRequestLogRetention records how long sealed request logs are kept. The
// request-log metadata endpoint uses it to tell an expired capture apart from
// one that never succeeded.
func (s *Store) SetRequestLogRetention(d time.Duration) {
	if d <= 0 {
		d = DefaultRequestLogRetention
	}
	s.requestLogKeep = d
}

func (s *Store) requestLogRetention() time.Duration {
	if s.requestLogKeep <= 0 {
		return DefaultRequestLogRetention
	}
	return s.requestLogKeep
}

// SetTraces enables the observability and usage views.
func (s *Store) SetTraces(t TraceStore) {
	s.traces = t
	s.applyOrganization(t)
}

// SetEventWriter enables ingest of gateway findings as runtime events.
func (s *Store) SetEventWriter(e EventWriter) {
	s.events = e
	s.applyOrganization(e)
}

// CredentialStore persists sealed provider credentials.
type CredentialStore interface {
	SaveCredential(ctx context.Context, providerID string, sealed []byte) error
	GetCredential(ctx context.Context, providerID string) ([]byte, error)
}

// SetCredentialStore enables provider credential management.
func (s *Store) SetCredentialStore(c CredentialStore) {
	s.creds = c
	s.applyOrganization(c)
}

// SetKEK enables envelope encryption for provider credentials. The same key
// seals and opens every record. Use SetKEKs when a previous KEK must still
// open ciphertext written before a rotation.
func (s *Store) SetKEK(kek []byte) {
	s.kek = kek
	s.previousKEKs = nil
}

// SetKEKs installs the current KEK used for sealing and optional previous KEKs
// used only for opening records written before a rotation. Open attempts the
// current key first, then each previous key in order. New writes never use a
// previous key.
func (s *Store) SetKEKs(current []byte, previous ...[]byte) {
	s.kek = current
	s.previousKEKs = append([][]byte(nil), previous...)
}

// openSealed decrypts a sealed record with the current KEK first, then each
// previous KEK. Individual attempt errors are deliberately discarded so the
// caller cannot distinguish an unknown KEK from a mismatched AAD.
func (s *Store) openSealed(sealed, aad []byte) ([]byte, error) {
	if plain, err := upstream.OpenWithAAD(s.kek, sealed, aad); err == nil {
		return plain, nil
	}
	for _, previous := range s.previousKEKs {
		if plain, err := upstream.OpenWithAAD(previous, sealed, aad); err == nil {
			return plain, nil
		}
	}
	return nil, errors.New("凭证解密失败")
}

// SetOrganizationID binds ingested data to the deployment organization and
// forwards it to every registered persistence adapter. Adapters that do not
// implement OrganizationScoped are left untouched (in-memory test doubles).
func (s *Store) SetOrganizationID(id string) {
	s.orgID = id
	s.applyOrganization(s.pg)
	s.applyOrganization(s.traces)
	s.applyOrganization(s.content)
	s.applyOrganization(s.requestLogs)
	s.applyOrganization(s.events)
	s.applyOrganization(s.creds)

	// The API wires PostgreSQL and calls LoadKeys before the bootstrap
	// organization is known. Retry that hydration once the organization is
	// bound so a restart still repopulates the in-memory key map.
	s.mu.RLock()
	pending := s.keysPending
	s.mu.RUnlock()
	if pending && id != "" && s.pg != nil {
		if err := s.LoadKeys(context.Background()); err != nil {
			slog.Warn("gateway key reload after organization binding failed", "error", err)
		}
	}
}

// applyOrganization forwards the configured organization to a registered
// adapter that supports organization scoping.
func (s *Store) applyOrganization(v any) {
	if v == nil || s.orgID == "" {
		return
	}
	scoped, ok := v.(OrganizationScoped)
	if !ok {
		return
	}
	// Interface values can hold a typed nil pointer; calling it would panic.
	rv := reflect.ValueOf(scoped)
	if rv.Kind() == reflect.Ptr && rv.IsNil() {
		return
	}
	scoped.SetOrganizationID(s.orgID)
}

// SetPolicySource supplies the platform DLP policy used to build bundle rules.
func (s *Store) SetPolicySource(fn func(context.Context) ([]dlp.Detector, []inspect.Rule, error)) {
	s.policySrc = fn
}

// policyReload selects how a rule reload treats the unpublished-change flag.
type policyReload int

const (
	// policyReloadQuiet applies the snapshot without touching the flag. Bundle
	// publication clears the flag itself, so publish paths use this mode.
	policyReloadQuiet policyReload = iota
	// policyReloadOnChange marks unpublished changes only when the snapshot
	// differs from the rules already loaded.
	policyReloadOnChange
	// policyReloadDrift marks unpublished changes when the loaded snapshot
	// differs from the last persisted bundle, so a restart cannot hide a policy
	// change the data plane has not loaded yet.
	policyReloadDrift
	// policyReloadForce always marks unpublished changes.
	policyReloadForce
)

// RefreshPolicy reloads detectors and rules from the platform policy source and
// always marks the configuration dirty.
func (s *Store) RefreshPolicy(ctx context.Context) error {
	return s.reloadPolicy(ctx, policyReloadForce)
}

// SyncPolicy reloads detectors and rules after a platform policy publish and
// marks the configuration dirty only when the gateway snapshot actually
// changed, so the console can show the pending gateway publish.
func (s *Store) SyncPolicy(ctx context.Context) error {
	return s.reloadPolicy(ctx, policyReloadOnChange)
}

// LoadPolicy hydrates rules at startup. It marks the configuration dirty when
// the current policy no longer matches the last persisted bundle, so a restart
// cannot make a stale data-plane bundle look up to date.
func (s *Store) LoadPolicy(ctx context.Context) error {
	return s.reloadPolicy(ctx, policyReloadDrift)
}

func (s *Store) reloadPolicy(ctx context.Context, mode policyReload) error {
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
	var persisted *policy.Bundle
	if mode == policyReloadDrift {
		persisted = s.latestPersistedBundle(ctx)
	}
	s.mu.Lock()
	changed := !slices.Equal(s.detectors, detectors) || !slices.Equal(s.rules, rules)
	s.detectors, s.rules = detectors, rules
	switch mode {
	case policyReloadForce:
		s.dirty = true
	case policyReloadOnChange:
		if changed {
			s.dirty = true
		}
	case policyReloadDrift:
		if policySnapshotDiffers(persisted, detectors, rules) {
			s.dirty = true
		}
	}
	s.mu.Unlock()
	return nil
}

// policySnapshotDiffers reports whether the loaded policy snapshot differs from
// the last signed bundle. A missing bundle is not drift: there is nothing the
// data plane could have loaded.
func policySnapshotDiffers(persisted *policy.Bundle, detectors []dlp.Detector, rules []inspect.Rule) bool {
	if persisted == nil {
		return false
	}
	return !slices.Equal(persisted.Detectors, detectors) || !slices.Equal(persisted.Rules, rules)
}

// latestPersistedBundle returns the last signed bundle, or nil when none is
// stored or it cannot be read. A missing bundle is not drift: there is nothing
// the data plane could have loaded.
func (s *Store) latestPersistedBundle(ctx context.Context) *policy.Bundle {
	if s.pg == nil {
		return nil
	}
	rev, err := s.pg.LatestRevision(ctx)
	if err != nil {
		return nil
	}
	b, err := policy.Parse(rev.Raw)
	if err != nil {
		return nil
	}
	return b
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
	s.dirty = true
	s.mu.Unlock()
	return nil
}

// SetProviders replaces the upstream provider table. It validates only the
// in-memory document; callers that also persist must use UpdateProviders.
func (s *Store) SetProviders(providers []policy.Provider) error {
	if err := validateProviders(providers); err != nil {
		return err
	}
	s.mu.Lock()
	s.providers = providers
	s.dirty = true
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
// It fails with ErrOrganizationNotSet until the deployment organization is
// bound; SetOrganizationID retries the load in that case.
func (s *Store) LoadKeys(ctx context.Context) error {
	if s.pg == nil {
		return nil
	}
	s.mu.Lock()
	s.keysPending = true
	s.mu.Unlock()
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
	s.keysPending = false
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
	s.dirty = true
	s.mu.Unlock()
	return k, "axg_" + keyID + "_" + secret, nil
}

func (s *Store) DisableKey(ctx context.Context, keyID string) error {
	s.mu.Lock()
	k, ok := s.keys[keyID]
	if ok {
		k.Disabled = true
		s.keys[keyID] = k
		s.dirty = true
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownKey, keyID)
	}
	if s.pg != nil {
		// Persist so the disabled state survives a restart and bundle rebuilds.
		return s.pg.SaveKey(ctx, k)
	}
	return nil
}

// Publish builds, validates and signs a new immutable bundle revision and
// records it as the current published revision in memory. Persisting the
// revision (when PostgreSQL is configured) is the caller's responsibility so
// a slow or failing database write never happens under the store lock.
func (s *Store) Publish(sig Signer, ttl time.Duration) (Revision, error) {
	if sig == nil {
		return Revision{}, ErrSigningKeyMissing
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Response block rules can only be enforced on strict routes, where the
	// whole response is buffered before any byte reaches the client. Reject the
	// publish instead of shipping a bundle that would silently stream past a
	// block rule.
	if len(s.rules) > 0 {
		c, err := inspect.Compile(s.detectors, s.rules)
		if err != nil {
			return Revision{}, err
		}
		if c.HasBlock("response") {
			for _, route := range s.routes {
				if route.StreamingProfile != "strict" {
					return Revision{}, fmt.Errorf("%w: route %s%s has streamingProfile %q",
						ErrBlockRequiresStrictStreaming,
						strings.Join(route.Hosts, ","), strings.Join(route.Paths, ","),
						route.StreamingProfile)
				}
			}
		}
	}
	next := s.version + 1
	keys := make([]policy.Key, 0, len(s.keys))
	for _, k := range s.keys {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].KeyID < keys[j].KeyID })
	b := policy.Bundle{
		Version:   fmt.Sprintf("%d", next),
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
		ID:        next,
		Version:   b.Version,
		Raw:       raw,
		Signature: sig.Sign(raw),
		CreatedAt: time.Now(),
	}
	s.version = next
	s.revisions = append(s.revisions, rev)
	s.published, s.publishedAt, s.dirty = rev.Version, rev.CreatedAt, false
	return rev, nil
}

// markPublishFailed rolls back an in-memory publish whose revision could not be
// persisted and marks the configuration dirty again so callers retry. A newer
// publish that completed in the meantime is left untouched.
func (s *Store) markPublishFailed(rev Revision) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Re-read the persisted version before the next publish: another replica
	// may have taken this version, or a transient database failure may have
	// hidden a newer revision.
	s.versionRestored = false
	n := len(s.revisions)
	if n == 0 || s.revisions[n-1].ID != rev.ID {
		return
	}
	s.revisions = s.revisions[:n-1]
	if s.version == rev.ID {
		s.version = rev.ID - 1
	}
	if n > 1 {
		last := s.revisions[n-2]
		s.published, s.publishedAt = last.Version, last.CreatedAt
	} else {
		s.published, s.publishedAt = "", time.Time{}
	}
	s.dirty = true
}

// PublishStatus reports the last published revision and whether unpublished
// changes are pending. When no publish happened in this process it falls back
// to the newest revision persisted in PostgreSQL.
func (s *Store) PublishStatus(ctx context.Context) PublishStatus {
	s.mu.RLock()
	st := PublishStatus{Version: s.published, Dirty: s.dirty}
	at := s.publishedAt
	s.mu.RUnlock()
	if st.Version == "" && s.pg != nil {
		if rev, err := s.pg.LatestRevision(ctx); err == nil {
			st.Version, at = rev.Version, rev.CreatedAt
		}
	}
	if !at.IsZero() {
		formatted := at.Format(time.RFC3339)
		st.PublishedAt = &formatted
	}
	return st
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

// Control-plane audit action names. They are stable identifiers written to both
// gateway_audit and the platform audit ledger. Sensitive-read actions keep the
// names the read handlers already used.
const (
	ActionKeyCreate        = "gateway.key.create"
	ActionKeyDisable       = "gateway.key.disable"
	ActionPolicyPublish    = "gateway.policy.publish"
	ActionPolicyRollback   = "gateway.policy.rollback"
	ActionRequestLogRead   = "request_log_read"
	ActionTraceContentRead = "trace_content_read"
)

// Control audit outcomes reported to the ledger appender.
const (
	ControlOutcomeSucceeded = "succeeded"
	ControlOutcomeDenied    = "denied"
)

// Actor header names carry the authenticated console identity from the Backend
// router to the gateway control plane. They are internal process headers: the
// router overwrites them after session authentication, so a client cannot forge
// them, and the gateway handler never forwards them to the data plane.
const (
	ActorTypeHeader = "X-Axivow-Actor-Type"
	ActorIDHeader   = "X-Axivow-Actor-ID"
	ActorNameHeader = "X-Axivow-Actor-Name"
)

// Audit actor kinds. The Backend router sets the user kind for console
// sessions and the api_key kind for authenticated OpenAPI keys; requests
// without headers (service-token endpoints, direct handler calls) keep the
// system attribution.
const (
	ActorKindUser   = "user"
	ActorKindAPIKey = "api_key"
	ActorKindSystem = "system"
)

// ControlAuditEvent is one control-plane audit record. Event is also written to
// gateway_audit; the remaining fields carry metadata that table has no column
// for (bundle version, rollback source, denial reason) instead of smuggling it
// into unrelated gateway event fields. The record only holds identifiers and
// versions: request bodies, credentials and key secrets must never be added.
type ControlAuditEvent struct {
	Event            audit.Event
	Outcome          string
	Reason           string
	Version          string
	SourceRevisionID int
}

// LedgerAppender appends one control-plane audit event to the platform audit
// ledger. It is best-effort: the caller logs a failure but never fails the
// audited operation after the gateway_audit row was written.
type LedgerAppender func(ctx context.Context, ev ControlAuditEvent) error

// SetLedgerAppender installs the platform audit-ledger writer. It must be
// called before the handler serves requests; the zero value disables mirroring.
func (s *Store) SetLedgerAppender(fn LedgerAppender) { s.ledger = fn }

// recordControlAudit writes a control-plane audit event to gateway_audit and
// then mirrors it into the platform ledger. Both writes are best-effort: a
// failure is logged and never blocks the control action, matching the existing
// gateway audit path.
func (s *Store) recordControlAudit(ctx context.Context, ev ControlAuditEvent) {
	s.recordAuditEvent(ctx, ev.Event)
	s.appendLedgerAudit(ctx, ev)
}

// appendLedgerAudit copies one audit event to the platform ledger when an
// appender is configured. The gateway_audit row is the primary record; a ledger
// failure is observable in the log and must not fail the operation.
func (s *Store) appendLedgerAudit(ctx context.Context, ev ControlAuditEvent) {
	if s.ledger == nil {
		return
	}
	if err := s.ledger(ctx, ev); err != nil {
		slog.Warn("gateway audit ledger append failed", "action", ev.Event.Action, "error", err)
	}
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
