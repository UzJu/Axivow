package inventory

import (
	"strings"
	"testing"
)

func TestNormalizeHostname(t *testing.T) {
	cases := map[string]string{
		"  mac-1 \n":             "mac-1",
		"mac\x00\x01-1":          "mac-1",
		strings.Repeat("电", 300): strings.Repeat("电", 255),
	}
	for in, want := range cases {
		if got := NormalizeHostname(in); got != want {
			t.Fatalf("NormalizeHostname(%q) = %q，期望 %q", in, got, want)
		}
	}
}
