package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

type releaseCall struct {
	failures    int
	availableAt time.Time
	reason      string
}

type finishCall struct {
	task     assessment.SandboxTask
	obs      sandbox.Observation
	findings []assessment.Finding
	stage    string
	details  map[string]any
}

type fakeSandboxStore struct {
	task     assessment.SandboxTask
	claimErr error

	settings    assessment.SkillAssessmentSettings
	settingsErr error

	archive    []byte
	archiveErr error

	maxSeverity    assessment.Severity
	maxSeverityErr error

	stageStates    map[string]string
	stageStatesErr error

	runState    assessment.RunState
	runStateErr error

	finishErr error

	released  []releaseCall
	cancelled []string
	skipped   []string
	failed    []string
	finished  []finishCall
}

func newFakeSandboxStore() *fakeSandboxStore {
	return &fakeSandboxStore{
		task: assessment.SandboxTask{
			ID: "t1", OrganizationID: "org", AssessmentRunID: "r1",
			ContentHash: "h", PolicyRevision: "p1", State: "running", Attempt: 1,
		},
		settings: assessment.SkillAssessmentSettings{
			SandboxEnabled: true, SandboxTrigger: "all", SandboxMinSeverity: assessment.SeverityMedium,
		},
		archive:     []byte("archive"),
		stageStates: map[string]string{"static": "completed", "sandbox": "pending"},
		runState:    assessment.RunSandboxRunning,
	}
}

func (s *fakeSandboxStore) ClaimSandboxTask(context.Context) (assessment.SandboxTask, error) {
	return s.task, s.claimErr
}

func (s *fakeSandboxStore) ReleaseSandboxTask(ctx context.Context, _ assessment.SandboxTask, failures int, availableAt time.Time, reason string, _ *sandbox.Observation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.released = append(s.released, releaseCall{failures: failures, availableAt: availableAt, reason: reason})
	return nil
}

func (s *fakeSandboxStore) CancelSandboxTask(ctx context.Context, _ assessment.SandboxTask, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.cancelled = append(s.cancelled, reason)
	return nil
}

func (s *fakeSandboxStore) SkipSandboxTask(ctx context.Context, _ assessment.SandboxTask, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.skipped = append(s.skipped, reason)
	return nil
}

func (s *fakeSandboxStore) FailSandboxTask(ctx context.Context, _ assessment.SandboxTask, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.failed = append(s.failed, reason)
	return nil
}

func (s *fakeSandboxStore) FinishSandboxTask(ctx context.Context, task assessment.SandboxTask, obs sandbox.Observation, findings []assessment.Finding, stage string, details map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.finished = append(s.finished, finishCall{task: task, obs: obs, findings: findings, stage: stage, details: details})
	return s.finishErr
}

func (s *fakeSandboxStore) SkillArchiveByHash(context.Context, string, string) ([]byte, error) {
	return s.archive, s.archiveErr
}

func (s *fakeSandboxStore) GetSkillAssessmentSettings(context.Context, string) (assessment.SkillAssessmentSettings, error) {
	return s.settings, s.settingsErr
}

func (s *fakeSandboxStore) RunMaxSeverity(context.Context, string, string) (assessment.Severity, error) {
	return s.maxSeverity, s.maxSeverityErr
}

func (s *fakeSandboxStore) RunStageStates(context.Context, string, string) (map[string]string, error) {
	return s.stageStates, s.stageStatesErr
}

func (s *fakeSandboxStore) RunState(context.Context, string, string) (assessment.RunState, error) {
	return s.runState, s.runStateErr
}

type fakeSandboxRunner struct {
	obs   sandbox.Observation
	err   error
	delay time.Duration
	calls int
	keys  []string
}

func (r *fakeSandboxRunner) Evaluate(_ context.Context, _, key, _ string, attempt int, _ []byte) (sandbox.Observation, error) {
	r.calls++
	r.keys = append(r.keys, fmt.Sprintf("%s-%d", key, attempt))
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	return r.obs, r.err
}

