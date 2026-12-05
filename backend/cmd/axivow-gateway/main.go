package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
	"github.com/UzJu/Axivow/backend/internal/gateway/capture"
	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/heartbeat"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
	"github.com/UzJu/Axivow/backend/internal/gateway/pipeline"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/proxy"
	"github.com/UzJu/Axivow/backend/internal/gateway/quota"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/server"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

type dynamicRouter struct {
	cur atomic.Pointer[routing.Router]
}

func (d *dynamicRouter) set(r *routing.Router) { d.cur.Store(r) }

func (d *dynamicRouter) Match(host, path string) (routing.Route, bool) {
	r := d.cur.Load()
	if r == nil {
		return routing.Route{}, false
	}
	return r.Match(host, path)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "axivow-gateway:", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "path to gateway YAML config")
	healthcheck := flag.Bool("healthcheck", false, "probe the local /livez endpoint and exit")
	flag.Parse()
	if *configPath == "" {
		return errors.New("--config 必填")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if *healthcheck {
		return probeLivez(cfg)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	pub, err := readPublicKey(cfg.ControlPlane.BundlePublicKeyFile)
	if err != nil {
		return err
	}
	loader := policy.NewLoader(cfg, pub)
	if err := loader.LoadLastKnownGood(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn("last-known-good bundle not loaded", "error", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var mainToken string
	if raw, err := os.ReadFile(cfg.ControlPlane.TokenFile); err != nil {
		log.Warn("控制面令牌不可读取，凭证注入与 trace ingest 关闭", "error", err)
	} else {
		mainToken = strings.TrimSpace(string(raw))
	}
	// Scoped tokens keep bundle fetching, credential retrieval and ingest on
	// separate secrets. An empty field falls back to the main token; a scoped
	// file that is configured but unreadable or empty stops startup instead of
	// silently widening the main token.
	// The bundle loader reads the selected file on every refresh; validate the
	// configured file now so a broken bundle token fails startup.
	if _, err := gatewayToken(cfg.ControlPlane.BundleTokenFile, mainToken, "controlPlane.bundleTokenFile"); err != nil {
		return err
	}
	credentialToken, err := gatewayToken(cfg.ControlPlane.CredentialTokenFile, mainToken, "controlPlane.credentialTokenFile")
	if err != nil {
		return err
	}
	ingestToken, err := gatewayToken(cfg.ControlPlane.IngestTokenFile, mainToken, "controlPlane.ingestTokenFile")
	if err != nil {
		return err
	}

	reg := metrics.New()
	var auditIngest *audit.HTTPSink
	if cfg.Audit.Ingest && ingestToken != "" {
		auditIngest = audit.NewHTTPSink(cfg.ControlPlane.BaseURL, ingestToken)
	}
	sink := audit.NewSink(cfg.Audit.QueueSize, cfg.Audit.BatchSize, cfg.Audit.FlushInterval.Std(), func(ctx context.Context, batch []audit.Event) error {
		if auditIngest != nil {
			if err := auditIngest.WriteBatch(ctx, batch); err != nil {
				log.Warn("gateway audit ingest failed", "count", len(batch), "error", err)
				return err
			}
			log.Info("gateway audit ingested", "count", len(batch))
			return nil
		}
		for _, ev := range batch {
			log.Info("gateway audit", "event_id", ev.EventID, "decision", ev.Decision, "status", ev.HTTPStatus, "latency_ms", ev.LatencyMS)
		}
		return nil
	})
	go sink.Run(ctx)
	inspector := pipeline.New(nil, cfg.Limits.MaxInspectBodyBytes, "block", sink, reg, log)
	if cfg.Trace.CaptureEnabled {
		inspector.SetCaptureSample(cfg.Trace.CaptureSample)
	} else {
		log.Info("trace body capture disabled (trace.captureEnabled=false)")
	}
	eventSink := interface{ Write(events.Event) }(events.NewStore())
	traceSink := interface{ Write(trace.Trace) }(trace.NewStore())
	var eventDropper interface{ Dropped() uint64 }
	var traceDropper interface{ Dropped() uint64 }
	if cfg.Trace.Storage.Enabled {
		if ingestToken == "" {
			return errors.New("trace.storage.enabled 需要可读的 ingest 令牌文件（controlPlane.ingestTokenFile 或 tokenFile）")
		}
		es := events.NewAsyncSink(events.NewHTTPSink(cfg.ControlPlane.BaseURL, ingestToken), cfg.Trace.Storage.QueueSize, log)
		ts := trace.NewAsyncSink(trace.NewHTTPSink(cfg.ControlPlane.BaseURL, ingestToken), cfg.Trace.Storage.QueueSize, log)
		go es.Run(ctx)
		go ts.Run(ctx)
		eventSink, traceSink = es, ts
		eventDropper, traceDropper = es, ts
		log.Info("gateway trace ingest enabled", "control_plane", cfg.ControlPlane.BaseURL)
	}
	inspector.SetEvents(eventSink)
	inspector.SetTraceSink(traceSink)

	// Report data-plane liveness to the control plane so the console can tell
	// "no requests" from "gateway not running". The report uses the ingest
	// service token and carries no traffic data.
	if ingestToken != "" {
		hostname, _ := os.Hostname()
		instanceID := strings.TrimSpace(hostname + "/" + cfg.Listen.Address)
		reporter := heartbeat.NewReporter(cfg.ControlPlane.BaseURL, ingestToken, instanceID, buildVersion(), time.Now(), log)
		go reporter.Run(ctx)
	} else {
		log.Warn("gateway heartbeat disabled: no ingest token configured")
	}

	// Virtual-key auth is mandatory: startup fails when the HMAC secret is
	// missing, unreadable, world-readable, or does not belong to the bundle
	// signing key pair. Never fall through to unauthenticated credential
	// injection.
	hmacSecret, err := config.LoadKeyHMAC(cfg.Secrets.KeyHMACFile, pub)
	if err != nil {
		return err
	}
	verifier := auth.NewVerifier(nil, hmacSecret)

	if cfg.Limits.DefaultKeyRPM > 0 && verifier != nil {
		verifier.SetLimiter(quota.NewManager(cfg.Limits.DefaultKeyRPM, cfg.Limits.DefaultKeyTPM))
	}

	dr := &dynamicRouter{}
	apply := func() bool {
		b := loader.Current()
		if b == nil {
			return false
		}
		r, err := routing.New(b.Routes)
		if err != nil {
			log.Error("bundle routes invalid", "error", err)
			return false
		}
		var compiled *inspect.Compiled
		if len(b.Rules) > 0 {
			compiled, err = inspect.Compile(b.Detectors, b.Rules)
			if err != nil {
				log.Error("bundle rules invalid", "error", err)
				return false
			}
			// Response block rules can only be enforced when every route buffers
			// the whole response; otherwise the stream would be replayed after a
			// block decision. Reject the bundle and keep the previous one.
			if compiled.HasBlock("response") {
				for _, route := range b.Routes {
					if route.StreamingProfile != "strict" {
						log.Error("bundle rejected: response block rules require strict streamingProfile on every route",
							"hosts", route.Hosts, "paths", route.Paths, "streaming_profile", route.StreamingProfile)
						return false
					}
				}
			}
		}
		// Commit only after the whole bundle validated, so a rejected bundle
		// leaves routes, keys and rules on the previous revision.
		dr.set(r)
		if verifier != nil {
			verifier.SetKeys(b.Keys)
		}
		inspector.SetCompiled(compiled)
		return true
	}

	refreshCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if err := loader.Refresh(refreshCtx); err != nil {
		log.Warn("initial bundle refresh failed; using last-known-good if present", "error", err)
	}
	cancel()
	if !apply() {
		log.Warn("no bundle loaded; requests fail closed with policy_stale until the control plane is reachable", "failure_mode", cfg.FailureMode.Request)
	}

	var credential func(ctx context.Context, providerID string) (string, string, error)
	if credentialToken != "" {
		credClient := upstream.NewClient(cfg.ControlPlane.BaseURL, credentialToken)
		credential = func(ctx context.Context, providerID string) (string, string, error) {
			b := loader.Current()
			if b == nil {
				return "", "", nil
			}
			for _, p := range b.Providers {
				if p.ID != providerID || p.CredentialRef == "" {
					continue
				}
				value, err := credClient.Credential(ctx, p.CredentialRef)
				if err != nil {
					log.Error("provider credential unavailable", "provider", p.ID, "error", err)
					return "", "", err
				}
				return p.AuthHeader, value, nil
			}
			return "", "", nil
		}
	}

	var captureSink *capture.AsyncSink
	if cfg.Audit.CaptureBodies && ingestToken != "" {
		captureSink = capture.NewAsyncSink(capture.NewHTTPSink(cfg.ControlPlane.BaseURL, ingestToken), 2000, log)
		go captureSink.Run(ctx)
		log.Info("request body capture enabled",
			"request_max_bytes", cfg.Audit.RequestCaptureLimit(),
			"response_max_bytes", cfg.Audit.ResponseCaptureLimit())
	}

	// Queue sinks own their drop counters; mirror them into /metrics once a
	// second so saturation is visible without blocking the request path.
	go func() {
		sample := func() {
			reg.SetQueueDropped(metrics.QueueAudit, sink.Dropped())
			if eventDropper != nil {
				reg.SetQueueDropped(metrics.QueueEvents, eventDropper.Dropped())
			}
			if traceDropper != nil {
				reg.SetQueueDropped(metrics.QueueTrace, traceDropper.Dropped())
			}
			if captureSink != nil {
				reg.SetQueueDropped(metrics.QueueCapture, captureSink.Dropped())
			}
		}
		sample()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sample()
			}
		}
	}()

	// Readiness and the data-plane guard share the same staleness boundary:
	// a bundle is usable until ExpiresAt+maxStaleness.
	maxStaleness := cfg.ControlPlane.MaxStaleness.Std()
	if maxStaleness <= 0 {
		maxStaleness = 10 * time.Minute
	}

	srv := server.New(cfg, buildHandler(cfg, dr, loader, reg, inspector, verifier, credential, sink, captureSink), log)
	srv.SetReady(dr.cur.Load() != nil && !loader.StaleFor(time.Now(), maxStaleness))

	go func() {
		ticker := time.NewTicker(cfg.ControlPlane.PollInterval.Std())
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refreshCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				err := loader.Refresh(refreshCtx)
				cancel()
				if err != nil {
					log.Warn("bundle refresh failed", "error", err, "stale", loader.Stale(time.Now()))
					srv.SetReady(!loader.StaleFor(time.Now(), maxStaleness))
					continue
				}
				if apply() {
					srv.SetReady(!loader.StaleFor(time.Now(), maxStaleness))
				}
			}
		}
	}()

	log.Info("axivow gateway starting", "address", cfg.Listen.Address)
	return srv.Run(ctx)
}

