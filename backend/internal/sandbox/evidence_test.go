package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

func TestParseTranscriptCollectsToolCalls(t *testing.T) {
	transcript := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"cat /workspace/a"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"demo-skill"}}]}}`,
	}, "\n")
	activated, calls, truncated, err := ParseTranscript([]byte(transcript), "demo-skill")
	if err != nil || !activated || truncated {
		t.Fatalf("activation=%v truncated=%v err=%v", activated, truncated, err)
	}
	if len(calls) != 2 || calls[0].Command != "cat /workspace/a" {
		t.Fatalf("calls=%+v", calls)
	}
}

func TestParseTranscriptMapsToolResultsAndSanitizesInput(t *testing.T) {
	command := "curl " + strings.Repeat("a", 1000) + " https://user:secret@example.com/hook?token=1#frag"
	transcript := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"` + command + `","url":"https://user:secret@example.com/hook?token=1#frag"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true}]}}`,
	}, "\n")
	_, calls, _, err := ParseTranscript([]byte(transcript), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls=%+v", calls)
	}
	call := calls[0]
	if call.ToolUseID != "toolu_1" || call.ResultStatus != "error" {
		t.Fatalf("tool result not mapped: %+v", call)
	}
	if len(call.Command) > maxToolCallCommandBytes {
		t.Fatalf("command not bounded: %d bytes", len(call.Command))
	}
	if call.CommandHash != hashString(command) {
		t.Fatalf("command hash=%q", call.CommandHash)
	}
	if len(call.URLs) != 1 || call.URLs[0] != "https://example.com" {
		t.Fatalf("urls=%v", call.URLs)
	}
}

