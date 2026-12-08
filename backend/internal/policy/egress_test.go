package policy

import (
	"strings"
	"testing"
)

const validEgressYAML = `apiVersion: axivow/v1
kind: EgressPolicy
spec:
  revision: "3"
  default_action: allow
  unknown_class_action: observe
  rules:
    - id: deny-relays
      action: block
      hosts: ["api.deepseek.com", "*.relay.example.com"]
      ports: [443]
      address_classes: [relay]
      products: [claudecode]
      reason: unapproved relay
  enforcement:
    config: enforce
    dns: enforce
    ip_rules: enforce
    proxy: observe
    fail_mode: hold
`

func TestParseEgressPolicy(t *testing.T) {
	p, err := ParseEgressPolicy(validEgressYAML)
	if err != nil {
		t.Fatalf("ParseEgressPolicy: %v", err)
	}
	if p.Revision != "3" || len(p.Rules) != 1 || p.Rules[0].Hosts[0] != "api.deepseek.com" {
		t.Fatalf("unexpected policy: %+v", p)
	}
	if !p.HasBlock() {
		t.Fatal("policy with a block rule must report HasBlock")
	}
}

// 层级 observe 已从模型中移除：旧修订必须仍可解析，但统一归并为 off。
func TestLegacyLayerObserveNormalizesToOff(t *testing.T) {
	p, err := ParseEgressPolicy(validEgressYAML)
	if err != nil {
		t.Fatalf("旧修订的层级 observe 必须仍可解析: %v", err)
	}
	if p.Enforcement.Proxy != EgressOff {
		t.Fatalf("proxy = %q，期望 observe 归并为 off", p.Enforcement.Proxy)
	}
	if p.Enforcement.DNS != EgressEnforce {
		t.Fatalf("dns = %q，未规范化的层不应被改写", p.Enforcement.DNS)
	}
}

func TestLayerObserveRejectedWithoutNormalize(t *testing.T) {
	p := DefaultEgressPolicy()
	p.Enforcement.Proxy = EgressObserve
	if err := p.Validate(); err == nil {
		t.Fatal("层级 observe 已移除，未规范化的文档必须校验失败")
	}
}

func TestParseEgressPolicyRejectsUnknownField(t *testing.T) {
	bad := strings.Replace(validEgressYAML, "  revision: \"3\"", "  revision: \"3\"\n  bogus: true", 1)
	if _, err := ParseEgressPolicy(bad); err == nil {
		t.Fatal("unknown field must be rejected")
	}
}

func TestEgressRuleRejectsURLHost(t *testing.T) {
	p := DefaultEgressPolicy()
	p.Rules = []EgressRuleSpec{{
		ID: "r1", Action: EgressActionBlock, Hosts: []string{"https://api.example.com/v1"},
	}}
	if err := p.Validate(); err == nil {
		t.Fatal("URL host must be rejected")
	}
}

func TestEgressRuleRejectsPortInHost(t *testing.T) {
	p := DefaultEgressPolicy()
	p.Rules = []EgressRuleSpec{{
		ID: "r1", Action: EgressActionBlock, Hosts: []string{"api.example.com:443"},
	}}
	if err := p.Validate(); err == nil {
		t.Fatal("host with port must be rejected")
	}
}

func TestEgressWildcardOnlyLeading(t *testing.T) {
	p := DefaultEgressPolicy()
	p.Rules = []EgressRuleSpec{{
		ID: "r1", Action: EgressActionBlock, Hosts: []string{"api.*.example.com"},
	}}
	if err := p.Validate(); err == nil {
		t.Fatal("non-leading wildcard must be rejected")
	}
}

func TestEgressClampObserve(t *testing.T) {
	p, err := ParseEgressPolicy(validEgressYAML)
	if err != nil {
		t.Fatal(err)
	}
	clamped := p.Clamp(ModeObserve)
	if clamped.HasBlock() {
		t.Fatal("observe clamp must remove every block action")
	}
	if clamped.Rules[0].Action != EgressActionObserve {
		t.Fatalf("rule action = %q", clamped.Rules[0].Action)
	}
}

func TestEgressClampBlockKeepsRules(t *testing.T) {
	p, err := ParseEgressPolicy(validEgressYAML)
	if err != nil {
		t.Fatal(err)
	}
	kept := p.Clamp(ModeBlock)
	if !kept.HasBlock() || kept.Rules[0].Action != EgressActionBlock {
		t.Fatal("block mode must keep block actions")
	}
}

func TestEgressNormalizeDeterministic(t *testing.T) {
	p := DefaultEgressPolicy()
	p.Rules = []EgressRuleSpec{
		{ID: "b", Action: EgressActionBlock, Hosts: []string{"API.Example.com.", "api.example.com"}},
		{ID: "a", Action: EgressActionObserve, Hosts: []string{"z.example.com"}},
	}
	n := p.Normalize()
	if len(n.Rules[1].Hosts) != 1 || n.Rules[1].Hosts[0] != "api.example.com" {
		t.Fatalf("hosts not normalized: %+v", n.Rules[1].Hosts)
	}
	if n.Rules[0].ID != "a" || n.Rules[1].ID != "b" {
		t.Fatalf("rules not sorted: %+v", n.Rules)
	}
	if len(n.Rules[1].Ports) != 2 || n.Rules[1].Ports[0] != 80 {
		t.Fatalf("default ports not applied: %+v", n.Rules[1].Ports)
	}
}

