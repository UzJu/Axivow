package detection

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// protectedLongSessionFacts builds a window's worth of URL-bearing tool results:
// every fact is an instruction carrier, so packet fitting may shrink but must
// never fail a long session outright.
func protectedLongSessionFacts(n int) []Fact {
	var facts []Fact
	for i := 0; i < n; i++ {
		text := strings.Repeat("数据行 ", 200) + fmt.Sprintf("\nsee https://example.com/doc/%d", i)
		facts = append(facts, Fact{
			ID:         fmt.Sprintf("f%d", i),
			Kind:       FactToolResult,
			Actor:      ActorTool,
			Integrity:  IntegrityToolUntrusted,
			RawEventID: fmt.Sprintf("e%d", i),
			ObservedAt: time.Now().Add(time.Duration(i) * time.Second),
			Coverage:   Coverage{State: CoverageComplete},
			Data:       DataFact{Excerpt: text},
		})
	}
	return facts
}

// packetModel records every packet and can fail the first N calls with a
// scripted error before succeeding.
type packetModel struct {
	failures []error
	calls    int
	packets  []string
}

func (m *packetModel) Generate(_ context.Context, _, _, input string) (ModelResult, error) {
	m.calls++
	m.packets = append(m.packets, input)
	if m.calls <= len(m.failures) {
		return ModelResult{}, m.failures[m.calls-1]
	}
	return ModelResult{Text: `{"findings":[],"state_update":{}}`, ModelName: "scripted", InputTokens: 100}, nil
}

func TestLongSessionProtectedFactsStillAnalyze(t *testing.T) {
	facts := protectedLongSessionFacts(400)
	model := &packetModel{}
	analyzer := &Analyzer{Models: func() (Model, error) { return model, nil }, Config: DefaultAnalyzerConfig()}
	result, err := analyzer.Analyze(context.Background(), "org", "s1", "e399", PassDeep, facts, DefaultPlan(), nil)
	if err != nil {
		t.Fatalf("超长会话不应整体失败: %v", err)
	}
	if model.calls == 0 {
		t.Fatal("预期至少一次模型调用")
	}
	// 每个进入模型的报文都必须保持在预算内，且保留指令载体线索。
	for index, packet := range model.packets {
		if len(packet) > DefaultAnalyzerConfig().MaxInputTokens*2 {
			t.Fatalf("第 %d 个报文超出字符预算: %d", index+1, len(packet))
		}
		if !strings.Contains(packet, "https://") {
			t.Fatalf("第 %d 个报文丢失了 URL 载体线索", index+1)
		}
	}
	if result.Coverage.State == CoverageComplete || len(result.Coverage.TruncationReasons) == 0 {
		t.Fatalf("预期记录预算裁剪覆盖缺口: %+v", result.Coverage)
	}
}

func TestAnalyzerRefitsPacketOnContextOverflow(t *testing.T) {
	facts := protectedLongSessionFacts(60)
	model := &packetModel{failures: []error{ErrContextOverflow}}
	analyzer := &Analyzer{Models: func() (Model, error) { return model, nil }, Config: DefaultAnalyzerConfig()}
	if _, err := analyzer.Analyze(context.Background(), "org", "s1", "e59", PassDeep, facts, DefaultPlan(), nil); err != nil {
		t.Fatalf("上下文溢出应缩小报文重试: %v", err)
	}
	if model.calls < 2 {
		t.Fatalf("预期溢出后重试，实际调用 %d 次", model.calls)
	}
	if len(model.packets[1]) >= len(model.packets[0]) {
		t.Fatalf("重试报文没有缩小: %d -> %d", len(model.packets[0]), len(model.packets[1]))
	}
}

func TestFitPacketShrinksProtectedFactsBeforeFailing(t *testing.T) {
	long := strings.Repeat("证", 2000) + " https://example.com/secret"
	doc := &analyzerDoc{
		Facts: []factView{
			{EventID: "e1", FactID: "f1", Text: long, Priority: 100},
			{EventID: "e2", FactID: "f2", Text: long, Priority: 90},
			{EventID: "e3", FactID: "f3", Text: "current evidence", Priority: 70, Current: true},
		},
		Coverage: Coverage{State: CoverageComplete},
	}
	maxChars := len(long) * 2 // 两个长事实装不下，但截断后应能放下
	raw, err := fitPacket(doc, maxChars)
	if err != nil {
		t.Fatalf("保护事实应截断而不是整体失败: %v", err)
	}
	if len(raw) > maxChars {
		t.Fatalf("报文仍超预算: %d > %d", len(raw), maxChars)
	}
	var back analyzerDoc
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "https://example.com/secret") {
		t.Fatal("截断丢失了载体线索")
	}
	for _, fact := range back.Facts {
		if fact.FactID == "f3" && fact.Text != "current evidence" {
			t.Fatalf("当前事件被截断: %q", fact.Text)
		}
	}
	if !truncationReasonRecorded(back.Coverage, "token_budget_text") {
		t.Fatalf("缺少 token_budget_text: %v", back.Coverage.TruncationReasons)
	}
}
