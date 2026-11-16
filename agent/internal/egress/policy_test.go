package egress

import (
	"context"
	"strings"
	"testing"

	yaml "go.yaml.in/yaml/v3"
)

func testPolicy() Policy {
	p := DefaultPolicy()
	p.Revision = "7"
	p.Enforcement = Enforcement{
		Config: LayerModeOff, DNS: LayerModeEnforce, IPRules: LayerModeOff, Proxy: LayerModeOff,
		FailMode: FailHold,
	}
	p.Rules = []Rule{
		{ID: "relay", Action: ActionBlock, Hosts: []string{"*.relay.example.com", "api.deepseek.com"}, Ports: []int{443}},
		{ID: "claude-only", Action: ActionObserve, Hosts: []string{"api.example.com"}, Products: []string{"claudecode"}},
	}
	return p.Normalize()
}

func TestDecideWildcardAndExact(t *testing.T) {
	p := testPolicy()
	if d := p.Decide("eu.relay.example.com", "codex"); d.Expectation != ActionBlock || d.RuleID != "relay" {
		t.Fatalf("wildcard decision = %+v", d)
	}
	if d := p.Decide("api.deepseek.com", "codex"); d.Expectation != ActionBlock {
		t.Fatalf("exact decision = %+v", d)
	}
	if d := p.Decide("relay.example.com", "codex"); d.Expectation != ActionAllow {
		t.Fatalf("apex must not match *. wildcard: %+v", d)
	}
}

func TestDecideProductScope(t *testing.T) {
	p := testPolicy()
	if d := p.Decide("api.example.com", "claudecode"); d.Expectation != ActionObserve {
		t.Fatalf("claudecode decision = %+v", d)
	}
	if d := p.Decide("api.example.com", "codex"); d.Expectation != ActionAllow {
		t.Fatalf("codex decision = %+v", d)
	}
}

func TestClampObserveRemovesBlock(t *testing.T) {
	p := testPolicy().Clamp("observe")
	if p.HasBlock() {
		t.Fatal("clamped policy still has block actions")
	}
	if d := p.Decide("api.deepseek.com", "codex"); d.Expectation != ActionObserve {
		t.Fatalf("clamped decision = %+v", d)
	}
}

func TestHostsBlockReplaceAndStrip(t *testing.T) {
	original := "127.0.0.1 localhost\n# user comment\n"
	updated := replaceHostsBlock(original, []string{"api.deepseek.com"})
	if !strings.Contains(updated, hostsBeginMarker) || !strings.Contains(updated, "0.0.0.0 api.deepseek.com") {
		t.Fatalf("block not written:\n%s", updated)
	}
	if !strings.Contains(updated, "# user comment") {
		t.Fatal("user content removed")
	}
	stripped := stripHostsBlock(updated)
	if strings.Contains(stripped, hostsBeginMarker) || strings.Contains(stripped, "api.deepseek.com") {
		t.Fatalf("block not removed:\n%s", stripped)
	}
	if !strings.Contains(stripped, "# user comment") {
		t.Fatal("user content removed on strip")
	}
}

func TestReplaceHostsBlockIdempotent(t *testing.T) {
	once := replaceHostsBlock("", []string{"a.example.com"})
	twice := replaceHostsBlock(once, []string{"a.example.com"})
	if strings.Count(twice, hostsBeginMarker) != 1 {
		t.Fatalf("duplicate blocks:\n%s", twice)
	}
}

func TestManagerApplyWithLayersOff(t *testing.T) {
	m := NewManager(nil)
	p := DefaultPolicy()
	p.Revision = "1"
	p.Enforcement = Enforcement{
		Config: LayerModeOff, DNS: LayerModeOff, IPRules: LayerModeOff, Proxy: LayerModeOff,
		FailMode: FailHold,
	}
	if err := m.Apply(context.Background(), p, "block"); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	status := m.Status()
	if len(status.Layers) == 0 {
		t.Fatal("no layer status")
	}
	for _, layer := range status.Layers {
		if layer.State != StateOff && layer.State != StateUnsupported {
			t.Fatalf("layer %s state = %s", layer.Layer, layer.State)
		}
	}
}

