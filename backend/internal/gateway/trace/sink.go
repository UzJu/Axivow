package trace

import (
	"context"
	"log/slog"
	"sync/atomic"
)

// Writer persists a single trace. PG satisfies it.
type Writer interface {
	Write(ctx context.Context, t Trace) error
}

// AsyncSink keeps storage latency off the request path: Write only enqueues,
// a single background worker persists. A full queue drops the trace and counts
// it; it never blocks the data plane on the database.
type AsyncSink struct {
	w       Writer
	ch      chan Trace
	log     *slog.Logger
	dropped atomic.Uint64
}

func NewAsyncSink(w Writer, queue int, log *slog.Logger) *AsyncSink {
	if queue <= 0 {
		queue = 10000
	}
	if log == nil {
		log = slog.Default()
	}
	return &AsyncSink{w: w, ch: make(chan Trace, queue), log: log}
}

func (s *AsyncSink) Write(t Trace) {
	select {
	case s.ch <- t:
	default:
		s.dropped.Add(1)
	}
}

func (s *AsyncSink) Dropped() uint64 { return s.dropped.Load() }

// Run persists queued traces until ctx is cancelled, then flushes the rest.
func (s *AsyncSink) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case t := <-s.ch:
					s.persist(t)
				default:
					return
				}
			}
		case t := <-s.ch:
			s.persist(t)
		}
	}
}

func (s *AsyncSink) persist(t Trace) {
	if err := s.w.Write(context.Background(), t); err != nil {
		s.log.Warn("gateway trace persist failed", "trace_id", t.ID, "error", err)
	}
}
