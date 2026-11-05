package assessment

import "testing"

func TestFinalRunState(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stageState map[string]string
		sandbox    string
		want       RunState
	}{
		{
			name:       "all completed including sandbox",
			stageState: map[string]string{"static": "completed", "ai": "completed", "sandbox": "pending"},
			sandbox:    "completed",
			want:       RunCompleted,
		},
		{
			name:       "not triggered is neutral",
			stageState: map[string]string{"static": "completed", "ai": "completed", "sandbox": "pending"},
			sandbox:    "not_triggered",
			want:       RunCompleted,
		},
		{
			name:       "empty sandbox state is neutral for disabled switch",
			stageState: map[string]string{"static": "completed", "sandbox": "pending"},
			sandbox:    "",
			want:       RunCompleted,
		},
		{
			name:       "sandbox not exercised is a coverage gap",
			stageState: map[string]string{"static": "completed", "ai": "completed"},
			sandbox:    "not_exercised",
			want:       RunPartial,
		},
		{
			name:       "sandbox unsupported is a coverage gap",
			stageState: map[string]string{"static": "completed"},
			sandbox:    "unsupported",
			want:       RunPartial,
		},
		{
			name:       "sandbox failed is a coverage gap",
			stageState: map[string]string{"static": "completed"},
			sandbox:    "failed",
			want:       RunPartial,
		},
		{
			name:       "no completed stage is inconclusive",
			stageState: map[string]string{"static": "unsupported"},
			sandbox:    "not_triggered",
			want:       RunInconclusive,
		},
		{
			name:       "sandbox alone completed counts as a completed detector",
			stageState: map[string]string{},
			sandbox:    "completed",
			want:       RunCompleted,
		},
		{
			name:       "sandbox alone not triggered has no completed detector",
			stageState: map[string]string{},
			sandbox:    "not_triggered",
			want:       RunInconclusive,
		},
		{
			name:       "stored sandbox stage is overridden by argument",
			stageState: map[string]string{"static": "completed", "sandbox": "pending"},
			sandbox:    "completed",
			want:       RunCompleted,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FinalRunState(tc.stageState, tc.sandbox); got != tc.want {
				t.Fatalf("FinalRunState(%v, %q) = %q, want %q", tc.stageState, tc.sandbox, got, tc.want)
			}
		})
	}
}

// 没有 completed 检测器时（沙箱按策略未触发且快速阶段也无结果）必须
// inconclusive，不能因 not_triggered 被当成完成。
func TestFinalRunStateWithoutCompletedDetectorIsInconclusive(t *testing.T) {
	if got := FinalRunState(nil, "not_triggered"); got != RunInconclusive {
		t.Fatalf("got %q, want inconclusive", got)
	}
}

func TestFastStageComplete(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state map[string]string
		want  bool
	}{
		{"all completed", map[string]string{"static": "completed", "ai": "completed"}, true},
		{"completed with not_triggered", map[string]string{"static": "completed", "ai": "not_triggered"}, true},
		{"missing ai stage", map[string]string{"static": "completed"}, true},
		{"unavailable ai", map[string]string{"static": "completed", "ai": "unavailable"}, false},
		{"unsupported static", map[string]string{"static": "unsupported"}, false},
		{"empty", map[string]string{}, false},
		{"only sandbox pending", map[string]string{"sandbox": "pending"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FastStageComplete(tc.state); got != tc.want {
				t.Fatalf("FastStageComplete(%v) = %v, want %v", tc.state, got, tc.want)
			}
		})
	}
}

func TestSeverityAtLeast(t *testing.T) {
	if !SeverityAtLeast(SeverityHigh, SeverityMedium) {
		t.Fatal("high should satisfy medium")
	}
	if SeverityAtLeast(SeverityLow, SeverityMedium) {
		t.Fatal("low should not satisfy medium")
	}
	if SeverityAtLeast("", SeverityInfo) {
		t.Fatal("missing severity must not satisfy a threshold")
	}
}
