package egress

import "strings"

// globalDNSIncludes 判断 resolvectl dns 输出中全局 DNS 列表是否包含 server。
// 输出形如：
//
//	Global: 127.0.0.1
//	Link 2 (eth0): 10.0.0.1
//
// 只检查 Global 段，遇到第一条 Link 行即停止，避免把链路 DNS 误当成已接管。
func globalDNSIncludes(output, server string) bool {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Link ") {
			return false
		}
		if !strings.HasPrefix(trimmed, "Global:") {
			continue
		}
		for _, field := range strings.Fields(strings.TrimPrefix(trimmed, "Global:")) {
			if field == server {
				return true
			}
		}
	}
	return false
}
