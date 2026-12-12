package judgment

import (
	"encoding/json"
	"testing"
	"time"
)

func TestStatusSummaryJSONShape(t *testing.T) {
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(StatusSummary{
		WindowHours: 24, Total: 10, Succeeded: 7, Failed: 1,
		Undetermined: 1, BudgetPaused: 1, SkippedOther: 0, LatestAt: &at,
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, key := range []string{"window_hours", "total", "succeeded", "failed", "undetermined", "budget_paused", "skipped_other", "latest_at"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("缺少字段 %s: %s", key, raw)
		}
	}
}
