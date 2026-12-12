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
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

const (
	defaultSummarySegmentEvents = 50
	defaultSummarySegmentBytes  = 65536
	defaultSummaryMaxCalls      = 40
	defaultSummaryMaxTokens     = 12000
	maxSummaryAttempts          = 5
)

// Model 是会话摘要使用的最小模型调用面。*modelprovider.Service
// 实现该接口；测试使用确定性 fake。摘要只由 Worker 调用，不在事件摄入或
// 研判请求中现场生成。
type Model interface {
	Generate(ctx context.Context, profileID, system, input string) (modelprovider.Result, error)
}

// ModelSource 在每条任务上解析当前模型配置，配置修订无需重启 Worker。
type ModelSource func() (Model, error)

// SessionSummaryStore 是 SessionMemoryWorker 需要的持久化能力。所有查询按
// organization_id 与会话作用域；Watermark 由 SaveSummaryVersion 单调推进。
type SessionSummaryStore interface {
	ClaimSummaryJob(ctx context.Context, workerID string) (memory.SummaryJob, error)
	SummarySegment(ctx context.Context, orgID, sessionID string, afterSequence, throughSequence int64, maxEvents, maxBytes int) (memory.Segment, bool, error)
	SummaryVersionBySourceHash(ctx context.Context, orgID, sessionID, kind string, toSequence int64, promptVersion, sourceHash string) (memory.SummarySnapshot, bool, error)
	SummaryCallCount(ctx context.Context, orgID, sessionID string) (int, error)
	SaveSummaryVersion(ctx context.Context, version memory.SummaryVersion) (memory.SummarySnapshot, error)
	CompleteSummaryJob(ctx context.Context, orgID, jobID string) error
	FailSummaryJob(ctx context.Context, orgID, jobID, code string, retryAt time.Time) error
	SkipSummaryJob(ctx context.Context, orgID, jobID, code string) error
}

// summarySettingsReader is optional so older test stores and deployments keep
// working; the production store implements it and its organization settings
// override the deployment Worker defaults.
type summarySettingsReader interface {
	GetJudgmentSettings(ctx context.Context, orgID string) (judgment.Settings, error)
}

// summarySweeper is optional so test stores only implement the job methods they
// exercise. The production PostgreSQL store also enqueues idle summary jobs.
type summarySweeper interface {
	EnqueueIdleSummaryJobs(ctx context.Context, limit int) (int, error)
}

// SessionMemoryWorkerConfig 是摘要 Worker 的运行时预算。零值使用默认值。
type SessionMemoryWorkerConfig struct {
	Enabled            bool
	ProfileID          string
	SegmentEvents      int
	SegmentBytes       int
	MaxCallsPerSession int
	MaxInputTokens     int
}

// SessionMemoryWorker 异步生成可验证的会话语义摘要。失败只影响摘要层：
// 事件摄入与会话研判不因摘要失败而阻塞。
type SessionMemoryWorker struct {
	logger   *slog.Logger
	store    SessionSummaryStore
	models   ModelSource
	cfg      SessionMemoryWorkerConfig
	interval time.Duration
	workerID string
	now      func() time.Time
}

// NewSessionMemoryWorker 构造摘要 Worker。注意：调用方负责在启用时把它接入
// 进程生命周期；本包不修改 app 装配。
func NewSessionMemoryWorker(logger *slog.Logger, store SessionSummaryStore, models ModelSource, cfg SessionMemoryWorkerConfig, interval time.Duration) *SessionMemoryWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 10 * time.Second
	}
	cfg.SegmentEvents = clampInt(cfg.SegmentEvents, defaultSummarySegmentEvents, 1, memory.MaxSummarySegmentEvents)
	cfg.SegmentBytes = clampInt(cfg.SegmentBytes, defaultSummarySegmentBytes, memory.MinSummarySegmentBytes, memory.MaxSummarySegmentBytes)
	cfg.MaxCallsPerSession = clampInt(cfg.MaxCallsPerSession, defaultSummaryMaxCalls, 1, 500)
	cfg.MaxInputTokens = clampInt(cfg.MaxInputTokens, defaultSummaryMaxTokens, 1000, 32000)
	return &SessionMemoryWorker{
		logger:   logger,
		store:    store,
		models:   models,
		cfg:      cfg,
		interval: interval,
		workerID: newSummaryWorkerID(),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// Run processes pending summary jobs until ctx is cancelled. It also performs a
// bounded idle sweep every minute so sessions that stop producing events still
// receive a final summary target.
func (w *SessionMemoryWorker) Run(ctx context.Context) error {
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
					w.logger.Warn("会话摘要任务循环失败", "error", err)
					break
				}
				if !processed {
					break
				}
			}
			if w.cfg.Enabled && w.now().Sub(lastSweep) >= time.Minute {
				lastSweep = w.now()
				if sweeper, ok := w.store.(summarySweeper); ok {
					queued, err := sweeper.EnqueueIdleSummaryJobs(ctx, 100)
					if err != nil {
						w.logger.Warn("会话摘要空闲扫描失败", "error", err)
					} else if queued > 0 {
						w.logger.Info("会话摘要空闲扫描已入队", "jobs", queued)
					}
				}
			}
		}
	}
}

