package windows

import (
	"strings"
	"testing"
)

func TestBuildPowerShellRules(t *testing.T) {
	scripts, err := BuildPowerShellRules(DefaultEgressRuleGroup, DefaultEgressRulePrefix, []EgressRule{
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny"},
		{CIDR: "::1", IPv6: true, Action: "deny"},
		{CIDR: "", Action: "deny"},
		{CIDR: "127.0.0.0/8", Action: "allow"},
	})
	if err != nil {
		t.Fatalf("BuildPowerShellRules: %v", err)
	}
	want := []string{
		"New-NetFirewallRule -DisplayName 'AxivowEgress-1' -Group 'Axivow Egress' -Direction Outbound -Action Block -Enabled True -Profile Any -Protocol TCP -RemoteAddress '203.0.113.0/24' -RemotePort 443 -Description 'axivow-egress-v1'",
		"New-NetFirewallRule -DisplayName 'AxivowEgress-2' -Group 'Axivow Egress' -Direction Outbound -Action Block -Enabled True -Profile Any -Protocol Any -RemoteAddress '::1' -Description 'axivow-egress-v1'",
		"New-NetFirewallRule -DisplayName 'AxivowEgress-3' -Group 'Axivow Egress' -Direction Outbound -Action Block -Enabled True -Profile Any -Protocol Any -Description 'axivow-egress-v1'",
		"New-NetFirewallRule -DisplayName 'AxivowEgress-4' -Group 'Axivow Egress' -Direction Outbound -Action Allow -Enabled True -Profile Any -Protocol Any -RemoteAddress '127.0.0.0/8' -Description 'axivow-egress-v1'",
	}
	if len(scripts) != len(want) {
		t.Fatalf("got %d scripts, want %d", len(scripts), len(want))
	}
	for i := range want {
		if scripts[i] != want[i] {
			t.Fatalf("script %d:\n got %s\nwant %s", i, scripts[i], want[i])
		}
	}
}

func TestBuildPowerShellRulesExpandsAnyProtocolPort(t *testing.T) {
	scripts, err := BuildPowerShellRules(DefaultEgressRuleGroup, "P", []EgressRule{
		{CIDR: "198.51.100.0/24", Port: 53, Protocol: "any", Action: "deny"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 2 || !strings.Contains(scripts[0], "-Protocol TCP") || !strings.Contains(scripts[1], "-Protocol UDP") {
		t.Fatalf("scripts = %v", scripts)
	}
}

func TestValidNameRejectsUnsafeValues(t *testing.T) {
	for _, name := range []string{"", " ", "bad\" name", "name; calc", "new\nline"} {
		if ValidName(name) {
			t.Fatalf("ValidName(%q) must be false", name)
		}
	}
	if !ValidName("Axivow Egress") {
		t.Fatal("valid name rejected")
	}
}