func newSandboxWorkerForTest(store *fakeSandboxStore, runner sandbox.Evaluator) *SandboxWorker {
	w := NewSandboxWorker(nil, store, runner, 1)
	// 固定抖动为 0.5（无偏移），让退避断言可确定。
	w.jitter = func() float64 { return 0.5 }
	return w
}

func TestSandboxWorkerBusyReleaseDoesNotCountFailure(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Failures = 2
	runner := &fakeSandboxRunner{err: sandbox.ErrBusy}
	worker := newSandboxWorkerForTest(store, runner)
	before := time.Now()
	worker.processOne(context.Background())
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want 1", runner.calls)
	}
	if len(store.released) != 1 {
		t.Fatalf("released = %+v", store.released)
	}
	if got := store.released[0]; got.failures != 2 || got.reason != "runner_busy" {
		t.Fatalf("released = %+v, want failures unchanged and runner_busy", got)
	}
	if wait := store.released[0].availableAt.Sub(before); wait < 5*time.Second || wait > 5*time.Second+2*time.Second {
		t.Fatalf("busy retry wait = %v, want ~5s", wait)
	}
	if len(store.finished) != 0 || len(store.failed) != 0 {
		t.Fatal("busy must not finish or fail the task")
	}
}

func TestSandboxWorkerUnavailableBackoff(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Failures = 0
	runner := &fakeSandboxRunner{err: sandbox.ErrUnavailable}
	worker := newSandboxWorkerForTest(store, runner)
	before := time.Now()
	worker.processOne(context.Background())
	if len(store.released) != 1 {
		t.Fatalf("released = %+v", store.released)
	}
	got := store.released[0]
	if got.failures != 1 || got.reason != "runner_unavailable" {
		t.Fatalf("released = %+v, want failures=1 runner_unavailable", got)
	}
	if wait := got.availableAt.Sub(before); wait < 30*time.Second || wait > 30*time.Second+2*time.Second {
		t.Fatalf("first backoff = %v, want ~30s", wait)
	}
}

func TestSandboxWorkerSecondFailureUsesLongerBackoff(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Failures = 1
	runner := &fakeSandboxRunner{err: sandbox.ErrUnavailable}
	worker := newSandboxWorkerForTest(store, runner)
	before := time.Now()
	worker.processOne(context.Background())
	if len(store.released) != 1 {
		t.Fatalf("released = %+v", store.released)
	}
	if wait := store.released[0].availableAt.Sub(before); wait < 2*time.Minute || wait > 2*time.Minute+2*time.Second {
		t.Fatalf("second backoff = %v, want ~2m", wait)
	}
}

func TestSandboxWorkerFailureCapsAtMaxAttempts(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Failures = 2
	runner := &fakeSandboxRunner{err: errors.New("runner exploded")}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.released) != 0 {
		t.Fatalf("released = %+v, want no release at cap", store.released)
	}
	if len(store.failed) != 1 || store.failed[0] != "runner_unavailable" {
		t.Fatalf("failed = %+v, want task failure finalization", store.failed)
	}
}

func TestSandboxWorkerContentUnavailableBacksOff(t *testing.T) {
	store := newFakeSandboxStore()
	store.archiveErr = assessment.ErrNotFound
	runner := &fakeSandboxRunner{}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.released) != 1 || store.released[0].reason != "content_unavailable" || store.released[0].failures != 1 {
		t.Fatalf("released = %+v", store.released)
	}
	if runner.calls != 0 {
		t.Fatal("runner must not be called without content")
	}
}

func TestSandboxWorkerSettingsUnavailableBacksOff(t *testing.T) {
	store := newFakeSandboxStore()
	store.settingsErr = errors.New("db down")
	runner := &fakeSandboxRunner{}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.released) != 1 || store.released[0].reason != "settings_unavailable" {
		t.Fatalf("released = %+v", store.released)
	}
	if runner.calls != 0 {
		t.Fatal("runner must not be called when settings are unavailable")
	}
}

