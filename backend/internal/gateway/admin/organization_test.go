package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// TestPGOrganizationIsolation verifies that every control-plane table is
// scoped by organization: two organizations can hold the same provider id and
// similarly named records without seeing each other.
func TestPGOrganizationIsolation(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pgA := NewPG(pool)
	pgA.SetOrganizationID(testOrgA)
	pgB := NewPG(pool)
	pgB.SetOrganizationID(testOrgB)

	// Keys.
	if err := pgA.SaveKey(ctx, policy.Key{KeyID: "key-a", TenantID: "tenant-a", AppID: "app-a", SecretHash: "hash-a"}); err != nil {
		t.Fatalf("组织 A SaveKey: %v", err)
	}
	if err := pgB.SaveKey(ctx, policy.Key{KeyID: "key-b", TenantID: "tenant-b", AppID: "app-b", SecretHash: "hash-b"}); err != nil {
		t.Fatalf("组织 B SaveKey: %v", err)
	}
	keysA, err := pgA.ListKeys(ctx)
	if err != nil || len(keysA) != 1 || keysA[0].KeyID != "key-a" {
		t.Fatalf("组织 A ListKeys = %+v, %v", keysA, err)
	}
	keysB, err := pgB.ListKeys(ctx)
	if err != nil || len(keysB) != 1 || keysB[0].KeyID != "key-b" {
		t.Fatalf("组织 B ListKeys = %+v, %v", keysB, err)
	}
	// Writing a key id owned by another organization must not mutate it.
	if err := pgB.SaveKey(ctx, policy.Key{KeyID: "key-a", TenantID: "tenant-b", AppID: "app-b", SecretHash: "hash-b"}); !errors.Is(err, ErrOrganizationMismatch) {
		t.Fatalf("跨组织 key 覆盖错误 = %v，期望 ErrOrganizationMismatch", err)
	}

	// Config: each organization owns one row.
	routesA := []routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Protocol: "openai", Provider: "openai"}}
	providersA := []policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}}
	routesB := []routing.Route{{Hosts: []string{"api.anthropic.com"}, Paths: []string{"/v1/messages"}, Protocol: "anthropic", Provider: "anthropic"}}
	if err := pgA.SaveConfig(ctx, routesA, providersA); err != nil {
		t.Fatalf("组织 A SaveConfig: %v", err)
	}
	if err := pgB.SaveConfig(ctx, routesB, nil); err != nil {
		t.Fatalf("组织 B SaveConfig: %v", err)
	}
	gotRoutesA, gotProvidersA, err := pgA.LoadConfig(ctx)
	if err != nil || len(gotRoutesA) != 1 || gotRoutesA[0].Provider != "openai" || len(gotProvidersA) != 1 {
		t.Fatalf("组织 A LoadConfig = %+v / %+v, %v", gotRoutesA, gotProvidersA, err)
	}
	gotRoutesB, gotProvidersB, err := pgB.LoadConfig(ctx)
	if err != nil || len(gotRoutesB) != 1 || gotRoutesB[0].Provider != "anthropic" || len(gotProvidersB) != 0 {
		t.Fatalf("组织 B LoadConfig = %+v / %+v, %v", gotRoutesB, gotProvidersB, err)
	}

	// Credentials share the provider id across organizations.
	if err := pgA.SaveCredential(ctx, "openai", []byte("sealed-a")); err != nil {
		t.Fatalf("组织 A SaveCredential: %v", err)
	}
	if err := pgB.SaveCredential(ctx, "openai", []byte("sealed-b")); err != nil {
		t.Fatalf("组织 B SaveCredential: %v", err)
	}
	if got, err := pgA.GetCredential(ctx, "openai"); err != nil || string(got) != "sealed-a" {
		t.Fatalf("组织 A GetCredential = %q, %v", got, err)
	}
	if got, err := pgB.GetCredential(ctx, "openai"); err != nil || string(got) != "sealed-b" {
		t.Fatalf("组织 B GetCredential = %q, %v", got, err)
	}

	// Policy revisions are per organization.
	if err := pgA.SaveRevision(ctx, Revision{Version: "1", Raw: []byte("version: \"1\""), Signature: []byte{1}}); err != nil {
		t.Fatalf("组织 A SaveRevision: %v", err)
	}
	if err := pgB.SaveRevision(ctx, Revision{Version: "9", Raw: []byte("version: \"9\""), Signature: []byte{9}}); err != nil {
		t.Fatalf("组织 B SaveRevision: %v", err)
	}
	revA, err := pgA.LatestRevision(ctx)
	if err != nil || revA.Version != "1" {
		t.Fatalf("组织 A LatestRevision = %+v, %v", revA, err)
	}
	revB, err := pgB.LatestRevision(ctx)
	if err != nil || revB.Version != "9" {
		t.Fatalf("组织 B LatestRevision = %+v, %v", revB, err)
	}

	// Audit reads are scoped too.
	if err := pgA.RecordAudit(ctx, audit.Event{EventID: "ev-a", OccurredAt: time.Now().UTC(), Decision: "allow"}); err != nil {
		t.Fatalf("组织 A RecordAudit: %v", err)
	}
	if err := pgB.RecordAudit(ctx, audit.Event{EventID: "ev-b", OccurredAt: time.Now().UTC(), Decision: "block"}); err != nil {
		t.Fatalf("组织 B RecordAudit: %v", err)
	}
	auditA, err := pgA.QueryAudit(ctx, "", time.Time{}, time.Time{}, 10, 0)
	if err != nil || len(auditA) != 1 || auditA[0].EventID != "ev-a" {
		t.Fatalf("组织 A QueryAudit = %v, %v", eventIDs(auditA), err)
	}
	auditB, err := pgB.QueryAudit(ctx, "", time.Time{}, time.Time{}, 10, 0)
	if err != nil || len(auditB) != 1 || auditB[0].EventID != "ev-b" {
		t.Fatalf("组织 B QueryAudit = %v, %v", eventIDs(auditB), err)
	}

	// Usage aggregates only the bound organization's traces.
	now := time.Now().UTC().Truncate(time.Second)
	for _, row := range []struct {
		org string
		id  string
		n   int
	}{
		{testOrgA, "trace-a", 10},
		{testOrgB, "trace-b", 20},
	} {
		if _, err := pool.Exec(ctx, `
INSERT INTO gateway_traces (organization_id, id, started_at, input_tokens, output_tokens)
VALUES ($1, $2, $3, $4, 0)`, row.org, row.id, now, row.n); err != nil {
			t.Fatalf("写入 trace %s: %v", row.id, err)
		}
	}
	usageA, err := pgA.Usage(ctx, now.Add(-time.Hour))
	if err != nil || usageA.Requests != 1 || usageA.Tokens != 10 {
		t.Fatalf("组织 A Usage = %+v, %v", usageA, err)
	}
	usageB, err := pgB.Usage(ctx, now.Add(-time.Hour))
	if err != nil || usageB.Requests != 1 || usageB.Tokens != 20 {
		t.Fatalf("组织 B Usage = %+v, %v", usageB, err)
	}
}

