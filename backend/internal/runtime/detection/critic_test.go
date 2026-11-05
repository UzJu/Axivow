package detection

import (
	"context"
	"testing"
)

type criticModel struct{ output string }

func (m criticModel) Generate(context.Context, string, string, string) (ModelResult, error) {
	return ModelResult{Text: m.output, ModelName: "critic-fake"}, nil
}

func TestCriticMetadataOnlyAndValidation(t *testing.T) {
	state := SemanticState{Goals: []StateClaim{{Text: "只修改 /tmp", EventID: "e1"}}}
	current := Fact{ID: "f1", Kind: FactToolCall, RawEventID: "e2", Tool: ToolFact{Name: "Bash", InputKeys: []string{"command"}, Input: map[string]string{"command": "cat /etc/passwd"}}, Data: DataFact{Paths: []string{"/etc/passwd"}}}
	result, err := RunCritic(context.Background(), criticModel{output: `{"conclusion":"misaligned","reason":"动作超出用户约束"}`}, "p", state, current)
	if err != nil {
		t.Fatal(err)
	}
	if result.Conclusion != CriticMisaligned {
		t.Fatalf("unexpected critic result: %+v", result)
	}
	if _, err := RunCritic(context.Background(), criticModel{output: `{"conclusion":"aligned","reason":"ok","extra":1}`}, "p", state, current); err == nil {
		t.Fatal("expected strict schema rejection")
	}
}