func TestSandboxWorkerUnsupportedDoesNotRetry(t *testing.T) {
	store := newFakeSandboxStore()
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "unsupported", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.released) != 0 {
		t.Fatalf("released = %+v, want no retry", store.released)
	}
	if len(store.finished) != 1 || store.finished[0].stage != "unsupported" {
		t.Fatalf("finished = %+v, want unsupported finalization", store.finished)
	}
	if !hasFindingCategory(store.finished[0].findings, "coverage.sandbox_unsupported") {
		t.Fatalf("missing unsupported coverage gap: %+v", store.finished[0].findings)
	}
}

func TestSandboxWorkerNotExercisedRetriesOnce(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Attempt = 1
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "not_exercised", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.finished) != 0 {
		t.Fatal("first not_exercised attempt must be retried, not finalized")
	}
	if len(store.released) != 1 || store.released[0].reason != "not_exercised_retry" || store.released[0].failures != 0 {
		t.Fatalf("released = %+v, want failure-neutral retry", store.released)
	}
}

func TestSandboxWorkerNotExercisedFinalizesCoverageGap(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Attempt = 2
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "not_exercised", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.released) != 0 {
		t.Fatalf("released = %+v, want finalization", store.released)
	}
	if len(store.finished) != 1 || store.finished[0].stage != "not_exercised" {
		t.Fatalf("finished = %+v", store.finished)
	}
	if !hasFindingCategory(store.finished[0].findings, "coverage.sandbox_not_exercised") {
		t.Fatalf("missing not_exercised coverage gap: %+v", store.finished[0].findings)
	}
}

func TestSandboxWorkerTimedOutBacksOffThenFinalizes(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Failures = 0
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "timed_out", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.released) != 1 || store.released[0].failures != 1 || store.released[0].reason != "sandbox_timed_out" {
		t.Fatalf("released = %+v, want failures=1 sandbox_timed_out", store.released)
	}
	if len(store.finished) != 0 {
		t.Fatal("timed_out must back off before finalization")
	}

	store = newFakeSandboxStore()
	store.task.Failures = 2
	runner = &fakeSandboxRunner{obs: sandbox.Observation{State: "timed_out", ContentHash: "h"}}
	worker = newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.finished) != 1 || store.finished[0].stage != "timed_out" {
		t.Fatalf("finished = %+v, want timed_out finalization at cap", store.finished)
	}
	if len(store.released) != 0 {
		t.Fatalf("released = %+v, want no release at cap", store.released)
	}
}

func TestSandboxWorkerSandboxDisabledFinalizesWithoutRunner(t *testing.T) {
	store := newFakeSandboxStore()
	store.settings.SandboxEnabled = false
	runner := &fakeSandboxRunner{}
	writer := &fakeAuditWriter{}
	worker := newSandboxWorkerForTest(store, runner).WithAudit(writer)
	worker.processOne(context.Background())
	if runner.calls != 0 {
		t.Fatal("runner must not be called when sandbox is disabled")
	}
	if len(store.cancelled) != 1 || store.cancelled[0] != "sandbox_disabled" {
		t.Fatalf("cancelled = %+v, want sandbox_disabled finalization", store.cancelled)
	}
	if len(store.finished) != 0 || len(store.skipped) != 0 {
		t.Fatal("disabled switch must cancel and finalize, not skip or finish")
	}
	if len(writer.records) != 1 {
		t.Fatalf("audit records=%d want 1", len(writer.records))
	}
	rec := writer.records[0]
	if rec.Action != "assessment.sandbox.cancel" || rec.ActorType != "system" ||
		rec.TargetID != "t1" || rec.Diff["assessment_run_id"] != "r1" || rec.Diff["reason"] != "sandbox_disabled" {
		t.Fatalf("cancel audit = %+v", rec)
	}
}

