package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// SweeperConfig 是存量回填扫描的部署级配置。AI 每小时配额、批量大小和模型
// 日额度都是部署级容量参数，不由组织设置覆盖。
type SweeperConfig struct {
	Interval   time.Duration
	BatchLimit int
	// MaxRunsPerHour 是每个组织每小时新建自动/回填 run 的上限；<=0 表示不限。
	MaxRunsPerHour int
	// RetryBackoff 是快速阶段瞬时失败后重新入队前的最小等待时间。
	RetryBackoff     time.Duration
	ModelProfile     string
	DailyTokenBudget int64
	Policy           assessment.AutoPolicy
	// PolicyProvider 在每轮扫描时返回当前模型策略与日额度，使 models_file
	// 热更新后无需重启。nil 时使用 Policy/DailyTokenBudget 快照（测试与
	// 静态部署兼容）。
	PolicyProvider func() (assessment.AutoPolicy, int64)
	// RequestConfig 绑定到回填 run 的请求配置；Policy 中的模型配置会覆盖其中
	// 的模型字段，其余字段（如沙箱策略版本）保留。
	RequestConfig assessment.RequestConfig

	// SandboxEvalRevision 参与沙箱策略版本计算；Runner 镜像或场景升级时必须
	// 由运维显式递增。空值使用文档默认值 "1"。
	SandboxEvalRevision string
	// SandboxQueueLimit 是全局 running 前排队上限（queued+retry_wait）；<=0
	// 表示不限。超过上限时把补建记为 deferred，而不是创建任务。
	SandboxQueueLimit int
	// SandboxMaxRunsPerHour 是每个组织每小时新建自动/回填沙箱任务的上限，
	// 与快速阶段配额分开统计；<=0 表示不限。
	SandboxMaxRunsPerHour int
	// Audit 记录自动入队、沙箱补建与开关取消；nil 时跳过审计（测试）。
	Audit assessment.AuditWriter
}

// SweepStore 是 AssessmentSweeper 消费的持久化端口。所有方法都按组织隔离；
// 只读的组织列表是跨组织扫描的入口。
type SweepStore interface {
	GetSkillAssessmentSettings(ctx context.Context, orgID string) (assessment.SkillAssessmentSettings, error)
	ListOrganizationIDs(ctx context.Context) ([]string, error)
	ListAutoAssessmentCandidates(ctx context.Context, orgID, policyRevision string, limit int) ([]string, error)
	CountAutoRunsSince(ctx context.Context, orgID string, since time.Time) (int, error)
	CreateAutoRun(ctx context.Context, orgID, versionID, requestHash, policyRevision, origin string, detectors []string, cfg assessment.RequestConfig) (assessment.Run, bool, error)
	// RetryTransientAutoRuns 用 CAS 把瞬时失败的自动/回填 run 重置为 queued，
	// 返回重置数量。configuration_changed、not_exercised 和证据不完整不重置。
	RetryTransientAutoRuns(ctx context.Context, orgID string, olderThan time.Time) (int, error)
	ModelTokensUsed(ctx context.Context, profile, day string) (int64, error)

	// ListSandboxAppendCandidates 返回快速阶段已终态、且没有当前沙箱策略版本
	// 任务的 run。沙箱补建只追加动态阶段，不重跑快速阶段。
	ListSandboxAppendCandidates(ctx context.Context, orgID, sandboxPolicyRevision string, limit int) ([]assessment.Run, error)
	AssetVersionRef(ctx context.Context, orgID, assetVersionID string) (assetID, contentHash string, byteSize int64, err error)
	RunMaxSeverity(ctx context.Context, orgID, runID string) (assessment.Severity, error)
	// AppendSandboxTask 用 CAS 把 run 从终态置回 sandbox_pending、清空
	// completed_at，取消同 run 上旧策略版本的非终态任务，并幂等创建新任务。
	AppendSandboxTask(ctx context.Context, spec assessment.SandboxTaskSpec) (bool, error)
	// MarkSandboxStage 在终态 run 上记录沙箱阶段状态（not_triggered/deferred），
	// 不创建任务。
	MarkSandboxStage(ctx context.Context, orgID, runID, sandboxPolicyRevision, stage string) (bool, error)
	CountSandboxQueue(ctx context.Context) (int, error)
	CountSandboxTasksSince(ctx context.Context, orgID string, since time.Time) (int, error)
	CancelNonManualSandboxTasks(ctx context.Context, orgID string) ([]assessment.SandboxTask, error)
}