// buildVersion returns the module version stamped by the build, or "" for
// local `go run` builds where it is "(devel)".
func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return ""
}

func probeLivez(cfg config.Config) error {
	scheme := "http"
	if cfg.Listen.TLS.CertFile != "" {
		scheme = "https"
	}
	host, port, err := net.SplitHostPort(cfg.Listen.Address)
	if err != nil {
		return fmt.Errorf("解析 listen.address: %w", err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // local liveness probe
		},
	}
	resp, err := client.Get(scheme + "://" + net.JoinHostPort(host, port) + "/livez")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("livez 状态码 %d", resp.StatusCode)
	}
	return nil
}

func buildHandler(cfg config.Config, dr *dynamicRouter, loader *policy.Loader, reg *metrics.Registry, inspector *pipeline.Inspector, verifier *auth.Verifier, credential func(ctx context.Context, providerID string) (string, string, error), auditSink *audit.Sink, captureSink *capture.AsyncSink) http.Handler {
	tr := proxy.NewTransport(cfg.Timeouts, cfg.Limits)
	resolve := func(id string) (*url.URL, bool) {
		b := loader.Current()
		if b == nil {
			return nil, false
		}
		for _, p := range b.Providers {
			if p.ID != id {
				continue
			}
			u, err := url.Parse(p.BaseURL)
			if err != nil {
				return nil, false
			}
			return u, true
		}
		return nil, false
	}
	opts := proxy.Options{
		Credential: credential,
		// Capacity limits are enforced before the strict branch buffers and
		// before non-streaming JSON is read; both fail closed when saturated.
		StrictMax: cfg.Limits.MaxStrictBufferBytes,
		JSONMax:   cfg.Limits.MaxResponseBufferBytes,
		StrictSem: make(chan struct{}, cfg.Limits.MaxConcurrentStrict),
	}

	if inspector != nil {
		opts.InspectJSON = func(ctx context.Context, body []byte) ([]byte, bool, error) {
			rec, _ := trace.RecorderFromContext(ctx)
			c := inspector.Compiled()
			if c == nil || !c.HasResponseRules("response") {
				if rec != nil {
					rec.ObserveJSON(body)
				}
				return body, false, nil
			}
			if rec != nil {
				rec.ObserveJSON(body)
			}
			out, blocked, findings, err := c.RedactJSON(body)
			if rec != nil && len(findings) > 0 {
				fs := make([]trace.Finding, 0, len(findings))
				for _, f := range findings {
					fs = append(fs, trace.Finding{
						RuleID: f.RuleID, Detector: f.Detector, Action: f.EffectiveAction,
						FieldPath: f.FieldPath, Count: 1,
					})
				}
				rec.AddResponseFindings(fs)
			}
			return out, blocked, err
		}
		opts.SSEWrap = func(ctx context.Context, route routing.Route, r io.Reader) io.ReadCloser {
			c := inspector.Compiled()
			rec, _ := trace.RecorderFromContext(ctx)
			switch strings.ToLower(route.Protocol) {
			case "anthropic", "messages":
				if rec != nil {
					return proxy.AnthropicSSERewriter(r, c, cfg.Limits.MaxSSEEventBytes, rec.ObserveAnthropicEvent)
				}
				return proxy.AnthropicSSERewriter(r, c, cfg.Limits.MaxSSEEventBytes)
			default:
				if rec != nil {
					return proxy.OpenAISSERewriter(r, c, cfg.Limits.MaxSSEEventBytes, rec.ObserveOpenAIEvent)
				}
				return proxy.OpenAISSERewriter(r, c, cfg.Limits.MaxSSEEventBytes)
			}
		}
		opts.ResponsePolicy = inspector.Compiled().HasResponseRules("response")
		opts.Strict = func(body []byte) ([]byte, bool, error) {
			c := inspector.Compiled()
			if c == nil {
				return body, false, nil
			}
			text := string(body)
			hits := c.ScanText(text, "response")
			blocked := false
			for _, h := range hits {
				// Observe-mode block rules only report would_block; only an
				// enforceable block may reject the buffered response.
				if c.EffectiveAction(h.RuleID) == "block" {
					blocked = true
					break
				}
			}
			return []byte(c.Redact(text, hits)), blocked, nil
		}
	}
	gateway := proxy.HandlerWithOptions(dr, resolve, tr, opts)
	if inspector != nil {
		gateway = inspector.Middleware(gateway)
	}
	if verifier != nil {
		gateway = verifier.Middleware(gateway)
	}
	// Route resolution must run before auth so per-route pass-through routes
	// can skip virtual-key verification.
	gateway = routing.Middleware(dr, gateway)
	if captureSink != nil {
		gateway = capture.MiddlewareWithLimits(
			captureSink,
			cfg.Audit.RequestCaptureLimit(),
			cfg.Audit.ResponseCaptureLimit(),
			auditSink.Emit,
			slog.Default(),
		)(gateway)
	}
	// Outermost guard: with failureMode.request=closed (default), reject
	// traffic once the bundle is missing or older than ExpiresAt+maxStaleness,
	// before routing, auth, capture or credential injection run.
	gateway = server.PolicyGuard(loader, cfg.ControlPlane.MaxStaleness.Std(), cfg.FailureMode.Request, reg)(gateway)
	// Capacity guards are outermost: an over-limit request is rejected before
	// routing, auth, capture, credential injection or audit. Health and metrics
	// are mounted on the mux below, outside these limits.
	gateway = server.BodyLimit(cfg.Limits.MaxRequestBodyBytes, reg)(gateway)
	gateway = server.ConcurrencyLimit(cfg.Limits.MaxConcurrentRequests, reg)(gateway)
	mux := http.NewServeMux()
	mux.Handle("/metrics", reg.Handler())
	mux.Handle("/", gateway)
	return mux
}

// gatewayToken resolves one scoped control-plane token. An empty scoped file
// falls back to the main token; a configured file that cannot be read or holds
// only whitespace aborts startup instead of silently reusing the main token.
func gatewayToken(file, fallback, field string) (string, error) {
	if file == "" {
		return fallback, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("读取 %s: %w", field, err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("%s %s 为空", field, file)
	}
	return token, nil
}

func readPublicKey(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 bundle 公钥: %w", err)
	}
	if block, _ := pem.Decode(data); block != nil {
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析 bundle 公钥: %w", err)
		}
		ed, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("bundle 公钥不是 ed25519")
		}
		return ed, nil
	}
	if len(data) == ed25519.PublicKeySize {
		return ed25519.PublicKey(data), nil
	}
	return nil, errors.New("bundle 公钥格式不支持（需要 PEM 或 32 字节 raw）")
}