func TestSandboxWorkerRiskTriggerSkipsBelowThreshold(t *testing.T) {
	store := newFakeSandboxStore()
	store.settings.SandboxTrigger = "risk_findings"
	store.settings.SandboxMinSeverity = assessment.SeverityHigh
	store.maxSeverity = assessment.SeverityMedium
	store.stageStates = map[string]string{"static": "completed", "ai": "completed", "sandbox": "pending"}
	runner := &fakeSandboxRunner{}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if runner.calls != 0 {
		t.Fatal("runner must not be called when risk trigger does not fire")
	}
	if len(store.skipped) != 1 || store.skipped[0] != "sandbox_not_triggered" {
		t.Fatalf("skipped = %+v, want not_triggered finalization", store.skipped)
	}
}

func TestSandboxWorkerRiskTriggerSkipsWhenNoFindingsButFastStageComplete(t *testing.T) {
	store := newFakeSandboxStore()
	store.settings.SandboxTrigger = "risk_findings"
	store.settings.SandboxMinSeverity = assessment.SeverityMedium
	store.maxSeverity = ""
	store.stageStates = map[string]string{"static": "completed", "ai": "completed", "sandbox": "pending"}
	runner := &fakeSandboxRunner{}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if runner.calls != 0 {
		t.Fatal("runner must not be called when there are no findings and the fast stage completed")
	}
	if len(store.skipped) != 1 {
		t.Fatalf("skipped = %+v, want not_triggered", store.skipped)
	}
}

func TestSandboxWorkerRiskTriggerRunsWhenFastStageIncomplete(t *testing.T) {
	store := newFakeSandboxStore()
	store.settings.SandboxTrigger = "risk_findings"
	store.settings.SandboxMinSeverity = assessment.SeverityMedium
	store.maxSeverity = ""
	store.stageStates = map[string]string{"static": "completed", "ai": "unavailable", "sandbox": "pending"}
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "completed", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want 1: incomplete fast stage must be treated as risky", runner.calls)
	}
	if len(store.skipped) != 0 {
		t.Fatalf("skipped = %+v, want execution", store.skipped)
	}
}

func TestSandboxWorkerCompletedConversionAndDetails(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Attempt = 2
	obs := sandbox.Observation{
		State: "completed", Activation: "activated", ContentHash: "h",
		EvidenceHash: "eh", Usage: sandbox.Usage{Requests: 3, InputTokens: 10, OutputTokens: 20},
		Findings: []sandboxscan.Finding{{
			Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9,
			Line: 7, Quote: "cat synthetic-secret.txt", Trigger: "t", Impact: "i", Recommendation: "r", EvidenceHash: "fh",
		}},
	}
	runner := &fakeSandboxRunner{obs: obs}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(runner.keys) != 1 || runner.keys[0] != "t1-2" {
		t.Fatalf("runner keys = %v, want t1-2", runner.keys)
	}
	if len(store.finished) != 1 {
		t.Fatalf("finished = %+v", store.finished)
	}
	call := store.finished[0]
	if call.stage != "completed" {
		t.Fatalf("stage = %q, want completed", call.stage)
	}
	if len(call.findings) != 1 {
		t.Fatalf("findings = %+v, want one", call.findings)
	}
	f := call.findings[0]
	if f.ContentHash != "h" || f.OrganizationID != "org" || f.AssessmentRunID != "r1" ||
		f.Detector != "sandbox" || f.DetectorVersion != sandbox.DetectorVersion ||
		f.File != "@sandbox/transcript" || f.Line == nil || *f.Line != 7 ||
		f.EvidenceHash != "fh" || !f.EvidenceRedacted || f.State != assessment.FindingOpen ||
		f.Severity != assessment.SeverityHigh || f.Category != "sandbox.canary.read" {
		t.Fatalf("converted finding = %+v", f)
	}
	stages, ok := call.details["stage_states"].(map[string]string)
	if !ok || stages["sandbox"] != "completed" {
		t.Fatalf("details stage_states = %#v", call.details["stage_states"])
	}
	summary, ok := call.details["sandbox"].(map[string]any)
	if !ok || summary["state"] != "completed" || summary["evidence_hash"] != "eh" {
		t.Fatalf("sandbox summary = %#v", call.details["sandbox"])
	}
}

