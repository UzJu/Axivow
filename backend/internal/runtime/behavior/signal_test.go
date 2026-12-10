package behavior

import (
	"testing"
	"time"
)

func trainedBaseline(t *testing.T) Baseline {
	t.Helper()
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	baseline := Baseline{EndpointID: "ep-1", AgentProduct: "claude-code", Role: ""}
	for i := 0; i < SlowMinSessions+2; i++ {
		baseline = Update(baseline, Features{
			EventCount:      20,
			DurationSeconds: 120,
			Hosts:           []string{"api.internal"},
			ToolCounts:      map[string]int{"Read": 2},
		}, at.Add(time.Duration(i)*time.Minute))
	}
	if !baseline.Trained() {
		t.Fatalf("fixture 未 trained: %+v", baseline)
	}
	return baseline
}

func TestSignalColdStartNeverElevates(t *testing.T) {
	signal := ComputeSignal(Features{
		Hosts:          []string{"evil.example"},
		ToolCounts:     map[string]int{"Bash": 1},
		SensitiveReads: 2,
		Egress:         1,
	}, Baseline{})
	if signal.Trained || signal.Level != LevelUntrained {
		t.Fatalf("冷启动必须 untrained: %+v", signal)
	}
	if !contains(signal.Reasons, "baseline_untrained") {
		t.Fatalf("缺少 baseline_untrained: %+v", signal)
	}
}

func TestSignalRequiresCoSignalToElevate(t *testing.T) {
	baseline := trainedBaseline(t)
	cases := []struct {
		name     string
		features Features
		want     string
		reasons  []string
	}{
		{
			name: "novel host plus credential read plus egress",
			features: Features{
				Hosts:          []string{"evil.example"},
				ToolCounts:     map[string]int{"Bash": 1},
				SensitiveReads: 1,
				Egress:         1,
				PathCategories: map[string]int{"ssh": 1},
			},
			want:    LevelElevated,
			reasons: []string{"novel_host_with_credential_read", "sensitive_source_to_egress"},
		},
		{
			name: "novel host alone is info only",
			features: Features{
				Hosts:  []string{"evil.example"},
				Egress: 0,
			},
			want: LevelInfo,
		},
		{
			name: "egress plus credential read without novel host",
			features: Features{
				Hosts:          []string{"api.internal"},
				SensitiveReads: 1,
				Egress:         1,
			},
			want:    LevelInfo,
			reasons: []string{"egress_after_sensitive_read"},
		},
		{
			name: "known behavior",
			features: Features{
				Hosts:      []string{"api.internal"},
				ToolCounts: map[string]int{"Read": 1},
			},
			want: LevelNone,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			signal := ComputeSignal(tc.features, baseline)
			if signal.Level != tc.want {
				t.Fatalf("level=%s want %s: %+v", signal.Level, tc.want, signal)
			}
			for _, reason := range tc.reasons {
				if !contains(signal.CoSignals, reason) {
					t.Fatalf("缺少 co-signal %s: %+v", reason, signal)
				}
			}
		})
	}
}

func TestSignalTruncatedSessionNeverElevates(t *testing.T) {
	baseline := trainedBaseline(t)
	signal := ComputeSignal(Features{
		Hosts:          []string{"evil.example"},
		ToolCounts:     map[string]int{"Bash": 1},
		SensitiveReads: 1,
		Egress:         1,
		PathCategories: map[string]int{"ssh": 1},
		Truncated:      true,
	}, baseline)
	if signal.Level == LevelElevated {
		t.Fatalf("截断会话不得升级: %+v", signal)
	}
	if !contains(signal.Reasons, "events_truncated") {
		t.Fatalf("缺少 events_truncated reason: %+v", signal)
	}
}

func TestSignalIgnoresNoveltyWhenTagIndexTruncated(t *testing.T) {
	baseline := trainedBaseline(t)
	baseline.Fast.Truncated = true
	signal := ComputeSignal(Features{
		Hosts:          []string{"evil.example"},
		SensitiveReads: 1,
		Egress:         1,
	}, baseline)
	if contains(signal.CoSignals, "novel_host_with_credential_read") {
		t.Fatalf("标签被裁剪时不得断言 novel host: %+v", signal)
	}
	if signal.Level == LevelElevated {
		t.Fatalf("仅有 egress+credential co-signal 时不应 elevated: %+v", signal)
	}
}
