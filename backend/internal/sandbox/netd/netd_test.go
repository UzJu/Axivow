package netd

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestApplyBuildsDefaultDropRules(t *testing.T) {
	var calls [][]string
	e := &Enforcer{run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return nil, nil
	}}
	if err := e.Apply(context.Background(), 42, net.ParseIP("10.0.5.2"), 8080); err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	for _, call := range calls {
		joined.WriteString(strings.Join(call, " "))
		joined.WriteString("\n")
	}
	out := joined.String()
	for _, want := range []string{
		"--net=/proc/42/ns/net",
		"policy drop",
		"oifname lo accept",
		"127.0.0.11 udp dport 53 accept",
		"10.0.5.2 tcp dport 8080 accept",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少 %q:\n%s", want, out)
		}
	}
}

func TestApplyRejectsInvalidGateway(t *testing.T) {
	e := New()
	if err := e.Apply(context.Background(), 1, nil, 8080); err == nil {
		t.Fatal("空网关必须拒绝")
	}
	if err := e.Apply(context.Background(), 0, net.ParseIP("10.0.5.2"), 8080); err == nil {
		t.Fatal("无效 PID 必须拒绝")
	}
}
