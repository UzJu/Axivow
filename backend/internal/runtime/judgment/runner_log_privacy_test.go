package judgment

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// An unparseable model reply may quote prompts, tool output or credentials. The
// warning must carry only length and a digest, never the raw prefix.
func TestUnparseableOutputLogOmitsRawText(t *testing.T) {
	const secret = "SECRET_MODEL_OUTPUT_TOKEN"
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	events := []runtime.StoredEvent{
		testEvent("e2", "PreToolUse", map[string]any{"tool_name": "Bash"}),
	}
	runner := &Runner{
		Models: func() (Model, error) { return fakeModel{text: secret + " not json"}, nil },
		Logger: logger,
		Config: Config{ProfileID: "test", DataPolicy: DataPolicyMetadataOnly, MaxEvents: 10, MaxInputTokens: 8000},
	}
	item := runner.Evaluate(context.Background(), testAlert(), events, "e2", TriggerPolicyDecision, "p-1", false)
	if item.Status != StatusFailed || item.ErrorCode != "invalid_model_output" {
		t.Fatalf("unexpected judgment: %+v", item)
	}
	logged := buf.String()
	if strings.Contains(logged, secret) {
		t.Fatalf("log leaked model output: %s", logged)
	}
	if !strings.Contains(logged, "length=") || !strings.Contains(logged, "sha256_prefix=") {
		t.Fatalf("log should carry length and digest: %s", logged)
	}
}
