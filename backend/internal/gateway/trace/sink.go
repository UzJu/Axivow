package trace

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Writer persists a single trace.
type Writer interface {
	Write(ctx context.Context, t Trace) error
}

// AsyncSink keeps storage latency off the request path: Write only enqueues,
// a background worker persists. A full queue drops the trace and counts it;
// it never blocks the data plane. Batch-capable writers receive up to
// batchSize traces per call.
type AsyncSink struct {
	w       Writer
	ch      chan Trace
	log     *slog.Logger
	dropped atomic.Uint64
	batch   int
	flush   time.Duration
}

func NewAsyncSink(w Writer, queue int, log *slog.Logger) *AsyncSink {
	if queue <= 0 {
		queue = 10000
	}
	if log == nil {
		log = slog.Default()
	}
	return &AsyncSink{w: w, ch: make(chan Trace, queue), log: log, batch: 200, flush: time.Second}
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
	ticker := time.NewTicker(s.flush)
	defer ticker.Stop()
	var buf []Trace
	flush := func() {
		if len(buf) == 0 {
			return
		}
		batch := buf
		buf = nil
		if bw, ok := s.w.(BatchWriter); ok {
			if err := bw.WriteBatch(context.Background(), batch); err != nil {
				s.log.Warn("gateway trace ingest failed", "count", len(batch), "error", err)
			}
			return
		}
		for _, t := range batch {
			s.persist(t)
		}
	}
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case t := <-s.ch:
					buf = append(buf, t)
				default:
					flush()
					return
				}
			}
		case t := <-s.ch:
			buf = append(buf, t)
			if len(buf) >= s.batch {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (s *AsyncSink) persist(t Trace) {
	if err := s.w.Write(context.Background(), t); err != nil {
		s.log.Warn("gateway trace persist failed", "trace_id", t.ID, "error", err)
	}
}
