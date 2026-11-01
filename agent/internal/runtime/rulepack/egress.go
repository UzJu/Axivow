package rulepack

import (
	"net"
	"strings"
)

// metadataIPs 是常见云厂商元数据服务地址；链路本地地址由 net.IP 判断覆盖。
var metadataIPs = []net.IP{
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("168.63.129.16"),   // Azure wireserver
	net.ParseIP("fd00:ec2::254"),   // AWS IMDS IPv6
}

func detectEgressIPLiteral(facts *facts) (string, []string, bool) {
	if facts.targetURL == nil {
		return "", nil, false
	}
	host := facts.targetURL.Hostname()
	if net.ParseIP(host) == nil {
		return "", nil, false
	}
	return "outbound URL uses an IP literal instead of a hostname", []string{host}, true
}

func detectEgressPrivateNetwork(facts *facts) (string, []string, bool) {
	if facts.targetURL == nil {
		return "", nil, false
	}
	host := strings.TrimSuffix(strings.ToLower(facts.targetURL.Hostname()), ".")
	if !privateHost(host) {
		return "", nil, false
	}
	return "outbound URL targets localhost, a private network, or a metadata endpoint", []string{host}, true
}

func detectEgressUserinfo(facts *facts) (string, []string, bool) {
	if facts.targetURL == nil || facts.targetURL.User == nil {
		return "", nil, false
	}
	// 证据只保留 host，绝不把 userinfo 中的口令写入决策记录。
	return "outbound URL includes userinfo (user:pass@host)", []string{facts.targetURL.Hostname()}, true
}

func privateHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return true
	}
	ip := net.ParseIP(host)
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