// TestPGRequiresOrganization verifies that adapters never read or write across
// organizations when the deployment organization has not been bound.
func TestPGRequiresOrganization(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pg := NewPG(pool)

	calls := []struct {
		name string
		call func() error
	}{
		{"SaveKey", func() error { return pg.SaveKey(ctx, policy.Key{KeyID: "k", SecretHash: "h"}) }},
		{"ListKeys", func() error { _, err := pg.ListKeys(ctx); return err }},
		{"ListKeysPage", func() error { _, _, err := pg.ListKeysPage(ctx, KeyListFilter{}, 1, 20); return err }},
		{"SaveRevision", func() error { return pg.SaveRevision(ctx, Revision{Version: "1"}) }},
		{"LatestRevision", func() error { _, err := pg.LatestRevision(ctx); return err }},
		{"RecordAudit", func() error { return pg.RecordAudit(ctx, audit.Event{EventID: "ev"}) }},
		{"QueryAudit", func() error { _, err := pg.QueryAudit(ctx, "", time.Time{}, time.Time{}, 10, 0); return err }},
		{"Usage", func() error { _, err := pg.Usage(ctx, time.Time{}); return err }},
		{"SaveConfig", func() error { return pg.SaveConfig(ctx, nil, nil) }},
		{"LoadConfig", func() error { _, _, err := pg.LoadConfig(ctx); return err }},
		{"SaveCredential", func() error { return pg.SaveCredential(ctx, "openai", []byte("sealed")) }},
		{"GetCredential", func() error { _, err := pg.GetCredential(ctx, "openai"); return err }},
	}
	for _, c := range calls {
		if err := c.call(); !errors.Is(err, ErrOrganizationNotSet) {
			t.Fatalf("%s 未设置组织时错误 = %v，期望 ErrOrganizationNotSet", c.name, err)
		}
	}

	s := New([]byte("secret"))
	s.SetPG(pg)
	if err := s.LoadKeys(ctx); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("LoadKeys 未设置组织时错误 = %v，期望 ErrOrganizationNotSet", err)
	}
}

