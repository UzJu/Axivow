// Package pipeline wires request inspection into the proxy chain.
package pipeline

import (
	"bytes"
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
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/metrics"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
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
	log        *slog.Logger
	seq        atomic.Uint64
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

func (i *Inspector) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := r.Header.Get("X-Request-Id")
		if reqID == "" {
			reqID = fmt.Sprintf("%d-%d", start.UnixNano(), i.seq.Add(1))
		}
		appID := r.Header.Get("X-Axivow-App")
		status := "200"
		if i.traces != nil {
			defer func() {
				i.traces.Write(trace.Trace{
					ID: reqID, AppID: appID,
					Status: status, StartedAt: start,
					LatencyMS: int(time.Since(start).Milliseconds()),
				})
			}()
		}
		compiled := i.compiled.Load()
		if compiled == nil || r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		ct := r.Header.Get("Content-Type")
		if ct != "" && !strings.HasPrefix(ct, "application/json") {
			next.ServeHTTP(w, r)
			return
		}
		prefix, err := io.ReadAll(io.LimitReader(r.Body, i.maxInspect+1))
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		if int64(len(prefix)) > i.maxInspect {
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix), r.Body))
			i.record(r, audit.Event{Decision: "allow", Action: "skipped_large_body"}, start)
			next.ServeHTTP(w, r)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(prefix))

		extractor, ok := i.registry.For(r.Host, r.URL.Path)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		fields, err := extractor.ExtractRequest(prefix)
		if err != nil {
			i.record(r, audit.Event{Decision: "allow", Action: "parse_failed"}, start)
			next.ServeHTTP(w, r)
			return
		}
		d := compiled.Evaluate(fields, i.mode)
		ev := audit.Event{Decision: d.Action, Action: d.Action, Protocol: extractor.Name()}
		if i.events != nil && len(d.Findings) > 0 {
			cats := map[string]bool{}
			for _, f := range d.Findings {
				cats[f.Detector] = true
			}
			list := make([]string, 0, len(cats))
			for c := range cats {
				list = append(list, c)
			}
			i.events.Write(events.Event{TraceID: reqID, AppID: appID, Direction: "request", Categories: list, Decision: d.Action})
		}
		for _, f := range d.Findings {
			ev.Findings = append(ev.Findings, audit.FindingSummary{
				RuleID: f.RuleID, Detector: f.Detector, FieldPath: f.FieldPath, Action: f.EffectiveAction, Count: 1,
			})
		}
		if d.Action == "block" {
			status = "blocked"
			i.record(r, ev, start)
			writeError(w, http.StatusForbidden, "blocked_by_policy")
			return
		}
		if d.Action == "redact" && len(d.Redactions) > 0 {
			out, err := protocol.ApplyFieldReplacements(prefix, d.Redactions)
			if err != nil {
				i.log.Error("gateway redaction failed", "error", err)
				i.record(r, audit.Event{Decision: "allow", Action: "redact_failed"}, start)
				next.ServeHTTP(w, r)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(out))
			r.ContentLength = int64(len(out))
			r.Header.Set("Content-Length", strconv.Itoa(len(out)))
		}
		i.record(r, ev, start)
		next.ServeHTTP(w, r)
	})
}

func (i *Inspector) record(r *http.Request, ev audit.Event, start time.Time) {
	ev.EventID = r.Header.Get("X-Request-Id")
	if ev.EventID == "" {
		ev.EventID = time.Now().UTC().Format("20060102T150405.000000000")
	}
	ev.RequestID = ev.EventID
	ev.OccurredAt = time.Now()
	ev.LatencyMS = time.Since(start).Milliseconds()
	if i.sink != nil {
		if !i.sink.Emit(ev) && i.metrics != nil {
			i.metrics.IncAuditDropped()
		}
	}
	if i.metrics != nil {
		i.metrics.IncRequest(ev.Protocol, http.StatusOK)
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
