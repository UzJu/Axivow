package egress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// PolicySource 按沙箱 ID 查询允许目标；实现可以是 Manager mTLS 接口。
type PolicySource interface {
	Resolve(ctx context.Context, sandboxID string) ([]Rule, error)
}

// Reporter 上报单次出站决策；查询失败不影响代理主路径。
type Reporter interface {
	Report(ctx context.Context, sandboxID string, event NetworkEvent) error
}

type NetworkEvent struct {
	Direction string `json:"direction"`
	Protocol  string `json:"protocol"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
}

type ManagerSourceConfig struct {
	URL      string
	CAFile   string
	CertFile string
	KeyFile  string
	Timeout  time.Duration
	CacheTTL time.Duration
}

type cachedRules struct {
	rules   []Rule
	expires time.Time
}

type ManagerSource struct {
	endpoint string
	http     *http.Client
	ttl      time.Duration
	mu       sync.Mutex
	cache    map[string]cachedRules
}

func NewManagerSource(cfg ManagerSourceConfig) (*ManagerSource, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("Manager URL 必须是无用户信息、无查询与片段的 https 地址")
	}
	ca, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, errors.New("Manager CA 不可读取")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("Manager CA 无效")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, errors.New("Manager 客户端证书不可读取")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ttl := cfg.CacheTTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &ManagerSource{
		endpoint: strings.TrimRight(cfg.URL, "/"),
		ttl:      ttl,
		cache:    map[string]cachedRules{},
		http: &http.Client{Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{cert}}},
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("Manager 禁止重定向")
			}},
	}, nil
}

func (m *ManagerSource) Resolve(ctx context.Context, sandboxID string) ([]Rule, error) {
	if sandboxID == "" || len(sandboxID) > 64 {
		return nil, errors.New("sandbox id 无效")
	}
	now := time.Now()
	m.mu.Lock()
	if hit, ok := m.cache[sandboxID]; ok && now.Before(hit.expires) {
		rules := append([]Rule(nil), hit.rules...)
		m.mu.Unlock()
		return rules, nil
	}
	m.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		m.endpoint+"/internal/v1/sandboxes/"+url.PathEscape(sandboxID)+"/egress", nil)
	if err != nil {
		return nil, err
	}
	res, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("Manager 返回 %d: %s", res.StatusCode, strings.TrimSpace(string(text)))
	}
	var body struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.cache[sandboxID] = cachedRules{rules: body.Rules, expires: now.Add(m.ttl)}
	m.mu.Unlock()
	return append([]Rule(nil), body.Rules...), nil
}

func (m *ManagerSource) Report(ctx context.Context, sandboxID string, event NetworkEvent) error {
	if sandboxID == "" || len(sandboxID) > 64 {
		return errors.New("sandbox id 无效")
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		m.endpoint+"/internal/v1/sandboxes/"+url.PathEscape(sandboxID)+"/network-events",
		strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := m.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("Manager 返回 %d", res.StatusCode)
	}
	return nil
}
