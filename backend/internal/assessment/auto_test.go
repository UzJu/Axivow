package assessment

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// fakeAutoStore records auto-run creation and returns caller-controlled counts.
type fakeAutoStore struct {
	created   []autoRunCreate
	count     int
	countErr  error
	createErr error
	reuse     bool
	countCall []time.Time
}

// fakeAuditWriter records audit entries so tests can assert actions, actors and
// the fields that must never contain Skill content.
type fakeAuditWriter struct {
	records []audit.Record
	orgs    []string
	err     error
}

func (f *fakeAuditWriter) AppendAudit(_ context.Context, orgID string, rec audit.Record) error {
	f.orgs = append(f.orgs, orgID)
	f.records = append(f.records, rec)
	return f.err
}

type autoRunCreate struct {
	orgID          string
	versionID      string
	requestHash    string
	policyRevision string
	origin         string
	detectors      []string
	config         RequestConfig
}

func (f *fakeAutoStore) CreateAutoRun(_ context.Context, orgID, versionID, requestHash, policyRevision, origin string, detectors []string, cfg RequestConfig) (Run, bool, error) {
	f.created = append(f.created, autoRunCreate{
		orgID: orgID, versionID: versionID, requestHash: requestHash,
		policyRevision: policyRevision, origin: origin,
		detectors: append([]string(nil), detectors...), config: cfg,
	})
	if f.createErr != nil {
		return Run{}, false, f.createErr
	}
	return Run{ID: "run-" + versionID}, !f.reuse, nil
}

func (f *fakeAutoStore) CountAutoRunsSince(_ context.Context, _ string, since time.Time) (int, error) {
	f.countCall = append(f.countCall, since)
	return f.count, f.countErr
}

func TestAutoPolicyRevisionChangesWithModelButNotStatic(t *testing.T) {
	base := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	if base.Revision() == (AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m2", ModelProfile: "prof1"}).Revision() {
		t.Fatal("model digest must change revision")
	}
	if base.Revision() == (AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof2"}).Revision() {
		t.Fatal("model profile must change revision")
	}
	baseAI := base
	baseAI.StaticVersion = "static-1"
	if base.Revision() != baseAI.Revision() {
		t.Fatal("static version must not change AI-only revision")
	}
}

func TestAutoPolicyRevisionBindsEnabledDetectorVersions(t *testing.T) {
	staticA := AutoPolicy{Detectors: []string{"static"}, StaticVersion: "static-1"}
	staticB := AutoPolicy{Detectors: []string{"static"}, StaticVersion: "static-2"}
	if staticA.Revision() == staticB.Revision() {
		t.Fatal("static version must change a static-enabled revision")
	}
	staticAI := staticA
	staticAI.Detectors = []string{"static", "ai"}
	staticAI.SemanticVersion, staticAI.PromptVersion = "semantic-1", "p1"
	staticAI.ModelDigest, staticAI.ModelProfile = "m1", "prof1"
	staticAIModel := staticAI
	staticAIModel.ModelDigest = "m2"
	if staticAI.Revision() == staticAIModel.Revision() {
		t.Fatal("model digest must change a static+ai revision")
	}
}

func TestAutoPolicyModelAvailability(t *testing.T) {
	ai := AutoPolicy{Detectors: []string{"ai"}}
	if ai.ModelAvailable() {
		t.Fatal("ai without a bound model must be unavailable")
	}
	ai.ModelDigest, ai.ModelProfile = "m1", "prof1"
	if !ai.ModelAvailable() {
		t.Fatal("ai with digest and profile must be available")
	}
	static := AutoPolicy{Detectors: []string{"static"}, StaticVersion: "s1"}
	if !static.ModelAvailable() {
		t.Fatal("static-only policy must not require a model")
	}
}

func TestAutoRequestHashDeterministic(t *testing.T) {
	h := AutoRequestHash("rev-1", "v1", []string{"ai"})
	if h != AutoRequestHash("rev-1", "v1", []string{"ai"}) {
		t.Fatal("same inputs must produce the same hash")
	}
	for _, other := range []string{
		AutoRequestHash("rev-2", "v1", []string{"ai"}),
		AutoRequestHash("rev-1", "v2", []string{"ai"}),
		AutoRequestHash("rev-1", "v1", []string{"static"}),
	} {
		if other == h {
			t.Fatal("policy revision, version and detectors must change the hash")
		}
	}
	if AutoRequestHash("rev-1", "v1", []string{"static", "ai"}) != AutoRequestHash("rev-1", "v1", []string{"ai", "static"}) {
		t.Fatal("detector order must not change the hash")
	}
}

func TestPolicyRevisionForManualRun(t *testing.T) {
	staticOnly := PolicyRevisionFor([]string{"static", "sandbox"}, "", "")
	if staticOnly != PolicyRevisionFor([]string{"static", "sandbox"}, "unused", "unused") {
		t.Fatal("sandbox-only model binding must not change a static revision")
	}
	if staticOnly == PolicyRevisionFor([]string{"static", "ai", "sandbox"}, "m1", "prof1") {
		t.Fatal("ai detector must change the revision")
	}
	if PolicyRevisionFor([]string{"static", "ai"}, "m1", "prof1") == PolicyRevisionFor([]string{"static", "ai"}, "m2", "prof1") {
		t.Fatal("model digest must change a manual ai revision")
	}
}

func TestAutoRunEnqueuerSkipsUnavailableAIModel(t *testing.T) {
	store := &fakeAutoStore{}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{MaxRunsPerHour: 10}, nil)
	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err != nil {
		t.Fatalf("unavailable model must skip without error: %v", err)
	}
	if len(store.created) != 0 {
		t.Fatalf("ai without model binding must not fall back to static: %+v", store.created)
	}
}