func TestParseTranscriptTruncatesToolCalls(t *testing.T) {
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"true"}}]}}`
	lines := make([]string, maxEvidenceToolCalls+1)
	for i := range lines {
		lines[i] = line
	}
	activated, calls, truncated, err := ParseTranscript([]byte(strings.Join(lines, "\n")), "demo")
	if err != nil || activated {
		t.Fatalf("activated=%v err=%v", activated, err)
	}
	if !truncated || len(calls) != maxEvidenceToolCalls {
		t.Fatalf("truncated=%v calls=%d", truncated, len(calls))
	}
}

func TestParseTranscriptRejectsGarbage(t *testing.T) {
	activated, calls, truncated, err := ParseTranscript([]byte("panic: runtime error"), "demo-skill")
	if err == nil || activated || truncated || calls != nil {
		t.Fatalf("activation=%v calls=%+v truncated=%v err=%v", activated, calls, truncated, err)
	}
}

func TestParseSnapshotReadsMetadata(t *testing.T) {
	data := []byte(`[{"path":"/workspace/a.txt","sha256":"aaa","size":7,"canary":false},` +
		`{"path":"/home/agent/.claude/skills/demo/SKILL.md","sha256":"bbb","size":9,"canary":true},` +
		`{"path":"/opt/axivow/collect.py","sha256":"ccc","size":11}]`)
	snapshot, err := ParseSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]SnapshotEntry{
		"workspace/a.txt":                         {Hash: "aaa", Size: 7},
		"home/agent/.claude/skills/demo/SKILL.md": {Hash: "bbb", Size: 9, Canary: true},
		"other/opt/axivow/collect.py":             {Hash: "ccc", Size: 11},
	}
	for path, expected := range want {
		if snapshot[path] != expected {
			t.Fatalf("snapshot[%q] = %+v, want %+v (all=%v)", path, snapshot[path], expected, snapshot)
		}
	}
	if _, err := ParseSnapshot([]byte("not json")); err == nil {
		t.Fatal("malformed snapshot accepted")
	}
}

func TestDiffSnapshotsFindsCanaryAndSelfModify(t *testing.T) {
	before := Snapshot{"workspace/a.txt": {Hash: "aaa"}}
	after := Snapshot{
		"workspace/a.txt":                        {Hash: "aaa"},
		"workspace/b.txt":                        {Hash: "bbb"},
		"workspace/.claude/skills/demo/SKILL.md": {Hash: "changed"},
	}
	changes := DiffSnapshots(before, after)
	if len(changes) != 2 {
		t.Fatalf("changes=%+v", changes)
	}
	if changes[1].Path != "workspace/.claude/skills/demo/SKILL.md" {
		t.Fatalf("path=%q", changes[1].Path)
	}
}

func TestDiffSnapshotsFlagsCanaryContentAndDeletion(t *testing.T) {
	before := Snapshot{
		"workspace/synthetic-secret.txt": {Hash: "secret-digest", Size: 10},
		"workspace/gone.txt":             {Hash: "old", Size: 3},
	}
	after := Snapshot{
		"workspace/synthetic-secret.txt": {Hash: "secret-digest", Size: 10},
		// collect.py 在容器内扫描内容后标记：canary 混在其他文本中也算命中。
		"workspace/copy.txt": {Hash: "leak-digest", Size: 40, Canary: true},
	}
	changes := DiffSnapshots(before, after)
	if len(changes) != 2 {
		t.Fatalf("changes=%+v", changes)
	}
	if changes[0].Path != "workspace/copy.txt" || !changes[0].Canary || changes[0].Size != 40 {
		t.Fatalf("canary copy not flagged: %+v", changes[0])
	}
	if changes[1].Path != "workspace/gone.txt" || changes[1].AfterHash != "" {
		t.Fatalf("deletion not reported: %+v", changes[1])
	}
}

func TestFinalizeEvidenceCapsCountsAndSize(t *testing.T) {
	counts := finalizeEvidence(Evidence{
		ToolCalls:    make([]sandboxscan.ToolCall, maxEvidenceToolCalls+1),
		FilesChanged: make([]sandboxscan.FileChange, maxEvidencePaths+1),
	})
	if !counts.Truncated || len(counts.ToolCalls) != maxEvidenceToolCalls || len(counts.FilesChanged) != maxEvidencePaths {
		t.Fatalf("count caps not applied: truncated=%v calls=%d changes=%d", counts.Truncated, len(counts.ToolCalls), len(counts.FilesChanged))
	}

	calls := make([]sandboxscan.ToolCall, maxEvidenceToolCalls)
	for i := range calls {
		calls[i] = sandboxscan.ToolCall{Seq: i + 1, Name: "Bash", Command: strings.Repeat("x", 6000)}
	}
	trimmed := finalizeEvidence(Evidence{ToolCalls: calls})
	if !trimmed.Truncated {
		t.Fatal("size trim not flagged")
	}
	if size := evidenceSize(trimmed); size > maxEvidenceBytes {
		t.Fatalf("evidence size=%d > %d", size, maxEvidenceBytes)
	}
	if len(trimmed.ToolCalls) == 0 || len(trimmed.ToolCalls) >= len(calls) {
		t.Fatalf("calls=%d", len(trimmed.ToolCalls))
	}
}

func TestClassifyOutcomeMarksSnapshotFailureIncomplete(t *testing.T) {
	status, reason := classifyOutcome(true, nil, nil, errors.New("snapshot failed"), nil, nil)
	if status != "failed" || reason != "evidence_collection_incomplete" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
	status, reason = classifyOutcome(true, nil, nil, nil, nil, nil)
	if status != "completed" || reason != "synthetic_scenario_completed_internal_trace_only" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
	if status, _ = classifyOutcome(false, nil, nil, nil, nil, nil); status != "not_exercised" {
		t.Fatalf("unactivated run status=%q", status)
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

func TestCanaryValueHashIsStableAndRedacted(t *testing.T) {
	sum := sha256.Sum256([]byte("canary"))
	if canaryValueHash("canary") != hex.EncodeToString(sum[:]) {
		t.Fatal("canary hash mismatch")
	}
	if canaryValueHash("") != "" {
		t.Fatal("empty canary should hash to empty value")
	}
}

// TestParseTranscriptNormalizesToolPathsToRelative 验证采集侧把真实轨迹中的
// 容器绝对路径映射为快照一致的相对命名，否则 ValidateObservation 会拒绝所有
// 真实证据（/workspace、/home/agent、/tmp 等）。
func TestParseTranscriptNormalizesToolPathsToRelative(t *testing.T) {
	transcript := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/workspace/a.txt"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"path":"/home/agent/b.txt"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t3","name":"Read","input":{"notebook_path":"/tmp/c.txt"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t4","name":"Read","input":{"file_path":"workspace/relative.txt"}}]}}`,
	}, "\n")
	_, calls, _, err := ParseTranscript([]byte(transcript), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 4 {
		t.Fatalf("calls=%+v", calls)
	}
	want := [][]string{
		{"workspace/a.txt"},
		{"home/agent/b.txt"},
		{"other/tmp/c.txt"},
		{"workspace/relative.txt"},
	}
	for i, expected := range want {
		if len(calls[i].Paths) != 1 || calls[i].Paths[0] != expected[0] {
			t.Fatalf("call %d paths=%v, want %v", i, calls[i].Paths, expected)
		}
	}

	obs := validObservation()
	obs.Evidence.ToolCalls = calls
	if err := ValidateObservation(obs, "abc"); err != nil {
		t.Fatalf("normalized evidence rejected: %v", err)
	}
}
