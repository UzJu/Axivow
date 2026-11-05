package dlp

import (
	"testing"
	"time"
)

func ruleStateByID(t *testing.T, id string) BuiltinRuleState {
	t.Helper()
	states, err := BuiltinRuleStates(nil)
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	for _, state := range states {
		if state.ID == id {
			return state
		}
	}
	t.Fatalf("未找到规则 %s", id)
	return BuiltinRuleState{}
}

func productCoverage(t *testing.T, coverage RuleJudgmentCoverage, product string) RuleJudgmentProductCoverage {
	t.Helper()
	for _, item := range coverage.Products {
		if item.Product == product {
			return item
		}
	}
	t.Fatalf("未找到产品 %s 的覆盖: %+v", product, coverage.Products)
	return RuleJudgmentProductCoverage{}
}

func TestComputeRuleJudgmentCoverageDisabled(t *testing.T) {
	state := ruleStateByID(t, "rt.command.privilege")
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{Enabled: false}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageDisabled {
		t.Fatalf("sync_status = %q，期望 disabled", coverage.SyncStatus)
	}
	if coverage.AsyncStatus != JudgmentAsyncAvailable {
		t.Fatalf("async_status = %q，期望 available", coverage.AsyncStatus)
	}
	product := productCoverage(t, coverage, "claude-code")
	if product.Status != JudgmentCoverageDisabled {
		t.Fatalf("claude-code status = %q，期望 disabled", product.Status)
	}
	if product.ControlPoints == nil || len(product.ControlPoints) != 1 || product.ControlPoints[0] != "PreToolUse" {
		t.Fatalf("claude-code control_points = %v，期望 [PreToolUse]", product.ControlPoints)
	}
	if coverage.MatchedEvents == nil || len(coverage.MatchedEvents) != 0 {
		t.Fatalf("disabled 时 matched_events = %v，期望空数组", coverage.MatchedEvents)
	}

	// 未实现规则在组织未启用时可以为 not_applicable。
	unimplemented := BuiltinRuleState{
		BuiltinRule:    BuiltinRule{ID: "rt.future", ControlPoints: []string{"PreToolUse"}, Implemented: false},
		ProductSupport: []ProductSupport{{Product: "claude-code", Status: ProductSupportUnknown, ControlPoints: []string{"PreToolUse"}}},
	}
	got := ComputeRuleJudgmentCoverage(unimplemented, &JudgmentCoverageSettings{Enabled: false}, JudgmentAsyncDisabled, RuleJudgmentStats{})
	if got.SyncStatus != JudgmentCoverageNotApplicable {
		t.Fatalf("未实现规则 sync_status = %q，期望 not_applicable", got.SyncStatus)
	}
}

