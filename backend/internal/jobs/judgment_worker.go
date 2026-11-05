package jobs

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// JudgmentWorker consumes the runtime judgment outbox. It is intentionally
// separate from AssessmentWorker so a slow model cannot delay Skill scans.
type JudgmentWorker struct {
	logger      *slog.Logger
	runner      *judgment.Runner
	interval    time.Duration
	concurrency int
}

// WithConcurrency sets how many independent workers drain the queue per tick.
// ClaimJob uses FOR UPDATE SKIP LOCKED, so multiple workers never share a job.
func (w *JudgmentWorker) WithConcurrency(n int) *JudgmentWorker {
	if n > 0 {
		w.concurrency = n
	}
	return w
}

// WithEmbeddingSource attaches the provider-backed L2 embedder. A nil source
// keeps the deterministic local embedding fallback.
func (w *JudgmentWorker) WithEmbeddingSource(source judgment.EmbeddingSource) *JudgmentWorker {
	w.runner.EmbeddingSource = source
	return w
}

func NewJudgmentWorker(logger *slog.Logger, store judgment.Store, models judgment.ModelSource, cfg judgment.Config, interval time.Duration) *JudgmentWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &JudgmentWorker{
		logger:   logger,
		runner:   &judgment.Runner{Store: store, Models: models, Config: cfg, Logger: logger},
		interval: interval,
	}
}

// Run processes pending judgments until ctx is cancelled.
func (w *JudgmentWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			concurrency := w.concurrency
			if concurrency <= 0 {
				concurrency = 1
			}
			var wg sync.WaitGroup
			for i := 0; i < concurrency; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						processed, err := w.ProcessOne(ctx)
						if err != nil {
							w.logger.Warn("研判任务循环失败", "error", err)
							return
						}
						if !processed {
							return
						}
					}
				}()
			}
			wg.Wait()
		}
	}
}

// ProcessOne claims and executes at most one queued judgment.
func (w *JudgmentWorker) ProcessOne(ctx context.Context) (bool, error) {
	return w.runner.ProcessOne(ctx)
}