// ProcessOne claims and executes at most one pending summary job. It returns
// false when the queue is empty or the feature is disabled.
func (w *SessionMemoryWorker) ProcessOne(ctx context.Context) (bool, error) {
	if !w.cfg.Enabled {
		return false, nil
	}
	job, err := w.store.ClaimSummaryJob(ctx, w.workerID)
	if errors.Is(err, memory.ErrNoSummaryJob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return w.process(ctx, job)
}

func (w *SessionMemoryWorker) process(ctx context.Context, job memory.SummaryJob) (bool, error) {
	cfg, enabled, err := w.configFor(ctx, job.OrganizationID)
	if err != nil {
		return true, w.fail(ctx, job, "store_unavailable", err)
	}
	if !enabled {
		// A queued job can survive a console toggle. Complete it without a model
		// call; the next enabled ingestion will enqueue a fresh target.
		if err := w.store.CompleteSummaryJob(ctx, job.OrganizationID, job.ID); err != nil {
			return true, err
		}
		return true, nil
	}
	calls, err := w.store.SummaryCallCount(ctx, job.OrganizationID, job.SessionID)
	if err != nil {
		return true, w.fail(ctx, job, "store_unavailable", err)
	}
	if calls > cfg.MaxCallsPerSession {
		if err := w.store.SkipSummaryJob(ctx, job.OrganizationID, job.ID, "skipped_budget"); err != nil {
			return true, err
		}
		w.logger.Info("会话摘要达到调用预算，已跳过",
			"job", job.ID, "session", job.SessionID, "calls", calls,
			"max_calls", cfg.MaxCallsPerSession)
		return true, nil
	}

	model, profileID, err := w.resolveModel(cfg.ProfileID)
	if err != nil {
		return true, w.fail(ctx, job, "model_unconfigured", err)
	}

	maxBytes := cfg.SegmentBytes
	if cfg.MaxInputTokens > 0 {
		// 粗略预算：CJK 约 3 字节/token，ASCII 约 4 字节/token；取 3 作为
		// 保守上限，避免分段明显超过 max_input_tokens。
		if tokenBytes := cfg.MaxInputTokens * 3; tokenBytes < maxBytes {
			maxBytes = tokenBytes
		}
	}
	segment, ok, err := w.store.SummarySegment(ctx, job.OrganizationID, job.SessionID,
		job.AfterSequence, job.TargetSequence, cfg.SegmentEvents, maxBytes)
	if err != nil {
		return true, w.fail(ctx, job, "segment_unavailable", err)
	}
	if !ok {
		// 目标水位已覆盖或投影已按保留策略清理；完成任务但不伪造摘要。
		if err := w.store.CompleteSummaryJob(ctx, job.OrganizationID, job.ID); err != nil {
			return true, err
		}
		return true, nil
	}

	if _, found, err := w.store.SummaryVersionBySourceHash(ctx, job.OrganizationID, job.SessionID,
		memory.SummaryKindSegment, segment.ToSequence, memory.SummaryPromptVersion, segment.SourceHash); err != nil {
		return true, w.fail(ctx, job, "store_unavailable", err)
	} else if found {
		if err := w.store.CompleteSummaryJob(ctx, job.OrganizationID, job.ID); err != nil {
			return true, err
		}
		w.logger.Info("会话摘要输入已存在成功版本，跳过模型调用",
			"job", job.ID, "session", job.SessionID, "to_sequence", segment.ToSequence)
		return true, nil
	}

	input, err := memory.BuildSummaryInput(segment)
	if err != nil {
		return true, w.fail(ctx, job, "input_build_failed", err)
	}
	result, callErr := model.Generate(ctx, profileID, memory.SummarySystemPrompt(), string(input))
	if callErr != nil {
		if errors.Is(callErr, modelprovider.ErrBudgetExceeded) {
			if err := w.store.SkipSummaryJob(ctx, job.OrganizationID, job.ID, "skipped_budget"); err != nil {
				return true, err
			}
			w.logger.Warn("模型预算不足，会话摘要已跳过", "job", job.ID, "session", job.SessionID)
			return true, nil
		}
		return true, w.fail(ctx, job, summaryModelErrorCode(callErr), callErr)
	}

	allowed := make(map[string]bool, len(segment.Events))
	for _, projection := range segment.Events {
		allowed[projection.EventID] = true
	}
	parsed, err := memory.ParseSummaryOutput(result.Text, allowed)
	if err != nil {
		return true, w.fail(ctx, job, "invalid_model_output", err)
	}
	var degraded []string
	if segment.Truncated {
		degraded = append(degraded, "segment_truncated")
	}
	coverage, err := memory.BuildSummaryCoverage(parsed.Coverage, parsed.RiskSignals, degraded)
	if err != nil {
		return true, w.fail(ctx, job, "invalid_model_output", err)
	}

	version := memory.SummaryVersion{
		OrganizationID: job.OrganizationID,
		SessionID:      job.SessionID,
		Kind:           memory.SummaryKindSegment,
		FromSequence:   segment.FromSequence,
		ToSequence:     segment.ToSequence,
		FromObservedAt: segment.FromObservedAt,
		ToObservedAt:   segment.ToObservedAt,
		SourceHash:     segment.SourceHash,
		Summary:        parsed.Summary,
		Claims:         parsed.Claims,
		Coverage:       coverage,
		ModelProfile:   profileID,
		ModelName:      summaryModelName(model, profileID),
		PromptVersion:  memory.SummaryPromptVersion,
		InputTokens:    result.InputTokens,
		OutputTokens:   result.OutputTokens,
		CreatedAt:      w.now(),
	}
	saved, err := w.store.SaveSummaryVersion(ctx, version)
	if errors.Is(err, memory.ErrSummaryStale) {
		// 另一 Worker 已推进水位；当前任务以已完成处理，不回写历史版本。
		if err := w.store.CompleteSummaryJob(ctx, job.OrganizationID, job.ID); err != nil {
			return true, err
		}
		return true, nil
	}
	if err != nil {
		return true, w.fail(ctx, job, "save_failed", err)
	}
	if err := w.store.CompleteSummaryJob(ctx, job.OrganizationID, job.ID); err != nil {
		return true, err
	}
	w.logger.Info("会话摘要版本已保存",
		"job", job.ID, "session", job.SessionID, "version", saved.Version,
		"from_sequence", segment.FromSequence, "to_sequence", segment.ToSequence,
		"claims", len(parsed.Claims), "input_tokens", result.InputTokens,
		"output_tokens", result.OutputTokens)
	return true, nil
}

// fail records a retryable failure with backoff, or a terminal degraded status
// once the attempt limit is reached. The returned error is only for the worker
// loop; the job state is authoritative.
func (w *SessionMemoryWorker) fail(ctx context.Context, job memory.SummaryJob, code string, cause error) error {
	retryAt := time.Time{}
	if job.Attempt < maxSummaryAttempts {
		retryAt = w.now().Add(summaryBackoff(job.Attempt))
	}
	if err := w.store.FailSummaryJob(ctx, job.OrganizationID, job.ID, code, retryAt); err != nil {
		w.logger.Warn("记录会话摘要失败状态失败", "job", job.ID, "error", err)
		return err
	}
	w.logger.Warn("会话摘要任务失败",
		"job", job.ID, "session", job.SessionID, "code", code,
		"attempt", job.Attempt, "degraded", retryAt.IsZero(), "error", cause)
	return nil
}

// configFor resolves the effective per-organization summary budget. The
// deployment config remains the fallback for stores that cannot expose saved
// settings (including test doubles).
func (w *SessionMemoryWorker) configFor(ctx context.Context, orgID string) (SessionMemoryWorkerConfig, bool, error) {
	cfg := w.cfg
	reader, ok := w.store.(summarySettingsReader)
	if !ok {
		return cfg, cfg.Enabled, nil
	}
	settings, err := reader.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return cfg, false, err
	}
	cfg.Enabled = settings.SessionMemory.Summary.Enabled &&
		strings.EqualFold(settings.DataPolicy, "redacted_excerpt")
	if !cfg.Enabled {
		return cfg, false, nil
	}
	if settings.SessionMemory.Summary.ProfileID != "" {
		cfg.ProfileID = settings.SessionMemory.Summary.ProfileID
	}
	if settings.SessionMemory.Summary.SegmentEvents > 0 {
		cfg.SegmentEvents = settings.SessionMemory.Summary.SegmentEvents
	}
	if settings.SessionMemory.Summary.SegmentBytes > 0 {
		cfg.SegmentBytes = settings.SessionMemory.Summary.SegmentBytes
	}
	if settings.SessionMemory.Summary.MaxCallsPerSession > 0 {
		cfg.MaxCallsPerSession = settings.SessionMemory.Summary.MaxCallsPerSession
	}
	if settings.SessionMemory.Summary.MaxInputTokens > 0 {
		cfg.MaxInputTokens = settings.SessionMemory.Summary.MaxInputTokens
	}
	cfg.SegmentEvents = clampInt(cfg.SegmentEvents, defaultSummarySegmentEvents, 1, memory.MaxSummarySegmentEvents)
	cfg.SegmentBytes = clampInt(cfg.SegmentBytes, defaultSummarySegmentBytes, memory.MinSummarySegmentBytes, memory.MaxSummarySegmentBytes)
	cfg.MaxCallsPerSession = clampInt(cfg.MaxCallsPerSession, defaultSummaryMaxCalls, 1, 500)
	cfg.MaxInputTokens = clampInt(cfg.MaxInputTokens, defaultSummaryMaxTokens, 1000, 32000)
	return cfg, true, nil
}

