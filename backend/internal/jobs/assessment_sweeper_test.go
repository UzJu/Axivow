package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

type createdBackfill struct {
	orgID          string
	versionID      string
	requestHash    string
	policyRevision string
	origin         string
	detectors      []string
	cfg            assessment.RequestConfig
}

type sandboxStageMark struct {
	runID          string
	policyRevision string
	stage          string
}

type fakeSweepStore struct {
	orgs        []string
	settings    assessment.SkillAssessmentSettings
	settingsErr error

	candidates     []string
	candidateCalls int
	autoRunCount   int
	tokensUsed     int64

	created        []createdBackfill
	retryCalls     int
	retryCount     int
	retryOlderThan time.Time

	sandboxCandidates     []assessment.Run
	sandboxCandidateCalls int
	severities            map[string]assessment.Severity
	appended              []assessment.SandboxTaskSpec
	stages                []sandboxStageMark
	queue                 int
	sandboxSinceCount     int
	cancelSandboxCalls    int
	cancelSandboxReturn   int
}

func (f *fakeSweepStore) GetSkillAssessmentSettings(context.Context, string) (assessment.SkillAssessmentSettings, error) {
	return f.settings, f.settingsErr
}

func (f *fakeSweepStore) ListOrganizationIDs(context.Context) ([]string, error) {
	if len(f.orgs) == 0 {
		return []string{"o1"}, nil
	}
	return f.orgs, nil
}

func (f *fakeSweepStore) ListAutoAssessmentCandidates(context.Context, string, string, int) ([]string, error) {
	f.candidateCalls++
	return f.candidates, nil
}

func (f *fakeSweepStore) CountAutoRunsSince(context.Context, string, time.Time) (int, error) {
	return f.autoRunCount, nil
}

func (f *fakeSweepStore) CreateAutoRun(_ context.Context, orgID, versionID, requestHash, policyRevision, origin string, detectors []string, cfg assessment.RequestConfig) (assessment.Run, error) {
	f.created = append(f.created, createdBackfill{
		orgID: orgID, versionID: versionID, requestHash: requestHash,
		policyRevision: policyRevision, origin: origin, detectors: detectors, cfg: cfg,
	})
	return assessment.Run{}, nil
}

func (f *fakeSweepStore) RetryTransientAutoRuns(_ context.Context, _ string, olderThan time.Time) (int, error) {
	f.retryCalls++
	f.retryOlderThan = olderThan
	return f.retryCount, nil
}

func (f *fakeSweepStore) ModelTokensUsed(context.Context, string, string) (int64, error) {
	return f.tokensUsed, nil
}

func (f *fakeSweepStore) ListSandboxAppendCandidates(context.Context, string, string, int) ([]assessment.Run, error) {
	f.sandboxCandidateCalls++
	return f.sandboxCandidates, nil
}

func (f *fakeSweepStore) AssetVersionRef(_ context.Context, _ string, versionID string) (string, string, int64, error) {
	return "a-" + versionID, "hash-" + versionID, 0, nil
}

func (f *fakeSweepStore) RunMaxSeverity(_ context.Context, _ string, runID string) (assessment.Severity, error) {
	return f.severities[runID], nil
}

func (f *fakeSweepStore) AppendSandboxTask(_ context.Context, spec assessment.SandboxTaskSpec) (bool, error) {
	f.appended = append(f.appended, spec)
	return true, nil
}

func (f *fakeSweepStore) MarkSandboxStage(_ context.Context, _ string, runID, policyRevision, stage string) (bool, error) {
	f.stages = append(f.stages, sandboxStageMark{runID: runID, policyRevision: policyRevision, stage: stage})
	return true, nil
}

func (f *fakeSweepStore) CountSandboxQueue(context.Context) (int, error) {
	return f.queue, nil
}

func (f *fakeSweepStore) CountSandboxTasksSince(context.Context, string, time.Time) (int, error) {
	return f.sandboxSinceCount, nil
}

func (f *fakeSweepStore) CancelNonManualSandboxTasks(context.Context, string) (int, error) {
	f.cancelSandboxCalls++
	return f.cancelSandboxReturn, nil
}

func testSweepPolicy() assessment.AutoPolicy {
	return assessment.AutoPolicy{
		Detectors:       []string{"ai"},
		SemanticVersion: "semantic-test",
		PromptVersion:   "prompt-test",
		ModelDigest:     "digest-1",
		ModelRevision:   "revision-1",
		ModelProfile:    "profile-1",
	}
}

