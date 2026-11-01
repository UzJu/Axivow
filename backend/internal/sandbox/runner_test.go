package sandbox

import (
	"context"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func TestRunnerRejectsUnpinnedImageAndInvalidArchive(t *testing.T) {
	models, err := modelprovider.NewManager("", modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewRunner("docker", "image:latest", "profile", models); err == nil {
		t.Fatal("unpinned image accepted")
	}
	runner, err := NewRunner("must-not-execute", "image@sha256:"+strings.Repeat("a", 64), "profile", models)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Evaluate(context.Background(), "task", strings.Repeat("0", 64), []byte("bad archive")); err == nil {
		t.Fatal("invalid archive accepted")
	}
}
func TestActivationRequiresStructuredSkillCall(t *testing.T) {
	if skillActivated([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"I used axivow-evaluation"}]}}`), "axivow-evaluation") {
		t.Fatal("model assertion treated as activation")
	}
	if !skillActivated([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"axivow-evaluation"}}]}}`), "axivow-evaluation") {
		t.Fatal("lost skill invocation event")
	}
}
