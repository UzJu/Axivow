//go:build linux

package linux

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestRenderNFTMultiChain(t *testing.T) {
	got, err := RenderNFTMultiChain("axivow_egress", []Chain{
		{Name: "yaml_out", Rules: []EgressRule{
			{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny", Comment: "yaml-deny"},
		}},
		{Name: "model_out", Rules: []EgressRule{
			{CIDR: "198.51.100.0/24", Port: 443, Protocol: "tcp", Action: "deny", Comment: "model-deny"},
		}},
	})
	if err != nil {
		t.Fatalf("RenderNFTMultiChain: %v", err)
	}
	if strings.Count(got, "add table inet axivow_egress") != 1 {
		t.Fatalf("同一事务只能有一次 add table:\n%s", got)
	}
	for _, want := range []string{
		"chain yaml_out {",
		"chain model_out {",
		"ip daddr 203.0.113.0/24 meta l4proto tcp tcp dport 443 drop # yaml-deny",
		"ip daddr 198.51.100.0/24 meta l4proto tcp tcp dport 443 drop # model-deny",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("多链规则缺少 %q:\n%s", want, got)
		}
	}
}

func TestRenderNFTMultiChainRejectsDuplicateOrUnsafeChain(t *testing.T) {
	if _, err := RenderNFTMultiChain("axivow_egress", []Chain{{Name: "x; flush ruleset"}}); err == nil {
		t.Fatal("非法链名必须被拒绝")
	}
	if _, err := RenderNFTMultiChain("axivow_egress", []Chain{{Name: "yaml_out"}, {Name: "yaml_out"}}); err == nil {
		t.Fatal("重复链名必须被拒绝")
	}
}

func TestRenderNFTChainLeavesOtherChainsAlone(t *testing.T) {
	got, err := RenderNFTChain("axivow_egress", Chain{Name: "yaml_out", Rules: []EgressRule{
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny", Comment: "yaml-deny"},
	}})
	if err != nil {
		t.Fatalf("RenderNFTChain: %v", err)
	}
	for _, want := range []string{
		"add table inet axivow_egress",
		"add chain inet axivow_egress yaml_out",
		"flush chain inet axivow_egress yaml_out",
		"add rule inet axivow_egress yaml_out ip daddr 203.0.113.0/24 meta l4proto tcp tcp dport 443 drop # yaml-deny",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("单链渲染缺少 %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "delete table") || strings.Contains(got, "delete chain") {
		t.Fatalf("增量应用不得删除表或其他链:\n%s", got)
	}
}

func TestRenderNFTRulesDeterministicOutput(t *testing.T) {
	rules := []EgressRule{
		{CIDR: "127.0.0.0/8", Protocol: "any", Action: "allow", Comment: "axivow:loopback"},
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny", Comment: "deny web"},
		{CIDR: "198.51.100.0/24", Port: 53, Protocol: "any", Action: "allow"},
		{CIDR: "::1/128", IPv6: true, Protocol: "udp", Action: "allow"},
		{Protocol: "any", Action: "deny", Comment: "axivow:default-deny"},
	}
	got, err := RenderNFTRules("axivow_egress", rules)
	if err != nil {
		t.Fatalf("RenderNFTRules: %v", err)
	}
	want := strings.Join([]string{
		"#!/usr/sbin/nft -f",
		"# axivow-egress-v1",
		"add table inet axivow_egress",
		"delete table inet axivow_egress",
		"table inet axivow_egress {",
		"\tchain output {",
		"\t\ttype filter hook output priority 0; policy accept;",
		"\t\tip daddr 127.0.0.0/8 accept # axivow:loopback",
		"\t\tip daddr 203.0.113.0/24 meta l4proto tcp tcp dport 443 drop # deny web",
		"\t\tip daddr 198.51.100.0/24 meta l4proto tcp tcp dport 53 accept",
		"\t\tip daddr 198.51.100.0/24 meta l4proto udp udp dport 53 accept",
		"\t\tip6 daddr ::1/128 meta l4proto udp accept",
		"\t\tdrop # axivow:default-deny",
		"\t}",
		"}",
		"",
	}, "\n")
	if got != want {
		t.Fatalf("nft 规则渲染不匹配:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderNFTRulesRejectsUnsafeTableName(t *testing.T) {
	if _, err := RenderNFTRules("x; flush ruleset", nil); err == nil {
		t.Fatal("非法表名必须被拒绝")
	}
}

func TestNFTCommandArgs(t *testing.T) {
	if got := strings.Join(NFTApplyArgs("/tmp/r.nft"), " "); got != "-f /tmp/r.nft" {
		t.Errorf("NFTApplyArgs = %q", got)
	}
	if got := strings.Join(NFTDeleteArgs("axivow_egress"), " "); got != "delete table inet axivow_egress" {
		t.Errorf("NFTDeleteArgs = %q", got)
	}
	if got := strings.Join(NFTListArgs("axivow_egress"), " "); got != "list table inet axivow_egress" {
		t.Errorf("NFTListArgs = %q", got)
	}
}

func TestApplyEgressRequiresRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("以 root 运行，跳过非 root 失败路径（不修改本机防火墙）")
	}
	err := ApplyEgress(context.Background(), "axivow_egress_test", []EgressRule{{
		CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny",
	}})
	if !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("非 root 应返回 ErrPermissionDenied，实际: %v", err)
	}
	if err := DeleteEgress(context.Background(), "axivow_egress_test"); !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("非 root DeleteEgress 应返回 ErrPermissionDenied，实际: %v", err)
	}
}