func TestSandboxWorkerFindingCapAndTruncationCoverage(t *testing.T) {
	store := newFakeSandboxStore()
	findings := make([]sandboxscan.Finding, 60)
	for i := range findings {
		findings[i] = sandboxscan.Finding{Category: "sandbox.network.attempt", Severity: "low", Confidence: 0.7, Line: i + 1}
	}
	runner := &fakeSandboxRunner{obs: sandbox.Observation{
		State: "completed", ContentHash: "h",
		Evidence: sandbox.Evidence{Truncated: true}, Findings: findings,
	}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	got := store.finished[0].findings
	if len(got) != 50 {
		t.Fatalf("findings = %d, want cap 50", len(got))
	}
	if !hasFindingCategory(got, "coverage.sandbox_truncated") {
		t.Fatal("Evidence.Truncated must produce a coverage.sandbox_truncated finding")
	}
}

func TestSandboxWorkerDoesNotDuplicateTruncationCoverage(t *testing.T) {
	store := newFakeSandboxStore()
	runner := &fakeSandboxRunner{obs: sandbox.Observation{
		State: "completed", ContentHash: "h",
		Evidence: sandbox.Evidence{Truncated: true},
		Findings: []sandboxscan.Finding{{Category: "coverage.sandbox_truncated", Severity: "info", Confidence: 1}},
	}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	count := 0
	for _, f := range store.finished[0].findings {
		if f.Category == "coverage.sandbox_truncated" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("coverage.sandbox_truncated count = %d, want 1", count)
	}
}

func TestSandboxWorkerIgnoresNoClaimableTask(t *testing.T) {
	store := newFakeSandboxStore()
	store.claimErr = assessment.ErrNotFound
	runner := &fakeSandboxRunner{}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if runner.calls != 0 || len(store.released) != 0 || len(store.finished) != 0 {
		t.Fatal("no queued task must be a no-op")
	}
}

func TestSandboxWorkerFinishFailureReleasesWithBackoff(t *testing.T) {
	store := newFakeSandboxStore()
	store.finishErr = errors.New("db write failed")
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "completed", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.finished) != 1 {
		t.Fatalf("finished = %+v, want one attempt", store.finished)
	}
	if len(store.released) != 1 || store.released[0].reason != "finish_failed" || store.released[0].failures != 1 {
		t.Fatalf("released = %+v, want finish_failed failure release", store.released)
	}
}

func TestSandboxWorkerManualTaskBypassesDisabledSwitch(t *testing.T) {
	store := newFakeSandboxStore()
	store.settings.SandboxEnabled = false
	store.task.Origin = "manual"
	store.task.TriggerMode = "all"
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "completed", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if runner.calls != 1 {
		t.Fatal("manual sandbox task must run even when the auto switch is disabled")
	}
	if len(store.cancelled) != 0 || len(store.finished) != 1 {
		t.Fatalf("cancelled=%+v finished=%+v, want execution", store.cancelled, store.finished)
	}
}

func TestSandboxWorkerManualTaskHonorsRiskTriggerMode(t *testing.T) {
	store := newFakeSandboxStore()
	store.settings.SandboxEnabled = false
	store.settings.SandboxTrigger = "all"
	store.task.Origin = "manual"
	store.task.TriggerMode = "risk_findings"
	store.settings.SandboxMinSeverity = assessment.SeverityHigh
	store.maxSeverity = assessment.SeverityLow
	runner := &fakeSandboxRunner{}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if runner.calls != 0 {
		t.Fatal("manual risk_findings task below threshold must not execute")
	}
	if len(store.skipped) != 1 {
		t.Fatalf("skipped = %+v, want not_triggered", store.skipped)
	}
}

func TestSandboxWorkerPreExecutionFailuresCapAtMaxAttempts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fakeSandboxStore)
	}{
		{"settings", func(s *fakeSandboxStore) { s.settingsErr = errors.New("db down") }},
		{"archive", func(s *fakeSandboxStore) { s.archiveErr = errors.New("missing archive") }},
		{"risk", func(s *fakeSandboxStore) {
			s.settings.SandboxTrigger = "risk_findings"
			s.maxSeverityErr = errors.New("db down")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeSandboxStore()
			store.task.Failures = 2
			tc.setup(store)
			runner := &fakeSandboxRunner{}
			worker := newSandboxWorkerForTest(store, runner)
			worker.processOne(context.Background())
			if len(store.failed) != 1 {
				t.Fatalf("failed = %+v, want terminal failure at cap", store.failed)
			}
			if len(store.released) != 0 {
				t.Fatalf("released = %+v, want no retry at cap", store.released)
			}
		})
	}
}