// AssessmentSweeper 周期扫描存量 Skill 版本，补齐缺失的自动评估、重试瞬时
// 失败，并在沙箱开启时为已完成的 run 追加动态阶段。
type AssessmentSweeper struct {
	logger *slog.Logger
	store  SweepStore
	cfg    SweeperConfig
	now    func() time.Time
}

// NewAssessmentSweeper 构造 Sweeper。零值容量参数按文档默认值处理。
func NewAssessmentSweeper(logger *slog.Logger, store SweepStore, cfg SweeperConfig) *AssessmentSweeper {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Minute
	}
	if cfg.BatchLimit <= 0 {
		cfg.BatchLimit = 50
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = 15 * time.Minute
	}
	if cfg.SandboxEvalRevision == "" {
		cfg.SandboxEvalRevision = "1"
	}
	return &AssessmentSweeper{logger: logger, store: store, cfg: cfg, now: time.Now}
}

// Run 按 Interval 周期扫描直到 ctx 取消。
func (s *AssessmentSweeper) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.sweepOnce(ctx)
		}
	}
}

// sweepOnce 扫描一轮所有组织。单个组织失败不阻塞其他组织；下一轮重试。
func (s *AssessmentSweeper) sweepOnce(ctx context.Context) {
	orgs, err := s.store.ListOrganizationIDs(ctx)
	if err != nil {
		s.logger.Warn("读取组织列表失败，跳过本轮自动评估", "error", err)
		return
	}
	for _, orgID := range orgs {
		if ctx.Err() != nil {
			return
		}
		s.sweepOrganization(ctx, orgID)
	}
}

// sweepOrganization 先处理沙箱开关（与 auto_enabled 独立），再在自动评估
// 开启时做预算预检、瞬时重试与存量回填。auto_enabled=false 只停止新建快速
// 阶段任务，不阻止关闭沙箱时取消已排队的非手动任务。
func (s *AssessmentSweeper) sweepOrganization(ctx context.Context, orgID string) {
	settings, err := s.store.GetSkillAssessmentSettings(ctx, orgID)
	if err != nil {
		s.logger.Warn("读取评估设置失败，跳过组织", "org", orgID, "error", err)
		return
	}
	s.sweepSandbox(ctx, orgID, settings)
	if !settings.AutoEnabled {
		return
	}
	s.sweepAuto(ctx, orgID)
}

// sweepAuto 创建缺失的 backfill run 并重试瞬时失败。
func (s *AssessmentSweeper) sweepAuto(ctx context.Context, orgID string) {
	policy, dailyBudget := s.currentPolicy()
	if len(policy.Detectors) == 0 {
		s.logger.Warn("自动评估跳过：未配置检测器", "org", orgID)
		return
	}
	// AI 不可用时整轮跳过，不回退静态、也不静默缩减检测器集合。
	if !policy.ModelAvailable() {
		s.logger.Warn("自动评估跳过：模型不可用", "org", orgID)
		return
	}
	if !s.budgetAvailable(ctx, policy, dailyBudget) {
		return
	}
	s.retryTransient(ctx, orgID)
	// 瞬时重试不新建 run，因此在每小时配额检查之前执行；达到配额后本轮不再
	// 创建任何新候选。
	if s.hourlyCapReached(ctx, orgID) {
		return
	}

	revision := policy.Revision()
	versions, err := s.store.ListAutoAssessmentCandidates(ctx, orgID, revision, s.cfg.BatchLimit)
	if err != nil {
		s.logger.Warn("读取自动评估候选失败", "org", orgID, "error", err)
		return
	}
	cfg := s.requestConfig(policy)
	for _, versionID := range versions {
		if ctx.Err() != nil {
			return
		}
		hash := assessment.AutoRequestHash(revision, versionID, policy.Detectors)
		run, created, err := s.store.CreateAutoRun(ctx, orgID, versionID, hash, revision, "backfill", policy.Detectors, cfg)
		if err != nil {
			s.logger.Warn("自动回填创建任务失败", "org", orgID, "version", versionID, "error", err)
			continue
		}
		if created {
			assessment.WriteAutoCreateAudit(ctx, s.logger, s.cfg.Audit, orgID, assessment.SystemAuditActor,
				run.ID, "backfill", revision, "sweep", policy.Detectors)
		}
	}
}

