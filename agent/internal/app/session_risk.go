package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	// sessionRiskPollInterval keeps the shared cache close to the Backend
	// without adding noticeable request volume.
	sessionRiskPollInterval = 5 * time.Second
	// sessionRiskFetchTimeout bounds one poll so a slow Control Plane never
	// delays daemon shutdown.
	sessionRiskFetchTimeout = 3 * time.Second
	sessionRiskEndpointPath = "/api/v1/agent/session-risks"
	sessionRiskCacheName    = "session-risk.json"
	// maxSessionRiskBytes bounds the response; the cache is a small map of
	// session ids and scores.
	maxSessionRiskBytes = 4 << 20
)

// sessionRiskRecord is one entry of the Backend response.
type sessionRiskRecord struct {
	NativeSessionID string `json:"native_session_id"`
	RiskScore       int    `json:"risk_score"`
	Verdict         string `json:"verdict"`
	ControlPoint    string `json:"control_point"`
	RuleID          string `json:"rule_id"`
	AlertID         string `json:"alert_id,omitempty"`
	UpdatedAt       string `json:"updated_at"`
}

type sessionRiskResponse struct {
	Sessions []sessionRiskRecord `json:"sessions"`
}

// sessionRiskCacheEntry is the per-session value written for the per-user
// helper. It deliberately contains no credentials or event content.
type sessionRiskCacheEntry struct {
	RiskScore    int    `json:"risk_score"`
	Verdict      string `json:"verdict"`
	UpdatedAt    string `json:"updated_at"`
	ControlPoint string `json:"control_point"`
	RuleID       string `json:"rule_id"`
	AlertID      string `json:"alert_id,omitempty"`
}

// sessionRiskCacheFile is the atomically replaced cache shared with helpers.
type sessionRiskCacheFile struct {
	UpdatedAt string                           `json:"updated_at"`
	Sessions  map[string]sessionRiskCacheEntry `json:"sessions"`
}

// SessionRiskPoller refreshes the Backend-published session risk cache. The
// daemon keeps the Agent Bearer token; per-user helpers only read the cache
// file next to the policy cache.
type SessionRiskPoller struct {
	logger    *slog.Logger
	url       string
	token     func() string
	cachePath string
	interval  time.Duration
	client    *http.Client

	// policy is the effective runtime policy gating requests. Zero value means
	// no policy yet, so Run stays idle until SetPolicy enables it.
	policyMu  sync.RWMutex
	policy    agentruntime.PolicyBundle
	policyGen uint64
	notify    chan struct{}

	lastCount int
	logged    bool
}

// sessionRiskPollingNeeded mirrors helper sessionRiskBlock: only an active,
// unexpired runtime policy with a positive risk threshold and shadow off reads
// the cache. Sync.Enabled is deliberately not required because continuous
// adjudication may publish a threshold without enabling synchronous calls.
func sessionRiskPollingNeeded(bundle agentruntime.PolicyBundle, now time.Time) bool {
	runtimePolicy := bundle.Runtime
	switch runtimePolicy.Status {
	case agentruntime.PolicyStatusExpiredFailOpen,
		agentruntime.PolicyStatusInvalid,
		agentruntime.PolicyStatusMissing:
		return false
	}
	if runtimePolicy.ExpiresAtUnixNano > 0 && now.After(time.Unix(0, runtimePolicy.ExpiresAtUnixNano)) {
		return false
	}
	if runtimePolicy.Judgment == nil {
		return false
	}
	sync := runtimePolicy.Judgment.Sync
	return !sync.Shadow && sync.RiskBlockThreshold > 0
}

// NewSessionRiskPoller builds a poller for one Control Plane endpoint. An
// empty endpoint leaves the poller unconfigured; Run then reports an error
// instead of issuing a request.
func NewSessionRiskPoller(logger *slog.Logger, endpoint, token, cachePath string) *SessionRiskPoller {
	return NewSessionRiskPollerFunc(logger, endpoint, func() string { return token }, cachePath)
}

// NewSessionRiskPollerFunc is NewSessionRiskPoller with a live token source:
// each poll reads the current token so a re-enroll applies without a restart.
func NewSessionRiskPollerFunc(logger *slog.Logger, endpoint string, token func() string, cachePath string) *SessionRiskPoller {
	if logger == nil {
		logger = slog.Default()
	}
	if token == nil {
		token = func() string { return "" }
	}
	url := ""
	if endpoint = strings.TrimSpace(endpoint); endpoint != "" {
		url = strings.TrimRight(endpoint, "/") + sessionRiskEndpointPath
	}
	return &SessionRiskPoller{
		logger:    logger,
		url:       url,
		token:     token,
		cachePath: cachePath,
		interval:  sessionRiskPollInterval,
		notify:    make(chan struct{}, 1),
		client: &http.Client{
			Timeout: sessionRiskFetchTimeout,
			// The Bearer token must only be presented to the configured
			// Control Plane endpoint; a redirect could send it elsewhere.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("会话风险接口禁止重定向")
			},
		},
	}
}

// SetPolicy replaces the effective runtime policy used to gate polling. A new
// policy wakes Run so enabling the risk threshold refreshes immediately and
// disabling it stops further requests without waiting for the next tick.
func (p *SessionRiskPoller) SetPolicy(bundle agentruntime.PolicyBundle) {
	p.setPolicy(bundle, true)
}

func (p *SessionRiskPoller) setPolicy(bundle agentruntime.PolicyBundle, wake bool) {
	p.policyMu.Lock()
	p.policy = bundle
	p.policyGen++
	p.policyMu.Unlock()
	if !wake {
		return
	}
	select {
	case p.notify <- struct{}{}:
	default:
	}
}

