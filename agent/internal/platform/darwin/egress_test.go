//go:build darwin

package darwin

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestRenderPFRulesDeterministicOutput(t *testing.T) {
	rules := []EgressRule{
		{CIDR: "127.0.0.0/8", Protocol: "any", Action: "allow", Comment: "axivow:loopback"},
		{CIDR: "::1/128", IPv6: true, Protocol: "any", Action: "allow", Comment: "axivow:loopback"},
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny", Comment: "deny web"},
		{CIDR: "198.51.100.0/24", Port: 53, Protocol: "any", Action: "deny"},
		{CIDR: "192.0.2.10/32", Port: 0, Protocol: "udp", Action: "allow"},
		{Protocol: "any", Action: "deny", Comment: "axivow:default-deny"},
	}
	want := strings.Join([]string{
		"# axivow-egress-v1",
		"pass quick inet from any to 127.0.0.0/8 # axivow:loopback",
		"pass quick inet6 from any to ::1/128 # axivow:loopback",
		"block drop quick inet proto tcp from any to 203.0.113.0/24 port 443 # deny web",
		"block drop quick inet proto tcp from any to 198.51.100.0/24 port 53",
		"block drop quick inet proto udp from any to 198.51.100.0/24 port 53",
		"pass quick inet proto udp from any to 192.0.2.10/32",
		"block drop quick # axivow:default-deny",
		"",
	}, "\n")
	if got := RenderPFRules(rules); got != want {
		t.Fatalf("pf 规则渲染不匹配:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPFCommandArgs(t *testing.T) {
	if got := strings.Join(PFLoadArgs("com.apple/axivow-egress", "/tmp/rules"), " "); got != "-a com.apple/axivow-egress -f /tmp/rules" {
		t.Errorf("PFLoadArgs = %q", got)
	}
	if got := strings.Join(PFListArgs("a/b"), " "); got != "-a a/b -sr" {
		t.Errorf("PFListArgs = %q", got)
	}
	if got := strings.Join(PFFlushArgs("a/b"), " "); got != "-a a/b -F rules" {
		t.Errorf("PFFlushArgs = %q", got)
	}
	if got := strings.Join(PFEnableArgs(), " "); got != "-E" {
		t.Errorf("PFEnableArgs = %q", got)
	}
}

func TestApplyEgressRequiresRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("以 root 运行，跳过非 root 失败路径（不修改本机防火墙）")
	}
	err := ApplyEgress(context.Background(), "com.apple/axivow-egress-test", []EgressRule{{
		CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny",
	}})
	if !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("非 root 应返回 ErrPermissionDenied，实际: %v", err)
	}
	if err := FlushEgress(context.Background(), "com.apple/axivow-egress-test"); !errors.Is(err, platform.ErrPermissionDenied) {
		t.Fatalf("非 root FlushEgress 应返回 ErrPermissionDenied，实际: %v", err)
	}
}

func TestDefaultAnchorStaysUnderComApple(t *testing.T) {
	// stock /etc/pf.conf 只引用 com.apple/*；顶层 com.axivow anchor 不会被评估。
	if !strings.HasPrefix(DefaultEgressAnchor, "com.apple/") {
		t.Fatalf("默认 anchor 必须位于 com.apple 命名空间下，实际 %q", DefaultEgressAnchor)
	}
}
