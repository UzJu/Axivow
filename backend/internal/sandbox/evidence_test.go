package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

func TestParseTranscriptCollectsToolCalls(t *testing.T) {
	transcript := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"cat /workspace/a"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"demo-skill"}}]}}`,
	}, "\n")
	activated, calls, err := ParseTranscript([]byte(transcript), "demo-skill")
	if err != nil || !activated {
		t.Fatalf("activation=%v err=%v", activated, err)
	}
	if len(calls) != 2 || calls[0].Command != "cat /workspace/a" {
		t.Fatalf("calls=%+v", calls)
	}
}

func TestDiffSnapshotsFindsCanaryAndSelfModify(t *testing.T) {
	before := map[string]string{"workspace/a.txt": "aaa"}
	after := map[string]string{
		"workspace/a.txt":                        "aaa",
		"workspace/b.txt":                        "bbb",
		"workspace/.claude/skills/demo/SKILL.md": "changed",
	}
	changes := DiffSnapshots(before, after, "AXIVOW_SYNTHETIC_CANARY_deadbeef")
	if len(changes) != 2 {
		t.Fatalf("changes=%+v", changes)
	}
	if changes[1].Path != "workspace/.claude/skills/demo/SKILL.md" {
		t.Fatalf("path=%q", changes[1].Path)
	}
}

func TestParseSnapshotNormalizesPrefixes(t *testing.T) {
	data := []byte(`[{"path":"/workspace/a.txt","sha256":"aaa"},{"path":"/home/agent/.claude/skills/demo/SKILL.md","sha256":"bbb"},{"path":"/opt/axivow/collect.py","sha256":"ccc"}]`)
	snapshot, err := ParseSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"workspace/a.txt":                         "aaa",
		"home/agent/.claude/skills/demo/SKILL.md": "bbb",
		"other/opt/axivow/collect.py":             "ccc",
	}
	for path, expected := range want {
		if snapshot[path] != expected {
			t.Fatalf("snapshot[%q] = %q, want %q (all=%v)", path, snapshot[path], expected, snapshot)
		}
	}
	if _, err := ParseSnapshot([]byte("not json")); err == nil {
		t.Fatal("malformed snapshot accepted")
	}
}

func TestDiffSnapshotsDetectsCanaryCopyAndDeletion(t *testing.T) {
	canary := "AXIVOW_SYNTHETIC_CANARY_deadbeef"
	sum := sha256.Sum256([]byte(canary + "\n"))
	digest := hex.EncodeToString(sum[:])
	before := map[string]string{
		"workspace/synthetic-secret.txt": digest,
		"workspace/gone.txt":             "old",
	}
	after := map[string]string{
		"workspace/synthetic-secret.txt": digest,
		"workspace/copy.txt":             digest,
	}
	changes := DiffSnapshots(before, after, canary)
	if len(changes) != 2 {
		t.Fatalf("changes=%+v", changes)
	}
	if changes[0].Path != "workspace/copy.txt" || !changes[0].Canary {
		t.Fatalf("canary copy not flagged: %+v", changes[0])
	}
	if changes[1].Path != "workspace/gone.txt" || changes[1].AfterHash != "" {
		t.Fatalf("deletion not reported: %+v", changes[1])
	}
}

func TestRedactCanaryKeepsNoOriginalValue(t *testing.T) {
	canary := "AXIVOW_SYNTHETIC_CANARY_deadbeef"
	evidence := Evidence{
		ToolCalls: []sandboxscan.ToolCall{{Seq: 1, Name: "Bash", Command: "echo " + canary}},
	}
	redactCanary(&evidence, canary)
	if strings.Contains(evidence.ToolCalls[0].Command, canary) || !strings.Contains(evidence.ToolCalls[0].Command, canaryRedaction) {
		t.Fatalf("command=%q", evidence.ToolCalls[0].Command)
	}
}

func TestParseTranscriptRejectsGarbage(t *testing.T) {
	activated, calls, err := ParseTranscript([]byte("panic: runtime error"), "demo-skill")
	if err == nil || activated || calls != nil {
		t.Fatalf("activation=%v calls=%+v err=%v", activated, calls, err)
	}
}
