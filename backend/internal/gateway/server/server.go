// Package server provides the gateway HTTP lifecycle and health endpoints.
package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
)

const (
	shutdownTimeout   = 60 * time.Second
	readHeaderTimeout = 10 * time.Second
	// defaultReadTimeout/defaultIdleTimeout mirror the config defaults and keep
	// directly constructed servers (tests, embedders) bounded as well.
	defaultReadTimeout = 30 * time.Second
	defaultIdleTimeout = 120 * time.Second
)

type Server struct {
	cfg     config.Config
	handler http.Handler
	log     *slog.Logger
	ready   atomic.Bool
	tls     *TLSReloader
	// shutdown and serve default to the http.Server methods. They are
	// unexported instance seams so tests can exercise failure branches;
	// production calls New and never sets them.
	shutdown func(context.Context) error
	serve    func(*http.Server, net.Listener) error
}

func New(cfg config.Config, handler http.Handler, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{cfg: cfg, handler: handler, log: log}
}

func (s *Server) SetReady(v bool) { s.ready.Store(v) }

func (s *Server) Ready() bool { return s.ready.Load() }

// Handler returns the full handler including health endpoints.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !s.ready.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/", s.handler)
	return recoverMiddleware(mux, s.log)
}

// Run listens until ctx is cancelled, then drains with a 60s timeout.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Listen.Address)
	if err != nil {
		return err
	}
	if s.cfg.Listen.TLS.CertFile != "" {
		reloader, err := NewTLSReloader(s.cfg.Listen.TLS.CertFile, s.cfg.Listen.TLS.KeyFile)
		if err != nil {
			_ = ln.Close()
			return err
		}
		s.tls = reloader
		ln = tls.NewListener(ln, &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: reloader.GetCertificate,
		})
	}
	srv := s.httpServer(ctx)

	errCh := make(chan error, 1)
	serve := s.serve
	if serve == nil {
		serve = func(srv *http.Server, ln net.Listener) error { return srv.Serve(ln) }
	}
	go func() {
		errCh <- serve(srv, ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		shutdown := s.shutdown
		if shutdown == nil {
			shutdown = srv.Shutdown
		}
		if err := shutdown(shutdownCtx); err != nil {
			s.log.Error("gateway shutdown", "error", err)
			return err
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// httpServer builds the HTTP server with the configured read and idle
// timeouts. WriteTimeout stays 0: SSE streams must not be cut off.
func (s *Server) httpServer(base context.Context) *http.Server {
	readTimeout := s.cfg.Limits.ServerReadTimeout.Std()
	if readTimeout <= 0 {
		readTimeout = defaultReadTimeout
	}
	idleTimeout := s.cfg.Limits.ServerIdleTimeout.Std()
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}
	return &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
}

// ConcurrencyLimit caps the number of data-plane requests in flight. Requests
// beyond the limit are rejected with 429 server_busy before routing, auth,
// capture or audit run. Health endpoints are mounted outside this middleware
// so /livez and /readyz stay answerable under saturation.
func ConcurrencyLimit(max int, reg *metrics.Registry) func(http.Handler) http.Handler {
	if max <= 0 {
		max = 2000
	}
	sem := make(chan struct{}, max)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			default:
				if reg != nil {
					reg.IncRequest("server_busy", http.StatusTooManyRequests)
				}
				writeJSONError(w, http.StatusTooManyRequests, "server_busy")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// BodyLimit rejects known oversized request bodies before anything else runs
// and, for chunked/unknown-length bodies, makes reads fail with
// *http.MaxBytesError past max so downstream code cannot treat truncation as a
// clean body. The proxy maps that error to 413 body_too_large.
func BodyLimit(max int64, reg *metrics.Registry) func(http.Handler) http.Handler {
	if max <= 0 {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > max {
				if reg != nil {
					reg.IncRequest("body_too_large", http.StatusRequestEntityTooLarge)
				}
				writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large")
				return
			}
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = http.MaxBytesReader(w, r.Body, max)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeJSONError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":{"message":%q,"code":%q}}`, code, code)
}

// StalenessSource reports whether traffic can still be served under the
// current policy bundle. *policy.Loader implements it via StaleFor.
type StalenessSource interface {
	StaleFor(now time.Time, maxStaleness time.Duration) bool
}

// PolicyGuard is the outermost data-plane middleware. With failureMode.request
// closed (the default) it rejects requests with 503 policy_stale when no
// bundle has ever loaded or the bundle expired more than maxStaleness ago.
// With "open" the request continues with whatever bundle state exists.
func PolicyGuard(source StalenessSource, maxStaleness time.Duration, failureMode string, reg *metrics.Registry) func(http.Handler) http.Handler {
	if maxStaleness <= 0 {
		maxStaleness = 10 * time.Minute
	}
	closed := failureMode != "open"
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if closed && source.StaleFor(time.Now(), maxStaleness) {
				if reg != nil {
					reg.IncRequest("policy_stale", http.StatusServiceUnavailable)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"message":"policy_stale","code":"policy_stale"}}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func recoverMiddleware(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v) // client/stream aborted; net/http handles it quietly
				}
				log.Error("gateway panic", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"message":"internal_error"}}`))
			}
		}()
		next.ServeHTTP(w, r)
	})
}
