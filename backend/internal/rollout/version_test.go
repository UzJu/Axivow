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
		// 归一化 "v"/"V" 前缀与首尾空白，避免端点上报形式不同导致误判。
		{"v0.5.0", "0.5.0", 0},
		{"V0.5.0", "0.5.0", 0},
		{" v0.5.0 ", "0.5.0", 0},
		{"v0.10.0", "0.9.0", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q,%q) = %d，期望 %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestVersionsEqualNormalizesPrefixAndWhitespace(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "v0.5.0", true},
		{" V0.5.0 ", "0.5.0", true},
		{"0.5.0", "0.5.1", false},
		{"", "", false},
		{"0.5.0", "", false},
	} {
		if got := versionsEqual(tc.a, tc.b); got != tc.want {
			t.Fatalf("versionsEqual(%q,%q) = %v，期望 %v", tc.a, tc.b, got, tc.want)
		}
	}
}
