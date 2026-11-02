package deepseekharness

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestCompareVersionsSemverPrecedence(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.2-alpha.2", "0.2.2-alpha.2", 0},
		{"0.2.2-alpha.3", "0.2.2-alpha.2", 1},
		{"0.2.2-alpha.10", "0.2.2-alpha.2", 1},
		{"0.2.2-alpha.2", "0.2.2", -1},
		{"0.2.2", "0.2.2-alpha.2", 1},
		{"0.2.2+build.7", "0.2.2", 0},
		{"0.2.1", "0.2.2-alpha.2", -1},
		{"0.3.0", "0.2.2-alpha.2", 1},
		{"", "0.2.2", -1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestVersionStateUsesInspectedBaseline(t *testing.T) {
	cases := []struct {
		version string
		want    adapter.CapabilityState
	}{
		{"0.2.2-alpha.2", adapter.CapabilitySupported},
		{"0.2.1", adapter.CapabilityUnsupported},
		{"0.2.2-alpha.3", adapter.CapabilityUnknown},
		{"0.3.0", adapter.CapabilityUnknown},
		{"", adapter.CapabilityUnknown},
	}
	for _, tc := range cases {
		if got := versionState(tc.version); got != tc.want {
			t.Fatalf("versionState(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}
