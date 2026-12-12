package worker

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type runnerEvaluatorFunc func(context.Context, string, protocol.AssessmentTask) (Observation, error)

func (evaluate runnerEvaluatorFunc) EvaluateInSandbox(ctx context.Context, id string, task protocol.AssessmentTask) (Observation, error) {
	return evaluate(ctx, id, task)
}

func TestSkillRunnerUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "ax-sb-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "runner.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	id := make(chan string, 2)
	server := &http.Server{Handler: NewAssessmentRunner(runnerEvaluatorFunc(func(_ context.Context, name string, task protocol.AssessmentTask) (Observation, error) {
		id <- name
		if task.Attempt == 2 {
			return Observation{}, ErrBusy
		}
		return Observation{State: "completed", Activation: "activated", ContentHash: task.ContentHash, LogSummary: "container removed"}, nil
	}))}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	client := sandbox.NewRunnerClient(path)
	obs, err := client.Evaluate(t.Context(), "org", "task", "hash", 1, []byte("archive"))
	if err != nil || obs.LogSummary != "container removed" {
		t.Fatalf("observation = %+v, error = %v", obs, err)
	}
	if _, err := client.Evaluate(t.Context(), "org", "task", "hash", 2, []byte("archive")); !errors.Is(err, sandbox.ErrBusy) {
		t.Fatalf("want busy, got %v", err)
	}
	if first, second := <-id, <-id; first == second || !strings.HasPrefix(first, "skill-") {
		t.Fatalf("container IDs must be attempt-specific, got %q and %q", first, second)
	}
}

func TestSkillRunnerRejectsDockerOptions(t *testing.T) {
	handler := NewAssessmentRunner(runnerEvaluatorFunc(func(context.Context, string, protocol.AssessmentTask) (Observation, error) {
		t.Fatal("request with runtime override reached evaluator")
		return Observation{}, nil
	}))
	req := httptest.NewRequest(http.MethodPost, sandbox.RunnerTaskPath, strings.NewReader(`{"organization_id":"org","task_id":"task","attempt":1,"runtime":"kata"}`))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.Code)
	}
}
