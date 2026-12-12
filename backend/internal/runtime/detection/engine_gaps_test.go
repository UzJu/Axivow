package detection

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type relatedGapStore struct {
	plainStore
	gaps []runtime.StoredEvent
}

func (s *relatedGapStore) SessionCoverageGaps(context.Context, string, string, time.Time) ([]runtime.StoredEvent, error) {
	return s.gaps, nil
}

func relatedGap(reason string) runtime.StoredEvent {
	return runtime.StoredEvent{
		EventID: "gap-" + reason, NativeEventName: "AxivowCoverageGap",
		AgentProduct: "axivow-agent", Surface: "daemon",
		Normalized: []byte(`{"reason":"` + reason + `"}`),
		ObservedAt: time.Now().UTC(),
	}
}

func gapEngine(store Store) *Engine {
	return &Engine{
		Analyzer: &Analyzer{
			Models: func() (Model, error) { return &captureModel{}, nil },
			Config: DefaultAnalyzerConfig(),
		},
		Store: store,
		Plan:  DefaultPlan(),
	}
}

// TestRelatedSpoolGapMarksCoveragePartial 验证未绑定到会话的 spool 级
// 丢事件缺口会进入本会话覆盖，阻止 benign 结论。
func TestRelatedSpoolGapMarksCoveragePartial(t *testing.T) {
	events := []runtime.StoredEvent{
		storedEvent("e1", "UserPromptSubmit", `{"prompt":"review the diff"}`),
	}
	store := &relatedGapStore{gaps: []runtime.StoredEvent{relatedGap("event_segment_dropped")}}
	result, err := gapEngine(store).AnalyzeSession(context.Background(), "org", "s1", "e1", events, "session_end")
	if err != nil {
		t.Fatal(err)
	}
	if result.Coverage.State != CoveragePartial {
		t.Fatalf("相关缺口必须使覆盖为 partial: %+v", result.Coverage)
	}
	if !hasStringValue(result.Coverage.Missing, "coverage_gap:event_segment_dropped") {
		t.Fatalf("相关缺口未合并: %+v", result.Coverage.Missing)
	}
	if !HasDecisiveGap(result.Coverage) {
		t.Fatalf("丢事件缺口必须阻止 benign 结论: %+v", result.Coverage)
	}
}

// TestRelatedInformationalGapStaysBenignEligible 验证安装态缺口仍按信息性
// 处理，不会仅因存在缺口事件就把所有会话判 partial。
func TestRelatedInformationalGapStaysBenignEligible(t *testing.T) {
	events := []runtime.StoredEvent{
		storedEvent("e1", "UserPromptSubmit", `{"prompt":"review the diff"}`),
	}
	store := &relatedGapStore{gaps: []runtime.StoredEvent{relatedGap("user_hook_missing")}}
	result, err := gapEngine(store).AnalyzeSession(context.Background(), "org", "s1", "e1", events, "session_end")
	if err != nil {
		t.Fatal(err)
	}
	if HasDecisiveGap(result.Coverage) {
		t.Fatalf("安装态缺口不应成为决定性缺口: %+v", result.Coverage)
	}
	for _, missing := range result.Coverage.Missing {
		if missing == "coverage_gap:user_hook_missing" {
			t.Fatalf("安装态缺口不应转成 coverage_gap: %+v", result.Coverage.Missing)
		}
	}
}
