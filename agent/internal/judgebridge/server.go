package judgebridge

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	defaultLoopbackAddr = "127.0.0.1:0"
	judgePath           = "/v1/judge"
	authorizePath       = "/v1/authorize"
	capabilityHeader    = "x-axivow-capability"
	maxJudgeBodyBytes   = 2 << 20
	// defaultAuthorizeTimeout bounds one authorization handler call server-side.
	// The caller's HTTP timeout is normally shorter (the helper budget is 500ms).
	defaultAuthorizeTimeout = 2 * time.Second
)

// Handler evaluates one request. It must honor the context deadline and must
// not return a deny itself.
type Handler func(context.Context, Request) (Response, error)

// AuthorizeHandler evaluates one synchronous tool/data authorization request.
// It must honor the context deadline and return an error instead of inventing
// an effect when the backend is unavailable.
type AuthorizeHandler func(context.Context, AuthorizeRequest) (AuthorizeResponse, error)

// Options configures the loopback judge bridge.
type Options struct {
	Addr             string
	Capability       string
	Handler          Handler
	AuthorizeHandler AuthorizeHandler
}

// Server is a running loopback bridge.
type Server struct {
	ln         net.Listener
	http       *http.Server
	url        string
	capability string
}

// Start binds a loopback HTTP endpoint. Non-loopback addresses are rejected.
func Start(opts Options) (*Server, error) {
	if opts.Handler == nil {
		return nil, errors.New("judge bridge: Handler 不能为空")
	}
	capability := strings.TrimSpace(opts.Capability)
	if capability == "" {
		var err error
		capability, err = NewCapability()
		if err != nil {
			return nil, err
		}
	}
	addr := opts.Addr
	if addr == "" {
		addr = defaultLoopbackAddr
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("judge bridge 地址无效: %w", err)
	}
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return nil, fmt.Errorf("judge bridge 只允许 loopback，拒绝 %q", host)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{
		ln:         ln,
		url:        "http://" + ln.Addr().String(),
		capability: capability,
	}
	mux := http.NewServeMux()
	mux.HandleFunc(judgePath, func(w http.ResponseWriter, r *http.Request) {
		s.handle(w, r, opts.Handler)
	})
	mux.HandleFunc(authorizePath, func(w http.ResponseWriter, r *http.Request) {
		s.handleAuthorize(w, r, opts.AuthorizeHandler)
	})
	s.http = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       185 * time.Second,
		WriteTimeout:      185 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	go func() { _ = s.http.Serve(ln) }()
	return s, nil
}

// URL returns the bridge base URL.
func (s *Server) URL() string { return s.url }

// Capability returns the per-user capability.
func (s *Server) Capability() string { return s.capability }

// Close stops the bridge.
func (s *Server) Close() error { return s.http.Close() }

func (s *Server) handle(w http.ResponseWriter, r *http.Request, handler Handler) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(capabilityHeader)), []byte(s.capability)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJudgeBodyBytes+1))
	if err != nil || len(body) > maxJudgeBodyBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var req Request
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "invalid judge request", http.StatusBadRequest)
		return
	}
	timeout := time.Duration(req.DeadlineMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	resp, err := handler(ctx, req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(Response{Verdict: "undetermined", ErrorCode: "judgment_unavailable"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request, handler AuthorizeHandler) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(capabilityHeader)), []byte(s.capability)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJudgeBodyBytes+1))
	if err != nil || len(body) > maxJudgeBodyBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var req AuthorizeRequest
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "invalid authorize request", http.StatusBadRequest)
		return
	}
	if handler == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(AuthorizeResponse{ReasonCode: "authorization_unsupported"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), defaultAuthorizeTimeout)
	defer cancel()
	resp, err := handler(ctx, req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(AuthorizeResponse{ReasonCode: "authorization_unavailable"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
