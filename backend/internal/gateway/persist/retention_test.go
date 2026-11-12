package persist

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestRequestLogsPurgeScopedBatchedAndIdempotent proves the hourly purge
// deletes only the bound organization's expired rows, works through more than
// one 2000-row batch, and is safe to run again.
func TestRequestLogsPurgeScopedBatchedAndIdempotent(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	old := time.Now().UTC().Add(-8 * 24 * time.Hour)
	recent := time.Now().UTC().Add(-time.Hour)

	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_request_logs (organization_id, request_id, captured_at, content)
SELECT $1, 'old-' || g, $2, '\x00'::bytea FROM generate_series(1, 4001) g`, testOrg, old); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_request_logs (organization_id, request_id, captured_at, content)
VALUES ($1, 'recent', $2, '\x00'::bytea), ($3, 'other-org-old', $2, '\x00'::bytea)`,
		testOrg, recent, testOrgB); err != nil {
		t.Fatal(err)
	}

	store := NewRequestLogs(pool)
	store.SetOrganizationID(testOrg)
	n, err := store.Purge(ctx, time.Now().UTC().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 4001 {
		t.Fatalf("purged %d rows, want 4001 across batches", n)
	}
	again, err := store.Purge(ctx, time.Now().UTC().Add(-7*24*time.Hour))
	if err != nil || again != 0 {
		t.Fatalf("second purge = %d, %v; want 0, nil", again, err)
	}

	var own, other int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_request_logs WHERE organization_id = $1`, testOrg).Scan(&own); err != nil {
		t.Fatal(err)
	}
	if own != 1 {
		t.Fatalf("own organization kept %d rows, want only the recent row", own)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_request_logs WHERE organization_id = $1`, testOrgB).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if other != 1 {
		t.Fatalf("other organization rows = %d, want 1 untouched", other)
	}
}

// TestAuditLogsPurgeScopedBatchedAndIdempotent is the audit analogue: only the
// bound organization's expired rows go, batched, and re-running is a no-op.
func TestAuditLogsPurgeScopedBatchedAndIdempotent(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	recent := time.Now().UTC().Add(-time.Hour)

	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_audit (organization_id, event_id, occurred_at, decision, payload)
SELECT $1, 'old-' || g, $2, 'allow', '{}'::jsonb FROM generate_series(1, 2003) g`, testOrg, old); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_audit (organization_id, event_id, occurred_at, decision, payload)
VALUES ($1, 'recent', $2, 'allow', '{}'::jsonb), ($3, 'other-org-old', $2, 'allow', '{}'::jsonb)`,
		testOrg, recent, testOrgB); err != nil {
		t.Fatal(err)
	}

	store := NewAuditLogs(pool)
	store.SetOrganizationID(testOrg)
	n, err := store.Purge(ctx, time.Now().UTC().Add(-90*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2003 {
		t.Fatalf("purged %d audit rows, want 2003 across batches", n)
	}
	again, err := store.Purge(ctx, time.Now().UTC().Add(-90*24*time.Hour))
	if err != nil || again != 0 {
		t.Fatalf("second purge = %d, %v; want 0, nil", again, err)
	}

	var own, other int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_audit WHERE organization_id = $1`, testOrg).Scan(&own); err != nil {
		t.Fatal(err)
	}
	if own != 1 {
		t.Fatalf("own organization kept %d audit rows, want only the recent row", own)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateway_audit WHERE organization_id = $1`, testOrgB).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if other != 1 {
		t.Fatalf("other organization audit rows = %d, want 1 untouched", other)
	}
}

// TestRetentionPurgesRequireOrganization proves neither purge falls back to an
// unfiltered delete when the deployment organization has not been bound.
func TestRetentionPurgesRequireOrganization(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	before := time.Now().UTC().Add(-24 * time.Hour)

	if _, err := NewRequestLogs(pool).Purge(ctx, before); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("RequestLogs.Purge = %v, want ErrOrganizationNotSet", err)
	}
	if _, err := NewAuditLogs(pool).Purge(ctx, before); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("AuditLogs.Purge = %v, want ErrOrganizationNotSet", err)
	}
}
