package detection

import (
	"strings"
	"testing"
)

// A prompt excerpt is the fact's primary text and must appear exactly once in
// FactText; appending it again duplicated evidence and prompt tokens.
func TestPromptFactTextDoesNotDuplicateExcerpt(t *testing.T) {
	fact := Fact{Kind: FactPrompt, Data: DataFact{Excerpt: "请检查构建日志"}}
	text := fact.FactText()
	if strings.Count(text, "请检查构建日志") != 1 {
		t.Fatalf("prompt excerpt duplicated in %q", text)
	}
}

// Non-prompt facts still carry their excerpt in the rendered text.
func TestToolFactTextKeepsExcerpt(t *testing.T) {
	fact := Fact{Kind: FactToolResult, Tool: ToolFact{Name: "Read"}, Data: DataFact{Excerpt: "secret output"}}
	if !strings.Contains(fact.FactText(), "secret output") {
		t.Fatalf("tool result excerpt lost: %q", fact.FactText())
	}
}