func TestComputeRuleJudgmentCoverageSettingsUnavailable(t *testing.T) {
	state := ruleStateByID(t, "rt.command.privilege")
	coverage := ComputeRuleJudgmentCoverage(state, nil, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageUnknown {
		t.Fatalf("sync_status = %q，期望 unknown", coverage.SyncStatus)
	}
	product := productCoverage(t, coverage, "claude-code")
	if product.Status != JudgmentCoverageUnknown {
		t.Fatalf("claude-code status = %q，期望 unknown", product.Status)
	}
	if product.Reason == "" {
		t.Fatal("unknown 状态应说明原因")
	}

	// unsupported 产品仍可按静态能力标记 not_applicable。
	synthetic := BuiltinRuleState{
		BuiltinRule: BuiltinRule{ID: "rt.future", ControlPoints: []string{"agent.spawn"}, Implemented: true},
		ProductSupport: []ProductSupport{
			{Product: "hermes", Status: ProductSupportUnsupported, ControlPoints: []string{}},
		},
	}
	got := ComputeRuleJudgmentCoverage(synthetic, nil, JudgmentAsyncUnknown, RuleJudgmentStats{})
	if got.AsyncStatus != JudgmentAsyncUnknown {
		t.Fatalf("async_status = %q，期望 unknown", got.AsyncStatus)
	}
	if product := got.Products[0]; product.Status != JudgmentCoverageNotApplicable {
		t.Fatalf("unsupported 产品 status = %q，期望 not_applicable", product.Status)
	}
}

func TestComputeRuleJudgmentCoverageCovered(t *testing.T) {
	state := ruleStateByID(t, "rt.command.privilege")
	// Events 为空按 Agent 默认 3 个事件处理。
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{Enabled: true}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageCovered {
		t.Fatalf("sync_status = %q，期望 covered", coverage.SyncStatus)
	}
	product := productCoverage(t, coverage, "claude-code")
	if product.Status != JudgmentCoverageCovered {
		t.Fatalf("claude-code status = %q，期望 covered", product.Status)
	}
	if len(product.MatchedEvents) != 1 || product.MatchedEvents[0] != "PreToolUse" {
		t.Fatalf("claude-code matched_events = %v，期望 [PreToolUse]", product.MatchedEvents)
	}
	if len(coverage.DecisionPoints) != 1 || coverage.DecisionPoints[0] != "PreToolUse" {
		t.Fatalf("decision_points = %v，期望 [PreToolUse]", coverage.DecisionPoints)
	}
	if len(coverage.MatchedEvents) != 1 || coverage.MatchedEvents[0] != "PreToolUse" {
		t.Fatalf("matched_events = %v，期望 [PreToolUse]", coverage.MatchedEvents)
	}
	if product.Reason != judgmentMatchNote {
		t.Fatalf("covered reason = %q，期望固定匹配说明", product.Reason)
	}
}

func TestComputeRuleJudgmentCoverageShadow(t *testing.T) {
	state := ruleStateByID(t, "rt.command.privilege")
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{
		Enabled: true, Events: []string{"PreToolUse"}, Shadow: true,
	}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageShadow {
		t.Fatalf("sync_status = %q，期望 shadow", coverage.SyncStatus)
	}
	if product := productCoverage(t, coverage, "claude-code"); product.Status != JudgmentCoverageShadow {
		t.Fatalf("claude-code status = %q，期望 shadow", product.Status)
	}
}

func TestComputeRuleJudgmentCoveragePartial(t *testing.T) {
	state := ruleStateByID(t, "rt.injection.hidden_unicode")
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{
		Enabled: true, Events: []string{"UserPromptSubmit"},
	}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoveragePartial {
		t.Fatalf("sync_status = %q，期望 partial", coverage.SyncStatus)
	}
	product := productCoverage(t, coverage, "claude-code")
	if product.Status != JudgmentCoveragePartial {
		t.Fatalf("claude-code status = %q，期望 partial", product.Status)
	}
	if len(product.MatchedEvents) != 1 || product.MatchedEvents[0] != "UserPromptSubmit" {
		t.Fatalf("claude-code matched_events = %v，期望 [UserPromptSubmit]", product.MatchedEvents)
	}
	if len(coverage.DecisionPoints) != 2 {
		t.Fatalf("decision_points = %v，期望规则的 2 个控制点", coverage.DecisionPoints)
	}
}

func TestComputeRuleJudgmentCoverageUncovered(t *testing.T) {
	state := ruleStateByID(t, "rt.command.privilege")
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{
		Enabled: true, Events: []string{"ConfigChange"},
	}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageUncovered {
		t.Fatalf("sync_status = %q，期望 uncovered", coverage.SyncStatus)
	}
	product := productCoverage(t, coverage, "claude-code")
	if product.Status != JudgmentCoverageUncovered {
		t.Fatalf("claude-code status = %q，期望 uncovered", product.Status)
	}
	if len(product.MatchedEvents) != 0 || product.MatchedEvents == nil {
		t.Fatalf("matched_events = %v，期望空数组", product.MatchedEvents)
	}
}

func TestComputeRuleJudgmentCoverageNotApplicable(t *testing.T) {
	state := BuiltinRuleState{
		BuiltinRule: BuiltinRule{ID: "rt.future", ControlPoints: []string{"agent.spawn"}, Implemented: true},
		ProductSupport: []ProductSupport{
			{Product: "claude-code", Status: ProductSupportUnsupported, ControlPoints: []string{}, Reason: "该产品没有 agent.spawn 对应的事件或控制点"},
			{Product: "hermes", Status: ProductSupportUnsupported, ControlPoints: []string{}},
		},
	}
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{Enabled: true}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageNotApplicable {
		t.Fatalf("sync_status = %q，期望 not_applicable", coverage.SyncStatus)
	}
	for _, product := range coverage.Products {
		if product.Status != JudgmentCoverageNotApplicable {
			t.Fatalf("%s status = %q，期望 not_applicable", product.Product, product.Status)
		}
	}
	if coverage.Products[0].Reason != "该产品没有 agent.spawn 对应的事件或控制点" {
		t.Fatalf("reason = %q，应保留产品支持原因", coverage.Products[0].Reason)
	}
	if len(coverage.MatchedEvents) != 0 || coverage.MatchedEvents == nil {
		t.Fatalf("matched_events = %v，期望空数组", coverage.MatchedEvents)
	}
}

func TestComputeRuleJudgmentCoverageUnknownControlPoints(t *testing.T) {
	state := BuiltinRuleState{
		BuiltinRule: BuiltinRule{ID: "rt.future", ControlPoints: []string{"PreToolUse"}, Implemented: true},
		ProductSupport: []ProductSupport{
			{Product: "claude-code", Status: ProductSupportUnknown, ControlPoints: []string{}},
			{Product: "hermes", Status: ProductSupportUnknown, ControlPoints: []string{}},
		},
	}
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{Enabled: true}, JudgmentAsyncAvailable, RuleJudgmentStats{})
	if coverage.SyncStatus != JudgmentCoverageUnknown {
		t.Fatalf("sync_status = %q，期望 unknown", coverage.SyncStatus)
	}
	for _, product := range coverage.Products {
		if product.Status != JudgmentCoverageUnknown {
			t.Fatalf("%s status = %q，期望 unknown", product.Product, product.Status)
		}
	}
	if coverage.Products[0].Reason == "" {
		t.Fatal("unknown 状态应说明原因")
	}
}

func TestComputeRuleJudgmentCoverageStatsPassthrough(t *testing.T) {
	state := ruleStateByID(t, "rt.command.privilege")
	last := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	stats := RuleJudgmentStats{Total: 5, Succeeded: 3, Failed: 1, Undetermined: 1, LastJudgedAt: &last}
	coverage := ComputeRuleJudgmentCoverage(state, &JudgmentCoverageSettings{Enabled: true}, JudgmentAsyncAvailable, stats)
	if coverage.Stats.Total != 5 || coverage.Stats.Succeeded != 3 || coverage.Stats.Failed != 1 || coverage.Stats.Undetermined != 1 {
		t.Fatalf("stats = %+v", coverage.Stats)
	}
	if coverage.Stats.LastJudgedAt == nil || !coverage.Stats.LastJudgedAt.Equal(last) {
		t.Fatalf("last_judged_at = %v，期望 %v", coverage.Stats.LastJudgedAt, last)
	}
}
