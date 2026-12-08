package runtime

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/egress"
)

// TestPolicyBundleCarriesEgress verifies the full wire path: a backend-rendered
// bundle with spec.runtime.egress is parsed, normalized and clamped by the
// agent, and still produces the intended decisions.
func TestPolicyBundleCarriesEgress(t *testing.T) {
	doc := `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-3
    mode: block
    egress:
      revision: "3"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: deny-relay
          action: block
          hosts: ["*.relay.example.com", "api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: observe
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`
	bundle, err := ParsePolicyBundle([]byte(doc), "v1")
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Egress == nil {
		t.Fatal("egress section missing")
	}
	if bundle.Runtime.Egress.Revision != "3" {
		t.Fatalf("revision = %q", bundle.Runtime.Egress.Revision)
	}
	if d := bundle.Runtime.Egress.Decide("eu.relay.example.com", "codex"); d.Expectation != egress.ActionBlock {
		t.Fatalf("wildcard decision = %+v", d)
	}
	if d := bundle.Runtime.Egress.Decide("allowed.example.com", "codex"); d.Expectation != egress.ActionAllow {
		t.Fatalf("default decision = %+v", d)
	}
}

// TestPolicyBundleClampsEgressInObserveMode ensures an observe runtime mode
// removes every block action even if the wire document still contains one.
func TestPolicyBundleClampsEgressInObserveMode(t *testing.T) {
	doc := strings.Replace(
		`apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: deny-relay
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement: {config: off, dns: enforce, ip_rules: off, proxy: off, fail_mode: hold}
  sensitive:
    version: none
    mode: observe
`, "mode: block", "mode: observe", 1)
	bundle, err := ParsePolicyBundle([]byte(doc), "v2")
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Egress == nil || bundle.Runtime.Egress.HasBlock() {
		t.Fatal("observe mode must clamp block actions")
	}
}

// TestPolicyBundleWithoutEgressKeepsLegacyBehavior ensures an old bundle still
// parses and contains no egress policy.
func TestPolicyBundleWithoutEgressKeepsLegacyBehavior(t *testing.T) {
	doc := `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
  sensitive:
    version: none
    mode: observe
`
	bundle, err := ParsePolicyBundle([]byte(doc), "v1")
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Egress != nil {
		t.Fatal("legacy bundle must not invent an egress policy")
	}
}

// TestPolicyBundleCarriesEgressNotice verifies the console-configured notice
// reaches the agent and renders with the matched rule and address.
func TestPolicyBundleCarriesEgressNotice(t *testing.T) {
	doc := `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-4
    mode: block
    egress:
      revision: "4"
      default_action: allow
      unknown_class_action: observe
      notice:
        blocked: "企业策略拦截：{address}（{rule}）。"
      rules:
        - id: deny-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement: {config: off, dns: enforce, ip_rules: off, proxy: off, fail_mode: hold}
  sensitive:
    version: none
    mode: observe
`
	bundle, err := ParsePolicyBundle([]byte(doc), "v1")
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Egress == nil || bundle.Runtime.Egress.Notice == nil {
		t.Fatal("notice missing from parsed bundle")
	}
	got := bundle.Runtime.Egress.RenderBlockedNotice("api.deepseek.com", 443, "deny-deepseek")
	if got != "企业策略拦截：api.deepseek.com:443（规则 deny-deepseek）。" {
		t.Fatalf("rendered notice = %q", got)
	}
}
