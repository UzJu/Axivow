// Package pipeline wires request inspection into the proxy chain.
package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
	"github.com/UzJu/Axivow/backend/internal/gateway/capture"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
	"github.com/UzJu/Axivow/backend/internal/gateway/quota"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type Inspector struct {
	registry   *protocol.Registry
	compiled   atomic.Pointer[inspect.Compiled]
	maxInspect int64
	mode       string
	sink       *audit.Sink
	metrics    *metrics.Registry
	events     interface{ Write(events.Event) }
	traces     interface{ Write(trace.Trace) }
	capture    string
	log        *slog.Logger
	seq        atomic.Uint64
	// replaceFields applies redaction edits to the request body. Nil means
	// protocol.ApplyFieldReplacements; tests may inject a failing variant.
	// It is instance state so parallel inspectors never share behavior.
	replaceFields func(body []byte, replacements map[string]string) ([]byte, error)
}

func (i *Inspector) applyReplacements(body []byte, replacements map[string]string) ([]byte, error) {
	if i.replaceFields != nil {
		return i.replaceFields(body, replacements)
	}
	return protocol.ApplyFieldReplacements(body, replacements)
}

func New(registry *protocol.Registry, maxInspect int64, mode string, sink *audit.Sink, reg *metrics.Registry, log *slog.Logger) *Inspector {
	if registry == nil {
		registry = protocol.DefaultRegistry()
	}
	if log == nil {
		log = slog.Default()
	}
	return &Inspector{registry: registry, maxInspect: maxInspect, mode: mode, sink: sink, metrics: reg, log: log}
}

func (i *Inspector) SetCompiled(c *inspect.Compiled) { i.compiled.Store(c) }

func (i *Inspector) Compiled() *inspect.Compiled { return i.compiled.Load() }

func (i *Inspector) SetEvents(s interface{ Write(events.Event) }) { i.events = s }

func (i *Inspector) SetTraceSink(s interface{ Write(trace.Trace) }) { i.traces = s }

// SetCaptureSample configures body capture sampling (10%/20%/50%/100%/high_risk_only).
func (i *Inspector) SetCaptureSample(sample string) { i.capture = sample }

