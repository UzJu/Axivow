package postgres

import "testing"

// S7：DeepSeek Harness 原生用户、调用与结果事件必须进入持续研判目录。

func TestContinuousJudgmentCatalogCoversDSHNativeEvents(t *testing.T) {
	for _, name := range []string{"user/message", "tool/call", "tool/result", "tools/pre-execute", "agent/pre-step"} {
		if !continuousJudgmentEvents[name] {
			t.Fatalf("%s 未进入持续研判目录", name)
		}
	}
	// 结果阶段不是执行前阶段，不共享 action_key。
	if _, ok := prePhaseEvent("tool/result"); ok {
		t.Fatal("tool/result 不应作为执行前阶段入口")
	}
}