func testSweepRun(id, versionID string, stageStates map[string]string) assessment.Run {
	return assessment.Run{
		ID: id, OrganizationID: "o1", AssetVersionID: versionID,
		State:            assessment.RunCompleted,
		ExecutionDetails: map[string]any{"stage_states": stageStates},
	}
}

func sweepOnceWith(t *testing.T, store *fakeSweepStore, cfg SweeperConfig) *AssessmentSweeper {
	t.Helper()
	sweeper := NewAssessmentSweeper(nil, store, cfg)
	sweeper.sweepOnce(context.Background())
	return sweeper
}

func TestSweeperSkipsWhenAutoDisabled(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: false},
		candidates: []string{"v1"},
	}
	sweepOnceWith(t, store, SweeperConfig{BatchLimit: 10, Policy: testSweepPolicy()})
	if len(store.created) != 0 || store.candidateCalls != 0 || store.retryCalls != 0 {
		t.Fatalf("auto disabled must not enqueue: created=%d candidates=%d retries=%d",
			len(store.created), store.candidateCalls, store.retryCalls)
	}
}

func TestSweeperSkipsWhenBudgetExhausted(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: true},
		candidates: []string{"v1"},
		tokensUsed: 100,
	}
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit: 10, Policy: testSweepPolicy(),
		ModelProfile: "profile-1", DailyTokenBudget: 100,
	})
	if len(store.created) != 0 || store.candidateCalls != 0 || store.retryCalls != 0 {
		t.Fatalf("budget exhausted must pause auto work: created=%d candidates=%d retries=%d",
			len(store.created), store.candidateCalls, store.retryCalls)
	}
}

func TestSweeperSkipsWhenHourlyCapReached(t *testing.T) {
	store := &fakeSweepStore{
		settings:     assessment.SkillAssessmentSettings{AutoEnabled: true},
		candidates:   []string{"v1"},
		autoRunCount: 5,
	}
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit: 10, MaxRunsPerHour: 5, Policy: testSweepPolicy(),
	})
	if len(store.created) != 0 || store.candidateCalls != 0 {
		t.Fatalf("hourly cap must skip candidates: created=%d calls=%d", len(store.created), store.candidateCalls)
	}
}

func TestSweeperCreatesBackfillRunsForCandidates(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: true},
		candidates: []string{"v1", "v2"},
	}
	policy := testSweepPolicy()
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit:    10,
		Policy:        policy,
		RequestConfig: assessment.RequestConfig{SandboxPolicyRevision: "sandbox-pol"},
	})
	if len(store.created) != 2 {
		t.Fatalf("created=%d want 2", len(store.created))
	}
	for i, item := range store.created {
		versionID := []string{"v1", "v2"}[i]
		if item.origin != "backfill" {
			t.Fatalf("origin=%q", item.origin)
		}
		if item.policyRevision != policy.Revision() {
			t.Fatalf("policy revision=%q want %q", item.policyRevision, policy.Revision())
		}
		if item.requestHash != assessment.AutoRequestHash(policy.Revision(), versionID, policy.Detectors) {
			t.Fatalf("request hash=%q", item.requestHash)
		}
		if item.cfg.ModelDigest != policy.ModelDigest || item.cfg.ModelRevision != policy.ModelRevision ||
			item.cfg.ModelProfile != policy.ModelProfile || item.cfg.PromptRevision != policy.PromptVersion {
			t.Fatalf("request config not bound to model: %+v", item.cfg)
		}
		if item.cfg.SandboxPolicyRevision != "sandbox-pol" {
			t.Fatalf("caller request config fields must be preserved: %+v", item.cfg)
		}
	}
}

func TestSweeperDoesNotFallBackToStaticWhenModelUnavailable(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: true},
		candidates: []string{"v1"},
	}
	policy := versionlessModelPolicy()
	sweepOnceWith(t, store, SweeperConfig{BatchLimit: 10, Policy: policy})
	if len(store.created) != 0 || store.candidateCalls != 0 {
		t.Fatalf("AI policy without a model must not enqueue: created=%d candidates=%d",
			len(store.created), store.candidateCalls)
	}
}