func TestRenderEgressPolicyRoundTrip(t *testing.T) {
	p, err := ParseEgressPolicy(validEgressYAML)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := RenderEgressPolicy(p.Normalize())
	if err != nil {
		t.Fatalf("RenderEgressPolicy: %v", err)
	}
	again, err := ParseEgressPolicy(rendered)
	if err != nil {
		t.Fatalf("re-parse rendered policy: %v\n%s", err, rendered)
	}
	if again.Revision != p.Revision || len(again.Rules) != len(p.Rules) {
		t.Fatalf("round trip changed policy: %+v", again)
	}
	if !strings.Contains(rendered, "kind: EgressPolicy") {
		t.Fatalf("rendered document missing kind:\n%s", rendered)
	}
}

func TestEgressDefaultBlockRequiresUnknownBlock(t *testing.T) {
	p := DefaultEgressPolicy()
	p.DefaultAction = EgressActionBlock
	p.UnknownClassAction = EgressActionAllow
	if err := p.Validate(); err == nil {
		t.Fatal("default_action=block with unknown_class_action=allow must be rejected")
	}
}

func TestEgressEnforcementValidation(t *testing.T) {
	p := DefaultEgressPolicy()
	p.Enforcement.FailMode = "maybe"
	if err := p.Validate(); err == nil {
		t.Fatal("invalid fail_mode must be rejected")
	}
	p = DefaultEgressPolicy()
	p.Enforcement.DNS = "sometimes"
	if err := p.Validate(); err == nil {
		t.Fatal("invalid layer mode must be rejected")
	}
}

func TestEgressRuleEndpointsNormalizeAndRoundTrip(t *testing.T) {
	doc := DefaultEgressPolicy()
	doc.Rules = []EgressRuleSpec{{
		ID:        "block-two-endpoints",
		Action:    EgressActionBlock,
		Hosts:     []string{"API.Example.com"},
		Ports:     []int{443},
		Endpoints: []string{"inst-2", " inst-1 ", "inst-2"},
	}}
	doc = doc.Normalize()
	endpoints := doc.Rules[0].Endpoints
	if len(endpoints) != 2 || endpoints[0] != "inst-1" || endpoints[1] != "inst-2" {
		t.Fatalf("endpoints normalize = %v，期望去重排序后的两个安装 ID", endpoints)
	}
	if err := doc.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	rendered, err := RenderEgressPolicy(doc)
	if err != nil {
		t.Fatalf("RenderEgressPolicy: %v", err)
	}
	if !strings.Contains(rendered, "endpoints:") {
		t.Fatalf("渲染结果缺少 endpoints:\n%s", rendered)
	}
	parsed, err := ParseEgressPolicy(rendered)
	if err != nil {
		t.Fatalf("ParseEgressPolicy: %v", err)
	}
	if len(parsed.Rules[0].Endpoints) != 2 {
		t.Fatalf("往返后 endpoints = %v", parsed.Rules[0].Endpoints)
	}

	bad := DefaultEgressPolicy()
	bad.Rules = []EgressRuleSpec{{
		ID: "bad-endpoint", Action: EgressActionBlock,
		Hosts: []string{"api.example.com"}, Ports: []int{443},
		Endpoints: []string{"bad id"},
	}}
	if err := bad.Validate(); err == nil {
		t.Fatal("包含空格的 endpoint 必须被拒绝")
	}
}

func TestEgressNoticeRoundTrip(t *testing.T) {
	doc := DefaultEgressPolicy()
	doc.Revision = "4"
	doc.Notice = &EgressNotice{Blocked: "已被企业策略拦截：{address}（{rule}）。请联系安全团队。"}
	doc = doc.Normalize()
	if err := doc.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	rendered, err := RenderEgressPolicy(doc)
	if err != nil {
		t.Fatalf("RenderEgressPolicy: %v", err)
	}
	if !strings.Contains(rendered, "notice:") || !strings.Contains(rendered, "blocked:") {
		t.Fatalf("渲染结果缺少 notice:\n%s", rendered)
	}
	parsed, err := ParseEgressPolicy(rendered)
	if err != nil {
		t.Fatalf("ParseEgressPolicy: %v", err)
	}
	if parsed.Notice == nil || parsed.Notice.Blocked != doc.Notice.Blocked {
		t.Fatalf("往返后 notice = %+v", parsed.Notice)
	}
}

func TestEgressNoticeEmptyNormalizesToNil(t *testing.T) {
	doc := DefaultEgressPolicy()
	doc.Notice = &EgressNotice{Blocked: "   "}
	doc = doc.Normalize()
	if doc.Notice != nil {
		t.Fatalf("空白文案应被丢弃，得到 %+v", doc.Notice)
	}
	rendered, err := RenderEgressPolicy(doc)
	if err != nil {
		t.Fatalf("RenderEgressPolicy: %v", err)
	}
	if strings.Contains(rendered, "notice:") {
		t.Fatalf("空文案不应出现在文档中:\n%s", rendered)
	}
}

func TestEgressNoticeValidation(t *testing.T) {
	cases := []string{
		"包含未知占位符 {domain}",
		"缺少结束括号 {host",
		"多余结束括号 }",
		"包含换行\n的文案",
	}
	for _, text := range cases {
		doc := DefaultEgressPolicy()
		doc.Notice = &EgressNotice{Blocked: text}
		if err := doc.Validate(); err == nil {
			t.Fatalf("模板 %q 应被拒绝", text)
		}
	}

	doc := DefaultEgressPolicy()
	doc.Notice = &EgressNotice{Blocked: strings.Repeat("长", MaxEgressNoticeLength+1)}
	if err := doc.Validate(); err == nil {
		t.Fatal("超长文案应被拒绝")
	}

	doc = DefaultEgressPolicy()
	doc.Notice = &EgressNotice{Blocked: "拦截 {address}（{rule}）；host={host} port={port}"}
	if err := doc.Validate(); err != nil {
		t.Fatalf("合法模板被拒绝: %v", err)
	}
}
