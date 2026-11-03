package events

import (
	"context"
	"log/slog"
	"sync/atomic"
)

// Writer persists one gateway finding. PG satisfies it.
type Writer interface {
	WriteRuntime(ctx context.Context, orgID string, ev Event) error
}

// AsyncSink enqueues findings so the data plane never waits on PostgreSQL.
// A full queue drops the event and counts it.
type AsyncSink struct {
	orgID   string
	w       Writer
	ch      chan Event
	log     *slog.Logger
	dropped atomic.Uint64
}

func NewAsyncSink(w Writer, orgID string, queue int, log *slog.Logger) *AsyncSink {
	if queue <= 0 {
		queue = 10000
	}
	if log == nil {
		log = slog.Default()
	}
	return &AsyncSink{orgID: orgID, w: w, ch: make(chan Event, queue), log: log}
}

func (s *AsyncSink) Write(ev Event) {
	select {
	case s.ch <- ev:
	default:
		s.dropped.Add(1)
	}
}

func (s *AsyncSink) Dropped() uint64 { return s.dropped.Load() }

// Run persists queued events until ctx is cancelled, then flushes the rest.
func (s *AsyncSink) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case ev := <-s.ch:
					s.persist(ev)
				default:
					return
				}
			}
		case ev := <-s.ch:
			s.persist(ev)
		}
	}
}

func (s *AsyncSink) persist(ev Event) {
	if err := s.w.WriteRuntime(context.Background(), s.orgID, ev); err != nil {
		s.log.Warn("gateway event persist failed", "trace_id", ev.TraceID, "error", err)
	}
}
