package modelprovider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
)

func allowedIP(ip net.IP, exceptions []string) bool {
	// Deny common non-public/metadata address ranges even if a provider name
	// resolves to them. Private model exceptions are checked separately below.
	for _, cidr := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		_, block, _ := net.ParseCIDR(cidr)
		if block.Contains(ip) {
			return false
		}
	}

	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if !ip.IsGlobalUnicast() && !ip.IsLoopback() {
		return false
	}
	if !ip.IsPrivate() && !ip.IsLoopback() {
		return true
	}
	for _, cidr := range exceptions {
		_, block, err := net.ParseCIDR(cidr)
		if err == nil && block.Contains(ip) {
			return true
		}
	}
	return false
}

func safeClient(p Provider) *http.Client {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(p.CAPEM) > 0 {
		pool := x509.NewCertPool()
		if pool.AppendCertsFromPEM(p.CAPEM) {
			tlsConfig.RootCAs = pool
		}
	}
	transport := &http.Transport{
		Proxy:                  nil, // Never inherit proxy environment variables.
		TLSClientConfig:        tlsConfig,
		MaxIdleConnsPerHost:    4,
		MaxResponseHeaderBytes: 32 << 10,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, errors.New("模型地址解析失败")
			}
			if len(ips) == 0 {
				return nil, errors.New("模型地址没有可用 IP")
			}
			// Filter to approved addresses before dialing. A dual-stack DNS
			// answer can legitimately contain a private IPv6 address next to a
			// public IPv4 address; rejecting the whole answer makes a valid
			// public model unreachable. Dialing only approved addresses keeps
			// the DNS-rebinding defense while allowing the usable result.
			allowed := make([]net.IP, 0, len(ips))
			for _, addr := range ips {
				if allowedIP(addr.IP, p.AllowedPrivateCIDRs) {
					allowed = append(allowed, addr.IP)
				}
			}
			if len(allowed) == 0 {
				return nil, errors.New("模型目标地址未获批准")
			}
			var dialer net.Dialer
			for _, ip := range allowed {
				conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if e == nil {
					return conn, nil
				}
			}
			return nil, errors.New("模型连接失败")
		},
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("模型接口禁止重定向") }}
}
