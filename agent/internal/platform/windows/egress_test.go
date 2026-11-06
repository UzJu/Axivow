//go:build windows

package windows

import (
	"strings"
	"testing"
)

func TestBuildAddRulesExpandsAnyProtocolPort(t *testing.T) {
	commands, err := BuildAddRules("Axivow Egress", "AxivowEgress", []EgressRule{
		{CIDR: "203.0.113.0/24", Port: 443, Protocol: "any", Action: "deny"},
		{CIDR: "127.0.0.0/8", Protocol: "any", Action: "allow"},
		{Protocol: "any", Action: "deny", Comment: "axivow:default-deny"},
	})
	if err != nil {
		t.Fatalf("BuildAddRules: %v", err)
	}
	if len(commands) != 4 {
		t.Fatalf("规则数量 = %d，期望 4（any+端口展开为 tcp/udp）", len(commands))
	}
	want := []string{
		"advfirewall firewall add rule name=AxivowEgress-1 dir=out action=block protocol=tcp remoteip=203.0.113.0/24 remoteport=443 group=Axivow Egress enable=yes profile=any",
		"advfirewall firewall add rule name=AxivowEgress-2 dir=out action=block protocol=udp remoteip=203.0.113.0/24 remoteport=443 group=Axivow Egress enable=yes profile=any",
		"advfirewall firewall add rule name=AxivowEgress-3 dir=out action=allow protocol=any remoteip=127.0.0.0/8 group=Axivow Egress enable=yes profile=any",
		"advfirewall firewall add rule name=AxivowEgress-4 dir=out action=block protocol=any remoteip=any group=Axivow Egress enable=yes profile=any",
	}
	for i, command := range commands {
		if got := strings.Join(command.Args, " "); got != want[i] {
			t.Errorf("命令 %d:\n got: %s\nwant: %s", i, got, want[i])
		}
	}
}

func TestDeleteRulesCommand(t *testing.T) {
	command := DeleteRulesCommand("Axivow Egress")
	want := "advfirewall firewall delete rule name=all dir=out group=Axivow Egress"
	if got := strings.Join(command.Args, " "); got != want {
		t.Fatalf("删除命令 = %q，期望 %q", got, want)
	}
}

func TestValidNameRejectsUnsafeValues(t *testing.T) {
	for _, name := range []string{"", " ", "bad\" name", "name; calc", "new\nline"} {
		if ValidName(name) {
			t.Errorf("非法名称 %q 应被拒绝", name)
		}
	}
	if !ValidName("Axivow Egress") {
		t.Error("合法组名被拒绝")
	}
}
