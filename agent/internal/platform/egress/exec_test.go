package egress

import (
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestValidateChainsRejectsDuplicateAndUnsafeNames(t *testing.T) {
	if err := validateChains([]Chain{{Name: "yaml_out"}, {Name: "yaml_out"}}); err == nil {
		t.Fatal("重复链名必须被拒绝")
	}
	if err := validateChains([]Chain{{Name: "x; flush ruleset"}}); err == nil {
		t.Fatal("非法链名必须被拒绝")
	}
	if err := validateChains([]Chain{{Name: ChainYAML}, {Name: ChainModel}}); err != nil {
		t.Fatalf("合法链名被拒绝: %v", err)
	}
}

func TestRuleFieldsDefaultDenyHasNoNetwork(t *testing.T) {
	cidr, ipv6, port, protocol, action, _ := ruleFields(CompiledRule{Action: ActionDeny, Protocol: ProtocolAny})
	if cidr != "" || ipv6 || port != 0 || protocol != "any" || action != "deny" {
		t.Fatalf("默认拒绝字段错误: %q %v %d %q %q", cidr, ipv6, port, protocol, action)
	}
	_, network, _ := net.ParseCIDR("203.0.113.0/24")
	cidr, ipv6, port, protocol, action, _ = ruleFields(CompiledRule{
		Network: network, Port: 443, Protocol: ProtocolTCP, Action: ActionAllow,
	})
	if cidr != "203.0.113.0/24" || ipv6 || port != 443 || protocol != "tcp" || action != "allow" {
		t.Fatalf("CIDR 规则字段错误: %q %v %d %q %q", cidr, ipv6, port, protocol, action)
	}
}

func TestFlatRulesCountsAllChains(t *testing.T) {
	chains := []Chain{
		{Name: ChainYAML, Rules: []CompiledRule{{Action: ActionDeny}, {Action: ActionAllow}}},
		{Name: ChainModel, Rules: []CompiledRule{{Action: ActionDeny}}},
	}
	if got := len(flatRules(chains)); got != 3 {
		t.Fatalf("flatRules = %d，期望 3", got)
	}
}

// TestValidateChainForWindowsRejectsDefaultDenyBeforeAnyChange 断言 Windows 在
// 删除旧规则前就能拒绝不可表达的 default-deny（fail-safe，而不是 fail-open）。
func TestValidateChainForWindowsRejectsDefaultDenyBeforeAnyChange(t *testing.T) {
	err := ValidateChainForWindows(Chain{
		Name: ChainYAML,
		Rules: []CompiledRule{
			{Action: ActionDeny, Protocol: ProtocolAny, Comment: DefaultDenyComment},
		},
	})
	if !errors.Is(err, platform.ErrUnsupported) {
		t.Fatalf("default-deny 必须返回 ErrUnsupported，实际 %v", err)
	}
	if err := ValidateChainForWindows(Chain{Name: ChainModel, Rules: []CompiledRule{{
		Network: mustNetworkForTest(t), Port: 443, Protocol: ProtocolTCP, Action: ActionDeny,
	}}}); err != nil {
		t.Fatalf("显式 deny 规则应通过校验: %v", err)
	}
}

func mustNetworkForTest(t *testing.T) *net.IPNet {
	t.Helper()
	_, network, err := net.ParseCIDR("198.51.100.0/24")
	if err != nil {
		t.Fatal(err)
	}
	return network
}

func TestWindowsScriptsSucceedWhenGroupMissing(t *testing.T) {
	script := windowsDeleteGroupScript("AxivowEgressYaml")
	for _, want := range []string{
		"Get-NetFirewallRule -Group 'AxivowEgressYaml' -ErrorAction SilentlyContinue",
		"if ($rules) { $rules | Remove-NetFirewallRule -ErrorAction Stop }",
		"exit 0",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("delete 脚本缺少 %q:\n%s", want, script)
		}
	}
	if !containsWindowsSuccessGuard(script) {
		t.Fatalf("delete 脚本缺少无匹配成功保护:\n%s", script)
	}
	legacy := windowsDeleteLegacyScript()
	if !containsWindowsSuccessGuard(legacy) || !strings.Contains(legacy, "-ErrorAction Stop") {
		t.Fatalf("旧组清理脚本应无匹配成功且删除失败非 0:\n%s", legacy)
	}
	count := windowsCountScript("AxivowEgressModel")
	for _, want := range []string{
		"$count = ($rules | Measure-Object).Count",
		"Write-Output $count",
		"exit 0",
	} {
		if !strings.Contains(count, want) {
			t.Errorf("计数脚本缺少 %q:\n%s", want, count)
		}
	}
}

// 新增/更新规则失败必须保持非 0：只有清理/计数脚本允许 exit 0；Windows 构建
// 下的断言见 exec_windows_test.go。
