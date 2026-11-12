// Package audit buffers gateway request metadata without bodies.
package audit

import (
	"context"
	"sync/atomic"
	"time"
)

type FindingSummary struct {
	RuleID    string `json:"rule_id"`
	Detector  string `json:"detector"`
	FieldPath string `json:"field_path,omitempty"`
	Action    string `json:"action"`
	Count     int    `json:"count"`
}

// Event intentionally contains metadata only. Bodies, prompts, credentials and
// raw PII must never be added to this struct.
type Event struct {
	EventID    string    `json:"event_id"`
	OccurredAt time.Time `json:"occurred_at"`
	// ActorType/ActorID/ActorName attribute control-plane and sensitive-read
	// events to the authenticated console user. They stay empty for per-request
	// data-plane audits and service-token paths. Only identifiers and the
	// username are recorded; never credentials or request bodies.
	ActorType      string           `json:"actor_type,omitempty"`
	ActorID        string           `json:"actor_id,omitempty"`
	ActorName      string           `json:"actor_name,omitempty"`
	TenantID       string           `json:"tenant_id,omitempty"`
	AppID          string           `json:"app_id,omitempty"`
	KeyID          string           `json:"key_id,omitempty"`
	RequestID      string           `json:"request_id,omitempty"`
	RouteID        string           `json:"route_id,omitempty"`
	Protocol       string           `json:"protocol,omitempty"`
	Provider       string           `json:"provider,omitempty"`
	Model          string           `json:"model,omitempty"`
	Decision       string           `json:"decision,omitempty"`
	MatchedRuleIDs []string         `json:"matched_rule_ids,omitempty"`
	Action         string           `json:"action,omitempty"`
	HTTPStatus     int              `json:"http_status,omitempty"`
	LatencyMS      int64            `json:"latency_ms,omitempty"`
	TTFTMS         int64            `json:"ttft_ms,omitempty"`
	Stream         bool             `json:"stream,omitempty"`
	Findings       []FindingSummary `json:"findings,omitempty"`
}

type Sink struct {
	ch       chan Event
	dropped  atomic.Uint64
	flush    func(context.Context, []Event) error
	batch    int
	interval time.Duration
}

func NewSink(size, batch int, interval time.Duration, flush func(context.Context, []Event) error) *Sink {
	if size <= 0 {
		size = 10000
	}
	if batch <= 0 {
		batch = 500
	}
	if interval <= 0 {
		interval = 2 * time.Second
	}
	return &Sink{ch: make(chan Event, size), flush: flush, batch: batch, interval: interval}
}

// Emit is non-blocking. It returns false and increments Dropped when full.
func (s *Sink) Emit(ev Event) bool {
	select {
	case s.ch <- ev:
		return true
	default:
		s.dropped.Add(1)
		return false
	}
}

func (s *Sink) Dropped() uint64 { return s.dropped.Load() }

func (s *Sink) Run(ctx context.Context) {
	if s.flush == nil {
		return
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	buf := make([]Event, 0, s.batch)
	doFlush := func() {
		if len(buf) == 0 {
			return
		}
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.flush(flushCtx, buf)
		cancel()
		buf = buf[:0]
	}
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case ev := <-s.ch:
					buf = append(buf, ev)
					if len(buf) >= s.batch {
						doFlush()
					}
				default:
					doFlush()
					return
				}
			}
		case ev := <-s.ch:
			buf = append(buf, ev)
			if len(buf) >= s.batch {
				doFlush()
			}
		case <-ticker.C:
			doFlush()
		}
	}
}