// currentPolicy 返回本轮扫描使用的策略与模型日额度。配置提供 PolicyProvider
// 时每轮重新读取当前模型视图，否则使用启动快照。
func (s *AssessmentSweeper) currentPolicy() (assessment.AutoPolicy, int64) {
	if s.cfg.PolicyProvider != nil {
		return s.cfg.PolicyProvider()
	}
	return s.cfg.Policy, s.cfg.DailyTokenBudget
}

// budgetAvailable 在部署级模型日额度耗尽时暂停 AI 自动任务，避免产生大量
// 必然 inconclusive 的 run。账本按 profile + UTC 日期统计。
func (s *AssessmentSweeper) budgetAvailable(ctx context.Context, policy assessment.AutoPolicy, dailyTokenBudget int64) bool {
	if !policy.Has("ai") {
		return true
	}
	profile := s.cfg.ModelProfile
	if profile == "" {
		profile = policy.ModelProfile
	}
	if dailyTokenBudget <= 0 || profile == "" {
		return true
	}
	used, err := s.store.ModelTokensUsed(ctx, profile, s.now().UTC().Format("2006-01-02"))
	if err != nil {
		s.logger.Warn("读取模型额度失败，本轮暂停 AI 自动任务", "error", err)
		return false
	}
	if used >= dailyTokenBudget {
		s.logger.Warn("自动评估暂停：模型日额度已耗尽", "profile", profile, "used", used, "budget", dailyTokenBudget)
		return false
	}
	return true
}

func (s *AssessmentSweeper) hourlyCapReached(ctx context.Context, orgID string) bool {
	if s.cfg.MaxRunsPerHour <= 0 {
		return false
	}
	count, err := s.store.CountAutoRunsSince(ctx, orgID, s.now().Add(-time.Hour))
	if err != nil {
		s.logger.Warn("统计自动评估任务失败，跳过组织", "org", orgID, "error", err)
		return true
	}
	if count >= s.cfg.MaxRunsPerHour {
		s.logger.Warn("自动评估跳过：达到每小时上限", "org", orgID, "count", count, "limit", s.cfg.MaxRunsPerHour)
		return true
	}
	return false
}

