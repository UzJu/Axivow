package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// fakeFastStore implements assessment.WorkerStore and assessment.FastStageStore
// so the fast stage can hand the sandbox task off without touching a runner.
type fakeFastStore struct {
	run     assessment.Run
	claimed bool
	task    *assessment.SandboxTaskSpec
	final   assessment.RunState
	details map[string]any
	saved   []assessment.Finding
}

func (f *fakeFastStore) ClaimNextRun(context.Context) (assessment.Run, error) {
	if f.claimed {
		return assessment.Run{}, assessment.ErrNotFound
	}
	f.claimed = true
	return f.run, nil
}
func (f *fakeFastStore) AssetVersionRef(context.Context, string, string) (string, string, int64, error) {
	return "a1", "h1", 0, nil
}
func (f *fakeFastStore) SkillArchiveByHash(context.Context, string, string) ([]byte, error) {
	return []byte("archive"), nil
}
func (f *fakeFastStore) InsertFindings(context.Context, string, []assessment.Finding) error {
	return nil
}
func (f *fakeFastStore) UpdateRunState(context.Context, string, assessment.RunState) error {
	return nil
}
func (f *fakeFastStore) CompleteFastStage(_ context.Context, _ assessment.Run, findings []assessment.Finding, state assessment.RunState, details map[string]any, task *assessment.SandboxTaskSpec) (bool, error) {
	f.task = task
	f.final = state
	f.details = details
	f.saved = findings
	return task != nil, nil
}

type failEvaluator struct{ t *testing.T }

func (f failEvaluator) Evaluate(context.Context, string, string, string, int, []byte) (sandbox.Observation, error) {
	f.t.Fatal("快速阶段不得调用 Runner")
	return sandbox.Observation{}, nil
}

func sandboxRun() assessment.Run {
	return assessment.Run{
		ID: "r1", OrganizationID: "o1", AssetVersionID: "v1",
		Detectors: []string{"sandbox"}, Origin: "auto",
		RequestConfig: assessment.RequestConfig{SandboxPolicyRevision: "sp1"},
	}
}

func TestEvaluateCreatesSandboxTaskInsteadOfRunning(t *testing.T) {
	store := &fakeFastStore{run: sandboxRun()}
	worker := NewAssessmentWorker(nil, store, time.Second)
	worker.WithSandbox(failEvaluator{t})
	_, state, details, task, err := worker.evaluate(context.Background(), store.run)
	if err != nil {
		t.Fatal(err)
	}
	if state != assessment.RunSandboxPending {
		t.Fatalf("state=%s", state)
	}
	if task == nil || task.PolicyRevision != "sp1" {
		t.Fatalf("task=%+v", task)
	}
	stageStates, ok := details["stage_states"].(map[string]string)
	if !ok || stageStates["sandbox"] != "pending" {
		t.Fatalf("details=%+v", details)
	}
	if task.OrganizationID != "o1" || task.AssessmentRunID != "r1" || task.ContentHash != "h1" ||
		task.TriggerMode != "all" || task.Origin != "auto" || task.Priority != 0 {
		t.Fatalf("task scope=%+v", task)
	}
}

func TestProcessOnePersistsSandboxTaskThroughFastStage(t *testing.T) {
	store := &fakeFastStore{run: sandboxRun()}
	worker := NewAssessmentWorker(nil, store, time.Second)
	worker.WithSandbox(failEvaluator{t})
	processed, err := worker.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("processed=%v err=%v", processed, err)
	}
	if store.final != assessment.RunSandboxPending {
		t.Fatalf("final=%s", store.final)
	}
	if store.task == nil || store.task.PolicyRevision != "sp1" {
		t.Fatalf("task=%+v", store.task)
	}
}
