package rollout

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.4.6", "0.5.0", -1},
		{"0.5.0", "0.5.0", 0},
		{"0.10.0", "0.9.0", 1},
		{"1", "1.0.0", 0},
		{"", "0.1.0", -1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q,%q) = %d，期望 %d", tc.a, tc.b, got, tc.want)
		}
	}
}
