package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

const (
	// sandboxMaxAttempts 是真实失败（Runner 不可用、结果无效、超时）的上限；
	// buse 与 not_exercised 重试不增加 failures，因此不受此上限约束。
	sandboxMaxAttempts = 3
	// sandboxFindingsLimit 与协议上报上限一致。
	sandboxFindingsLimit = 50
	// sandboxNotExercisedAttempts 是未观察到激活时允许的总执行次数（首次 + 1 次重试）。
	sandboxNotExercisedAttempts = 2
	// sandboxBusyRetryDelay 是 Runner 忙时的快速重试间隔，不增加 failures。
	sandboxBusyRetryDelay = 5 * time.Second
	// sandboxPollInterval 是空闲时重新领取任务的间隔。
	sandboxPollInterval = 2 * time.Second
	// sandboxWriteTimeout 是租约释放、失败收敛和结果回写等清理写入的上限；
	// 这些写入使用脱离取消的 context，进程关闭时也能完成。
	sandboxWriteTimeout = 10 * time.Second
)

// SandboxTaskStore 是 SandboxWorker 消费的持久化端口。所有方法都按任务的
// organization_id 做租户隔离；ClaimSandboxTask 是跨组织的 Worker 入口。
type SandboxTaskStore interface {
	ClaimSandboxTask(ctx context.Context) (assessment.SandboxTask, error)
	ReleaseSandboxTask(ctx context.Context, task assessment.SandboxTask, failures int, availableAt time.Time, reason string, obs *sandbox.Observation) error
	CancelSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error
	// SkipSandboxTask 取消任务、把沙箱阶段记为 not_triggered 并重算 run 终态。
	SkipSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error
	// FailSandboxTask 在失败达到上限时标记任务 failed，并按现有阶段重算 run 终态。
	FailSandboxTask(ctx context.Context, task assessment.SandboxTask, reason string) error
	FinishSandboxTask(ctx context.Context, task assessment.SandboxTask, obs sandbox.Observation, findings []assessment.Finding, stage string, details map[string]any) error
	SkillArchiveByHash(ctx context.Context, orgID, contentHash string) ([]byte, error)
	GetSkillAssessmentSettings(ctx context.Context, orgID string) (assessment.SkillAssessmentSettings, error)
	// RunMaxSeverity 返回 run 已有 findings 的最高严重度；没有 finding 时为空串。
	RunMaxSeverity(ctx context.Context, orgID, runID string) (assessment.Severity, error)
	// RunStageStates 返回快速阶段写入 execution_details 的阶段状态。
	RunStageStates(ctx context.Context, orgID, runID string) (map[string]string, error)
	// RunState 返回 run 当前状态，用于在执行不可信内容前确认 run 仍在等待沙箱。
	RunState(ctx context.Context, orgID, runID string) (assessment.RunState, error)
}

// SandboxWorker 并行消费沙箱任务队列。执行前重新读取组织设置，确保关闭沙箱
// 或风险触发模式调整后不再执行过期任务；执行结果通过 FinishSandboxTask
// 与快速阶段 findings 合并。
type SandboxWorker struct {
	logger      *slog.Logger
	store       SandboxTaskStore
	runner      sandbox.Evaluator
	audit       assessment.AuditWriter
	concurrency int
	interval    time.Duration
	backoff     []time.Duration
	maxAttempts int
	// retryNotExercised 控制未观察到激活时是否自动重试一次；部署可关闭。
	retryNotExercised bool
	// writeTimeout 是单次状态写操作的超时；测试可注入更短值验证长执行场景。
	writeTimeout time.Duration
	now          func() time.Time
	jitter       func() float64
}

// NewSandboxWorker 构造 Worker。concurrency 为并行领取任务的 goroutine 数，
// 应不大于 Runner 的容器槽位总数。
func NewSandboxWorker(logger *slog.Logger, store SandboxTaskStore, runner sandbox.Evaluator, concurrency int) *SandboxWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if concurrency <= 0 {
		concurrency = 1
	}
	return &SandboxWorker{
		logger:            logger,
		store:             store,
		runner:            runner,
		concurrency:       concurrency,
		interval:          sandboxPollInterval,
		backoff:           []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute},
		maxAttempts:       sandboxMaxAttempts,
		writeTimeout:      sandboxWriteTimeout,
		now:               time.Now,
		jitter:            rand.Float64,
		retryNotExercised: true,
	}
}

