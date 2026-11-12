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

// maxQueueBytes bounds the queued trace payloads, not just their count: one
// trace can carry megabytes of captured bodies, so a count-only bound could
// retain gigabytes while the backend is slow.
const maxQueueBytes = 256 << 20

// AsyncSink keeps storage latency off the request path: Write only enqueues,
// a background worker persists. A full queue or exceeded byte budget drops the
// trace and counts it; it never blocks the data plane. Batch-capable writers
// receive up to batchSize traces per call.
type AsyncSink struct {
	w           Writer
	ch          chan Trace
	log         *slog.Logger
	dropped     atomic.Uint64
	queuedBytes atomic.Int64
	maxBytes    int64
	batch       int
	flush       time.Duration
}

func NewAsyncSink(w Writer, queue int, log *slog.Logger) *AsyncSink {
	if queue <= 0 {
		queue = 10000
	}
	if log == nil {
		log = slog.Default()
	}
	return &AsyncSink{w: w, ch: make(chan Trace, queue), log: log, maxBytes: maxQueueBytes, batch: 200, flush: time.Second}
}

func traceSize(t Trace) int64 {
	n := int64(256 + len(t.Spans)*48 + len(t.Findings)*64)
	if t.Content != nil {
		n += int64(len(t.Content.Request) + len(t.Content.Response))
	}
	return n
}

func (s *AsyncSink) Write(t Trace) {
	size := traceSize(t)
	for {
		cur := s.queuedBytes.Load()
		if s.maxBytes > 0 && cur+size > s.maxBytes {
			s.dropped.Add(1)
			return
		}
		if s.queuedBytes.CompareAndSwap(cur, cur+size) {
			break
		}
	}
	select {
	case s.ch <- t:
	default:
		s.queuedBytes.Add(-size)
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
					s.queuedBytes.Add(-traceSize(t))
					buf = append(buf, t)
				default:
					flush()
					return
				}
			}
		case t := <-s.ch:
			s.queuedBytes.Add(-traceSize(t))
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
