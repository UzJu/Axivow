package windows

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	// DefaultEgressRuleGroup is the Windows firewall group that owns Axivow
	// outbound rules.
	DefaultEgressRuleGroup = "Axivow Egress"
	// DefaultEgressRulePrefix is the fixed display-name prefix inside the group.
	DefaultEgressRulePrefix = "AxivowEgress"
	// EgressRuleSetMarker is written into each rule description.
	EgressRuleSetMarker = "axivow-egress-v1"
)

var ruleNamePattern = regexp.MustCompile(`^[A-Za-z0-9 ._-]+$`)

// EgressRule is the pure data needed to render one Windows firewall rule.
// An empty CIDR means "remote address any" (default deny).
type EgressRule struct {
	CIDR     string
	IPv6     bool
	Port     int
	Protocol string
	Action   string
	Comment  string
}

// ValidName validates group and display-name prefixes so arbitrary text cannot
// be injected into a PowerShell command.
func ValidName(name string) bool {
	return strings.TrimSpace(name) != "" && ruleNamePattern.MatchString(name)
}

// BuildPowerShellRules renders New-NetFirewallRule commands. PowerShell is the
// supported path: the current Windows netsh build rejects group= and IPv6
// remoteip literals, while the cmdlets accept both.
func BuildPowerShellRules(group, prefix string, rules []EgressRule) ([]string, error) {
	if !ValidName(group) {
		return nil, fmt.Errorf("Windows 防火墙组名 %q 无效", group)
	}
	if !ValidName(prefix) {
		return nil, fmt.Errorf("Windows 防火墙规则名前缀 %q 无效", prefix)
	}
	var scripts []string
	index := 0
	add := func(action, protocol, remote string, port int) {
		index++
		script := fmt.Sprintf(
			"New-NetFirewallRule -DisplayName '%s-%d' -Group '%s' -Direction Outbound -Action %s -Enabled True -Profile Any -Protocol %s",
			prefix, index, group, action, protocol,
		)
		if remote != "" {
			script += fmt.Sprintf(" -RemoteAddress '%s'", remote)
		}
		if port > 0 {
			script += " -RemotePort " + strconv.Itoa(port)
		}
		script += fmt.Sprintf(" -Description '%s'", EgressRuleSetMarker)
		scripts = append(scripts, script)
	}
	for _, rule := range rules {
		action := "Allow"
		if rule.Action == "deny" {
			action = "Block"
		}
		if rule.CIDR == "" {
			add(action, "Any", "", 0)
			continue
		}
		switch rule.Protocol {
		case "tcp", "udp":
			add(action, protocolName(rule.Protocol), rule.CIDR, rule.Port)
		default:
			if rule.Port == 0 {
				add(action, "Any", rule.CIDR, 0)
				continue
			}
			add(action, "TCP", rule.CIDR, rule.Port)
			add(action, "UDP", rule.CIDR, rule.Port)
		}
	}
	return scripts, nil
}

func protocolName(value string) string {
	switch value {
	case "tcp":
		return "TCP"
	case "udp":
		return "UDP"
	default:
		return "Any"
	}
}
