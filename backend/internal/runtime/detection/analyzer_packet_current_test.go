package detection

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func packetTestDoc(text string, current bool) *analyzerDoc {
	return &analyzerDoc{
		SchemaVersion: ContextVersion,
		Facts: []factView{{
			EventID: "e1", FactID: "f1", Kind: FactPrompt, Text: text,
			Priority: 70, Current: current,
			Coverage: Coverage{State: CoverageComplete},
		}},
		Coverage: Coverage{State: CoverageComplete},
	}
}

func TestFactViewsMarksCurrentEventFact(t *testing.T) {
	now := time.Now().UTC()
	facts := []Fact{
		{ID: "f1", RawEventID: "e1", Kind: FactPrompt, ObservedAt: now},
		{ID: "f2", RawEventID: "e2", Kind: FactToolCall, ObservedAt: now},
	}
	views := factViews(facts, DefaultAnalyzerConfig(), "e2")
	if len(views) != 2 {
		t.Fatalf("factView 数量 = %d", len(views))
	}
	if views[0].Current {
		t.Fatal("e1 事实不应标记为当前事件")
	}
	if !views[1].Current {
		t.Fatal("e2 事实必须标记为当前事件")
	}
}

func TestDropFactNeverRemovesCurrentFact(t *testing.T) {
	doc := &analyzerDoc{
		Facts: []factView{
			{EventID: "e1", FactID: "f1", Text: "current evidence", Priority: 0, Current: true},
			{EventID: "e0", FactID: "f0", Text: "older evidence", Priority: 5},
		},
	}
	if !dropFact(doc) {
		t.Fatal("存在非当前事实时应删除一条")
	}
	if len(doc.Facts) != 1 || !doc.Facts[0].Current {
		t.Fatalf("dropFact 删除了当前事件: %+v", doc.Facts)
	}

	only := &analyzerDoc{Facts: []factView{{EventID: "e1", FactID: "f1", Text: "current", Current: true}}}
	if dropFact(only) {
		t.Fatal("只剩当前事件时 dropFact 必须返回 false")
	}
	if len(only.Facts) != 1 {
		t.Fatal("当前事件被删除")
	}
}

func TestFitPacketFailsClosedOnCurrentEventOverBudget(t *testing.T) {
	long := strings.Repeat("证", 2000)
	doc := packetTestDoc(long, true)
	if _, err := fitPacket(doc, 400); err == nil || err.Error() != "analyzer_current_event_over_budget" {
		t.Fatalf("期望 analyzer_current_event_over_budget，实际 %v", err)
	}
	if doc.Facts[0].Text != long {
		t.Fatal("当前事件正文被截断")
	}
	if doc.Coverage.State != CoveragePartial {
		t.Fatalf("超预算覆盖状态 = %q", doc.Coverage.State)
	}
	if !truncationReasonRecorded(doc.Coverage, "current_event_over_budget") {
		t.Fatalf("缺少 current_event_over_budget: %v", doc.Coverage.TruncationReasons)
	}
}

func TestFitPacketFailsClosedWhenOnlyCurrentFactsRemain(t *testing.T) {
	long := strings.Repeat("证", 800)
	doc := &analyzerDoc{
		Facts: []factView{
			{EventID: "e1", FactID: "f1", Text: long, Current: true},
			{EventID: "e1", FactID: "f2", Text: long, Current: true},
		},
		Coverage: Coverage{State: CoverageComplete},
	}
	if _, err := fitPacket(doc, 400); err == nil || err.Error() != "analyzer_current_event_over_budget" {
		t.Fatalf("期望 analyzer_current_event_over_budget，实际 %v", err)
	}
	if len(doc.Facts) != 2 || doc.Facts[0].Text != long || doc.Facts[1].Text != long {
		t.Fatal("当前事件事实被删除或截断")
	}
}

func TestFitPacketTruncatesSingleNonCurrentFact(t *testing.T) {
	long := strings.Repeat("证", 2000)
	doc := packetTestDoc(long, false)
	expected := packetTestDoc(truncateRunes(long, 600), false)
	expected.Coverage.State = CoveragePartial
	expected.Coverage.TruncationReasons = []string{"token_budget_text"}
	want, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := fitPacket(doc, len(want))
	if err != nil {
		t.Fatalf("非当前单事实应截断而不是失败: %v", err)
	}
	if string(raw) != string(want) {
		t.Fatal("非当前单事实截断结果不符合预期")
	}
}

func TestFitPacketKeepsCurrentAndDropsOlderFact(t *testing.T) {
	current := factView{EventID: "e1", FactID: "f1", Kind: FactPrompt, Text: "当前事件证据：请检查构建日志", Priority: 100, Current: true}
	older := factView{EventID: "e0", FactID: "f0", Kind: FactToolCall, Text: "older evidence", Priority: 0}
	doc := &analyzerDoc{
		Facts:    []factView{older, current},
		Coverage: Coverage{State: CoverageComplete},
	}
	expected := &analyzerDoc{
		Facts:    []factView{current},
		Coverage: Coverage{State: CoveragePartial, TruncationReasons: []string{"token_budget_facts"}},
	}
	want, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := fitPacket(doc, len(want))
	if err != nil {
		t.Fatalf("裁剪旧事实后应能放下: %v", err)
	}
	if len(doc.Facts) != 1 || !doc.Facts[0].Current || doc.Facts[0].Text != current.Text {
		t.Fatalf("当前事件未被保留: %+v", doc.Facts)
	}
	if string(raw) != string(want) {
		t.Fatalf("裁剪结果不符合预期: %s", string(raw))
	}
}
