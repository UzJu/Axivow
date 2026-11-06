package egress

import (
	"strings"
	"testing"
)

func TestValidateSpecAcceptsValidRules(t *testing.T) {
	spec := Spec{
		Enabled:       true,
		DefaultAction: "deny",
		Rules: []Rule{
			{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny", Comment: "test"},
			{CIDR: "198.51.100.7", Port: 0, Protocol: "any", Action: "allow"},
			{CIDR: "2001:db8::/32", Port: 53, Protocol: "udp", Action: "allow"},
		},
	}
	if err := ValidateSpec(spec); err != nil {
		t.Fatalf("ValidateSpec: %v", err)
	}
}

func TestValidateSpecRejectsDomainAsUnsupported(t *testing.T) {
	spec := Spec{Enabled: true, DefaultAction: "allow", Rules: []Rule{
		{CIDR: "api.example.com", Port: 443, Protocol: "tcp", Action: "deny"},
	}}
	err := ValidateSpec(spec)
	if err == nil || !strings.Contains(err.Error(), "不支持域名") {
		t.Fatalf("域名规则必须被明确拒绝为 unsupported，实际: %v", err)
	}
}

func TestValidateSpecRejectsInvalidFields(t *testing.T) {
	base := func(rule Rule) Spec {
		return Spec{Enabled: true, DefaultAction: "allow", Rules: []Rule{rule}}
	}
	cases := map[string]Spec{
		"invalid cidr":       base(Rule{CIDR: "10.0.0.0/33", Port: 80, Protocol: "tcp", Action: "deny"}),
		"invalid port":       base(Rule{CIDR: "10.0.0.0/8", Port: 70000, Protocol: "tcp", Action: "deny"}),
		"negative port":      base(Rule{CIDR: "10.0.0.0/8", Port: -1, Protocol: "tcp", Action: "deny"}),
		"invalid protocol":   base(Rule{CIDR: "10.0.0.0/8", Port: 80, Protocol: "icmp", Action: "deny"}),
		"empty protocol":     base(Rule{CIDR: "10.0.0.0/8", Port: 80, Action: "deny"}),
		"invalid action":     base(Rule{CIDR: "10.0.0.0/8", Port: 80, Protocol: "tcp", Action: "block"}),
		"empty cidr":         base(Rule{Port: 80, Protocol: "tcp", Action: "deny"}),
		"comment newline":    base(Rule{CIDR: "10.0.0.0/8", Port: 80, Protocol: "tcp", Action: "deny", Comment: "a\nb"}),
		"default action err": {Enabled: true, DefaultAction: "block"},
	}
	for name, spec := range cases {
		if err := ValidateSpec(spec); err == nil {
			t.Errorf("%s: 期望校验失败", name)
		}
	}
}

func TestValidateSpecRequiresDefaultActionWhenEnabled(t *testing.T) {
	if err := ValidateSpec(Spec{Enabled: true}); err == nil || !strings.Contains(err.Error(), "default_action") {
		t.Fatalf("enabled=true 时缺少 default_action 必须失败，实际: %v", err)
	}
	if err := ValidateSpec(Spec{Enabled: false}); err != nil {
		t.Fatalf("禁用状态允许空 default_action: %v", err)
	}
}

func TestValidateSpecRejectsTooManyRules(t *testing.T) {
	rules := make([]Rule, MaxRules+1)
	for i := range rules {
		rules[i] = Rule{CIDR: "10.0.0.0/8", Port: 1, Protocol: "tcp", Action: "deny"}
	}
	err := ValidateSpec(Spec{Enabled: true, DefaultAction: "allow", Rules: rules})
	if err == nil || !strings.Contains(err.Error(), "256") {
		t.Fatalf("超过 %d 条规则必须失败，实际: %v", MaxRules, err)
	}
}

func TestCompileOrderingDenyFirstProtectedBeforeAll(t *testing.T) {
	spec := Spec{Enabled: true, DefaultAction: "deny", Rules: []Rule{
		{CIDR: "192.0.2.0/24", Port: 443, Protocol: "tcp", Action: "allow"},
		{CIDR: "198.51.100.0/24", Port: 80, Protocol: "tcp", Action: "deny"},
	}}
	protected := []ProtectedEndpoint{{CIDR: "192.168.1.253", Port: 9443, Protocol: "tcp", Comment: "backend"}}
	plan, err := Compile(spec, protected)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if plan.DefaultAction != ActionDeny {
		t.Fatalf("default action = %q", plan.DefaultAction)
	}
	var sawLoopback, sawProtected, sawDeny, sawAllow, sawDefaultDeny bool
	lastDeny, firstAllow := -1, -1
	for i, rule := range plan.Rules {
		switch {
		case rule.Comment == LoopbackComment:
			sawLoopback = true
		case rule.Comment == "backend":
			sawProtected = true
		case rule.Comment == DefaultDenyComment:
			sawDefaultDeny = true
			if rule.Network != nil {
				t.Errorf("默认拒绝规则应为任意地址族（Network=nil）")
			}
			if i != len(plan.Rules)-1 {
				t.Errorf("默认拒绝必须是最后一条规则")
			}
		case rule.Action == ActionDeny:
			sawDeny = true
			lastDeny = i
		case rule.Action == ActionAllow:
			sawAllow = true
			if firstAllow == -1 {
				firstAllow = i
			}
		}
	}
	if !sawLoopback || !sawProtected || !sawDeny || !sawAllow || !sawDefaultDeny {
		t.Fatalf("计划缺少规则: loopback=%v protected=%v deny=%v allow=%v defaultDeny=%v",
			sawLoopback, sawProtected, sawDeny, sawAllow, sawDefaultDeny)
	}
	if lastDeny > firstAllow {
		t.Errorf("拒绝规则必须排在允许规则之前: lastDeny=%d firstAllow=%d", lastDeny, firstAllow)
	}
	if !plan.Rules[0].Network.IP.IsLoopback() {
		t.Errorf("保护规则必须最先匹配，首条 = %v", plan.Rules[0].Network)
	}
}

func TestCompileDefaultAllowHasNoDefaultDeny(t *testing.T) {
	spec := Spec{Enabled: true, DefaultAction: "allow", Rules: []Rule{
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny"},
	}}
	plan, err := Compile(spec, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	for _, rule := range plan.Rules {
		if rule.Comment == DefaultDenyComment {
			t.Fatalf("default_action=allow 不应生成默认拒绝")
		}
	}
}

func TestCompileDisabledReturnsEmptyPlan(t *testing.T) {
	plan, err := Compile(Spec{Enabled: false}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(plan.Rules) != 0 {
		t.Fatalf("禁用状态不应生成规则，实际 %d 条", len(plan.Rules))
	}
	if plan.DefaultAction != ActionAllow {
		t.Fatalf("默认动作 = %q", plan.DefaultAction)
	}
}

func TestCompileIsDeterministicAcrossInputOrder(t *testing.T) {
	rulesA := []Rule{
		{CIDR: "192.0.2.0/24", Port: 443, Protocol: "tcp", Action: "allow", Comment: "a"},
		{CIDR: "198.51.100.0/24", Port: 80, Protocol: "tcp", Action: "deny", Comment: "b"},
		{CIDR: "2001:db8::/32", Port: 53, Protocol: "udp", Action: "deny", Comment: "c"},
	}
	rulesB := []Rule{rulesA[2], rulesA[0], rulesA[1]}
	planA, err := Compile(Spec{Enabled: true, DefaultAction: "deny", Rules: rulesA}, nil)
	if err != nil {
		t.Fatalf("Compile A: %v", err)
	}
	planB, err := Compile(Spec{Enabled: true, DefaultAction: "deny", Rules: rulesB}, nil)
	if err != nil {
		t.Fatalf("Compile B: %v", err)
	}
	if len(planA.Rules) != len(planB.Rules) {
		t.Fatalf("规则数量不同: %d vs %d", len(planA.Rules), len(planB.Rules))
	}
	for i := range planA.Rules {
		if ruleKey(planA.Rules[i]) != ruleKey(planB.Rules[i]) {
			t.Fatalf("规则 %d 不确定: %s vs %s", i, ruleKey(planA.Rules[i]), ruleKey(planB.Rules[i]))
		}
	}
}

func TestCompileDeduplicatesProtectedEndpoints(t *testing.T) {
	spec := Spec{Enabled: true, DefaultAction: "allow"}
	protected := []ProtectedEndpoint{
		{CIDR: "192.168.1.253", Port: 9443, Protocol: "tcp"},
		{CIDR: "192.168.1.253/32", Port: 9443, Protocol: "tcp"},
	}
	plan, err := Compile(spec, protected)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	count := 0
	for _, rule := range plan.Rules {
		if rule.Network != nil && rule.Network.String() == "192.168.1.253/32" && rule.Port == 9443 {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("重复的保护端点应去重，实际 %d 条", count)
	}
}

func TestCompileRejectsInvalidProtectedEndpoint(t *testing.T) {
	spec := Spec{Enabled: true, DefaultAction: "deny"}
	if _, err := Compile(spec, []ProtectedEndpoint{{CIDR: "backend.example.com", Port: 443}}); err == nil {
		t.Fatal("受保护端点也必须只接受 IP/CIDR")
	}
}