func versionlessModelPolicy() assessment.AutoPolicy {
	return assessment.AutoPolicy{
		Detectors:       []string{"ai"},
		SemanticVersion: "semantic-test",
		PromptVersion:   "prompt-test",
	}
}

func TestSweeperRetriesTransientRunsAfterBackoff(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: true},
		retryCount: 2,
	}
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	sweeper := NewAssessmentSweeper(nil, store, SweeperConfig{
		BatchLimit: 10, RetryBackoff: 20 * time.Minute, Policy: testSweepPolicy(),
	})
	sweeper.now = func() time.Time { return now }
	sweeper.sweepOnce(context.Background())
	if store.retryCalls != 1 {
		t.Fatalf("retry calls=%d", store.retryCalls)
	}
	if !store.retryOlderThan.Equal(now.Add(-20 * time.Minute)) {
		t.Fatalf("olderThan=%v want %v", store.retryOlderThan, now.Add(-20*time.Minute))
	}
}

func TestSweeperSandboxRiskGateAppendsOnlyQualifyingRuns(t *testing.T) {
	store := &fakeSweepStore{
		settings: assessment.SkillAssessmentSettings{
			AutoEnabled: false, SandboxEnabled: true,
			SandboxTrigger: "risk_findings", SandboxMinSeverity: assessment.SeverityHigh,
		},
		sandboxCandidates: []assessment.Run{
			testSweepRun("r1", "v1", map[string]string{"static": "completed"}),
			testSweepRun("r2", "v2", map[string]string{"static": "completed"}),
		},
		severities: map[string]assessment.Severity{
			"r1": assessment.SeverityHigh,
			"r2": assessment.SeverityMedium,
		},
	}
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit: 10, SandboxEvalRevision: "7", Policy: testSweepPolicy(),
	})
	if len(store.appended) != 1 {
		t.Fatalf("appended=%d want 1", len(store.appended))
	}
	spec := store.appended[0]
	if spec.AssessmentRunID != "r1" || spec.Origin != "backfill" || spec.Priority != 1 {
		t.Fatalf("unexpected spec: %+v", spec)
	}
	if spec.PolicyRevision != sandbox.PolicyRevision("7") {
		t.Fatalf("policy revision=%q want %q", spec.PolicyRevision, sandbox.PolicyRevision("7"))
	}
	if spec.ContentHash != "hash-v1" {
		t.Fatalf("content hash=%q", spec.ContentHash)
	}
	if len(store.stages) != 1 || store.stages[0].runID != "r2" || store.stages[0].stage != "not_triggered" {
		t.Fatalf("stages=%+v", store.stages)
	}
	if store.stages[0].policyRevision != sandbox.PolicyRevision("7") {
		t.Fatalf("stage policy=%q", store.stages[0].policyRevision)
	}
}

func TestSweeperSandboxAllTriggerAppendsEveryCandidate(t *testing.T) {
	store := &fakeSweepStore{
		settings: assessment.SkillAssessmentSettings{
			AutoEnabled: false, SandboxEnabled: true, SandboxTrigger: "all",
		},
		sandboxCandidates: []assessment.Run{
			testSweepRun("r1", "v1", nil),
			testSweepRun("r2", "v2", map[string]string{"sandbox": "deferred"}),
		},
	}
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit: 10, SandboxEvalRevision: "1", Policy: testSweepPolicy(),
	})
	if len(store.appended) != 2 {
		t.Fatalf("appended=%d want 2", len(store.appended))
	}
	if len(store.stages) != 0 {
		t.Fatalf("stages=%+v", store.stages)
	}
}

func TestSweeperSandboxMarksDeferredWhenQueueFull(t *testing.T) {
	store := &fakeSweepStore{
		settings: assessment.SkillAssessmentSettings{
			AutoEnabled: false, SandboxEnabled: true, SandboxTrigger: "all",
		},
		sandboxCandidates: []assessment.Run{
			testSweepRun("r1", "v1", nil),
			testSweepRun("r2", "v2", map[string]string{"sandbox": "deferred"}),
		},
		queue: 3,
	}
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit: 10, SandboxEvalRevision: "1", SandboxQueueLimit: 3, Policy: testSweepPolicy(),
	})
	if len(store.appended) != 0 {
		t.Fatalf("appended=%d want 0", len(store.appended))
	}
	if len(store.stages) != 2 {
		t.Fatalf("stages=%+v", store.stages)
	}
	for _, mark := range store.stages {
		if mark.stage != "deferred" {
			t.Fatalf("stage=%q want deferred", mark.stage)
		}
	}
}

