package events

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Writer persists one finding.
type Writer interface {
	Write(ctx context.Context, ev Event) error
}

// AsyncSink enqueues findings so the data plane never waits on the Backend.
// A full queue drops the event and counts it. When the writer supports batch
// ingestion, items are sent in batches of up to batchSize.
type AsyncSink struct {
	w       Writer
	ch      chan Event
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
	return &AsyncSink{w: w, ch: make(chan Event, queue), log: log, batch: 200, flush: time.Second}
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
	ticker := time.NewTicker(s.flush)
	defer ticker.Stop()
	var buf []Event
	flush := func() {
		if len(buf) == 0 {
			return
		}
		batch := buf
		buf = nil
		if bw, ok := s.w.(BatchWriter); ok {
			if err := bw.WriteEvents(context.Background(), batch); err != nil {
				s.log.Warn("gateway event ingest failed", "count", len(batch), "error", err)
			}
			return
		}
		for _, ev := range batch {
			s.persist(ev)
		}
	}
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case ev := <-s.ch:
					buf = append(buf, ev)
				default:
					flush()
					return
				}
			}
		case ev := <-s.ch:
			buf = append(buf, ev)
			if len(buf) >= s.batch {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (s *AsyncSink) persist(ev Event) {
	if err := s.w.Write(context.Background(), ev); err != nil {
		s.log.Warn("gateway event persist failed", "trace_id", ev.TraceID, "error", err)
	}
}
