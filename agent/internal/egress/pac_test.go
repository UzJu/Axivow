package egress

import (
	"strings"
	"testing"
)

func TestBuildPACScopesBlockedHosts(t *testing.T) {
	pac := BuildPAC("127.0.0.1:8888", []string{"API.DeepSeek.com", "*.relay.example.com", ""})
	for _, want := range []string{
		`if (host === "api.deepseek.com") return "PROXY 127.0.0.1:8888";`,
		`if (dnsDomainIs(host, ".relay.example.com")) return "PROXY 127.0.0.1:8888";`,
		`return "DIRECT";`,
	} {
		if !strings.Contains(pac, want) {
			t.Fatalf("PAC missing %q:\n%s", want, pac)
		}
	}
	if strings.Contains(pac, `"relay.example.com"`) {
		t.Fatalf("apex must not be matched directly:\n%s", pac)
	}
}

func TestBuildPACDedupes(t *testing.T) {
	pac := BuildPAC("127.0.0.1:1", []string{"a.example.com", "A.example.com.", "a.example.com"})
	if strings.Count(pac, "a.example.com") != 1 {
		t.Fatalf("duplicate entries:\n%s", pac)
	}
}