func (w *SessionMemoryWorker) resolveModel(profileID string) (Model, string, error) {
	if w.models == nil {
		return nil, "", errors.New("摘要模型来源未配置")
	}
	model, err := w.models()
	if err != nil {
		return nil, "", err
	}
	if model == nil {
		return nil, "", errors.New("摘要模型不可用")
	}
	if strings.TrimSpace(profileID) == "" {
		if viewer, ok := model.(interface {
			View() modelprovider.ConfigurationView
		}); ok {
			view := viewer.View()
			profileID = view.DefaultProfile
			if profileID == "" && len(view.Profiles) == 1 {
				profileID = view.Profiles[0].ID
			}
			if strings.TrimSpace(profileID) == "" {
				return nil, "", errors.New("摘要模型未配置默认 Profile")
			}
		}
	}
	return model, profileID, nil
}

func summaryModelName(model Model, profileID string) string {
	namer, ok := model.(interface {
		ResolveProfile(string) (modelprovider.Profile, error)
	})
	if !ok {
		return ""
	}
	profile, err := namer.ResolveProfile(profileID)
	if err != nil {
		return ""
	}
	return profile.Model
}

func summaryModelErrorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "model_timeout"
	case errors.Is(err, context.Canceled):
		return "model_canceled"
	case errors.Is(err, modelprovider.ErrBusy):
		return "model_busy"
	case errors.Is(err, modelprovider.ErrNotConfigured):
		return "model_unconfigured"
	case errors.Is(err, modelprovider.ErrOutputTruncated):
		return "model_output_truncated"
	case errors.Is(err, modelprovider.ErrInvalidOutput):
		return "invalid_model_output"
	case errors.Is(err, modelprovider.ErrUnavailable):
		return "model_unavailable"
	default:
		return "model_error"
	}
}

func summaryBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 4 {
		attempt = 4
	}
	return time.Minute << (attempt - 1)
}

func newSummaryWorkerID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	return fmt.Sprintf("worker-%d", time.Now().UnixNano())
}

func clampInt(value, fallback, min, max int) int {
	if value <= 0 {
		value = fallback
	}
	if value < min {
		value = min
	}
	if value > max {
		value = max
	}
	return value
}
