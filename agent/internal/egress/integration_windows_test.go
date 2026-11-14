//go:build integration && windows

package egress

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

func TestIntegrationWindowsHosts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := ApplyHosts(ctx, []string{"example.com"})
	if err != nil {
		t.Fatalf("ApplyHosts: %v", err)
	}
	if result.State != StateApplied {
		t.Fatalf("state = %s: %s", result.State, result.Reason)
	}
	hosts, err := ReadHostsBlock()
	if err != nil || !containsHost(hosts, "example.com") {
		t.Fatalf("hosts block = %v err=%v", hosts, err)
	}
	if _, err := RevertHosts(ctx); err != nil {
		t.Fatalf("RevertHosts: %v", err)
	}
	hosts, _ = ReadHostsBlock()
	if containsHost(hosts, "example.com") {
		t.Fatalf("hosts block not removed: %v", hosts)
	}
}

func TestIntegrationWindowsDNS(t *testing.T) {
	state := filepath.Join(os.TempDir(), "axivow-dns-state.json")
	defer func() { _ = RestoreSystemDNS(state) }()
	if err := SetSystemDNS("127.0.0.1:53", state); err != nil {
		t.Fatalf("SetSystemDNS: %v", err)
	}
	out, err := exec.Command("netsh", "interface", "ip", "show", "dnsservers").Output()
	if err != nil {
		t.Fatalf("show dnsservers: %v", err)
	}
	if !strings.Contains(string(out), "127.0.0.1") {
		t.Fatalf("DNS not set:\n%s", out)
	}
	if err := RestoreSystemDNS(state); err != nil {
		t.Fatalf("RestoreSystemDNS: %v", err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state file not removed")
	}
}

func TestIntegrationWindowsFirewall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	spec := platformegress.Spec{
		Enabled:       true,
		DefaultAction: string(platformegress.ActionAllow),
		Rules: []platformegress.Rule{{
			CIDR: "203.0.113.10", Port: 443, Protocol: string(platformegress.ProtocolAny),
			Action: string(platformegress.ActionDeny), Comment: "axivow:it",
		}},
	}
	plan, err := platformegress.Compile(spec, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if _, err := platformegress.Apply(ctx, plan); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	out, err := exec.Command("netsh", "advfirewall", "firewall", "show", "rule",
		"name="+windows.DefaultEgressRulePrefix+"-1", "dir=out").Output()
	if err != nil {
		t.Fatalf("show rule: %v", err)
	}
	if !strings.Contains(string(out), "203.0.113.10") {
		t.Fatalf("firewall rule missing:\n%s", out)
	}
	if err := platformegress.Restore(ctx); err != nil {
		t.Fatalf("Restore: %v", err)
	}
}

func containsHost(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