func TestManagerEmergencyOffSkipsApply(t *testing.T) {
	m := NewManager(nil)
	// Non-root unit tests cannot flush platform rules; the switch still records
	// the emergency state and must skip any further Apply.
	_ = m.SetEmergencyOff(context.Background(), true)
	p := testPolicy()
	p.Enforcement.IPRules = LayerModeOff
	if err := m.Apply(context.Background(), p, "block"); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !m.Status().EmergencyOff {
		t.Fatal("status must record emergency off")
	}
}

func TestManagerRevertDoesNotClaimBlock(t *testing.T) {
	m := NewManager(nil)
	_ = m.Revert(context.Background(), "policy_removed")
	for _, layer := range m.Status().Layers {
		if layer.State == StateApplied {
			t.Fatalf("reverted layer %s still applied", layer.Layer)
		}
	}
}

func TestValidateRejectsURLHost(t *testing.T) {
	p := DefaultPolicy()
	p.Rules = []Rule{{ID: "r", Action: ActionBlock, Hosts: []string{"https://api.example.com"}}}
	if err := p.Validate(); err == nil {
		t.Fatal("URL host must be rejected")
	}
}

func TestDecideForProcess(t *testing.T) {
	p := DefaultPolicy()
	p.Rules = []Rule{
		{ID: "block-curl", Action: ActionBlock, Hosts: []string{"api.example.com"}, Processes: []string{"/usr/bin/curl"}},
		{ID: "block-all", Action: ActionBlock, Hosts: []string{"all.example.com"}},
	}
	p = p.Normalize()
	if d := p.DecideForProcess("api.example.com", "", "/usr/bin/curl"); d.Expectation != ActionBlock {
		t.Fatalf("curl by path = %+v", d)
	}
	if d := p.DecideForProcess("api.example.com", "", "curl"); d.Expectation != ActionBlock {
		t.Fatalf("curl by basename = %+v", d)
	}
	if d := p.DecideForProcess("api.example.com", "", "/opt/claude"); d.Expectation != ActionAllow {
		t.Fatalf("other process = %+v", d)
	}
	if d := p.Decide("api.example.com", ""); d.Expectation != ActionAllow {
		t.Fatalf("no attribution must skip process rule: %+v", d)
	}
	if d := p.DecideForProcess("all.example.com", "", ""); d.Expectation != ActionBlock {
		t.Fatalf("host-scoped rule = %+v", d)
	}
	if p.BlocksHost("api.example.com") {
		t.Fatal("DNS layer must skip process-scoped rules")
	}
}

func TestForInstallationDropsForeignRules(t *testing.T) {
	p := testPolicy()
	p.Rules = append(p.Rules, Rule{
		ID: "only-inst-1", Action: ActionBlock,
		Hosts: []string{"scoped.example.com"}, Ports: []int{443},
		Endpoints: []string{"inst-1"},
	})
	p = p.Normalize()
	base := len(p.Rules)

	filtered := p.ForInstallation("inst-1")
	if len(filtered.Rules) != base {
		t.Fatalf("本机规则数 = %d，期望 %d", len(filtered.Rules), base)
	}
	other := p.ForInstallation("inst-9")
	if len(other.Rules) != base-1 {
		t.Fatalf("其他终端规则数 = %d，期望 %d", len(other.Rules), base-1)
	}
	for _, rule := range other.Rules {
		if rule.ID == "only-inst-1" {
			t.Fatal("其他终端的规则未被剔除")
		}
	}
	if len(p.Rules) != base {
		t.Fatalf("ForInstallation 不应修改原策略，现有 %d 条", len(p.Rules))
	}
}

func TestPublishMode(t *testing.T) {
	p := Policy{}
	if got := p.PublishMode("observe"); got != "observe" {
		t.Fatalf("缺省回退 = %q", got)
	}
	p.Mode = "block"
	if got := p.PublishMode("observe"); got != "block" {
		t.Fatalf("显式 block 被丢弃: %q", got)
	}
	p.Mode = "weird"
	if got := p.PublishMode("block"); got != "block" {
		t.Fatalf("非法值应回退: %q", got)
	}
}

func TestPolicyParsesPublishModeFromYAML(t *testing.T) {
	var p Policy
	if err := yaml.Unmarshal([]byte("revision: \"1\"\nmode: block\ndefault_action: allow\nenforcement:\n  ip_rules: enforce\n"), &p); err != nil {
		t.Fatal(err)
	}
	if got := p.PublishMode("observe"); got != "block" {
		t.Fatalf("YAML mode 未解析为 block: %q", got)
	}
}