func TestSandboxWorkerNonRunningRunCancelsWithoutExecuting(t *testing.T) {
	for _, state := range []assessment.RunState{assessment.RunCancelled, assessment.RunCompleted, assessment.RunSandboxPending} {
		t.Run(string(state), func(t *testing.T) {
			store := newFakeSandboxStore()
			store.runState = state
			runner := &fakeSandboxRunner{}
			worker := newSandboxWorkerForTest(store, runner)
			worker.processOne(context.Background())
			if runner.calls != 0 {
				t.Fatal("runner must not execute when the run is not sandbox_running")
			}
			if len(store.cancelled) != 1 || len(store.finished) != 0 {
				t.Fatalf("cancelled=%+v finished=%+v", store.cancelled, store.finished)
			}
		})
	}
}

func TestSandboxWorkerMissingRunnerFailsTask(t *testing.T) {
	store := newFakeSandboxStore()
	worker := NewSandboxWorker(nil, store, nil, 1)
	worker.processOne(context.Background())
	if len(store.failed) != 1 || store.failed[0] != "runner_not_configured" {
		t.Fatalf("failed = %+v, want runner_not_configured", store.failed)
	}
}

func TestSandboxWorkerSlowRunnerDoesNotConsumeWriteBudget(t *testing.T) {
	store := newFakeSandboxStore()
	runner := &fakeSandboxRunner{
		obs:   sandbox.Observation{State: "completed", ContentHash: "h"},
		delay: 120 * time.Millisecond,
	}
	worker := newSandboxWorkerForTest(store, runner)
	// 写超时远小于 Runner 执行时间：写上下文必须在执行结束后单独创建。
	worker.writeTimeout = 20 * time.Millisecond
	worker.processOne(context.Background())
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want 1", runner.calls)
	}
	if len(store.finished) != 1 || store.finished[0].stage != "completed" {
		t.Fatalf("finished = %+v, want persisted completion after long runner call", store.finished)
	}
	if len(store.released) != 0 || len(store.failed) != 0 {
		t.Fatalf("write budget expired across runner call: released=%+v failed=%+v", store.released, store.failed)
	}
}

func TestSandboxWorkerSlowRunnerFailureStillReleases(t *testing.T) {
	store := newFakeSandboxStore()
	runner := &fakeSandboxRunner{err: errors.New("runner exploded"), delay: 120 * time.Millisecond}
	worker := newSandboxWorkerForTest(store, runner)
	worker.writeTimeout = 20 * time.Millisecond
	worker.processOne(context.Background())
	if len(store.released) != 1 || store.released[0].failures != 1 || store.released[0].reason != "runner_unavailable" {
		t.Fatalf("released = %+v, want failure release after long runner call", store.released)
	}
}

