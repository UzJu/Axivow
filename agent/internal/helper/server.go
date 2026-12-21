package helper

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// MaxBodyBytes bounds a single hook payload (matches the Hook 1 MiB limit).
const MaxBodyBytes int64 = 1 << 20

// MaxEventsBodyBytes bounds one observation batch. The Hook CLI truncates
// oversized observation events before forwarding them, so a batch carrying
// several bounded events needs more room than one synchronous payload.
const MaxEventsBodyBytes int64 = 2 << 20

// MaxBatchEvents bounds one observe-event batch.
const MaxBatchEvents = 100

// Options configures the per-user helper.
type Options struct {
	// Addr must be loopback. Empty means 127.0.0.1:0 (system-assigned port).
	Addr string
	// Capability authenticates the short-lived Hook process.
	Capability string
	// PolicyPath is the shared, verified policy cache written by the service.
	PolicyPath string
	// SpoolPath is this user's event file.
	SpoolPath string
	// Home resolves per-product instance IDs for this user.
	Home string
	// Adapter is the default product adapter when a request names none.
	Adapter integration.Adapter
	// Adapters routes requests by product ID (header or path).
	Adapters map[adapter.ProductID]integration.Adapter
	// FailClosed is integrations.<product>.fail_closed, used by the helper-side
	// failure matrix. A missing entry means false.
	FailClosed map[adapter.ProductID]bool
	// Offline mirrors backend.offline: no control plane means failures degrade to
	// observe with an explicit coverage gap.
	Offline bool
	// DeferPIDResolution keeps the process-table walk off the synchronous hook
	// path. nil means enabled (the default); explicit false keeps the legacy
	// behavior for rollback.
	DeferPIDResolution *bool
	// FallbackTrigger classifies a helper transport failure for the D1=C
	// matrix. Empty means helper_unavailable.
	FallbackTrigger FailureTrigger
	// RiskMaxSessions bounds how many sessions the per-user judgment risk file
	// keeps. Zero uses the default (512).
	RiskMaxSessions int
	// RiskTTL bounds how long a judgment risk entry is kept. Zero uses 24h.
	RiskTTL time.Duration
}

// defersPIDResolution reports whether session PID resolution runs in the
// background after the response. The default is enabled.
func (o Options) defersPIDResolution() bool {
	return o.DeferPIDResolution == nil || *o.DeferPIDResolution
}

// Server is a running helper IPC endpoint.
type Server struct {
	ln         net.Listener
	http       *http.Server
	url        string
	capability string
	stopWatch  chan struct{}
	closeOnce  sync.Once
	control    *controlQueue
}

// Start binds a loopback HTTP endpoint and serves hook decisions. Requests may
// name a product via the x-axivow-agent-product header or the
// /v1/hook/<product> path; /v1/hook falls back to Options.Adapter.
func Start(opts Options) (*Server, error) {
	if opts.Adapter == nil && len(opts.Adapters) == 0 {
		return nil, errors.New("helper: Adapter 不能为空")
	}
	if opts.Capability == "" {
		return nil, errors.New("helper: Capability 不能为空")
	}
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("helper 地址无效: %w", err)
	}
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return nil, fmt.Errorf("helper 只允许 loopback，拒绝 %q", host)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	// The helper and hook processes are distinct OS processes in production.
	// Mark the role once so adapter handlers invoked by this server never record
	// the helper's own PID or walk the process table synchronously, without any
	// overlapping per-request global counter.
	runtime.MarkAdapterHelperProcess()
	s := &Server{
		ln:         ln,
		capability: opts.Capability,
		url:        "http://" + ln.Addr().String(),
		stopWatch:  make(chan struct{}),
		control:    newControlQueue(),
	}
	mux := http.NewServeMux()
	hook := func(w http.ResponseWriter, r *http.Request) {
		s.handleHook(w, r, opts)
	}
	mux.HandleFunc("/v1/hook", hook)
	mux.HandleFunc("/v1/hook/", hook)
	events := func(w http.ResponseWriter, r *http.Request) {
		s.handleEvents(w, r, opts)
	}
	mux.HandleFunc("/v1/events", events)
	mux.HandleFunc("/v1/events/", events)
	control := func(w http.ResponseWriter, r *http.Request) {
		s.handleControl(w, r, opts)
	}
	mux.HandleFunc("/v1/control", control)
	mux.HandleFunc("/v1/control/", control)
	s.http = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       185 * time.Second,
		WriteTimeout:      185 * time.Second,
	}
	go func() { _ = s.http.Serve(ln) }()
	s.startExecutableWatch()
	checkPersistentBlockStateAtStartup(opts)
	return s, nil
}

func (s *Server) URL() string        { return s.url }
func (s *Server) Capability() string { return s.capability }

func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.stopWatch != nil {
			close(s.stopWatch)
		}
	})
	return s.http.Close()
}

// resolveAdapter routes one request to a product adapter. The product may be
// carried by the x-axivow-agent-product header or the /v1/hook/<product> path.
func resolveAdapter(r *http.Request, opts Options) (adapter.ProductID, integration.Adapter) {
	product := adapter.ProductID(strings.TrimSpace(r.Header.Get("x-axivow-agent-product")))
	if product == "" {
		for _, prefix := range []string{"/v1/hook/", "/v1/events/"} {
			if rest := strings.TrimPrefix(r.URL.Path, prefix); rest != r.URL.Path {
				product = adapter.ProductID(strings.Trim(strings.TrimSpace(rest), "/"))
				break
			}
		}
	}
	if product == "" {
		return "", opts.Adapter
	}
	if ad, ok := opts.Adapters[product]; ok {
		return product, ad
	}
	if opts.Adapter != nil && opts.Adapter.Descriptor().ID == product {
		return product, opts.Adapter
	}
	return product, nil
}

// requestDecisionCache keeps the decision bytes for one x-axivow-request-id so a
// duplicated request (Kilo retry or double path) is handled exactly once.
const (
	hookRequestCacheTTL = 5 * time.Minute
	hookRequestCacheMax = 1024
)

type requestDecisionEntry struct {
	at       time.Time
	decision []byte
}

type requestDecisionCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]requestDecisionEntry
}

var hookRequestCache = newRequestDecisionCache(hookRequestCacheTTL, hookRequestCacheMax)

func newRequestDecisionCache(ttl time.Duration, max int) *requestDecisionCache {
	return &requestDecisionCache{ttl: ttl, max: max, entries: map[string]requestDecisionEntry{}}
}

func (c *requestDecisionCache) get(id string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok {
		return nil, false
	}
	if time.Since(entry.at) > c.ttl {
		delete(c.entries, id)
		return nil, false
	}
	return entry.decision, true
}

func (c *requestDecisionCache) put(id string, decision []byte) {
	if id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.max {
		for k := range c.entries {
			delete(c.entries, k)
			break
		}
	}
	c.entries[id] = requestDecisionEntry{at: time.Now(), decision: decision}
}

func (s *Server) authorised(r *http.Request) bool {
	got := r.Header.Get("x-axivow-capability")
	if got == "" {
		const prefix = "Bearer "
		if auth := r.Header.Get("Authorization"); len(auth) > len(prefix) && auth[:len(prefix)] == prefix {
			got = auth[len(prefix):]
		}
	}
	if len(got) != len(s.capability) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.capability)) == 1
}