// orgRecording is embedded in test adapters that implement OrganizationScoped.
type orgRecording struct{ id string }

func (o *orgRecording) SetOrganizationID(id string) { o.id = id }

type orgFakeTraces struct{ orgRecording }

func (f *orgFakeTraces) Write(context.Context, trace.Trace) error { return nil }
func (f *orgFakeTraces) Query(context.Context, trace.Query) (trace.Page, error) {
	return trace.Page{}, nil
}
func (f *orgFakeTraces) Health(context.Context, time.Time) (persist.Health, error) {
	return persist.Health{}, nil
}
func (f *orgFakeTraces) HealthFiltered(ctx context.Context, from time.Time, _ persist.UsageFilter) (persist.Health, error) {
	return f.Health(ctx, from)
}
func (f *orgFakeTraces) Series(context.Context, time.Time) ([]persist.SeriesPoint, error) {
	return nil, nil
}
func (f *orgFakeTraces) SeriesFiltered(ctx context.Context, from time.Time, _ persist.UsageFilter) ([]persist.SeriesPoint, error) {
	return f.Series(ctx, from)
}
func (f *orgFakeTraces) Models(context.Context, time.Time) ([]persist.ModelUsage, error) {
	return nil, nil
}
func (f *orgFakeTraces) ModelsFiltered(ctx context.Context, from time.Time, _ persist.UsageFilter) ([]persist.ModelUsage, error) {
	return f.Models(ctx, from)
}

type orgFakeContent struct{ orgRecording }

func (f *orgFakeContent) PutContent(context.Context, string, time.Time, []byte) error { return nil }
func (f *orgFakeContent) GetContent(context.Context, string) ([]byte, bool, error) {
	return nil, false, nil
}

type orgFakeRequestLogs struct{ orgRecording }

func (f *orgFakeRequestLogs) Put(context.Context, string, time.Time, []byte) error { return nil }
func (f *orgFakeRequestLogs) Get(context.Context, string) ([]byte, bool, error) {
	return nil, false, nil
}

type orgFakeEvents struct{ orgRecording }

func (f *orgFakeEvents) WriteRuntime(context.Context, string, events.Event) error { return nil }

type orgFakeCredentials struct{ orgRecording }

func (f *orgFakeCredentials) SaveCredential(context.Context, string, []byte) error { return nil }
func (f *orgFakeCredentials) GetCredential(context.Context, string) ([]byte, error) {
	return nil, nil
}

// TestStorePropagatesOrganization verifies the organization is forwarded to
// adapters registered before and after binding.
func TestStorePropagatesOrganization(t *testing.T) {
	s := New(nil)
	traces := &orgFakeTraces{}
	content := &orgFakeContent{}
	requestLogs := &orgFakeRequestLogs{}
	eventWriter := &orgFakeEvents{}
	creds := &orgFakeCredentials{}
	s.SetTraces(traces)
	s.SetContentStore(content)
	s.SetRequestLogStore(requestLogs)
	s.SetEventWriter(eventWriter)
	s.SetCredentialStore(creds)

	pg := NewPG(nil)
	s.SetPG(pg)
	s.SetOrganizationID("org-1")

	for name, got := range map[string]string{
		"traces":      traces.id,
		"content":     content.id,
		"requestLogs": requestLogs.id,
		"eventWriter": eventWriter.id,
		"credentials": creds.id,
		"postgres":    pg.organizationID,
	} {
		if got != "org-1" {
			t.Fatalf("%s 未收到组织: %q", name, got)
		}
	}

	// Registration after binding also forwards the organization.
	late := &orgFakeTraces{}
	s.SetTraces(late)
	if late.id != "org-1" {
		t.Fatalf("后注册的 traces 未收到组织: %q", late.id)
	}
}
