package egress

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/metrics"
)

var (
	ErrDenied      = errors.New("egress denied by policy")
	ErrInvalidHost = errors.New("invalid egress host")
)

type Rule struct {
	Host   string `yaml:"host" json:"host"`
	Port   int    `yaml:"port" json:"port"`
	Action string `yaml:"action" json:"action"`
}

type Policy struct {
	Name  string `yaml:"name" json:"name"`
	Rules []Rule `yaml:"rules" json:"rules"`
}

// Engine enforces default-deny egress. Authorization resolves DNS once and
// rejects loopback, link-local, private, multicast and unspecified addresses
// after resolution, which prevents DNS-rebinding into the node or metadata.
type Engine struct {
	mu       sync.RWMutex
	policies []Policy
	source   PolicySource
	resolve  func(context.Context, string) ([]net.IP, error)
	registry *metrics.Registry
}

func NewEngine(policies []Policy) *Engine {
	return &Engine{policies: policies, registry: metrics.NewRegistry(),
		resolve: func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}}
}

func (e *Engine) decide(decision string) {
	e.registry.Counter("axivow_sandbox_egress_requests_total", 1, "decision", decision)
}

func (e *Engine) MetricsText() string {
	e.mu.RLock()
	policies := len(e.policies)
	e.mu.RUnlock()
	r := metrics.NewRegistry()
	r.Gauge("axivow_sandbox_egress_policies", float64(policies))
	return r.Text() + e.registry.Text()
}

func (e *Engine) SetPolicies(policies []Policy) {
	e.mu.Lock()
	e.policies = policies
	e.mu.Unlock()
}

func (e *Engine) SetSource(source PolicySource) {
	e.mu.Lock()
	e.source = source
	e.mu.Unlock()
}

// Report 异步上报单次决策；没有 Reporter 或没有沙箱身份时静默跳过。
// 上报失败不能改变已经做出的放行/拒绝决定。
func (e *Engine) Report(sandboxID string, event NetworkEvent) {
	if sandboxID == "" {
		return
	}
	e.mu.RLock()
	source := e.source
	e.mu.RUnlock()
	reporter, ok := source.(Reporter)
	if !ok {
		return
	}
	if len(event.Reason) > 256 {
		event.Reason = event.Reason[:256]
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = reporter.Report(ctx, sandboxID, event)
	}()
}

// Authorize 使用部署级静态策略；AuthorizeFor 在配置了 PolicySource 时
// 优先按沙箱 ID 查询动态策略，查询失败一律拒绝。
func (e *Engine) Authorize(ctx context.Context, host string, port int) ([]net.IP, error) {
	return e.authorize(ctx, "", host, port)
}

func (e *Engine) AuthorizeFor(ctx context.Context, sandboxID, host string, port int) ([]net.IP, error) {
	return e.authorize(ctx, sandboxID, host, port)
}

func (e *Engine) authorize(ctx context.Context, sandboxID, host string, port int) ([]net.IP, error) {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" || len(host) > 253 || strings.ContainsAny(host, "/\\@ \t\r\n") {
		e.decide("deny")
		return nil, ErrInvalidHost
	}
	if port < 1 || port > 65535 {
		e.decide("deny")
		return nil, ErrInvalidHost
	}
	rules, err := e.rulesFor(ctx, sandboxID)
	if err != nil || !matches(rules, host, port) {
		e.decide("deny")
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrDenied, err)
		}
		return nil, ErrDenied
	}
	ips, err := e.resolve(ctx, host)
	if err != nil || len(ips) == 0 {
		e.decide("deny")
		return nil, fmt.Errorf("%w: DNS 解析失败", ErrDenied)
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			e.decide("deny")
			return nil, fmt.Errorf("%w: 目标解析到受限地址 %s", ErrDenied, ip)
		}
	}
	e.decide("allow")
	return ips, nil
}

func (e *Engine) rulesFor(ctx context.Context, sandboxID string) ([]Rule, error) {
	e.mu.RLock()
	source := e.source
	policies := e.policies
	e.mu.RUnlock()
	if source != nil {
		if sandboxID == "" {
			return nil, errors.New("缺少沙箱身份")
		}
		return source.Resolve(ctx, sandboxID)
	}
	var rules []Rule
	for _, policy := range policies {
		rules = append(rules, policy.Rules...)
	}
	return rules, nil
}

