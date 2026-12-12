package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

// PG persists control-plane state in PostgreSQL. It is used by the Backend
// API; the data plane never imports it.
type PG struct {
	pool           *pgxpool.Pool
	organizationID string
}

func NewPG(pool *pgxpool.Pool) *PG { return &PG{pool: pool} }

// SetOrganizationID binds this adapter to a deployment organization. Every
// read and write is scoped to it; calls made before it is set fail with
// ErrOrganizationNotSet instead of crossing tenant boundaries.
func (p *PG) SetOrganizationID(id string) { p.organizationID = id }

func (p *PG) orgID() (string, error) {
	if p.organizationID == "" {
		return "", ErrOrganizationNotSet
	}
	return p.organizationID, nil
}

func (p *PG) SaveKey(ctx context.Context, k policy.Key) error {
	org, err := p.orgID()
	if err != nil {
		return err
	}
	models, _ := json.Marshal(k.AllowedModels)
	tag, err := p.pool.Exec(ctx, `
INSERT INTO gateway_keys (organization_id, key_id, tenant_id, app_id, key_name, key_group, secret_hash, allowed_models, disabled, expires_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT (key_id) DO UPDATE SET disabled=EXCLUDED.disabled,
  key_name=EXCLUDED.key_name, key_group=EXCLUDED.key_group,
  allowed_models=EXCLUDED.allowed_models, expires_at=EXCLUDED.expires_at
WHERE gateway_keys.organization_id = EXCLUDED.organization_id`,
		org, k.KeyID, k.TenantID, k.AppID, k.Name, k.Group, k.SecretHash, models, k.Disabled, nullTime(k.ExpiresAt))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: key %s", ErrOrganizationMismatch, k.KeyID)
	}
	return nil
}

func (p *PG) ListKeys(ctx context.Context) ([]policy.Key, error) {
	org, err := p.orgID()
	if err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `SELECT key_id, tenant_id, app_id, key_name, key_group, secret_hash, allowed_models, disabled, expires_at FROM gateway_keys WHERE organization_id = $1 ORDER BY key_id`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanKeys(rows, 0)
}

// keyListWhere applies the console key filters. $1 is the organization, $2 the
// case-insensitive query over key_id/app_id/name, $3 the exact group and $4 the
// status label. Status mirrors the console: disabled takes precedence over
// expiry.
const keyListWhere = `WHERE organization_id = $1
  AND ($2 = '' OR position(lower($2) in lower(key_id)) > 0
       OR position(lower($2) in lower(app_id)) > 0
       OR position(lower($2) in lower(key_name)) > 0)
  AND ($3 = '' OR key_group = $3)
  AND ($4 = '' OR
       ($4 = 'enabled' AND NOT disabled AND (expires_at IS NULL OR expires_at > now())) OR
       ($4 = 'disabled' AND disabled) OR
       ($4 = 'expired' AND NOT disabled AND expires_at IS NOT NULL AND expires_at <= now()))`

