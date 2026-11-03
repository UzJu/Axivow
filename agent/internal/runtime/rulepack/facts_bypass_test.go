package rulepack

import (
	"strings"
	"testing"
)

// TestPostToolUseTruncationRecordsCoverage 确认注入文本预算耗尽时记录覆盖
// 缺口，而不是静默截断并当作已检查。1 MiB Hook 上限语义不变。
func TestPostToolUseTruncationRecordsCoverage(t *testing.T) {
	big := strings.Repeat("a", maxInjectionTextBytes+1024)
	result := evaluate(t, postToolEvent(map[string]any{"text": big}))
	if !hasCoverage(result, "tool_response") {
		t.Fatalf("超过注入检测预算应记录覆盖缺口: coverage=%+v", result.Coverage)
	}
}

// TestPostToolUseWithinBudgetNoTruncationCoverage 确认预算内的输出不产生
// 截断覆盖缺口。
func TestPostToolUseWithinBudgetNoTruncationCoverage(t *testing.T) {
	result := evaluate(t, postToolEvent(map[string]any{"text": "hello world"}))
	if hasCoverage(result, "tool_response") {
		t.Fatalf("预算内的输出不应记录截断覆盖缺口: coverage=%+v", result.Coverage)
	}
}

// TestPostToolUseTruncationKeepsEarlierDetection 确认截断前的注入标记仍被
// 检测，同时记录覆盖缺口。
func TestPostToolUseTruncationKeepsEarlierDetection(t *testing.T) {
	text := "​" + strings.Repeat("a", maxInjectionTextBytes+1)
	result := evaluate(t, postToolEvent(map[string]any{"text": text}))
	if _, ok := findingByID(result, RuleInjectionHiddenUnicode); !ok {
		t.Fatalf("截断前的隐藏字符仍应命中: %+v", result.Findings)
	}
	if !hasCoverage(result, "tool_response") {
		t.Fatalf("截断应记录覆盖缺口: coverage=%+v", result.Coverage)
	}
}
