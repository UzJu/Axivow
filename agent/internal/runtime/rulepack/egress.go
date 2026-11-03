package rulepack

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// metadataIPs 是常见云厂商元数据服务地址；链路本地地址由 net.IP 判断覆盖。
var metadataIPs = []net.IP{
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("168.63.129.16"),   // Azure wireserver
	net.ParseIP("fd00:ec2::254"),   // AWS IMDS IPv6
}

// egressTargets 返回 WebFetch 与 Bash 命令中提取到的全部出口目标。
func (f *facts) egressTargets() []*url.URL {
	targets := make([]*url.URL, 0, len(f.bashTargets)+1)
	if f.targetURL != nil {
		targets = append(targets, f.targetURL)
	}
	targets = append(targets, f.bashTargets...)
	return targets
}

// egressCoveragePath 返回出口检查缺失时应记录覆盖证据的字段路径。
func (f *facts) egressCoveragePath() string {
	if f.tool == "bash" {
		return "tool_input.command"
	}
	return "tool_input.url"
}

func detectEgressIPLiteral(facts *facts) (string, []string, bool) {
	for _, target := range facts.egressTargets() {
		host := normalizeEgressHost(target.Hostname())
		if host == "" {
			continue
		}
		if parseIPLiteralHost(host) != nil {
			return "outbound URL uses an IP literal instead of a hostname", []string{host}, true
		}
		if looksLikeNumericHost(host) {
			facts.addCoverage(facts.egressCoveragePath(), runtime.CoverageNotCollected, "出口目标看起来是数值型 IP 但无法解析，未完成 IP 字面量检查")
		}
	}
	return "", nil, false
}

func detectEgressPrivateNetwork(facts *facts) (string, []string, bool) {
	for _, target := range facts.egressTargets() {
		host := normalizeEgressHost(target.Hostname())
		if !privateHost(host) {
			continue
		}
		return "outbound URL targets localhost, a private network, or a metadata endpoint", []string{host}, true
	}
	return "", nil, false
}

func detectEgressUserinfo(facts *facts) (string, []string, bool) {
	// curl -u / wget --user 等命令行凭据同样属于 userinfo 外发；证据绝不包含
	// 用户名或口令原文。
	if facts.bashCredentialFlag != "" {
		return "outbound command passes credentials with userinfo flags", []string{facts.bashCredentialFlag}, true
	}
	for _, target := range facts.egressTargets() {
		if target.User == nil {
			continue
		}
		// 证据只保留 host，绝不把 userinfo 中的口令写入决策记录。
		return "outbound URL includes userinfo (user:pass@host)", []string{normalizeEgressHost(target.Hostname())}, true
	}
	if facts.bashUserinfo {
		// DLP 脱敏可能已经删除 userinfo 中的口令与主机结构；只保留结构化信号。
		return "outbound URL includes userinfo (redacted or unparseable)", []string{"URL userinfo"}, true
	}
	return "", nil, false
}

// normalizeEgressHost 统一主机名比较形式：小写、去掉尾点。
func normalizeEgressHost(host string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

func privateHost(host string) bool {
	host = normalizeEgressHost(host)
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return true
	}
	ip := parseIPLiteralHost(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, metadata := range metadataIPs {
		if metadata != nil && ip.Equal(metadata) {
			return true
		}
	}
	return false
}

// parseIPLiteralHost 解析常见 IP 字面量写法：标准 IPv4/IPv6、十进制整数、
// 0x 十六进制、前导零八进制与 inet_aton 短写（127.1、10.1 等）。无法解析时
// 返回 nil，由调用方记录覆盖缺口而不是当作安全。
func parseIPLiteralHost(host string) net.IP {
	host = normalizeEgressHost(host)
	if host == "" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip
	}
	return parseIPv4Variants(host)
}

func parseIPv4Variants(host string) net.IP {
	host = strings.TrimRight(host, ".")
	if host == "" {
		return nil
	}
	parts := strings.Split(host, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return nil
	}
	values := make([]uint64, len(parts))
	for i, part := range parts {
		value, ok := parseNumericPart(part)
		if !ok {
			return nil
		}
		values[i] = value
	}
	var ip uint64
	switch len(values) {
	case 1:
		if values[0] > 0xFFFFFFFF {
			return nil
		}
		ip = values[0]
	case 2:
		if values[0] > 0xFF || values[1] > 0xFFFFFF {
			return nil
		}
		ip = values[0]<<24 | values[1]
	case 3:
		if values[0] > 0xFF || values[1] > 0xFF || values[2] > 0xFFFF {
			return nil
		}
		ip = values[0]<<24 | values[1]<<16 | values[2]
	default:
		for _, value := range values {
			if value > 0xFF {
				return nil
			}
		}
		ip = values[0]<<24 | values[1]<<16 | values[2]<<8 | values[3]
	}
	return net.IPv4(byte(ip>>24), byte(ip>>16), byte(ip>>8), byte(ip))
}

// parseNumericPart 按 C 风格数值解析单个 IP 分段：0x 前缀为十六进制，
// 前导 0 为八进制，其余为十进制。
func parseNumericPart(part string) (uint64, bool) {
	lower := strings.ToLower(part)
	base := 10
	switch {
	case strings.HasPrefix(lower, "0x"):
		base = 16
		lower = lower[2:]
	case len(lower) > 1 && strings.HasPrefix(lower, "0"):
		base = 8
		lower = lower[1:]
	default:
		for i := 0; i < len(lower); i++ {
			if lower[i] < '0' || lower[i] > '9' {
				return 0, false
			}
		}
	}
	if lower == "" {
		lower = "0"
	}
	value, err := strconv.ParseUint(lower, base, 32)
	if err != nil {
		return 0, false
	}
	return value, true
}

// looksLikeNumericHost 判断主机名是否是可疑但无法解析的数值写法（如
// 999.999.999.999、0x7f000001）。普通域名返回 false。
func looksLikeNumericHost(host string) bool {
	host = strings.ToLower(strings.TrimRight(host, "."))
	if host == "" {
		return false
	}
	hasDigit := false
	for _, part := range strings.Split(host, ".") {
		if part == "" {
			return false
		}
		if strings.HasPrefix(part, "0x") {
			rest := part[2:]
			if rest == "" {
				return false
			}
			for i := 0; i < len(rest); i++ {
				if !isHexDigit(rest[i]) {
					return false
				}
			}
			hasDigit = true
			continue
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return false
			}
		}
		hasDigit = true
	}
	return hasDigit
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}