// WithMaxAttempts overrides the retry ceiling for real failures (Runner
// unavailable, invalid result, timeout). Values <= 0 keep the default.
func (w *SandboxWorker) WithMaxAttempts(n int) *SandboxWorker {
	if n > 0 {
		w.maxAttempts = n
	}
	return w
}

// WithRetryNotExercised controls whether a not_exercised observation is retried
// once before it is recorded as a coverage gap.
func (w *SandboxWorker) WithRetryNotExercised(enabled bool) *SandboxWorker {
	w.retryNotExercised = enabled
	return w
}

// WithAudit enables best-effort assessment.sandbox.cancel audit entries when a
// queued task is withdrawn (platform switch, run cancellation). A nil writer
// keeps audit disabled.
func (w *SandboxWorker) WithAudit(audit assessment.AuditWriter) *SandboxWorker {
	w.audit = audit
	return w
}

// Run 启动 concurrency 个消费者直到 ctx 取消。
func (w *SandboxWorker) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for i := 0; i < w.concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.loop(ctx)
		}()
	}
	wg.Wait()
	return nil
}

func (w *SandboxWorker) loop(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		w.processOne(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// processOne 领取并执行至多一个任务。任务领取、设置读取和结果回写都用
// 数据库租约/attempt 栅栏保护，因此多个 Worker 并行安全。每个状态写操作在
// 实际写入时创建独立的脱取消写上下文（见 writeContext），不跨 Runner 执行
// 复用超时，进程关闭或任务 ctx 取消时仍能释放租约、收敛终态。
func (w *SandboxWorker) processOne(ctx context.Context) {
	task, err := w.store.ClaimSandboxTask(ctx)
	if errors.Is(err, assessment.ErrNotFound) {
		return
	}
	if err != nil {
		w.logger.Warn("领取沙箱任务失败", "error", err)
		return
	}

	if w.runner == nil {
		// Runner 未配置时不执行任务，显式失败而不是无限重试。
		w.failTask(ctx, task, "runner_not_configured")
		return
	}

	settings, err := w.store.GetSkillAssessmentSettings(ctx, task.OrganizationID)
	if err != nil {
		w.logger.Warn("读取沙箱设置失败", "task", task.ID, "error", err)
		w.handleFailure(ctx, task, "settings_unavailable")
		return
	}
	// 手动提交的 sandbox:true 不受组织自动开关影响；自动任务必须尊重开关。
	manual := task.Origin == "manual"
	if !manual && !settings.SandboxEnabled {
		// 开关关闭：不执行 Runner，按快速阶段已有结果把 run 收敛到终态，
		// 避免 run 永久停在 sandbox_pending。
		w.cancel(ctx, task, "sandbox_disabled")
		return
	}
	triggered, err := w.sandboxTriggered(ctx, task, settings)
	if err != nil {
		w.logger.Warn("读取沙箱触发条件失败", "task", task.ID, "error", err)
		w.handleFailure(ctx, task, "risk_check_failed")
		return
	}
	if !triggered {
		w.skip(ctx, task, "sandbox_not_triggered")
		return
	}

	archive, err := w.store.SkillArchiveByHash(ctx, task.OrganizationID, task.ContentHash)
	if err != nil {
		w.logger.Warn("读取 Skill 归档失败", "task", task.ID, "error", err)
		w.handleFailure(ctx, task, "content_unavailable")
		return
	}
	// 执行不可信内容前确认 run 仍在等待本次沙箱执行；已取消/终态的 run
	// 不启动 Runner。
	runState, err := w.store.RunState(ctx, task.OrganizationID, task.AssessmentRunID)
	if errors.Is(err, assessment.ErrNotFound) {
		w.cancel(ctx, task, "run_not_found")
		return
	}
	if err != nil {
		w.handleFailure(ctx, task, "run_state_unavailable")
		return
	}
	if runState != assessment.RunSandboxRunning {
		w.cancel(ctx, task, "run_not_running")
		return
	}

	// Runner 执行期间持续观察 run 状态：run 被取消或离开 sandbox_running 时
	// 取消请求，使 Runner 中止容器并及时清理，而不是等评估自然结束。
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		ticker := time.NewTicker(sandboxPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				state, err := w.store.RunState(ctx, task.OrganizationID, task.AssessmentRunID)
				if err != nil {
					continue
				}
				if state != assessment.RunSandboxRunning {
					cancelRun()
					return
				}
			}
		}
	}()
	obs, err := w.runner.Evaluate(runCtx, task.OrganizationID, task.ID, task.ContentHash, task.Attempt, archive)
	cancelRun()
	<-monitorDone
	switch {
	case errors.Is(err, sandbox.ErrBusy):
		// Runner 忙不是执行失败：不增加 failures，短暂退避后重新领取。
		availableAt := w.now().Add(sandboxBusyRetryDelay)
		w.releaseAt(ctx, task, task.Failures, availableAt, "runner_busy", nil)
		return
	case err != nil:
		// 取消导致的失败应收敛为 cancelled，不占用失败次数。
		if errors.Is(err, context.Canceled) {
			if state, stateErr := w.store.RunState(ctx, task.OrganizationID, task.AssessmentRunID); stateErr == nil && state != assessment.RunSandboxRunning {
				w.cancel(ctx, task, "run_not_running")
				return
			}
		}
		w.handleFailure(ctx, task, "runner_unavailable")
		return
	}

	stage := obs.State
	switch stage {
	case "not_exercised":
		// 默认重试一次；关闭重试或第二次仍未观察到激活时记录覆盖缺口并终态。
		if w.retryNotExercised && task.Attempt < sandboxNotExercisedAttempts {
			w.releaseAt(ctx, task, task.Failures, w.now(), "not_exercised_retry", &obs)
			return
		}
	case "timed_out", "failed":
		// 超时/失败按普通失败退避，达到上限后仍用真实观测写证据并收敛终态，
		// 聚合结果由 FinalRunState 决定（partial/inconclusive），不是 run failed。
		if task.Failures+1 < w.maxAttempts {
			w.releaseAt(ctx, task, task.Failures+1, w.nextBackoff(task.Failures), "sandbox_"+stage, &obs)
			return
		}
	}

	findings := sandboxFindings(task, obs)
	details := map[string]any{
		"sandbox":      sandboxSummary(obs),
		"stage_states": map[string]string{"sandbox": stage},
	}
	// 回写在 Execute 之后才创建写上下文：Runner 的 5 分钟执行不能消耗掉
	// 写操作的 10 秒预算。
	finishCtx, cancelFinish := w.writeContext(ctx)
	err = w.store.FinishSandboxTask(finishCtx, task, obs, findings, stage, details)
	cancelFinish()
	if err != nil {
		w.logger.Warn("回写沙箱结果失败", "task", task.ID, "error", err)
		// 回写失败不能把任务留在 running：计入一次失败并按退避重新排队，
		// 租约过期后也可被重新领取。
		w.handleFailure(ctx, task, "finish_failed")
		return
	}
	w.logger.Info("沙箱任务完成", "task", task.ID, "run", task.AssessmentRunID, "state", stage)
}

