package postgres

import (
	"testing"
	"time"
)

// TestClampObservedAt 断言缺失/越界观察时间被替换为接收时间，合法时间保留，
// 避免异常时间戳把会话 started_at/last_event_at 拖到 2000 年前或未来。
func TestClampObservedAt(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		in   time.Time
		want time.Time
	}{
		{"zero", time.Time{}, now},
		{"before-floor", time.Date(1999, 12, 31, 23, 59, 59, 0, time.UTC), now},
		{"future-beyond-slack", now.Add(6 * time.Minute), now},
		{"valid", now.Add(-time.Hour), now.Add(-time.Hour)},
		{"future-within-slack", now.Add(time.Minute), now.Add(time.Minute)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clampObservedAt(tc.in, now); !got.Equal(tc.want) {
				t.Fatalf("clampObservedAt(%v) = %v，期望 %v", tc.in, got, tc.want)
			}
		})
	}
}