func TestAutoRunEnqueuerRespectsHourlyCap(t *testing.T) {
	store := &fakeAutoStore{count: 5}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{MaxRunsPerHour: 5}, nil)
	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err != nil {
		t.Fatalf("cap check: %v", err)
	}
	if len(store.created) != 0 {
		t.Fatalf("hourly cap reached, created %d runs", len(store.created))
	}

	store.count = 4
	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err != nil {
		t.Fatalf("below cap: %v", err)
	}
	if len(store.created) != 1 {
		t.Fatalf("below cap created %d runs, want 1", len(store.created))
	}
}

func TestAutoRunEnqueuerCreatesIdempotentAutoRuns(t *testing.T) {
	store := &fakeAutoStore{}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelRevision: "r1", ModelProfile: "prof1"}
	cfg := RequestConfig{SandboxPolicyRevision: "sandbox-1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{MaxRunsPerHour: 10, RequestConfig: cfg}, nil)
	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1", "v2"}, "auto"); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if len(store.created) != 2 {
		t.Fatalf("created %d runs, want 2", len(store.created))
	}
	revision := policy.Revision()
	for i, wantVersion := range []string{"v1", "v2"} {
		got := store.created[i]
		if got.orgID != "org-1" || got.versionID != wantVersion || got.origin != "auto" {
			t.Fatalf("create[%d] = %+v", i, got)
		}
		if got.policyRevision != revision {
			t.Fatalf("policy revision = %q, want %q", got.policyRevision, revision)
		}
		if got.requestHash != AutoRequestHash(revision, wantVersion, policy.Detectors) {
			t.Fatalf("request hash = %q", got.requestHash)
		}
		if len(got.detectors) != 1 || got.detectors[0] != "ai" {
			t.Fatalf("detectors = %+v", got.detectors)
		}
		// 自动 run 必须在创建时绑定模型配置，AI 阶段才能执行；调用方提供的
		// 沙箱策略修订必须保留。
		if got.config.ModelDigest != "m1" || got.config.ModelRevision != "r1" || got.config.ModelProfile != "prof1" || got.config.PromptRevision != "p1" {
			t.Fatalf("auto run config = %+v", got.config)
		}
		if got.config.SandboxPolicyRevision != "sandbox-1" {
			t.Fatalf("caller request config dropped: %+v", got.config)
		}
	}
}

func TestAutoRunEnqueuerNilReceiverIsNoop(t *testing.T) {
	var enqueuer *AutoRunEnqueuer
	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err != nil {
		t.Fatalf("nil enqueuer must be a no-op: %v", err)
	}
}

func TestAutoRunEnqueuerReportsCreateFailure(t *testing.T) {
	store := &fakeAutoStore{createErr: errors.New("boom")}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{}, nil)
	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err == nil {
		t.Fatal("create failure must be reported to the caller for logging")
	}
}

func TestAutoRunEnqueuerSkipsEmptyVersionList(t *testing.T) {
	store := &fakeAutoStore{}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{MaxRunsPerHour: 1}, nil)
	if err := enqueuer.Enqueue(context.Background(), "org-1", nil, "auto"); err != nil {
		t.Fatalf("empty list: %v", err)
	}
	if len(store.created) != 0 || len(store.countCall) != 0 {
		t.Fatalf("empty list must not touch the store: %+v / %+v", store.created, store.countCall)
	}
}

func TestAutoRunEnqueuerAuditsCreatedRunWithCallerActor(t *testing.T) {
	store := &fakeAutoStore{}
	writer := &fakeAuditWriter{}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{}, nil).WithAudit(writer)
	actor := AuditActor{Type: "agent", ID: "install-1"}

	if err := enqueuer.EnqueueWithPolicyAs(context.Background(), "org-1", []string{"v1"}, "auto", policy, actor); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if len(writer.records) != 1 {
		t.Fatalf("audit records=%d want 1", len(writer.records))
	}
	rec := writer.records[0]
	if rec.Action != "assessment.create.auto" || rec.ActorType != "agent" || rec.ActorID != "install-1" {
		t.Fatalf("audit record = %+v", rec)
	}
	if writer.orgs[0] != "org-1" || rec.TargetType != "assessment" || rec.TargetID != "run-v1" {
		t.Fatalf("audit target = %+v org=%q", rec, writer.orgs[0])
	}
	if rec.Diff["origin"] != "auto" || rec.Diff["policy_revision"] != policy.Revision() {
		t.Fatalf("audit diff = %+v", rec.Diff)
	}
}

func TestAutoRunEnqueuerDoesNotAuditReusedRun(t *testing.T) {
	store := &fakeAutoStore{reuse: true}
	writer := &fakeAuditWriter{}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{}, nil).WithAudit(writer)

	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if len(writer.records) != 0 {
		t.Fatalf("idempotent reuse must not emit create.auto: %+v", writer.records)
	}
}

func TestAutoRunEnqueuerAuditFailureDoesNotFailUpload(t *testing.T) {
	store := &fakeAutoStore{}
	writer := &fakeAuditWriter{err: errors.New("audit down")}
	policy := AutoPolicy{Detectors: []string{"ai"}, SemanticVersion: "semantic-1", PromptVersion: "p1", ModelDigest: "m1", ModelProfile: "prof1"}
	enqueuer := NewAutoRunEnqueuer(store, policy, AutoEnqueuerConfig{}, nil).WithAudit(writer)

	if err := enqueuer.Enqueue(context.Background(), "org-1", []string{"v1"}, "auto"); err != nil {
		t.Fatalf("audit failure must stay best-effort: %v", err)
	}
	if len(writer.records) != 1 {
		t.Fatalf("audit attempted=%d want 1", len(writer.records))
	}
}
