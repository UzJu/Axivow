package helper

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
	}
	go func() { _ = s.http.Serve(ln) }()
	s.startExecutableWatch()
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

func (s *Server) handleHook(w http.ResponseWriter, r *http.Request, opts Options) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	policy := runtime.LoadPolicy(opts.PolicyPath)
	product, ad := resolveAdapter(r, opts)
	if ad == nil {
		http.Error(w, "未知产品："+string(product), http.StatusNotFound)
		return
	}
	handler, ok := integration.HookHandlerFor(ad)
	if !ok {
		// 产品没有已验证的同步 Hook 能力：明确拒绝，不伪造决策。
		http.Error(w, "产品 "+string(ad.Descriptor().ID)+" 未提供同步 Hook 处理", http.StatusNotImplemented)
		return
	}
	instanceID := ad.InstanceID(opts.Home)
	var out bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(body), &out, policy, opts.SpoolPath, instanceID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Bytes())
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

// BatchRequest is the observe-event batch envelope: the plugin forwards the
// same bridge envelope it would send per event. The hook process reuses it to
// POST one observation event at a time.
type BatchRequest struct {
	Schema string            `json:"schema"`
	Events []json.RawMessage `json:"events"`
}

// BatchRejection reports one event the helper rejected inside an accepted batch.
type BatchRejection struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

// BatchResponse summarizes an accepted observation batch.
type BatchResponse struct {
	Accepted int              `json:"accepted"`
	Rejected []BatchRejection `json:"rejected,omitempty"`
}

// handleEvents accepts a bounded batch of observation envelopes and feeds each
// through the product's HookHandler. One malformed event does not discard the
// rest; rejected entries are reported by index.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, opts Options) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	product, ad := resolveAdapter(r, opts)
	if ad == nil {
		http.Error(w, "未知产品："+string(product), http.StatusNotFound)
		return
	}
	handler, ok := integration.HookHandlerFor(ad)
	if !ok {
		http.Error(w, "产品 "+string(ad.Descriptor().ID)+" 未提供同步 Hook 处理", http.StatusNotImplemented)
		return
	}
	var batch BatchRequest
	if err := json.Unmarshal(body, &batch); err != nil {
		http.Error(w, "批量事件格式无效", http.StatusBadRequest)
		return
	}
	if len(batch.Events) > MaxBatchEvents {
		http.Error(w, "批量事件数量超限", http.StatusBadRequest)
		return
	}
	policy := runtime.LoadPolicy(opts.PolicyPath)
	instanceID := ad.InstanceID(opts.Home)
	resp := BatchResponse{}
	for i, raw := range batch.Events {
		var out bytes.Buffer
		if err := handler.HandleHook(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID); err != nil {
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: err.Error()})
			continue
		}
		resp.Accepted++
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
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
