package persist

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// TestOrganizationRequiredEverywhere proves an unbound store refuses to fall
// back to unfiltered reads or writes.
func TestOrganizationRequiredEverywhere(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	now := time.Now().UTC()
	from := now.Add(-time.Hour)

	traces := NewTraces(pool)
	if err := traces.Write(ctx, trace.Trace{ID: "t1", StartedAt: now}); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Write = %v, want ErrOrganizationNotSet", err)
	}
	if err := traces.WriteBatch(ctx, []trace.Trace{{ID: "t1", StartedAt: now}}); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("WriteBatch = %v, want ErrOrganizationNotSet", err)
	}
	if err := traces.PutContent(ctx, "t1", now, []byte("x")); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("PutContent = %v, want ErrOrganizationNotSet", err)
	}
	if err := traces.PutContentBatch(ctx, []TraceContentEntry{{TraceID: "t1", Payload: []byte("x")}}); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("PutContentBatch = %v, want ErrOrganizationNotSet", err)
	}
	if _, _, err := traces.GetContent(ctx, "t1"); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("GetContent = %v, want ErrOrganizationNotSet", err)
	}
	if _, err := traces.PurgeContent(ctx, now); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("PurgeContent = %v, want ErrOrganizationNotSet", err)
	}
	if _, err := traces.Query(ctx, trace.Query{From: from, To: now}); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Query = %v, want ErrOrganizationNotSet", err)
	}
	if _, err := traces.Series(ctx, from); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Series = %v, want ErrOrganizationNotSet", err)
	}
	if _, err := traces.Models(ctx, from); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Models = %v, want ErrOrganizationNotSet", err)
	}
	if _, err := traces.Health(ctx, from); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Health = %v, want ErrOrganizationNotSet", err)
	}

	logs := NewRequestLogs(pool)
	if err := logs.Put(ctx, "r1", now, []byte("x")); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Put = %v, want ErrOrganizationNotSet", err)
	}
	if err := logs.PutBatch(ctx, []RequestLogEntry{{RequestID: "r1", Sealed: []byte("x")}}); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("PutBatch = %v, want ErrOrganizationNotSet", err)
	}
	if _, _, err := logs.Get(ctx, "r1"); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("Get = %v, want ErrOrganizationNotSet", err)
	}

	evs := NewEvents(pool)
	if err := evs.WriteRuntime(ctx, "", events.Event{TraceID: "t1", ObservedAt: now}); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("WriteRuntime = %v, want ErrOrganizationNotSet", err)
	}
}