// ListKeysPage returns one page of filtered keys and the total number of
// matches. pageSize defaulting and the upper bound are owned by the HTTP layer
// (see parseKeyPageSize); values outside the accepted range are normalized here
// as a defensive fallback.
func (p *PG) ListKeysPage(ctx context.Context, f KeyListFilter, page, pageSize int) ([]policy.Key, int, error) {
	org, err := p.orgID()
	if err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultKeyPageSize
	}
	if pageSize > maxKeyPageSize {
		pageSize = maxKeyPageSize
	}
	args := []any{org, strings.TrimSpace(f.Query), strings.TrimSpace(f.Group), strings.TrimSpace(f.Status)}
	var total int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM gateway_keys `+keyListWhere, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT key_id, tenant_id, app_id, key_name, key_group, secret_hash, allowed_models, disabled, expires_at
FROM gateway_keys ` + keyListWhere + fmt.Sprintf(` ORDER BY key_id LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	rows, err := p.pool.Query(ctx, q, append(args, pageSize, (page-1)*pageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	keys, err := scanKeys(rows, pageSize)
	if err != nil {
		return nil, 0, err
	}
	return keys, total, nil
}

func scanKeys(rows pgx.Rows, capacity int) ([]policy.Key, error) {
	out := make([]policy.Key, 0, capacity)
	for rows.Next() {
		var k policy.Key
		var models []byte
		var expires *time.Time
		if err := rows.Scan(&k.KeyID, &k.TenantID, &k.AppID, &k.Name, &k.Group, &k.SecretHash, &models, &k.Disabled, &expires); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(models, &k.AllowedModels)
		if expires != nil {
			k.ExpiresAt = *expires
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (p *PG) SaveRevision(ctx context.Context, rev Revision) error {
	org, err := p.orgID()
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `INSERT INTO gateway_policy_revisions (organization_id, version, raw, signature) VALUES ($1,$2,$3,$4)`,
		org, rev.Version, rev.Raw, rev.Signature)
	return err
}

// LatestRevision returns the newest published bundle revision for the bound
// organization.
func (p *PG) LatestRevision(ctx context.Context) (Revision, error) {
	org, err := p.orgID()
	if err != nil {
		return Revision{}, err
	}
	var rev Revision
	err = p.pool.QueryRow(ctx, `SELECT id, version, raw, signature, created_at
FROM gateway_policy_revisions WHERE organization_id = $1 ORDER BY id DESC LIMIT 1`, org).
		Scan(&rev.ID, &rev.Version, &rev.Raw, &rev.Signature, &rev.CreatedAt)
	return rev, err
}

// MaxVersion returns the highest numeric revision version for the bound
// organization (0 when there is none). Labels are not monotonic in id: the
// 00083 dedupe migration renumbers older duplicate rows above the previous
// maximum, so the publish baseline must be MAX(version), never the newest
// row's label. A non-numeric label is reported instead of being guessed
// around.
func (p *PG) MaxVersion(ctx context.Context) (int, error) {
	org, err := p.orgID()
	if err != nil {
		return 0, err
	}
	var nonNumeric, max int64
	err = p.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE version !~ '^[0-9]{1,18}$'),
       COALESCE(MAX(CASE WHEN version ~ '^[0-9]{1,18}$' THEN version::bigint END), 0)
FROM gateway_policy_revisions WHERE organization_id = $1`, org).Scan(&nonNumeric, &max)
	if err != nil {
		return 0, err
	}
	if nonNumeric > 0 {
		return 0, fmt.Errorf("%w（组织 %s，%d 行）", ErrNonNumericRevisionVersion, org, nonNumeric)
	}
	return int(max), nil
}

