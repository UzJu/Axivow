package runner_test

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/test/vm/manifest"
	"github.com/UzJu/Axivow/test/vm/runner"
)

func TestDryRunReturnsSkipped(t *testing.T) {
	job := testJob("macos-15-arm64", "install")

	result, err := (runner.DryRun{}).Run(context.Background(), job)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Status != "skipped" {
		t.Errorf("Status = %q, want %q", result.Status, "skipped")
	}
	if result.TargetID != job.Target.ID {
		t.Errorf("TargetID = %q, want %q", result.TargetID, job.Target.ID)
	}
	if result.Layer != job.Layer {
		t.Errorf("Layer = %q, want %q", result.Layer, job.Layer)
	}
	wantLogs := "install build/axivow-agent-<version>.pkg on darwin/arm64 (tart)\n"
	if string(result.Logs) != wantLogs {
		t.Errorf("Logs = %q, want %q", result.Logs, wantLogs)
	}
	if (runner.DryRun{}).Name() != "dry-run" {
		t.Errorf("Name() = %q, want %q", (runner.DryRun{}).Name(), "dry-run")
	}
}

func TestDryRunHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := (runner.DryRun{}).Run(ctx, testJob("macos-15-arm64", "install"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
}

func TestRunAllPreservesOrder(t *testing.T) {
	jobs := []manifest.Job{
		testJob("target-a", "install"),
		testJob("target-b", "service"),
		testJob("target-c", "uninstall"),
	}

	results, err := runner.RunAll(context.Background(), runner.DryRun{}, jobs)
	if err != nil {
		t.Fatalf("RunAll() error = %v", err)
	}
	if len(results) != len(jobs) {
		t.Fatalf("len(results) = %d, want %d", len(results), len(jobs))
	}
	for i, result := range results {
		if result.TargetID != jobs[i].Target.ID {
			t.Errorf("results[%d].TargetID = %q, want %q", i, result.TargetID, jobs[i].Target.ID)
		}
		if result.Layer != jobs[i].Layer {
			t.Errorf("results[%d].Layer = %q, want %q", i, result.Layer, jobs[i].Layer)
		}
		if result.Status != "skipped" {
			t.Errorf("results[%d].Status = %q, want %q", i, result.Status, "skipped")
		}
	}
}

func TestRunAllStopsWhenContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results, err := runner.RunAll(ctx, runner.DryRun{}, []manifest.Job{
		testJob("target-a", "install"),
		testJob("target-b", "install"),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunAll() error = %v, want context.Canceled", err)
	}
	if len(results) != 0 {
		t.Fatalf("len(results) = %d, want 0", len(results))
	}
}

func TestRunAllStopsOnExecutorError(t *testing.T) {
	executor := &failingExecutor{}
	jobs := []manifest.Job{
		testJob("target-a", "install"),
		testJob("target-b", "install"),
		testJob("target-c", "install"),
	}

	results, err := runner.RunAll(context.Background(), executor, jobs)
	if err == nil {
		t.Fatal("RunAll() error = nil, want executor error")
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if executor.calls != 2 {
		t.Fatalf("executor calls = %d, want 2", executor.calls)
	}
}

func testJob(id, layer string) manifest.Job {
	return manifest.Job{
		Target: manifest.Target{
			ID:      id,
			OS:      "darwin",
			Arch:    "arm64",
			Runner:  "tart",
			Package: "build/axivow-agent-<version>.pkg",
		},
		Layer: layer,
	}
}

// failingExecutor 在第二次调用时返回错误，用于验证 RunAll 的停止行为。
type failingExecutor struct {
	calls int
}

func (f *failingExecutor) Name() string { return "failing" }

func (f *failingExecutor) Run(_ context.Context, job manifest.Job) (runner.Result, error) {
	f.calls++
	if f.calls == 2 {
		return runner.Result{}, errors.New("boom")
	}
	return runner.Result{
		TargetID: job.Target.ID,
		Layer:    job.Layer,
		Status:   "passed",
	}, nil
}
