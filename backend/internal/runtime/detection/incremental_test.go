package detection

import (
	"testing"
	"time"
)

func TestSemanticStateModelViewStripsBookkeeping(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	state := SemanticState{
		SessionID: "s1", Version: "v1",
		Goals:                []StateClaim{{Text: "整理配置", EventID: "e1"}},
		LastJudgedObservedAt: now,
		LastJudgedSequence:   42,
		LastJudgedEventID:    "evt-42",
		LastFullPassAt:       now,
		EventsSinceFullPass:  7,
	}
	view := state.ModelView()
	if !view.LastJudgedObservedAt.IsZero() || view.LastJudgedSequence != 0 ||
		view.LastJudgedEventID != "" || !view.LastFullPassAt.IsZero() || view.EventsSinceFullPass != 0 {
		t.Fatalf("ModelView 泄漏了簿记字段: %+v", view)
	}
	if len(view.Goals) != 1 || view.Goals[0].Text != "整理配置" {
		t.Fatalf("ModelView 丢失了语义内容: %+v", view)
	}
}

func TestPlanFullPassDue(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	plan := DefaultPlan()
	prior := &SemanticState{LastFullPassAt: now.Add(-time.Minute)}
	if !plan.FullPassDue("session_end", prior, 1, now) {
		t.Fatal("session_end 必须触发全量复核")
	}
	if plan.FullPassDue("session_event", prior, 1, now) {
		t.Fatal("正常增量事件不应触发全量复核")
	}
	if !plan.FullPassDue("session_event", nil, 1, now) {
		t.Fatal("无历史状态时必须全量")
	}
	if !plan.FullPassDue("session_event", prior, fullPassIntervalEvents, now) {
		t.Fatal("事件数达到阈值必须全量")
	}
	stale := &SemanticState{LastFullPassAt: now.Add(-time.Duration(fullPassIntervalSeconds) * time.Second)}
	if !plan.FullPassDue("session_event", stale, 1, now) {
		t.Fatal("时间达到阈值必须全量")
	}
	if !plan.FullPassDue("session_event", &SemanticState{}, 1, now) {
		t.Fatal("从未全量过必须全量")
	}
}
