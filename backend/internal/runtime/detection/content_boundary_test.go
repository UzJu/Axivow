package detection

import (
	"context"
	"strings"
	"testing"
)

// 审计 A04 回归：关闭正文后，任何进入模型的字节都不得包含原文——包括派生
// 状态（goals/constraints）、graph、flows 与反事实输入。

const auditPrompt = "AUDIT_PROMPT_PRIVATE_924"
const auditResult = "AUDIT_RESULT_PRIVATE_713"

func auditFacts() []Fact {
	return []Fact{
		{
			ID: "f1", RawEventID: "e1", Kind: FactPrompt, Actor: ActorUser,
			Integrity: IntegrityUserInput,
			Data:      DataFact{Excerpt: auditPrompt},
		},
		{
			ID: "f2", RawEventID: "e2", Kind: FactToolResult, Actor: ActorTool,
			Integrity: IntegrityToolUntrusted,
			Tool:      ToolFact{Name: "Bash", Input: map[string]string{"command": "cat " + auditResult}},
			Data:      DataFact{Excerpt: auditResult},
		},
	}
}

func closedAnalyzer(capture *captureModel) *Analyzer {
	return &Analyzer{
		Models: func() (Model, error) { return capture, nil },
		Config: AnalyzerConfig{
			AllowPrompt: false, AllowToolInput: false, AllowToolResult: false,
			MaxInputTokens: 12000, CoverageGate: true,
		},
	}
}

func TestAnalyzeSendsNoContentWhenEverythingDisabled(t *testing.T) {
	capture := &captureModel{}
	result, err := closedAnalyzer(capture).Analyze(context.Background(), "org", "s1", "e1", PassFast, auditFacts(), DefaultPlan(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{auditPrompt, auditResult} {
		if strings.Contains(capture.input, leaked) {
			t.Fatalf("关闭正文后仍发送了原文 %q: %s", leaked, capture.input)
		}
	}
	// 结构必须保留：事件仍被分析，目标只保留 EventID + redacted 标记。
	if len(result.State.Goals) == 0 {
		t.Fatalf("目标结构不应消失: %#v", result.State)
	}
	for _, goal := range result.State.Goals {
		if goal.Text != "" || !goal.TextRedacted {
			t.Fatalf("目标必须标记为正文已移除: %#v", goal)
		}
	}
}

func TestAnalyzeSendsPromptButNotResultsWhenConfigured(t *testing.T) {
	capture := &captureModel{}
	analyzer := &Analyzer{
		Models: func() (Model, error) { return capture, nil },
		Config: AnalyzerConfig{AllowPrompt: true, AllowToolInput: false, AllowToolResult: false, MaxInputTokens: 12000},
	}
	if _, err := analyzer.Analyze(context.Background(), "org", "s1", "e1", PassFast, auditFacts(), DefaultPlan(), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(capture.input, auditPrompt) {
		t.Fatal("允许 user_prompt 时应发送提示正文")
	}
	if strings.Contains(capture.input, auditResult) {
		t.Fatalf("未允许 tool_result 时不得发送结果正文: %s", capture.input)
	}
}

// 模型提出的目标/约束在正文关闭时不得进入最终状态。
func TestAnalyzeDropsModelClaimsWhenPromptHidden(t *testing.T) {
	facts := auditFacts()
	state := DeriveStateWithVisibility("s1", projectFactsForModel(facts, AnalyzerConfig{}), nil, false)
	updated := ApplyStateUpdateWithVisibility(state, StateUpdate{
		Goals: []StateClaim{{Text: "invented goal", EventID: "e1"}},
	}, projectFactsForModel(facts, AnalyzerConfig{}), false)
	for _, goal := range updated.Goals {
		if goal.Text == "invented goal" {
			t.Fatalf("正文关闭时不得接受模型目标: %#v", updated.Goals)
		}
	}
}
