//go:build windows

package egress

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

func TestWindowsLegacyPrefixMatchesPlatformConstant(t *testing.T) {
	if windows.DefaultEgressRulePrefix != windowsLegacyDisplayPrefix {
		t.Fatalf("legacy 前缀漂移: windows=%q scripts=%q",
			windows.DefaultEgressRulePrefix, windowsLegacyDisplayPrefix)
	}
}

// 创建规则脚本失败必须非 0；只有无匹配的清理/计数脚本才允许 exit 0。
func TestWindowsCreateScriptsDoNotSwallowErrors(t *testing.T) {
	scripts, err := windows.BuildPowerShellRules("AxivowEgressModel", "AxivowEgressModel", []windows.EgressRule{
		{CIDR: "198.51.100.0/24", Port: 443, Protocol: "tcp", Action: "deny"},
	})
	if err != nil {
		t.Fatalf("BuildPowerShellRules: %v", err)
	}
	for _, script := range scripts {
		if strings.Contains(script, "exit 0") {
			t.Fatalf("创建规则脚本不得包含 exit 0:\n%s", script)
		}
	}
}