func (p *SessionRiskPoller) policySnapshot() (agentruntime.PolicyBundle, uint64) {
	p.policyMu.RLock()
	defer p.policyMu.RUnlock()
	return p.policy, p.policyGen
}

// pollingEnabled reports whether the poller would issue requests right now.
func (p *SessionRiskPoller) pollingEnabled(now time.Time) bool {
	bundle, _ := p.policySnapshot()
	return sessionRiskPollingNeeded(bundle, now)
}

// Run polls while the effective runtime policy needs session risk, refreshing
// immediately on enable and on every policy update. With no policy, an
// expired/invalid policy, threshold <= 0 or shadow enabled it issues no
// request and writes no cache file; it wakes only for shutdown or a new policy.
func (p *SessionRiskPoller) Run(ctx context.Context) {
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()

	var lastGen uint64
	var nextPoll time.Time
	for {
		if ctx.Err() != nil {
			return
		}
		now := time.Now()
		bundle, gen := p.policySnapshot()
		if !sessionRiskPollingNeeded(bundle, now) {
			lastGen = gen
			nextPoll = time.Time{}
			select {
			case <-ctx.Done():
				return
			case <-p.notify:
				continue
			}
		}
		if nextPoll.IsZero() || gen != lastGen || !now.Before(nextPoll) {
			p.pollAndLog(ctx)
			if ctx.Err() != nil {
				return
			}
			lastGen = gen
			nextPoll = time.Now().Add(p.interval)
		}
		wait := time.Until(nextPoll)
		if wait < 0 {
			wait = 0
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-p.notify:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

// pollAndLog keeps logging to counts and errors only: never the token, session
// ids or event content.
func (p *SessionRiskPoller) pollAndLog(ctx context.Context) {
	count, err := p.pollOnce(ctx)
	if err != nil {
		p.logger.Warn("拉取会话风险失败，保留旧缓存", "error", err)
		return
	}
	if !p.logged || count != p.lastCount {
		p.logger.Info("会话风险缓存已更新", "sessions", count)
		p.logged = true
		p.lastCount = count
	}
}

// pollOnce fetches the session risks and atomically replaces the cache. A
// failure leaves the previous file untouched.
func (p *SessionRiskPoller) pollOnce(ctx context.Context) (int, error) {
	if p.url == "" {
		return 0, errors.New("backend.endpoint 未配置")
	}
	token := strings.TrimSpace(p.token())
	if token == "" {
		return 0, errors.New("agent token 未配置")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("会话风险接口返回 %d", resp.StatusCode)
	}
	var payload sessionRiskResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSessionRiskBytes)).Decode(&payload); err != nil {
		return 0, fmt.Errorf("解析会话风险响应: %w", err)
	}
	cache := sessionRiskCacheFile{
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Sessions:  make(map[string]sessionRiskCacheEntry, len(payload.Sessions)),
	}
	for _, item := range payload.Sessions {
		id := strings.TrimSpace(item.NativeSessionID)
		if id == "" {
			continue
		}
		cache.Sessions[id] = sessionRiskCacheEntry{
			RiskScore:    item.RiskScore,
			Verdict:      item.Verdict,
			UpdatedAt:    item.UpdatedAt,
			ControlPoint: item.ControlPoint,
			RuleID:       item.RuleID,
			AlertID:      item.AlertID,
		}
	}
	if err := writeSessionRiskCache(p.cachePath, cache); err != nil {
		return 0, err
	}
	return len(cache.Sessions), nil
}

// writeSessionRiskCache replaces the cache atomically. The file is 0644
// because per-user helpers must read it; it contains no credentials.
func writeSessionRiskCache(path string, cache sessionRiskCacheFile) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建会话风险缓存目录: %w", err)
	}
	data, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".session-risk-*")
	if err != nil {
		return fmt.Errorf("创建会话风险缓存临时文件: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("替换会话风险缓存: %w", err)
	}
	return nil
}

// startSessionRiskPoller runs the poller alongside the daemon. The helper
// reads <policy cache dir>/session-risk.json. token is read per poll so a
// re-enroll applies without a restart.
func (a *App) startSessionRiskPoller(ctx context.Context, token func() string) {
	cachePath := ""
	if path := a.config.PolicyCachePath(); path != "" {
		cachePath = filepath.Join(filepath.Dir(path), sessionRiskCacheName)
	}
	if cachePath == "" || a.config.Backend.Endpoint == "" || token == nil || strings.TrimSpace(token()) == "" {
		a.logger.Warn("会话风险缓存不可用：缺少 backend.endpoint、agent token 或策略缓存路径")
		return
	}
	poller := NewSessionRiskPollerFunc(a.logger, a.config.Backend.Endpoint, token, cachePath)
	if a.sessionRiskTransport != nil {
		poller.client.Transport = a.sessionRiskTransport
	}
	// Startup policy comes from the local cache; applyPolicy updates it live.
	poller.setPolicy(agentruntime.LoadPolicyBundle(a.config.PolicyCachePath()), false)
	a.sessionRiskMu.Lock()
	a.sessionRiskPoller = poller
	a.sessionRiskMu.Unlock()
	go poller.Run(ctx)
}

// updateSessionRiskPolicy re-evaluates polling after a verified policy bundle
// is applied. It is a no-op before Run wires the poller.
func (a *App) updateSessionRiskPolicy(bundle agentruntime.PolicyBundle) {
	a.sessionRiskMu.RLock()
	poller := a.sessionRiskPoller
	a.sessionRiskMu.RUnlock()
	if poller != nil {
		poller.SetPolicy(bundle)
	}
}
