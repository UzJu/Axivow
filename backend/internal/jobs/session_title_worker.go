package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const (
	defaultTitleMaxInputChars = 2000
	defaultTitleTimeoutMS     = 5000
	defaultTitleMaxAttempts   = 3
	titleSweepInterval        = time.Minute
	titleSweepLimit           = 100
)

// SessionTitleStore is the persistence surface used by SessionTitleWorker.
// Every method is organization-scoped; the worker never reads native payloads.
type SessionTitleStore interface {
	ClaimSessionTitleJob(ctx context.Context, workerID string) (runtime.SessionTitleJob, error)
	CompleteSessionTitleJob(ctx context.Context, orgID, jobID, sessionID, title, profileID, modelName, promptVersion, inputHash string) error
	FailSessionTitleJob(ctx context.Context, orgID, jobID, code string, retryAt time.Time) error
	SkipSessionTitleJob(ctx context.Context, orgID, jobID, code string) error
	EnqueueIdleSessionTitleJobs(ctx context.Context, limit int) (int, error)
}

// SessionTitleWorkerConfig holds internal budgets for one title generation
// call. Titles are enabled by default; callers do not need to configure them.
type SessionTitleWorkerConfig struct {
	Enabled       bool
	ProfileID     string
	MaxInputChars int
	TimeoutMS     int
}

// SessionTitleWorker generates short listing titles from the already
// DLP-scrubbed first prompt of a session. It is asynchronous by design: event
// ingestion never calls a model, and a title failure only leaves the existing
// first-prompt fallback in place. The worker runs by default and only sweeps
// while a model profile is resolvable.
type SessionTitleWorker struct {
	logger   *slog.Logger
	store    SessionTitleStore
	models   ModelSource
	cfg      SessionTitleWorkerConfig
	interval time.Duration
	workerID string
	now      func() time.Time
}

// NewSessionTitleWorker constructs the title worker. The caller wires it into
// the process lifecycle; it is a no-op while disabled.
func NewSessionTitleWorker(logger *slog.Logger, store SessionTitleStore, models ModelSource, cfg SessionTitleWorkerConfig, interval time.Duration) *SessionTitleWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 10 * time.Second
	}
	cfg.MaxInputChars = clampInt(cfg.MaxInputChars, defaultTitleMaxInputChars, 200, 8000)
	cfg.TimeoutMS = clampInt(cfg.TimeoutMS, defaultTitleTimeoutMS, 500, 30000)
	return &SessionTitleWorker{
		logger:   logger,
		store:    store,
		models:   models,
		cfg:      cfg,
		interval: interval,
		workerID: newTitleWorkerID(),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// Run processes title jobs until ctx is cancelled and periodically queues
// sessions that have a first prompt but no title yet.
func (w *SessionTitleWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	var lastSweep time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			for {
				processed, err := w.ProcessOne(ctx)
				if err != nil {
					w.logger.Warn("会话标题任务循环失败", "error", err)
					break
				}
				if !processed {
					break
				}
			}
			if w.cfg.Enabled && w.now().Sub(lastSweep) >= titleSweepInterval {
				lastSweep = w.now()
				if !w.modelReady() {
					continue
				}
				queued, err := w.store.EnqueueIdleSessionTitleJobs(ctx, titleSweepLimit)
				if err != nil {
					w.logger.Warn("会话标题空闲扫描失败", "error", err)
				} else if queued > 0 {
					w.logger.Info("会话标题空闲扫描已入队", "jobs", queued)
				}
			}
		}
	}
}