// ListRevisions returns the newest revisions for the bound organization,
// without raw bundle content or signatures.
func (p *PG) ListRevisions(ctx context.Context, limit int) ([]RevisionSummary, error) {
	org, err := p.orgID()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := p.pool.Query(ctx, `SELECT id, version, created_at
FROM gateway_policy_revisions WHERE organization_id = $1 ORDER BY id DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RevisionSummary, 0, limit)
	for rows.Next() {
		var rev RevisionSummary
		if err := rows.Scan(&rev.ID, &rev.Version, &rev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}

// GetRevision loads one historical revision. The query is organization-scoped,
// so a revision id owned by another organization resolves to pgx.ErrNoRows.
func (p *PG) GetRevision(ctx context.Context, id int) (Revision, error) {
	org, err := p.orgID()
	if err != nil {
		return Revision{}, err
	}
	var rev Revision
	err = p.pool.QueryRow(ctx, `SELECT id, version, raw, signature, created_at
FROM gateway_policy_revisions WHERE organization_id = $1 AND id = $2`, org, id).
		Scan(&rev.ID, &rev.Version, &rev.Raw, &rev.Signature, &rev.CreatedAt)
	return rev, err
}

func (p *PG) RecordAudit(ctx context.Context, ev audit.Event) error {
	org, err := p.orgID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `INSERT INTO gateway_audit (organization_id, event_id, occurred_at, decision, payload)
VALUES ($1,$2,$3,$4,$5) ON CONFLICT (event_id) DO NOTHING`, org, ev.EventID, ev.OccurredAt, ev.Decision, payload)
	return err
}

// AuditOccurredAt returns the newest audit time associated with a gateway
// request id. It is used to explain a missing request-log capture: a request
// whose audit is older than the log retention expired, while a recent one was
// never captured. A request with no audit row reports found=false.
func (p *PG) AuditOccurredAt(ctx context.Context, requestID string) (time.Time, bool, error) {
	org, err := p.orgID()
	if err != nil {
		return time.Time{}, false, err
	}
	var at time.Time
	err = p.pool.QueryRow(ctx, `SELECT occurred_at FROM gateway_audit
WHERE organization_id = $1 AND (event_id = $2 OR payload->>'request_id' = $2)
ORDER BY occurred_at DESC LIMIT 1`, org, requestID).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at, true, nil
}

func (p *PG) QueryAudit(ctx context.Context, decision string, from, to time.Time, limit, offset int) ([]audit.Event, error) {
	org, err := p.orgID()
	if err != nil {
		return nil, err
	}
	// The HTTP handler asks for limit+1 rows (up to 201) to detect has_more.
	if limit <= 0 || limit > 201 {
		limit = 50
	}
	q := `SELECT payload FROM gateway_audit
WHERE organization_id = $1 AND ($2 = '' OR decision = $2)`
	args := []any{org, decision}
	if !from.IsZero() {
		args = append(args, from)
		q += fmt.Sprintf(" AND occurred_at >= $%d", len(args))
	}
	if !to.IsZero() {
		args = append(args, to)
		q += fmt.Sprintf(" AND occurred_at <= $%d", len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(" ORDER BY occurred_at DESC LIMIT $%d", len(args))
	if offset < 0 {
		offset = 0
	}
	args = append(args, offset)
	q += fmt.Sprintf(" OFFSET $%d", len(args))
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []audit.Event
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var ev audit.Event
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// Usage aggregates gateway traces since a cutoff for the usage page.
type Usage struct {
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	TTFTMS   int64 `json:"ttft_ms"`
	Blocked  int64 `json:"blocked"`
}

func (p *PG) Usage(ctx context.Context, since time.Time) (Usage, error) {
	org, err := p.orgID()
	if err != nil {
		return Usage{}, err
	}
	var u Usage
	err = p.pool.QueryRow(ctx, `
SELECT count(*),
       COALESCE(sum(input_tokens + output_tokens), 0),
       COALESCE(avg(ttft_ms) FILTER (WHERE ttft_ms > 0), 0)::bigint,
       count(*) FILTER (WHERE status = 'blocked')
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2`, org, since).
		Scan(&u.Requests, &u.Tokens, &u.TTFTMS, &u.Blocked)
	return u, err
}

// SaveConfig persists the per-organization route/provider document the bundle
// is built from.
func (p *PG) SaveConfig(ctx context.Context, routes []routing.Route, providers []policy.Provider) error {
	org, err := p.orgID()
	if err != nil {
		return err
	}
	rawRoutes, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	rawProviders, err := json.Marshal(providers)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx,
		`INSERT INTO gateway_config (organization_id, routes, providers, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (organization_id) DO UPDATE SET
  routes = EXCLUDED.routes,
  providers = EXCLUDED.providers,
  updated_at = now()`,
		org, rawRoutes, rawProviders)
	return err
}

// LoadConfig reads the persisted route/provider document for the bound
// organization.
func (p *PG) LoadConfig(ctx context.Context) ([]routing.Route, []policy.Provider, error) {
	org, err := p.orgID()
	if err != nil {
		return nil, nil, err
	}
	var rawRoutes, rawProviders []byte
	err = p.pool.QueryRow(ctx, `SELECT routes, providers FROM gateway_config WHERE organization_id = $1`, org).
		Scan(&rawRoutes, &rawProviders)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var routes []routing.Route
	var providers []policy.Provider
	if err := json.Unmarshal(rawRoutes, &routes); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(rawProviders, &providers); err != nil {
		return nil, nil, err
	}
	return routes, providers, nil
}

func (p *PG) SaveCredential(ctx context.Context, providerID string, sealed []byte) error {
	org, err := p.orgID()
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `
INSERT INTO gateway_provider_credentials (organization_id, provider_id, sealed, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (organization_id, provider_id) DO UPDATE SET sealed = EXCLUDED.sealed, updated_at = now()`,
		org, providerID, sealed)
	return err
}

func (p *PG) GetCredential(ctx context.Context, providerID string) ([]byte, error) {
	org, err := p.orgID()
	if err != nil {
		return nil, err
	}
	var sealed []byte
	err = p.pool.QueryRow(ctx,
		`SELECT sealed FROM gateway_provider_credentials WHERE organization_id = $1 AND provider_id = $2`, org, providerID).Scan(&sealed)
	return sealed, err
}

// CredentialExists reports whether the bound organization has a stored
// credential for providerID.
func (p *PG) CredentialExists(ctx context.Context, providerID string) (bool, error) {
	org, err := p.orgID()
	if err != nil {
		return false, err
	}
	var exists bool
	err = p.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM gateway_provider_credentials WHERE organization_id = $1 AND provider_id = $2)`,
		org, providerID).Scan(&exists)
	return exists, err
}
