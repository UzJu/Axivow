// Package pipeline wires request inspection into the proxy chain.
package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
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
		// Audit, trace and request-log primary keys and the body-capture
		// sampling hash must never come from a client-supplied header: reusing
		// a known X-Request-Id would let a caller collapse audit/trace rows via
		// ON CONFLICT and evade sampling. The capture middleware (outermost)
		// generates a server id and vouches for it through request state; the
		// internal header is accepted only with that voucher, because a client
		// can send it too when capture is disabled.
		reqID := r.Header.Get(capture.RequestIDHeader)
		if id, ok := capture.ServerRequestID(r.Context()); ok {
			reqID = id
		} else {
			reqID = ""
		}
		if reqID == "" {
			reqID = capture.NewRequestID()
		}
		// Publish the resolved id for downstream consumers; this overwrites any
		// client-supplied value in the internal header.
		r.Header.Set(capture.RequestIDHeader, reqID)
		// The calling key owns the request: its AppID always wins so a client
		// cannot attribute audit rows to another application via X-Axivow-App.
		// Only pass-through requests without a verified identity may use the
		// header.
		appID := ""
		if id, ok := auth.FromContext(r.Context()); ok {
			appID = id.AppID
		} else {
			appID = r.Header.Get("X-Axivow-App")
		}
		// Share the resolved app with the capture fallback audit so both
		// records attribute the request identically.
		capture.SetAppID(r.Context(), appID)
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
				t := rec.Trace(reqID, appID, label, time.Now())
				// Key and upstream dimensions come from the same request contexts
				// the audit event uses, so trace filters stay aligned with audit.
				if id, ok := auth.FromContext(r.Context()); ok {
					t.KeyID = id.KeyID
				}
				if route, ok := routing.FromContext(r.Context()); ok {
					t.Provider = route.Provider
					t.RouteID = route.EffectiveID()
				}
				i.traces.Write(t)
			}()
		}
		forward := func() { next.ServeHTTP(sw, r) }

		compiled := i.compiled.Load()
		// Expose the runtime response-rule state to the proxy through the
		// per-request Recorder; ModifyResponse only sees Options and cannot
		// query the inspector.
		rec.SetResponseRulesActive(compiled != nil && compiled.HasResponseRules("response"))
		// enforceRequest marks requests with active request-direction rules that
		// must not be forwarded when they cannot be inspected. HasRedaction
		// already covers block rules (both modify the payload), so it is the
		// single predicate. Observe mode never enforces (the decision is
		// forwarded as would-block), matching Compiled.Evaluate.
		enforceRequest := compiled != nil && i.mode != "observe" && compiled.HasRedaction("request")
		// Any response rule enables the deferred end-of-response scan. Redact and
		// block rules still inspect/rewrite each stream event in the SSE
		// rewriters; the accumulated text is scanned exactly once after the
		// response finishes and is the only source of response findings, so a
		// redact/block stream no longer drops alert/observe hits. It never
		// rewrites bytes already sent to the client.
		if compiled != nil && compiled.HasResponseRules("response") {
			rec.SetResponseScan(true)
		}
		// forced marks requests that cannot be forwarded without an enforcement
		// decision: request-direction block/redact rules, or a key restricted to
		// an explicit model allowlist.
		forced := forcedInspection(r.Context(), compiled)
		if compiled == nil || r.Body == nil || r.Body == http.NoBody {
			ct := r.Header.Get("Content-Type")
			model, proto := "", ""
			var bodyPrefix []byte
			if r.Body != nil && r.Body != http.NoBody {
				if forced && ct != "" && !isJSONContentType(ct) {
					writeError(sw, http.StatusUnsupportedMediaType, "unsupported_content_type")
					i.record(r, audit.Event{Decision: "deny", Action: "rejected_content_type", AppID: appID}, start, http.StatusUnsupportedMediaType)
					return
				}
				if ct == "" || isJSONContentType(ct) {
					limit := int64(64 << 10)
					if forced {
						// A model allowlist applies to the whole body; a body that
						// exceeds the inspect limit cannot be parsed reliably.
						limit = i.maxInspect + 1
					}
					prefix, err := io.ReadAll(io.LimitReader(r.Body, limit))
					if err != nil {
						i.rejectUnreadableBody(sw, r, appID, start, err, rec)
						return
					}
					r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix), r.Body))
					bodyPrefix = prefix
					if forced && int64(len(prefix)) > i.maxInspect {
						writeError(sw, http.StatusRequestEntityTooLarge, "body_too_large_for_policy")
						i.record(r, audit.Event{Decision: "deny", Action: "rejected_large_body", AppID: appID}, start, http.StatusRequestEntityTooLarge)
						return
					}
					if int64(len(prefix)) <= limit {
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
		if ct != "" && !isJSONContentType(ct) {
			if forced {
				writeError(sw, http.StatusUnsupportedMediaType, "unsupported_content_type")
				i.record(r, audit.Event{Decision: "deny", Action: "rejected_content_type", AppID: appID}, start, http.StatusUnsupportedMediaType)
				return
			}
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "skipped_content_type", AppID: appID}, start, sw.status)
			return
		}
		prefix, err := io.ReadAll(io.LimitReader(r.Body, i.maxInspect+1))
		if err != nil {
			// An unreadable (truncated, timed-out or oversized) body cannot be
			// inspected; forwarding it would silently skip request DLP.
			i.rejectUnreadableBody(sw, r, appID, start, err, rec)
			return
		}
		if int64(len(prefix)) > i.maxInspect {
			if forced {
				writeError(sw, http.StatusRequestEntityTooLarge, "body_too_large_for_policy")
				i.record(r, audit.Event{Decision: "deny", Action: "rejected_large_body", AppID: appID}, start, http.StatusRequestEntityTooLarge)
				return
			}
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
			rec.AddSpan("request_coverage", time.Since(start), "no_protocol_match")
			if enforceRequest {
				writeError(sw, http.StatusUnsupportedMediaType, "no_protocol_match")
				i.record(r, audit.Event{Decision: "deny", Action: "no_protocol_match", AppID: appID, Model: rec.Model()}, start, http.StatusUnsupportedMediaType)
				return
			}
			forward()
			i.record(r, audit.Event{Decision: "allow", Action: "no_protocol_match", AppID: appID, Model: rec.Model()}, start, sw.status)
			return
		}
		inspectStart := time.Now()
		fields, err := extractor.ExtractRequest(prefix)
		if err != nil {
			// 无法完整检查与结构解析失败是两件事：前者说明请求合法但存在
			// 读不到正文的位置，强制模式下必须拒绝，不能当成“没有敏感文本”。
			if errors.Is(err, protocol.ErrIncompleteInspection) {
				rec.AddSpan("inspect", time.Since(inspectStart), "incomplete_inspection")
				rec.AddSpan("request_coverage", time.Since(inspectStart), "incomplete_inspection")
				if enforceRequest {
					writeError(sw, http.StatusBadRequest, "incomplete_inspection")
					i.record(r, audit.Event{Decision: "deny", Action: "incomplete_inspection", AppID: appID, Model: rec.Model()}, start, http.StatusBadRequest)
					return
				}
				forward()
				i.record(r, audit.Event{Decision: "allow", Action: "incomplete_inspection", AppID: appID, Model: rec.Model()}, start, sw.status)
				return
			}
			rec.AddSpan("inspect", time.Since(inspectStart), "parse_failed")
			rec.AddSpan("request_coverage", time.Since(inspectStart), "parse_failed")
			if enforceRequest {
				writeError(sw, http.StatusBadRequest, "parse_failed")
				i.record(r, audit.Event{Decision: "deny", Action: "parse_failed", AppID: appID, Model: rec.Model()}, start, http.StatusBadRequest)
				return
			}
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
				// The redaction decision was already made, so forwarding the raw
				// body would leak exactly what the rules required to mask.
				writeError(sw, http.StatusInternalServerError, "redact_failed")
				i.record(r, audit.Event{
					Decision: "deny", Action: "redact_failed",
					Protocol: extractor.Name(), AppID: appID, Model: rec.Model(),
					Findings: ev.Findings,
				}, start, http.StatusInternalServerError)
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

// rejectUnreadableBody fails a request whose body could not be read. A body
// cut off by http.MaxBytesReader maps to 413/body_too_large; any other read
// error maps to 400/read_body_failed. The request is never forwarded: an
// uninspected body would bypass the active request rules.
func (i *Inspector) rejectUnreadableBody(sw *statusWriter, r *http.Request, appID string, start time.Time, err error, rec *trace.Recorder) {
	status, code := http.StatusBadRequest, "read_body_failed"
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		status, code = http.StatusRequestEntityTooLarge, "body_too_large"
	}
	rec.AddSpan("request_coverage", time.Since(start), code)
	writeError(sw, status, code)
	i.record(r, audit.Event{Decision: "deny", Action: code, AppID: appID, Model: rec.Model()}, start, status)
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

// forcedInspection reports whether the request must be inspected before it is
// forwarded: a request-direction block/redact rule exists, or the calling key
// is bound to an explicit model allowlist.
func forcedInspection(ctx context.Context, c *inspect.Compiled) bool {
	if c.HasRedaction("request") {
		return true
	}
	id, ok := auth.FromContext(ctx)
	return ok && len(id.AllowedModels) > 0
}

func isJSONContentType(ct string) bool {
	return strings.HasPrefix(ct, "application/json")
}

func modelAllowed(ctx context.Context, model string) bool {
	id, ok := auth.FromContext(ctx)
	if !ok || len(id.AllowedModels) == 0 {
		return true
	}
	// A key restricted to an allowlist cannot authorize a request whose model is
	// unknown (for example a non-JSON or truncated body); forwarding it would
	// bypass the allowlist.
	if model == "" {
		return false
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
	// The matched route identifies which gateway route carried the request.
	// Legacy routes without an explicit id fall back to the deterministic
	// EffectiveID the console also reads, so route filters stay aligned.
	if route, ok := routing.FromContext(r.Context()); ok {
		ev.RouteID = route.EffectiveID()
		if ev.Provider == "" {
			ev.Provider = route.Provider
		}
		if ev.Protocol == "" {
			ev.Protocol = route.Protocol
		}
	}
	// Always use the server-generated id; the client's own X-Request-Id stays
	// only as request metadata in the captured request text.
	ev.EventID = r.Header.Get(capture.RequestIDHeader)
	if ev.EventID == "" {
		ev.EventID = capture.NewRequestID()
	}
	ev.RequestID = ev.EventID
	ev.OccurredAt = time.Now()
	ev.LatencyMS = time.Since(start).Milliseconds()
	ev.HTTPStatus = status
	if rec, ok := trace.RecorderFromContext(r.Context()); ok {
		ev.TTFTMS = int64(rec.TTFT())
		ev.Stream = rec.Streaming()
		i.collectResponseFindings(rec, &ev)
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

const (
	// responseFieldPath labels findings produced by the end-of-response text
	// scan; it has no JSON path because the value is the concatenated model
	// output.
	responseFieldPath = "$response"
	// maxResponseFindings bounds aggregated response findings per request.
	maxResponseFindings = 100
	// responseTruncatedRuleID/action mark a response scan that only covered the
	// first trace.MaxResponseScanBytes of model output. It is recorded as a
	// finding instead of silently reporting full coverage.
	responseTruncatedRuleID = "gateway.response_scan_truncated"
	responseTruncatedAction = "truncated"
)

var actionRank = map[string]int{
	"allow":        0,
	"alert":        1,
	"would_redact": 2,
	"redact":       3,
	"would_block":  4,
	"block":        5,
}

// collectResponseFindings finishes the deferred response inspection: it scans
// the accumulated stream text exactly once, then appends the response findings
// to the audit event and emits a response-direction sensitivity event. It
// never touches the request-direction decision semantics.
func (i *Inspector) collectResponseFindings(rec *trace.Recorder, ev *audit.Event) {
	if rec.ResponseScanEnabled() && rec.MarkResponseScanned() {
		text, truncated := rec.ResponseText()
		if c := i.compiled.Load(); c != nil && text != "" {
			rec.AddResponseFindings(aggregateResponseHits(c, text))
		}
		if truncated {
			rec.AddResponseFindings([]trace.Finding{{
				RuleID:    responseTruncatedRuleID,
				Action:    responseTruncatedAction,
				FieldPath: responseFieldPath,
				Count:     1,
			}})
		}
	}
	findings := rec.ResponseFindings()
	if len(findings) == 0 {
		return
	}
	for _, f := range findings {
		ev.Findings = append(ev.Findings, audit.FindingSummary{
			RuleID: f.RuleID, Detector: f.Detector, FieldPath: f.FieldPath, Action: f.Action, Count: f.Count,
		})
	}
	if i.events == nil {
		return
	}
	categories := make([]string, 0, len(findings))
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Detector == "" || seen[f.Detector] {
			continue
		}
		seen[f.Detector] = true
		categories = append(categories, f.Detector)
	}
	model := ev.Model
	if model == "" {
		model = rec.Model()
	}
	i.events.Write(events.Event{
		TraceID:    ev.EventID,
		AppID:      ev.AppID,
		Model:      model,
		Direction:  "response",
		Categories: categories,
		Decision:   responseDecision(findings),
		ObservedAt: time.Now(),
	})
}

// aggregateResponseHits groups hits by rule into trace findings (count per
// rule), bounded by maxResponseFindings distinct findings.
func aggregateResponseHits(c *inspect.Compiled, text string) []trace.Finding {
	hits := c.ScanText(text, "response")
	if len(hits) == 0 {
		return nil
	}
	type key struct {
		rule, detector, action string
	}
	counts := map[key]int{}
	order := make([]key, 0, len(hits))
	for _, h := range hits {
		k := key{rule: h.RuleID, detector: h.Detector, action: c.EffectiveAction(h.RuleID)}
		if _, ok := counts[k]; !ok {
			if len(order) >= maxResponseFindings {
				continue
			}
			order = append(order, k)
		}
		counts[k]++
	}
	out := make([]trace.Finding, 0, len(order))
	for _, k := range order {
		out = append(out, trace.Finding{
			RuleID:    k.rule,
			Detector:  k.detector,
			Action:    k.action,
			FieldPath: responseFieldPath,
			Count:     counts[k],
		})
	}
	return out
}

// responseDecision returns the highest effective action among response
// findings; a truncation-only result is reported as "truncated".
func responseDecision(findings []trace.Finding) string {
	decision, rank := "", 0
	for _, f := range findings {
		if r := actionRank[f.Action]; r > rank {
			decision, rank = f.Action, r
		}
	}
	if decision == "" {
		return responseTruncatedAction
	}
	return decision
}
