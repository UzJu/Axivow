package app

import (
	"context"
	"net"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const (
	modelProbeMaxAddresses = 50
	modelProbeWorkers      = 4
	modelProbeTimeout      = 1500 * time.Millisecond
)

// modelProbeResult is one model address's reachability evidence.
type modelProbeResult struct {
	State  string // allowed, blocked_by_resolver, not_enforced_unknown
	Detail string
}

// probeModelAddresses resolves and connects to each distinct address with a
// bounded budget. It never probes loopback, private or metadata addresses: the
// list comes from untrusted configuration and must not become an SSRF probe.
func probeModelAddresses(ctx context.Context, addresses []string) map[string]modelProbeResult {
	unique := make([]string, 0, len(addresses))
	seen := map[string]bool{}
	for _, address := range addresses {
		if address == "" || seen[address] || len(unique) >= modelProbeMaxAddresses {
			continue
		}
		seen[address] = true
		unique = append(unique, address)
	}
	results := make(map[string]modelProbeResult, len(unique))
	var mu sync.Mutex
	jobs := make(chan string)
	var wg sync.WaitGroup
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for i := 0; i < modelProbeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for address := range jobs {
				result := probeModelAddress(ctx, address)
				mu.Lock()
				results[address] = result
				mu.Unlock()
			}
		}()
	}
	for _, address := range unique {
		select {
		case jobs <- address:
		case <-ctx.Done():
		}
	}
	close(jobs)
	wg.Wait()
	return results
}

func probeModelAddress(ctx context.Context, address string) modelProbeResult {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" {
		return modelProbeResult{State: "not_enforced_unknown", Detail: "地址无效"}
	}
	host := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	if portNumber, err := strconv.Atoi(port); err != nil || portNumber <= 0 || portNumber > 65535 {
		port = "443"
	}
	if unsafeModelProbeHost(host) {
		return modelProbeResult{State: "not_enforced_unknown", Detail: "跳过私网或回环地址"}
	}
	resolveCtx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	addrs, err := net.DefaultResolver.LookupHost(resolveCtx, host)
	cancel()
	if err != nil || len(addrs) == 0 {
		return modelProbeResult{State: "not_enforced_unknown", Detail: "解析失败"}
	}
	for _, addr := range addrs {
		if addr == "0.0.0.0" || addr == "::" {
			return modelProbeResult{State: "blocked_by_resolver", Detail: "域名解析到黑洞地址"}
		}
	}
	dialCtx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return modelProbeResult{State: "not_enforced_unknown", Detail: "连接失败"}
	}
	_ = conn.Close()
	return modelProbeResult{State: "allowed", Detail: "TCP 连接成功"}
}

func unsafeModelProbeHost(host string) bool {
	if host == "localhost" || host == "metadata.google.internal" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
	}
	return false
}