func matches(rules []Rule, host string, port int) bool {
	for _, rule := range rules {
		if rule.Port != 0 && rule.Port != port {
			continue
		}
		if rule.Host == host || (strings.HasPrefix(rule.Host, "*.") && strings.HasSuffix(host, rule.Host[1:])) {
			if rule.Action == "" || rule.Action == "allow" {
				return true
			}
		}
	}
	return false
}

func publicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 169.254.169.254 and the 100.64/10 CGNAT range are never valid targets.
		if v4[0] == 169 && v4[1] == 254 {
			return false
		}
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return false
		}
	}
	return true
}

type Proxy struct {
	Engine  *Engine
	Dialer  *net.Dialer
	Timeout time.Duration
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.Timeout <= 0 {
		p.Timeout = 30 * time.Second
	}
	host, port, err := splitTarget(r.Host)
	if err != nil {
		http.Error(w, "invalid target", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), p.Timeout)
	defer cancel()
	ips, err := p.Engine.AuthorizeFor(ctx, proxySandboxID(r), host, port)
	if err != nil {
		p.Engine.Report(proxySandboxID(r), NetworkEvent{Direction: "egress", Protocol: "tcp",
			Host: host, Port: port, Decision: "deny", Reason: err.Error()})
		http.Error(w, "egress denied", http.StatusForbidden)
		return
	}
	p.Engine.Report(proxySandboxID(r), NetworkEvent{Direction: "egress", Protocol: "tcp",
		Host: host, Port: port, Decision: "allow"})
	target := net.JoinHostPort(ips[0].String(), fmt.Sprint(port))
	if r.Method == http.MethodConnect {
		p.connect(w, r, target)
		return
	}
	p.forward(w, r, host, target)
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request, target string) {
	upstream, err := p.dialer().DialContext(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(w, "hijacking unavailable", http.StatusInternalServerError)
		return
	}
	client, _, err := hijacker.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	copyBoth(client, upstream)
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, host, target string) {
	if r.URL.Scheme != "" && r.URL.Scheme != "http" {
		http.Error(w, "only http or CONNECT", http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.URL.Scheme = "http"
	out.URL.Host = host
	out.Host = host
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return p.dialer().DialContext(ctx, network, target)
		},
	}
	res, err := transport.RoundTrip(out)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	for key, values := range res.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = copyBuffered(w, res.Body)
}

func (p *Proxy) dialer() *net.Dialer {
	if p.Dialer != nil {
		return p.Dialer
	}
	return &net.Dialer{Timeout: 10 * time.Second}
}

// proxySandboxID 从标准 Proxy-Authorization 或 URL userinfo 中取沙箱 ID。
// 只作为策略查询键，不作为认证凭据；查询仍受 Manager mTLS 保护。
func proxySandboxID(r *http.Request) string {
	header := r.Header.Get("Proxy-Authorization")
	if strings.HasPrefix(header, "Basic ") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(header, "Basic ")))
		if err == nil {
			id, _, _ := strings.Cut(string(raw), ":")
			if id = strings.TrimSpace(id); id != "" {
				return id
			}
		}
	}
	// 仅作兜底；目标 URL 的 userinfo 不可信，不能覆盖 Proxy-Authorization。
	if u := r.URL.User; u != nil {
		return strings.TrimSpace(u.Username())
	}
	return ""
}

func splitTarget(raw string) (string, int, error) {
	if strings.Contains(raw, "://") {
		return "", 0, ErrInvalidHost
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return "", 0, ErrInvalidHost
	}
	port, err := net.LookupPort("tcp", portText)
	if err != nil {
		return "", 0, ErrInvalidHost
	}
	return host, port, nil
}

func copyBoth(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = copyBuffered(a, b); done <- struct{}{} }()
	go func() { _, _ = copyBuffered(b, a); done <- struct{}{} }()
	<-done
	_ = a.Close()
	_ = b.Close()
}

func copyBuffered(dst interface{ Write([]byte) (int, error) }, src interface{ Read([]byte) (int, error) }) (int64, error) {
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			written, werr := dst.Write(buf[:n])
			total += int64(written)
			if werr != nil {
				return total, werr
			}
		}
		if err != nil {
			return total, nil
		}
	}
}
