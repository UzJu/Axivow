package egress

import "strings"

// 以下脚本生成器不依赖 Windows 构建标签，便于在各平台做文本断言。
// PowerShell 的 `Get-NetFirewallRule -Group '<不存在>' -ErrorAction SilentlyContinue`
// 仍会让 `$?` 为 false 并以 1 退出；所有“无匹配即成功”的脚本都必须先取结果、
// 有才操作，最后显式 `exit 0`。

// windowsLegacyDisplayPrefix 与 windows.DefaultEgressRulePrefix 保持一致；
// 此文件无 Windows 构建标签，供跨平台文本测试使用。
const windowsLegacyDisplayPrefix = "AxivowEgress"

func windowsDeleteGroupScript(group string) string {
	return "$rules = Get-NetFirewallRule -Group '" + group + "' -ErrorAction SilentlyContinue\n" +
		"if ($rules) { $rules | Remove-NetFirewallRule -ErrorAction Stop }\n" +
		"exit 0"
}

func windowsDeleteLegacyScript() string {
	return "$rules = Get-NetFirewallRule -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -like '" +
		windowsLegacyDisplayPrefix + "-*' }\n" +
		"if ($rules) { $rules | Remove-NetFirewallRule -ErrorAction Stop }\n" +
		"exit 0"
}

func windowsCountScript(group string) string {
	return "$rules = Get-NetFirewallRule -Group '" + group + "' -ErrorAction SilentlyContinue\n" +
		"$count = ($rules | Measure-Object).Count\n" +
		"Write-Output $count\n" +
		"exit 0"
}

// containsWindowsSuccessGuard 供测试复用：脚本必须包含 if ($rules) 与 exit 0。
func containsWindowsSuccessGuard(script string) bool {
	return strings.Contains(script, "if ($rules)") && strings.Contains(script, "exit 0")
}