// TestTracesOrganizationIsolation writes as one organization and proves a
// second organization can neither read nor aggregate the data.
func TestTracesOrganizationIsolation(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	now := time.Now().UTC().Truncate(time.Second)
	store.SetOrganizationID(testOrg)

	if err := store.Write(ctx, trace.Trace{ID: "t1", Model: "gpt", Status: "200", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutContent(ctx, "t1", now, []byte("sealed")); err != nil {
		t.Fatal(err)
	}

	store.SetOrganizationID(testOrgB)
	page, err := store.Query(ctx, trace.Query{From: now.Add(-time.Hour), To: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.HasMore {
		t.Fatalf("cross-org query leaked rows: %+v", page)
	}
	if _, ok, err := store.GetContent(ctx, "t1"); err != nil || ok {
		t.Fatalf("cross-org content = ok=%v err=%v", ok, err)
	}
	series, err := store.Series(ctx, now.Add(-time.Hour))
	if err != nil || len(series) != 0 {
		t.Fatalf("cross-org series = %+v err=%v", series, err)
	}
	models, err := store.Models(ctx, now.Add(-time.Hour))
	if err != nil || len(models) != 0 {
		t.Fatalf("cross-org models = %+v err=%v", models, err)
	}
	h, err := store.Health(ctx, now.Add(-time.Hour))
	if err != nil || h.Requests != 0 {
		t.Fatalf("cross-org health = %+v err=%v", h, err)
	}

	store.SetOrganizationID(testOrg)
	page, err = store.Query(ctx, trace.Query{From: now.Add(-time.Hour), To: now.Add(time.Hour)})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "t1" {
		t.Fatalf("own query = %+v err=%v", page, err)
	}
	if got, ok, err := store.GetContent(ctx, "t1"); err != nil || !ok || string(got) != "sealed" {
		t.Fatalf("own content = %q ok=%v err=%v", got, ok, err)
	}
}

// TestPurgeContentScopedToOrganization proves one organization's retention
// run never deletes another organization's expired bodies.
func TestPurgeContentScopedToOrganization(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	old := time.Now().UTC().Add(-8 * 24 * time.Hour)

	store.SetOrganizationID(testOrg)
	if err := store.PutContent(ctx, "a-old", old, []byte("a")); err != nil {
		t.Fatal(err)
	}
	store.SetOrganizationID(testOrgB)
	if err := store.PutContent(ctx, "b-old", old, []byte("b")); err != nil {
		t.Fatal(err)
	}

	store.SetOrganizationID(testOrg)
	n, err := store.PurgeContent(ctx, time.Now().UTC().Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged %d rows, want only the caller's row", n)
	}
	if _, ok, _ := store.GetContent(ctx, "a-old"); ok {
		t.Fatal("own old content still present")
	}

	store.SetOrganizationID(testOrgB)
	if _, ok, err := store.GetContent(ctx, "b-old"); err != nil || !ok {
		t.Fatalf("other org content removed: ok=%v err=%v", ok, err)
	}
}

// TestRequestLogsOrganizationIsolation proves cross-organization reads return
// not found and a colliding request id cannot overwrite another tenant's row.
func TestRequestLogsOrganizationIsolation(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewRequestLogs(pool)
	now := time.Now().UTC()
	store.SetOrganizationID(testOrg)

	if err := store.Put(ctx, "req-shared", now, []byte("org-a")); err != nil {
		t.Fatal(err)
	}

	store.SetOrganizationID(testOrgB)
	if got, ok, err := store.Get(ctx, "req-shared"); err != nil || ok {
		t.Fatalf("cross-org get = %q ok=%v err=%v", got, ok, err)
	}
	if err := store.PutBatch(ctx, []RequestLogEntry{{RequestID: "req-shared", CapturedAt: now, Sealed: []byte("org-b")}}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Get(ctx, "req-shared"); err != nil || ok {
		t.Fatalf("cross-org upsert made the row visible: ok=%v err=%v", ok, err)
	}

	store.SetOrganizationID(testOrg)
	got, ok, err := store.Get(ctx, "req-shared")
	if err != nil || !ok || string(got) != "org-a" {
		t.Fatalf("original row overwritten: %q ok=%v err=%v", got, ok, err)
	}
}

// TestBatchWritesStampOrganization verifies every batch path writes the bound
// organization id into the row, without relying on a column default.
func TestBatchWritesStampOrganization(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	traces := NewTraces(pool)
	traces.SetOrganizationID(testOrg)
	if err := traces.WriteBatch(ctx, []trace.Trace{{ID: "b1", StartedAt: now}}); err != nil {
		t.Fatal(err)
	}
	if err := traces.PutContentBatch(ctx, []TraceContentEntry{{TraceID: "b1", At: now, Payload: []byte("x")}}); err != nil {
		t.Fatal(err)
	}

	logs := NewRequestLogs(pool)
	logs.SetOrganizationID(testOrg)
	if err := logs.PutBatch(ctx, []RequestLogEntry{{RequestID: "r1", CapturedAt: now, Sealed: []byte("x")}}); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`SELECT organization_id::text FROM gateway_traces WHERE id = 'b1'`,
		`SELECT organization_id::text FROM gateway_trace_content WHERE trace_id = 'b1'`,
		`SELECT organization_id::text FROM gateway_request_logs WHERE request_id = 'r1'`,
	} {
		var org string
		if err := pool.QueryRow(ctx, q).Scan(&org); err != nil {
			t.Fatal(err)
		}
		if org != testOrg {
			t.Fatalf("%s stamped %q, want %q", q, org, testOrg)
		}
	}
}

// TestEventsOrganizationBinding checks the explicit event org cannot disagree
// with the store binding, and that an unbound store still requires one.
func TestEventsOrganizationBinding(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewEvents(pool)
	ev := events.Event{TraceID: "t1", Direction: "request", Decision: "redact", ObservedAt: time.Now().UTC()}

	if err := store.WriteRuntime(ctx, testOrg, ev); err != nil {
		t.Fatalf("unbound store with explicit org: %v", err)
	}

	store.SetOrganizationID(testOrg)
	if err := store.WriteRuntime(ctx, testOrgB, ev); !errors.Is(err, ErrOrganizationMismatch) {
		t.Fatalf("mismatched org = %v, want ErrOrganizationMismatch", err)
	}
	if err := store.WriteRuntime(ctx, testOrg, ev); err != nil {
		t.Fatalf("matching org: %v", err)
	}
	if err := store.WriteRuntime(ctx, "", ev); err != nil {
		t.Fatalf("empty explicit org falls back to the binding: %v", err)
	}
}