// ProcessOne claims and executes at most one pending job. It returns false when
// the queue is empty or the feature is disabled.
func (w *SessionTitleWorker) ProcessOne(ctx context.Context) (bool, error) {
	if !w.cfg.Enabled {
		return false, nil
	}
	job, err := w.store.ClaimSessionTitleJob(ctx, w.workerID)
	if errors.Is(err, runtime.ErrNoSessionTitleJob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return w.process(ctx, job)
}

func (w *SessionTitleWorker) process(ctx context.Context, job runtime.SessionTitleJob) (bool, error) {
	if strings.TrimSpace(job.Prompt) == "" {
		return true, w.store.SkipSessionTitleJob(ctx, job.OrganizationID, job.ID, "prompt_missing")
	}
	if strings.TrimSpace(job.CurrentTitle) != "" {
		return true, w.store.SkipSessionTitleJob(ctx, job.OrganizationID, job.ID, "title_exists")
	}
	model, profileID, err := w.resolveModel()
	if err != nil {
		// No profile means titles are not usable yet. Delete the job instead of
		// burning retries; the idle sweep only runs once a model resolves, so it
		// will be queued again after model configuration changes.
		return true, w.store.SkipSessionTitleJob(ctx, job.OrganizationID, job.ID, "model_unavailable")
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(w.cfg.TimeoutMS)*time.Millisecond)
	defer cancel()
	result, err := model.Generate(callCtx, profileID, runtime.SessionTitleSystemPrompt(),
		string(runtime.BuildSessionTitleInput(job.Prompt, w.cfg.MaxInputChars)))
	if err != nil {
		return true, w.fail(ctx, job, titleModelErrorCode(err), err)
	}
	title, err := runtime.ParseSessionTitleOutput(result.Text, runtime.MaxSessionTitleRunes)
	if err != nil {
		return true, w.fail(ctx, job, "invalid_output", err)
	}
	modelName := summaryModelName(model, profileID)
	if err := w.store.CompleteSessionTitleJob(ctx, job.OrganizationID, job.ID, job.SessionID,
		title, profileID, modelName, runtime.SessionTitlePromptVersion, job.InputHash); err != nil {
		return true, fmt.Errorf("保存会话标题: %w", err)
	}
	return true, nil
}

func (w *SessionTitleWorker) modelReady() bool {
	_, _, err := w.resolveModel()
	return err == nil
}

func (w *SessionTitleWorker) resolveModel() (Model, string, error) {
	if w.models == nil {
		return nil, "", errors.New("标题模型来源未配置")
	}
	model, err := w.models()
	if err != nil {
		return nil, "", err
	}
	if model == nil {
		return nil, "", errors.New("标题模型不可用")
	}
	profileID := strings.TrimSpace(w.cfg.ProfileID)
	if profileID != "" {
		return model, profileID, nil
	}
	viewer, ok := model.(interface {
		View() modelprovider.ConfigurationView
	})
	if !ok {
		return nil, "", errors.New("标题模型未配置 Profile")
	}
	view := viewer.View()
	profileID = view.DefaultProfile
	if profileID == "" && len(view.Profiles) == 1 {
		profileID = view.Profiles[0].ID
	}
	if strings.TrimSpace(profileID) == "" {
		return nil, "", errors.New("标题模型未配置默认 Profile")
	}
	return model, profileID, nil
}

func (w *SessionTitleWorker) fail(ctx context.Context, job runtime.SessionTitleJob, code string, cause error) error {
	var retryAt time.Time
	if job.Attempt < defaultTitleMaxAttempts {
		retryAt = w.now().Add(titleRetryDelay(job.Attempt))
	}
	w.logger.Warn("会话标题生成失败",
		"organization_id", job.OrganizationID, "session_id", job.SessionID,
		"attempt", job.Attempt, "code", code, "error", cause)
	if err := w.store.FailSessionTitleJob(ctx, job.OrganizationID, job.ID, code, retryAt); err != nil {
		return fmt.Errorf("记录会话标题失败: %w", err)
	}
	return nil
}

func titleRetryDelay(attempt int) time.Duration {
	delay := time.Duration(1<<uint(attempt)) * time.Minute
	if delay > 10*time.Minute {
		return 10 * time.Minute
	}
	return delay
}

func titleModelErrorCode(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, modelprovider.ErrOutputTruncated) {
		return "output_truncated"
	}
	return "model_error"
}

func newTitleWorkerID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "session-title-worker"
	}
	return "session-title-" + hex.EncodeToString(b[:])
}