func (s *AssessmentSweeper) retryTransient(ctx context.Context, orgID string) {
	n, err := s.store.RetryTransientAutoRuns(ctx, orgID, s.now().Add(-s.cfg.RetryBackoff))
	if err != nil {
		s.logger.Warn("重置瞬时失败任务失败", "org", orgID, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("已重新入队瞬时失败的自动评估任务", "org", orgID, "count", n)
	}
}

// requestConfig 把策略中的当前模型绑定合并进调用方配置，使回填 run 创建时
// 即可执行 AI 阶段；调用方提供的其它字段（如沙箱策略修订）保留。
func (s *AssessmentSweeper) requestConfig(policy assessment.AutoPolicy) assessment.RequestConfig {
	cfg := s.cfg.RequestConfig
	if !policy.Has("ai") {
		return cfg
	}
	if policy.ModelDigest != "" {
		cfg.ModelDigest = policy.ModelDigest
	}
	if policy.ModelRevision != "" {
		cfg.ModelRevision = policy.ModelRevision
	}
	if policy.ModelProfile != "" {
		cfg.ModelProfile = policy.ModelProfile
	}
	if policy.PromptVersion != "" {
		cfg.PromptRevision = policy.PromptVersion
	}
	return cfg
}

// sweepSandbox 处理沙箱开关与补建。开关关闭时取消非手动排队任务，由存储层
// 把对应 run 收敛到现有阶段的终态；开关开启时为终态 run 追加动态阶段。
func (s *AssessmentSweeper) sweepSandbox(ctx context.Context, orgID string, settings assessment.SkillAssessmentSettings) {
	if !settings.SandboxEnabled {
		cancelled, err := s.store.CancelNonManualSandboxTasks(ctx, orgID)
		if err != nil {
			s.logger.Warn("取消非手动沙箱任务失败", "org", orgID, "error", err)
		}
		for _, task := range cancelled {
			assessment.WriteSandboxCancelAudit(ctx, s.logger, s.cfg.Audit, task.OrganizationID,
				assessment.SystemAuditActor, task.ID, task.AssessmentRunID, "sandbox_disabled")
		}
		if len(cancelled) > 0 {
			s.logger.Info("已取消非手动沙箱任务", "org", orgID, "count", len(cancelled))
		}
		return
	}

	policyRevision := sandbox.PolicyRevision(s.cfg.SandboxEvalRevision)
	if s.cfg.SandboxMaxRunsPerHour > 0 {
		n, err := s.store.CountSandboxTasksSince(ctx, orgID, s.now().Add(-time.Hour))
		if err != nil {
			s.logger.Warn("统计沙箱任务失败，跳过组织", "org", orgID, "error", err)
			return
		}
		if n >= s.cfg.SandboxMaxRunsPerHour {
			s.logger.Warn("沙箱补建跳过：达到每小时上限", "org", orgID, "count", n, "limit", s.cfg.SandboxMaxRunsPerHour)
			return
		}
	}

	queueCount := 0
	if s.cfg.SandboxQueueLimit > 0 {
		count, err := s.store.CountSandboxQueue(ctx)
		if err != nil {
			s.logger.Warn("读取沙箱队列长度失败，跳过组织", "org", orgID, "error", err)
			return
		}
		queueCount = count
	}

	runs, err := s.store.ListSandboxAppendCandidates(ctx, orgID, policyRevision, s.cfg.BatchLimit)
	if err != nil {
		s.logger.Warn("读取沙箱补建候选失败", "org", orgID, "error", err)
		return
	}
	appended := 0
	for _, run := range runs {
		if ctx.Err() != nil {
			return
		}
		queueFull := s.cfg.SandboxQueueLimit > 0 && queueCount+appended >= s.cfg.SandboxQueueLimit
		if s.appendSandbox(ctx, orgID, run, settings, policyRevision, queueFull) {
			appended++
		}
	}
}

// appendSandbox 对单个 run 做触发判定后补建任务、记 deferred 或记
// not_triggered。返回是否创建了新任务。
func (s *AssessmentSweeper) appendSandbox(ctx context.Context, orgID string, run assessment.Run, settings assessment.SkillAssessmentSettings, policyRevision string, queueFull bool) bool {
	triggered := true
	if settings.SandboxTrigger == "risk_findings" {
		stageStates := runStageStates(run)
		// 快速阶段不完整时按“有风险”处理，与 SandboxWorker 的判定保持一致，
		// 避免 AI 不可用漏掉动态验证。
		if assessment.FastStageComplete(stageStates) {
			severity, err := s.store.RunMaxSeverity(ctx, orgID, run.ID)
			if err != nil {
				s.logger.Warn("读取 run 最高严重度失败", "run", run.ID, "error", err)
				return false
			}
			triggered = assessment.SeverityAtLeast(severity, settings.SandboxMinSeverity)
		}
	}
	if !triggered {
		if _, err := s.store.MarkSandboxStage(ctx, orgID, run.ID, policyRevision, "not_triggered"); err != nil {
			s.logger.Warn("记录沙箱未触发失败", "run", run.ID, "error", err)
		}
		return false
	}
	if queueFull {
		// 队列满时保留候选状态为 deferred，下一轮有余量时继续补建。
		if _, err := s.store.MarkSandboxStage(ctx, orgID, run.ID, policyRevision, "deferred"); err != nil {
			s.logger.Warn("记录沙箱 deferred 失败", "run", run.ID, "error", err)
		}
		return false
	}

	_, contentHash, _, err := s.store.AssetVersionRef(ctx, orgID, run.AssetVersionID)
	if err != nil {
		s.logger.Warn("读取 run 内容哈希失败", "run", run.ID, "error", err)
		return false
	}
	created, err := s.store.AppendSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID:  orgID,
		AssessmentRunID: run.ID,
		ContentHash:     contentHash,
		PolicyRevision:  policyRevision,
		TriggerMode:     settings.SandboxTrigger,
		Origin:          "backfill",
		Priority:        1,
	})
	if err != nil {
		s.logger.Warn("补建沙箱任务失败", "run", run.ID, "error", err)
		return false
	}
	if created {
		assessment.WriteSandboxEnqueueAudit(ctx, s.logger, s.cfg.Audit, orgID, assessment.SystemAuditActor,
			run.ID, "backfill", settings.SandboxTrigger, policyRevision, "sweep")
	}
	return created
}

// runStageStates 从 execution_details 读取阶段状态；存储层可能返回
// map[string]string（测试）或 map[string]any（JSON 解码）。
func runStageStates(run assessment.Run) map[string]string {
	out := map[string]string{}
	raw, ok := run.ExecutionDetails["stage_states"]
	if !ok {
		return out
	}
	switch typed := raw.(type) {
	case map[string]string:
		for key, value := range typed {
			out[key] = value
		}
	case map[string]any:
		for key, value := range typed {
			out[key] = fmt.Sprint(value)
		}
	}
	return out
}