func TestSweeperSandboxSkipsAppendWhenHourlyCapped(t *testing.T) {
	store := &fakeSweepStore{
		settings: assessment.SkillAssessmentSettings{
			AutoEnabled: false, SandboxEnabled: true, SandboxTrigger: "all",
		},
		sandboxCandidates: []assessment.Run{testSweepRun("r1", "v1", nil)},
		sandboxSinceCount: 20,
	}
	sweepOnceWith(t, store, SweeperConfig{
		BatchLimit: 10, SandboxEvalRevision: "1", SandboxMaxRunsPerHour: 20, Policy: testSweepPolicy(),
	})
	if store.sandboxCandidateCalls != 0 || len(store.appended) != 0 {
		t.Fatalf("hourly cap must skip sandbox append: candidates=%d appended=%d",
			store.sandboxCandidateCalls, len(store.appended))
	}
}

func TestSweeperSandboxDisabledCancelsNonManualTasks(t *testing.T) {
	store := &fakeSweepStore{
		settings: assessment.SkillAssessmentSettings{AutoEnabled: false, SandboxEnabled: false},
	}
	sweepOnceWith(t, store, SweeperConfig{BatchLimit: 10, Policy: testSweepPolicy()})
	if store.cancelSandboxCalls != 1 {
		t.Fatalf("cancel calls=%d", store.cancelSandboxCalls)
	}
	if store.sandboxCandidateCalls != 0 || len(store.appended) != 0 {
		t.Fatalf("disabled sandbox must not append: candidates=%d appended=%d",
			store.sandboxCandidateCalls, len(store.appended))
	}
}

func TestSweeperRunStopsOnContextCancellation(t *testing.T) {
	store := &fakeSweepStore{settings: assessment.SkillAssessmentSettings{AutoEnabled: false}}
	sweeper := NewAssessmentSweeper(nil, store, SweeperConfig{
		Interval: time.Hour, BatchLimit: 10, Policy: testSweepPolicy(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sweeper.Run(ctx); err != nil {
		t.Fatalf("run returned %v", err)
	}
}

func TestSweeperReloadsPolicyFromProviderEachSweep(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: true},
		candidates: []string{"v1"},
	}
	revisions := []string{"revision-1", "revision-2"}
	call := 0
	provider := func() (assessment.AutoPolicy, int64) {
		policy := testSweepPolicy()
		policy.ModelRevision = revisions[call]
		call++
		return policy, 0
	}
	sweeper := NewAssessmentSweeper(nil, store, SweeperConfig{BatchLimit: 10, PolicyProvider: provider})

	sweeper.sweepOnce(context.Background())
	store.candidates = []string{"v2"}
	sweeper.sweepOnce(context.Background())

	if call != 2 {
		t.Fatalf("provider calls=%d want 2", call)
	}
	if len(store.created) != 2 {
		t.Fatalf("created=%d want 2", len(store.created))
	}
	for i, revision := range revisions {
		policy := testSweepPolicy()
		policy.ModelRevision = revision
		if got := store.created[i].policyRevision; got != policy.Revision() {
			t.Fatalf("sweep %d policy revision=%q want %q (hot reload)", i, got, policy.Revision())
		}
	}
}

func TestSweeperProviderModelRecoversAfterStartupUnavailable(t *testing.T) {
	store := &fakeSweepStore{
		settings:   assessment.SkillAssessmentSettings{AutoEnabled: true},
		candidates: []string{"v1"},
	}
	call := 0
	provider := func() (assessment.AutoPolicy, int64) {
		call++
		if call == 1 {
			return versionlessModelPolicy(), 0 // 启动时模型不可用
		}
		return testSweepPolicy(), 0
	}
	sweeper := NewAssessmentSweeper(nil, store, SweeperConfig{BatchLimit: 10, PolicyProvider: provider})

	sweeper.sweepOnce(context.Background())
	if len(store.created) != 0 || store.candidateCalls != 0 {
		t.Fatalf("unavailable model must skip: created=%d candidates=%d", len(store.created), store.candidateCalls)
	}
	sweeper.sweepOnce(context.Background())
	if len(store.created) != 1 {
		t.Fatalf("model recovery must resume auto runs: created=%d", len(store.created))
	}
}