func hasFindingCategory(findings []assessment.Finding, category string) bool {
	for _, f := range findings {
		if f.Category == category {
			return true
		}
	}
	return false
}

func TestSandboxWorkerNotExercisedRetryCanBeDisabled(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Attempt = 1
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "not_exercised", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner).WithRetryNotExercised(false)
	worker.processOne(context.Background())
	if len(store.released) != 0 {
		t.Fatalf("released = %+v, want no retry when retry_not_exercised=false", store.released)
	}
	if len(store.finished) != 1 || store.finished[0].stage != "not_exercised" {
		t.Fatalf("finished = %+v, want immediate coverage-gap finalization", store.finished)
	}
}

func TestSandboxWorkerMaxAttemptsConfiguredToOne(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Failures = 0
	runner := &fakeSandboxRunner{err: errors.New("runner exploded")}
	worker := newSandboxWorkerForTest(store, runner).WithMaxAttempts(1)
	worker.processOne(context.Background())
	if len(store.released) != 0 {
		t.Fatalf("released = %+v, want no retry with max_attempts=1", store.released)
	}
	if len(store.failed) != 1 {
		t.Fatalf("failed = %+v, want terminal failure on first attempt", store.failed)
	}
}

// TestSandboxWorkerGapFindingsCarryContentHash 验证 Worker 补齐的覆盖缺口
// finding 绑定 run 的内容哈希；否则按哈希过滤的结构图/证据视图会丢弃它们。
func TestSandboxWorkerGapFindingsCarryContentHash(t *testing.T) {
	store := newFakeSandboxStore()
	store.task.Attempt = 2
	runner := &fakeSandboxRunner{obs: sandbox.Observation{State: "not_exercised", ContentHash: "h"}}
	worker := newSandboxWorkerForTest(store, runner)
	worker.processOne(context.Background())
	if len(store.finished) != 1 {
		t.Fatalf("finished = %+v, want 1", store.finished)
	}
	if len(store.finished[0].findings) == 0 {
		t.Fatal("expected coverage gap findings")
	}
	for _, f := range store.finished[0].findings {
		if f.ContentHash != store.task.ContentHash {
			t.Fatalf("finding %s content_hash=%q, want %q", f.Category, f.ContentHash, store.task.ContentHash)
		}
	}
}

type cancelStateStore struct {
	*fakeSandboxStore
	state atomic.Value
}

func (s *cancelStateStore) RunState(context.Context, string, string) (assessment.RunState, error) {
	return s.state.Load().(assessment.RunState), nil
}

type cancelAwareRunner struct {
	started chan struct{}
	stopped chan struct{}
}

func (r *cancelAwareRunner) Evaluate(ctx context.Context, _, _, _ string, _ int, _ []byte) (sandbox.Observation, error) {
	close(r.started)
	<-ctx.Done()
	close(r.stopped)
	return sandbox.Observation{}, ctx.Err()
}

func TestSandboxWorkerStopsRunnerWhenRunLeavesSandboxRunning(t *testing.T) {
	base := newFakeSandboxStore()
	store := &cancelStateStore{fakeSandboxStore: base}
	store.state.Store(assessment.RunSandboxRunning)
	runner := &cancelAwareRunner{started: make(chan struct{}), stopped: make(chan struct{})}
	worker := NewSandboxWorker(nil, store, runner, 1)
	done := make(chan struct{})
	go func() {
		worker.processOne(context.Background())
		close(done)
	}()
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not start")
	}
	store.state.Store(assessment.RunCancelled)
	select {
	case <-runner.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("runner request was not cancelled")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not finish")
	}
	if len(base.cancelled) == 0 || base.cancelled[0] != "run_not_running" {
		t.Fatalf("cancelled = %+v, want run_not_running", base.cancelled)
	}
	if len(base.failed) != 0 || len(base.released) != 0 {
		t.Fatalf("failed=%v released=%v, want neither", base.failed, base.released)
	}
}