func (i *Inspector) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := r.Header.Get("X-Request-Id")
		if reqID == "" {
			reqID = fmt.Sprintf("%d-%d", start.UnixNano(), i.seq.Add(1))
			r.Header.Set("X-Request-Id", reqID)
		}
		appID := r.Header.Get("X-Axivow-App")
		if appID == "" {
			if id, ok := auth.FromContext(r.Context()); ok {
				appID = id.AppID
			}
		}
		rec := trace.NewRecorder(start)
		r = r.WithContext(trace.WithRecorder(r.Context(), rec))
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		blocked := false
		if res, ok := quota.ReservationFromContext(r.Context()); ok {
			defer func() { res.Settle(rec.Tokens()) }()
		}
		if i.traces != nil {
			defer func() {
				label := strconv.Itoa(sw.status)
				if blocked {
					label = "blocked"
				}
				traceApp := appID
				if traceApp == "" {
					if id, ok := auth.FromContext(r.Context()); ok {
						traceApp = id.AppID
					}
				}
				i.traces.Write(rec.Trace(reqID, traceApp, label, time.Now()))
			}()
		}
		forward := func() { next.ServeHTTP(sw, r) }

		compiled := i.compiled.Load()
		if compiled == nil || r.Body == nil || r.Body == http.NoBody {
			model, proto := "", ""
			var bodyPrefix []byte
			if r.Body != nil && r.Body != http.NoBody {
				ct := r.Header.Get("Content-Type")
				if ct == "" || strings.HasPrefix(ct, "application/json") {
					prefix, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
					r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix), r.Body))
					bodyPrefix = prefix
					if len(prefix) <= 64<<10 {
						model = requestModel(prefix)
						rec.SetModel(model)
						rec.SetSession(requestSession(prefix))
					}
				}
				if ex, ok := i.registry.For(r.Host, r.URL.Path); ok {
					proto = ex.Name()
				}
			}
			if !modelAllowed(r.Context(), model) {
				writeError(sw, http.StatusForbidden, "model_not_allowed")
				i.record(r, audit.Event{Decision: "deny", Action: "model_not_allowed", AppID: appID, Model: model, Protocol: proto}, start, http.StatusForbidden)
				return
			}
			rec.AddSpan("inspect", time.Since(start), "ok")
			if i.capture != "" && trace.ShouldCapture(reqID, i.capture, false) {
				rec.SetCapture(true)
				if len(bodyPrefix) > 0 {
					rec.SetRequestContent(bodyPrefix)
				}
			}
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "no_rules", AppID: appID, Model: model, Protocol: proto}, start, sw.status)
			return
		}
		ct := r.Header.Get("Content-Type")
		if ct != "" && !strings.HasPrefix(ct, "application/json") {
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "skipped_content_type", AppID: appID}, start, sw.status)
			return
		}
		prefix, err := io.ReadAll(io.LimitReader(r.Body, i.maxInspect+1))
		if err != nil {
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "read_body_failed", AppID: appID}, start, sw.status)
			return
		}
		if int64(len(prefix)) > i.maxInspect {
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix), r.Body))
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "skipped_large_body", AppID: appID}, start, sw.status)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(prefix))
		rec.SetModel(requestModel(prefix))
		rec.SetSession(requestSession(prefix))
		if !modelAllowed(r.Context(), rec.Model()) {
			writeError(sw, http.StatusForbidden, "model_not_allowed")
			i.record(r, audit.Event{Decision: "deny", Action: "model_not_allowed", AppID: appID, Model: rec.Model()}, start, http.StatusForbidden)
			return
		}

		extractor, ok := i.registry.For(r.Host, r.URL.Path)
		if !ok {
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "no_protocol_match", AppID: appID, Model: rec.Model()}, start, sw.status)
			return
		}
		inspectStart := time.Now()
		fields, err := extractor.ExtractRequest(prefix)
		if err != nil {
			rec.AddSpan("inspect", time.Since(inspectStart), "parse_failed")
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "parse_failed", AppID: appID}, start, sw.status)
			return
		}
		d := compiled.Evaluate(fields, i.mode)
		rec.AddSpan("inspect", time.Since(inspectStart), "ok")
		ev := audit.Event{Decision: d.Action, Action: d.Action, Protocol: extractor.Name(), AppID: appID, Model: rec.Model()}
		if i.events != nil && len(d.Findings) > 0 {
			cats := map[string]bool{}
			for _, f := range d.Findings {
				cats[f.Detector] = true
			}
			list := make([]string, 0, len(cats))
			for c := range cats {
				list = append(list, c)
			}
			i.events.Write(events.Event{TraceID: reqID, AppID: appID, Model: rec.Model(), Direction: "request", Categories: list, Decision: d.Action, ObservedAt: time.Now()})
		}
		traceFindings := make([]trace.Finding, 0, len(d.Findings))
		for _, f := range d.Findings {
			ev.Findings = append(ev.Findings, audit.FindingSummary{
				RuleID: f.RuleID, Detector: f.Detector, FieldPath: f.FieldPath, Action: f.EffectiveAction, Count: 1,
			})
			traceFindings = append(traceFindings, trace.Finding{
				RuleID: f.RuleID, Detector: f.Detector, Action: f.EffectiveAction, FieldPath: f.FieldPath, Count: 1,
			})
		}
		rec.SetFindings(traceFindings)
		rec.SetDecision(d.Action)
		captured := false
		if i.capture != "" {
			force := d.Action != "allow" || len(d.Findings) > 0
			if trace.ShouldCapture(reqID, i.capture, force) {
				rec.SetCapture(true)
				captured = true
			}
		}
		if d.Action == "block" {
			blocked = true
			writeError(sw, http.StatusForbidden, "blocked_by_policy")
			i.record(r, ev, start, http.StatusForbidden)
			return
		}
		if d.Action == "redact" && len(d.Redactions) > 0 {
			out, err := i.applyReplacements(prefix, d.Redactions)
			if err != nil {
				i.log.Error("gateway redaction failed", "error", err)
				forward()
				i.record(r, audit.Event{
					Decision: "allow", Action: "redact_failed",
					Protocol: extractor.Name(), AppID: appID, Model: rec.Model(),
					Findings: ev.Findings,
				}, start, sw.status)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(out))
			r.ContentLength = int64(len(out))
			r.Header.Set("Content-Length", strconv.Itoa(len(out)))
			// Only the redacted body may be captured; observe/alert bodies
			// would preserve raw sensitive values and are never stored.
			if captured {
				rec.SetRequestContent(out)
			}
		} else if captured && d.Action == "allow" && len(d.Findings) == 0 {
			rec.SetRequestContent(prefix)
		}
		forward()
		i.record(r, ev, start, sw.status)
	})
}

// statusWriter captures the response status without hiding Flusher or
// ResponseController support from the proxy.
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status = code
		s.wroteHeader = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wroteHeader {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func modelAllowed(ctx context.Context, model string) bool {
	id, ok := auth.FromContext(ctx)
	if !ok || len(id.AllowedModels) == 0 || model == "" {
		return true
	}
	for _, m := range id.AllowedModels {
		if m == model {
			return true
		}
	}
	return false
}

func requestSession(body []byte) string {
	var v struct {
		Metadata struct {
			UserID string `json:"user_id"`
		} `json:"metadata"`
		User string `json:"user"`
	}
	_ = json.Unmarshal(body, &v)
	if v.Metadata.UserID != "" {
		return v.Metadata.UserID
	}
	return v.User
}

func requestModel(body []byte) string {
	var v struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &v)
	return v.Model
}

func (i *Inspector) record(r *http.Request, ev audit.Event, start time.Time, status int) {
	if id, ok := auth.FromContext(r.Context()); ok {
		ev.KeyID = id.KeyID
		if ev.AppID == "" {
			ev.AppID = id.AppID
		}
	}
	ev.EventID = r.Header.Get("X-Request-Id")
	if ev.EventID == "" {
		ev.EventID = time.Now().UTC().Format("20060102T150405.000000000")
	}
	ev.RequestID = ev.EventID
	ev.OccurredAt = time.Now()
	ev.LatencyMS = time.Since(start).Milliseconds()
	ev.HTTPStatus = status
	if rec, ok := trace.RecorderFromContext(r.Context()); ok {
		ev.TTFTMS = int64(rec.TTFT())
		ev.Stream = rec.Streaming()
	}
	if i.sink != nil {
		if !i.sink.Emit(ev) && i.metrics != nil {
			i.metrics.IncAuditDropped()
		}
		capture.MarkAudited(r.Context())
	}
	if i.metrics != nil {
		i.metrics.IncRequest(ev.Protocol, ev.HTTPStatus)
		for _, f := range ev.Findings {
			i.metrics.IncDetect(f.RuleID, f.Action)
		}
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": code, "code": code}})
}
