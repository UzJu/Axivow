package detection

import (
	"context"
	"fmt"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// A high-confidence rule hit must not be dropped by low-rate sampling. The
// promotion only decides whether a model pass runs; it cannot create a finding.
func TestSamplingDoesNotSkipRulePromotedFacts(t *testing.T) {
	plan := DefaultPlan()
	plan.RiskGating = true
	plan.SamplingPercent = 1
	eventID := ""
	for i := 0; i < 1000; i++ {
		candidate := fmt.Sprintf("rule-%d", i)
		if !sampledIn("s1", candidate, plan.SamplingPercent) {
			eventID = candidate
			break
		}
	}
	if eventID == "" {
		t.Skip("找不到未被抽中的事件标识")
	}
	events := []runtime.StoredEvent{
		storedEvent(eventID, "PreToolUse", `{"tool_name":"Bash","tool_input":{"command":"rm -rf /"}}`),
	}
	facts, _ := ExtractFacts("s1", events, plan.MaxFactsFor(PassFast))
	if !rulePromoted(facts) {
		t.Fatalf("测试事实必须触发规则提升: %+v", facts)
	}
	if highRiskFacts(facts) {
		t.Fatal("测试事实不应通过高风险事实分支跳过，否则无法验证规则提升")
	}

	store := &fakePassStore{}
	engine := newPassEngine(&captureModel{}, store, DefaultAnalyzerConfig(), plan)
	result, err := engine.AnalyzeSession(context.Background(), "org", "s1", eventID, events, "pre_tool_use")
	if err != nil {
		t.Fatal(err)
	}
	if result.SkippedBySampling {
		t.Fatalf("规则强命中不应被抽样跳过: %+v", result)
	}
	if !result.Analyzed {
		t.Fatalf("规则强命中必须进入模型分析: %+v", result)
	}
}
