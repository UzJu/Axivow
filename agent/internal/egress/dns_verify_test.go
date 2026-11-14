package egress

import "testing"

func TestGlobalDNSIncludes(t *testing.T) {
	cases := []struct {
		name   string
		output string
		server string
		want   bool
	}{
		{"global only", "Global: 127.0.0.1\n", "127.0.0.1", true},
		{"global with others", "Global: 1.1.1.1 127.0.0.1\nLink 2 (eth0): 9.9.9.9\n", "127.0.0.1", true},
		{"link only must not count", "Global:\nLink 2 (eth0): 127.0.0.1\n", "127.0.0.1", false},
		{"different global", "Global: 1.1.1.1\n", "127.0.0.1", false},
		{"no substring match", "Global: 127.0.0.10\n", "127.0.0.1", false},
		{"empty", "", "127.0.0.1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := globalDNSIncludes(tc.output, tc.server); got != tc.want {
				t.Fatalf("globalDNSIncludes(%q) = %v, want %v", tc.output, got, tc.want)
			}
		})
	}
}