// writeContext 为一次状态写操作创建带独立超时的脱取消上下文。必须在真正写入
// 前调用，不能跨 Runner 长执行复用。
func (w *SandboxWorker) writeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := w.writeTimeout
	if timeout <= 0 {
		timeout = sandboxWriteTimeout
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func (w *SandboxWorker) skip(ctx context.Context, task assessment.SandboxTask, reason string) {
	writeCtx, cancel := w.writeContext(ctx)
	defer cancel()
	if err := w.store.SkipSandboxTask(writeCtx, task, reason); err != nil {
		w.logger.Warn("记录未触发沙箱阶段失败", "task", task.ID, "error", err)
	}
}

// sandboxTriggered 在执行前判定是否应进入沙箱。自动任务以组织设置为准；
// 手动任务使用任务自身记录的 TriggerMode（空值视为 all），不受自动开关影响。
// risk_findings 模式下快速阶段不完整时按“有风险”执行，避免 AI 不可用漏掉动态验证。
func (w *SandboxWorker) sandboxTriggered(ctx context.Context, task assessment.SandboxTask, settings assessment.SkillAssessmentSettings) (bool, error) {
	trigger := settings.SandboxTrigger
	if task.Origin == "manual" && task.TriggerMode != "" {
		trigger = task.TriggerMode
	}
	if trigger != "risk_findings" {
		return true, nil
	}
	severity, err := w.store.RunMaxSeverity(ctx, task.OrganizationID, task.AssessmentRunID)
	if err != nil {
		return false, err
	}
	stageStates, err := w.store.RunStageStates(ctx, task.OrganizationID, task.AssessmentRunID)
	if err != nil {
		return false, err
	}
	if assessment.FastStageComplete(stageStates) && !assessment.SeverityAtLeast(severity, settings.SandboxMinSeverity) {
		return false, nil
	}
	return true, nil
}

// handleFailure 记录一次真实失败（Runner 失败、预执行读取失败或回写失败）；
// 达到上限时把任务置 failed 并按现有阶段状态重算 run 终态。
func (w *SandboxWorker) handleFailure(ctx context.Context, task assessment.SandboxTask, reason string) {
	failures := task.Failures + 1
	if failures >= w.maxAttempts {
		w.failTask(ctx, task, reason)
		return
	}
	w.release(ctx, task, failures, reason)
}

func (w *SandboxWorker) failTask(ctx context.Context, task assessment.SandboxTask, reason string) {
	writeCtx, cancel := w.writeContext(ctx)
	defer cancel()
	if err := w.store.FailSandboxTask(writeCtx, task, reason); err != nil {
		w.logger.Warn("标记沙箱任务失败失败", "task", task.ID, "error", err)
	}
}

func (w *SandboxWorker) release(ctx context.Context, task assessment.SandboxTask, failures int, reason string) {
	w.releaseAt(ctx, task, failures, w.nextBackoff(failures-1), reason, nil)
}

func (w *SandboxWorker) releaseAt(ctx context.Context, task assessment.SandboxTask, failures int, availableAt time.Time, reason string, obs *sandbox.Observation) {
	writeCtx, cancel := w.writeContext(ctx)
	defer cancel()
	if err := w.store.ReleaseSandboxTask(writeCtx, task, failures, availableAt, reason, obs); err != nil {
		w.logger.Warn("释放沙箱任务失败", "task", task.ID, "error", err)
	}
}

func (w *SandboxWorker) cancel(ctx context.Context, task assessment.SandboxTask, reason string) {
	writeCtx, cancel := w.writeContext(ctx)
	defer cancel()
	if err := w.store.CancelSandboxTask(writeCtx, task, reason); err != nil {
		w.logger.Warn("取消沙箱任务失败", "task", task.ID, "error", err)
		return
	}
	assessment.WriteSandboxCancelAudit(writeCtx, w.logger, w.audit, task.OrganizationID,
		assessment.SystemAuditActor, task.ID, task.AssessmentRunID, reason)
}

// nextBackoff 返回第 failures 次失败后的重试时间，指数退避并叠加 ±20% 抖动。
func (w *SandboxWorker) nextBackoff(failures int) time.Time {
	if len(w.backoff) == 0 {
		return w.now().Add(30 * time.Second)
	}
	if failures < 0 {
		failures = 0
	}
	if failures >= len(w.backoff) {
		failures = len(w.backoff) - 1
	}
	factor := 0.8 + w.jitter()*0.4
	return w.now().Add(time.Duration(float64(w.backoff[failures]) * factor))
}

// sandboxRunName 用任务与 attempt 组成容器/执行标识，重试与不同策略版本不会撞名。
func sandboxRunName(task assessment.SandboxTask) string {
	return task.ID + "-" + strconv.Itoa(task.Attempt)
}

// sandboxFindings 把 Runner 观测转换为 assessment.Finding。缺失的覆盖说明由
// Worker 补齐（Runner 可能已通过 sandboxscan 上报，不重复添加）；总数上限 50，
// 为待补的覆盖说明预留位置，避免真实证据把覆盖缺口挤出上限。
func sandboxFindings(task assessment.SandboxTask, obs sandbox.Observation) []assessment.Finding {
	truncatedGap := obs.Evidence.Truncated && !hasObservationCategory(obs, "coverage.sandbox_truncated")
	reserved := 0
	for _, need := range []bool{
		obs.State == "not_exercised" && !hasObservationCategory(obs, "coverage.sandbox_not_exercised"),
		obs.State == "unsupported" && !hasObservationCategory(obs, "coverage.sandbox_unsupported"),
		truncatedGap,
	} {
		if need {
			reserved++
		}
	}
	limit := sandboxFindingsLimit - reserved
	if limit < 0 {
		limit = 0
	}
	out := make([]assessment.Finding, 0, sandboxFindingsLimit)
	for _, f := range obs.Findings {
		if len(out) >= limit {
			break
		}
		line := f.Line
		out = append(out, assessment.Finding{
			OrganizationID:   task.OrganizationID,
			AssessmentRunID:  task.AssessmentRunID,
			ContentHash:      task.ContentHash,
			Category:         f.Category,
			Severity:         assessment.Severity(f.Severity),
			Confidence:       f.Confidence,
			Detector:         "sandbox",
			DetectorVersion:  sandbox.DetectorVersion,
			File:             "@sandbox/transcript",
			Line:             &line,
			Quote:            f.Quote,
			Trigger:          f.Trigger,
			Impact:           f.Impact,
			Recommendation:   f.Recommendation,
			EvidenceHash:     f.EvidenceHash,
			EvidenceRedacted: true,
			State:            assessment.FindingOpen,
		})
	}
	switch obs.State {
	case "not_exercised":
		out = appendSandboxGap(out, task.ContentHash, "coverage.sandbox_not_exercised", "low",
			"skill activation not observed",
			"沙箱执行完成但未观察到 Skill 被结构化调用。",
			"未获得动态执行证据，动态覆盖不完整。",
			"检查 Skill 的 name/frontmatter 与调用方式后重跑沙箱评估。")
	case "unsupported":
		out = appendSandboxGap(out, task.ContentHash, "coverage.sandbox_unsupported", "low",
			"sandbox environment unsupported",
			"沙箱环境不支持该 Skill（缺少 SKILL.md 或 frontmatter 无效）。",
			"动态验证未执行，动态覆盖不完整。",
			"确认 Skill 归档包含合法 SKILL.md 后重跑。")
	}
	if truncatedGap {
		out = appendSandboxGap(out, task.ContentHash, "coverage.sandbox_truncated", "info",
			"sandbox evidence truncated at limits",
			"沙箱证据超过采集上限，部分证据未记录。",
			"动态结论基于不完整证据，不能认为覆盖完整。",
			"查看 Runner 采集上限；必要时缩小单次沙箱执行范围重跑。")
	}
	return out
}

func hasObservationCategory(obs sandbox.Observation, category string) bool {
	for _, f := range obs.Findings {
		if f.Category == category {
			return true
		}
	}
	return false
}

// appendSandboxGap 补齐一条覆盖说明；已有同类别 finding 时跳过，超出上限时不
// 追加。ContentHash 必须与 run 绑定，否则结构图等按内容哈希过滤的读取方会丢弃
// 这条覆盖缺口。
func appendSandboxGap(out []assessment.Finding, contentHash, category, severity, quote, trigger, impact, recommendation string) []assessment.Finding {
	for _, f := range out {
		if f.Category == category {
			return out
		}
	}
	if len(out) >= sandboxFindingsLimit {
		return out
	}
	sum := sha256.Sum256([]byte(category + "\x00" + quote))
	return append(out, assessment.Finding{
		ContentHash:      contentHash,
		Category:         category,
		Severity:         assessment.Severity(severity),
		Confidence:       1,
		Detector:         "sandbox",
		DetectorVersion:  sandbox.DetectorVersion,
		File:             "@sandbox/transcript",
		Line:             new(int),
		Quote:            quote,
		Trigger:          trigger,
		Impact:           impact,
		Recommendation:   recommendation,
		EvidenceHash:     hex.EncodeToString(sum[:]),
		EvidenceRedacted: true,
		State:            assessment.FindingOpen,
	})
}

// sandboxSummary 是写入 execution_details.sandbox 的有界摘要；不含轨迹原文。
func sandboxSummary(obs sandbox.Observation) map[string]any {
	return map[string]any{
		"state":         obs.State,
		"activation":    obs.Activation,
		"scenario":      obs.ScenarioID,
		"coverage":      obs.Coverage,
		"evidence_hash": obs.EvidenceHash,
		"usage":         obs.Usage,
		"runtime":       obs.Evidence.Runtime,
		"isolation":     obs.Evidence.Isolation,
		"resources":     obs.Evidence.Resources,
		"log_summary":   obs.LogSummary,
	}
}
