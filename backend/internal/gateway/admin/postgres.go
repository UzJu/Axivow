package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	pool *pgxpool.Pool
}

func NewPG(pool *pgxpool.Pool) *PG { return &PG{pool: pool} }

func (p *PG) SaveKey(ctx context.Context, k policy.Key) error {
	models, _ := json.Marshal(k.AllowedModels)
	_, err := p.pool.Exec(ctx, `
INSERT INTO gateway_keys (key_id, tenant_id, app_id, key_name, key_group, secret_hash, allowed_models, disabled, expires_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT (key_id) DO UPDATE SET disabled=EXCLUDED.disabled,
  key_name=EXCLUDED.key_name, key_group=EXCLUDED.key_group,
  allowed_models=EXCLUDED.allowed_models, expires_at=EXCLUDED.expires_at`,
		k.KeyID, k.TenantID, k.AppID, k.Name, k.Group, k.SecretHash, models, k.Disabled, nullTime(k.ExpiresAt))
	return err
}

func (p *PG) ListKeys(ctx context.Context) ([]policy.Key, error) {
	rows, err := p.pool.Query(ctx, `SELECT key_id, tenant_id, app_id, key_name, key_group, secret_hash, allowed_models, disabled, expires_at FROM gateway_keys ORDER BY key_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []policy.Key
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
	_, err := p.pool.Exec(ctx, `INSERT INTO gateway_policy_revisions (version, raw, signature) VALUES ($1,$2,$3)`,
		rev.Version, rev.Raw, rev.Signature)
	return err
}

// LatestRevision returns the newest published bundle revision.
func (p *PG) LatestRevision(ctx context.Context) (Revision, error) {
	var rev Revision
	err := p.pool.QueryRow(ctx, `SELECT id, version, raw, signature, created_at
FROM gateway_policy_revisions ORDER BY id DESC LIMIT 1`).Scan(&rev.ID, &rev.Version, &rev.Raw, &rev.Signature, &rev.CreatedAt)
	return rev, err
}

func (p *PG) RecordAudit(ctx context.Context, ev audit.Event) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `INSERT INTO gateway_audit (event_id, occurred_at, decision, payload)
VALUES ($1,$2,$3,$4) ON CONFLICT (event_id) DO NOTHING`, ev.EventID, ev.OccurredAt, ev.Decision, payload)
	return err
}

func (p *PG) QueryAudit(ctx context.Context, decision string, from, to time.Time, limit, offset int) ([]audit.Event, error) {
	// The HTTP handler asks for limit+1 rows (up to 201) to detect has_more.
	if limit <= 0 || limit > 201 {
		limit = 50
	}
	q := `SELECT payload FROM gateway_audit
WHERE ($1 = '' OR decision = $1)
  AND COALESCE(payload->>'action','') NOT IN ('trace_content_read','request_log_read')`
	args := []any{decision}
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
	var u Usage
	err := p.pool.QueryRow(ctx, `
SELECT count(*),
       COALESCE(sum(input_tokens + output_tokens), 0),
       COALESCE(avg(ttft_ms), 0)::bigint,
       count(*) FILTER (WHERE status = 'blocked')
FROM gateway_traces WHERE started_at >= $1`, since).
		Scan(&u.Requests, &u.Tokens, &u.TTFTMS, &u.Blocked)
	return u, err
}

// SaveConfig persists the route/provider document the bundle is built from.
func (p *PG) SaveConfig(ctx context.Context, routes []routing.Route, providers []policy.Provider) error {
	rawRoutes, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	rawProviders, err := json.Marshal(providers)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx,
		`UPDATE gateway_config SET routes = $1, providers = $2, updated_at = now() WHERE id = 1`,
		rawRoutes, rawProviders)
	return err
}

// LoadConfig reads the persisted route/provider document.
func (p *PG) LoadConfig(ctx context.Context) ([]routing.Route, []policy.Provider, error) {
	var rawRoutes, rawProviders []byte
	err := p.pool.QueryRow(ctx, `SELECT routes, providers FROM gateway_config WHERE id = 1`).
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
	_, err := p.pool.Exec(ctx, `
INSERT INTO gateway_provider_credentials (provider_id, sealed, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (provider_id) DO UPDATE SET sealed = EXCLUDED.sealed, updated_at = now()`,
		providerID, sealed)
	return err
}

func (p *PG) GetCredential(ctx context.Context, providerID string) ([]byte, error) {
	var sealed []byte
	err := p.pool.QueryRow(ctx,
		`SELECT sealed FROM gateway_provider_credentials WHERE provider_id = $1`, providerID).Scan(&sealed)
	return sealed, err
}
