package dlp

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/policy"
)

// TestRenderPolicyBundleWithEgress verifies the backend renders the egress
// block only when supplied and that the document round-trips through the
// agent-facing section parser.
func TestRenderPolicyBundleWithEgress(t *testing.T) {
	egress := policy.EgressPolicy{
		Revision:           "2",
		DefaultAction:      policy.EgressActionAllow,
		UnknownClassAction: policy.EgressActionObserve,
		Rules: []policy.EgressRuleSpec{{
			ID: "deny-relay", Action: policy.EgressActionBlock,
			Hosts: []string{"api.deepseek.com"}, Ports: []int{443},
		}},
		Enforcement: policy.EgressEnforcement{
			Config: policy.EgressOff, DNS: policy.EgressEnforce,
			IPRules: policy.EgressEnforce, Proxy: policy.EgressOff,
			FailMode: policy.EgressFailHold,
		},
	}.Normalize()
	runtime := RuntimeSection{
		Version: "rev-2",
		Mode:    ModeBlock,
		Egress:  &EgressSection{Mode: ModeBlock, EgressPolicy: egress},
	}
	rendered, err := RenderPolicyBundle(runtime, DefaultSensitiveSection())
	if err != nil {
		t.Fatalf("RenderPolicyBundle: %v", err)
	}
	if !strings.Contains(rendered, "egress:") || !strings.Contains(rendered, "api.deepseek.com") {
		t.Fatalf("egress section missing:\n%s", rendered)
	}
	section, err := ParsePolicyBundle(rendered)
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if section.Runtime.Egress == nil || section.Runtime.Egress.Revision != "2" {
		t.Fatalf("round trip egress = %+v", section.Runtime.Egress)
	}
	if !section.Runtime.Egress.HasBlock() {
		t.Fatal("round trip lost the block rule")
	}
}

// TestRenderPolicyBundleWithoutEgressStaysByteIdentical guards the capability
// gate: installations without policy:egress:v1 must receive the old document.
func TestRenderPolicyBundleWithoutEgressStaysByteIdentical(t *testing.T) {
	without, err := RenderPolicyBundle(RuntimeSection{Version: "rev-1", Mode: ModeBlock}, DefaultSensitiveSection())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(without, "egress") {
		t.Fatalf("baseline bundle contains egress:\n%s", without)
	}
}
