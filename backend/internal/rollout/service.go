package rollout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

var (
	ErrInvalidInput       = errors.New("rollout: invalid input")
	ErrInvalidTransition  = errors.New("rollout: invalid rollout transition")
	ErrWaveNotFinished    = errors.New("rollout: active wave has unfinished targets")
	ErrNoActiveWave       = errors.New("rollout: no active wave")
	ErrTargetNotRestarted = errors.New("rollout: target is not restarted")
	ErrVersionMismatch    = errors.New("rollout: observed version does not match target version")
	// ErrDuplicate 表示计划级重复冲突（例如同一目标版本已存在进行中计划）。
	// Part 1 当前不产生该错误；保留稳定哨兵供计划去重与 HTTP 契约映射。
	ErrDuplicate = errors.New("rollout: duplicate rollout")
	// ErrScopeUnavailable 表示部署未装配 labels/percent scope 的候选查询存储。
	ErrScopeUnavailable = errors.New("rollout: scope store is not configured")
	// ErrReconcileUnavailable 表示部署未装配 offered target 候选查询存储。
	ErrReconcileUnavailable = errors.New("rollout: reconcile store is not configured")
)

// DefaultUpgradeOfferTTL 与 agent.upgrade_offer_ttl 的默认值一致：物化出的
// upgrade action 在该期限内可投递，过期后由 Worker 收敛 target。
const DefaultUpgradeOfferTTL = 24 * time.Hour

// MaxPauseReasonLength bounds pause/abort reasons; REST 层也必须拒绝超长值。
const MaxPauseReasonLength = 2000

// PreflightError 是创建门禁失败；REST 层映射 400 rollout_preflight_failed，
// details.issues 直接使用 Issues。
type PreflightError struct {
	Issues []Issue
}

func (e *PreflightError) Error() string {
	return fmt.Sprintf("rollout: preflight failed with %d issue(s)", len(e.Issues))
}

type CreateInput struct {
	TargetVersion    string
	Scope            inventory.RolloutScope
	Waves            []WaveSpec
	FailureThreshold float64
	AutoAdvance      bool
	WindowStart      *time.Time
	WindowEnd        *time.Time
	RollbackVersion  string
	DryRun           bool
	// RollbackOf 非空时生成源计划的反向计划；HTTP /rollback 传入源计划 ID。
	// 以下回滚内部字段只由 createRollback 填充，创建 API 的请求解码不暴露它们。
	RollbackOf      string
	Rollback        bool
	ParentRolloutID string
}

type CreateResult struct {
	Rollout inventory.AgentRollout
	Preview PreflightResult
	// ExcludedTargets 是回滚源计划中被排除的 verified target 总数（已撤销/卸载、
	// 已在回滚版本，或未上报 agent:upgrade_offer_v2），供 handler 审计。
	ExcludedTargets int
	// CapabilityExcludedTargets 只统计因缺少 agent:upgrade_offer_v2 被排除的
	// target 数，单独写入回滚审计 diff。
	CapabilityExcludedTargets int
}

// Service 编排升级计划的创建与状态流转。它不执行授权判定，也不写审计；
// 二者由传输层在调用前后完成。
type Service struct {
	store    Store
	releases ReleaseLoader
	now      func() time.Time
	// auto 是自动推进 Worker 使用的可选持久化能力；store 实现
	// AutoAdvanceStore 时自动注入，测试可用 WithAutoAdvanceStore 覆盖。
	auto AutoAdvanceStore
	// rollback 是计划级回滚所需的可选持久化能力；store 实现 RollbackStore
	// 时自动注入，测试可用 WithRollbackStore 覆盖。
	rollback RollbackStore
	// scope 是 labels/percent scope 的候选端点查询能力；store 实现 ScopeStore
	// 时自动注入，测试可用 WithScopeStore 覆盖。
	scope ScopeStore
	// metrics 是部署级指标聚合能力；store 实现 MetricsStore 时自动注入，
	// 测试可用 WithMetricsStore 覆盖。
	metrics MetricsStore
	// reconcile 是 offered target 收敛所需的候选查询能力；store 实现
	// ReconcileStore 时自动注入。
	reconcile ReconcileStore
	// abortStore 让 Abort 同步跳过所有仍在 offered 的 target（含已投递未
	// 执行）；store 实现 AbortStore 时自动注入。
	abortStore AbortStore
	// advanceInterval 是上一波结束后到激活下一波的最小停留；非正值不等待。
	advanceInterval time.Duration
	// upgradeOfferTTL 与 agent.upgrade_offer_ttl 一致：物化 action 的截止时间
	// 以及 offer 过期收敛的阈值。
	upgradeOfferTTL time.Duration
}

func NewService(store Store, releases ReleaseLoader, opts ...Option) *Service {
	s := &Service{store: store, releases: releases, now: time.Now, upgradeOfferTTL: DefaultUpgradeOfferTTL}
	if auto, ok := store.(AutoAdvanceStore); ok {
		s.auto = auto
	}
	if rb, ok := store.(RollbackStore); ok {
		s.rollback = rb
	}
	if sc, ok := store.(ScopeStore); ok {
		s.scope = sc
	}
	if ms, ok := store.(MetricsStore); ok {
		s.metrics = ms
	}
	if rc, ok := store.(ReconcileStore); ok {
		s.reconcile = rc
	}
	if ab, ok := store.(AbortStore); ok {
		s.abortStore = ab
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (in CreateInput) validate() error {
	if strings.TrimSpace(in.TargetVersion) == "" {
		return fmt.Errorf("%w: target_version 必填", ErrInvalidInput)
	}
	// endpoints 只允许回滚分支内部使用；创建 API 的 Rollback 恒为 false。
	if err := ValidateScope(in.Scope, in.Rollback); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	switch in.Scope.Type {
	case inventory.ScopeTypeGroup:
		for _, groupID := range in.Scope.GroupIDs {
			if strings.TrimSpace(groupID) == "" {
				return fmt.Errorf("%w: group_ids 不允许空值", ErrInvalidInput)
			}
		}
	case inventory.ScopeTypeEndpoints:
		for _, endpointID := range in.Scope.EndpointIDs {
			if strings.TrimSpace(endpointID) == "" {
				return fmt.Errorf("%w: endpoint_ids 不允许空值", ErrInvalidInput)
			}
		}
	}
	if in.FailureThreshold < 0 || in.FailureThreshold > 1 {
		return fmt.Errorf("%w: failure_threshold 必须在 [0,1]", ErrInvalidInput)
	}
	if in.RollbackVersion != "" && in.RollbackVersion == in.TargetVersion {
		return fmt.Errorf("%w: rollback_version 不能等于 target_version", ErrInvalidInput)
	}
	if in.WindowStart != nil && in.WindowEnd != nil && !in.WindowEnd.After(*in.WindowStart) {
		return fmt.Errorf("%w: window_end 必须晚于 window_start", ErrInvalidInput)
	}
	return ValidateWaveSpecs(in.Waves)
}

// PlanWaves 是纯波次划分入口，供 REST 预览与 Create 共用。
func (s *Service) PlanWaves(endpoints []inventory.Endpoint, specs []WaveSpec) ([]PlannedWave, error) {
	return ComputeWaves(endpoints, specs)
}

// Preflight 读取范围内端点快照并执行预检，同时返回按波划分的预览。
func (s *Service) Preflight(ctx context.Context, orgID string, in CreateInput) (PreflightResult, error) {
	_, result, err := s.preflight(ctx, orgID, in)
	return result, err
}

func (s *Service) preflight(ctx context.Context, orgID string, in CreateInput) ([]inventory.Endpoint, PreflightResult, error) {
	if err := in.validate(); err != nil {
		return nil, PreflightResult{}, err
	}
	endpoints, sel, err := s.scopeEndpoints(ctx, orgID, in)
	if err != nil {
		return nil, PreflightResult{}, err
	}
	releases, err := s.orderedReleases()
	if err != nil {
		return nil, PreflightResult{}, err
	}
	active, err := s.store.ActiveRolloutEndpointIDs(ctx, orgID)
	if err != nil {
		return nil, PreflightResult{}, err
	}
	result := EvaluatePreflight(PreflightInput{
		TargetVersion:   in.TargetVersion,
		RollbackVersion: in.RollbackVersion,
		Rollback:        in.Rollback,
		Releases:        releases,
		Endpoints:       endpoints,
		ActiveTargets:   active,
	})
	result.Summary.ExcludedAlreadyOnVersion = sel.excluded
	// group/labels/percent 在快照中已排除已在目标版本的端点；排除后没有任何
	// 候选时用 already_on_version 明确表达“范围内无可升级端点”，避免创建空
	// 计划。目标版本本身无效时只报 release_index_invalid。
	if (in.Scope.Type == inventory.ScopeTypeGroup || in.Scope.Type == inventory.ScopeTypeLabels ||
		in.Scope.Type == inventory.ScopeTypePercent) &&
		sel.eligible == 0 && !hasIssueCode(result.Issues, IssueReleaseIndexInvalid) {
		result.Issues = append(result.Issues, Issue{
			Code: IssueAlreadyOnVersion,
			Message: fmt.Sprintf("范围内没有可升级端点（已在目标版本 %s 或不符合范围）",
				in.TargetVersion),
		})
	}
	// percent 候选非空但稳定哈希一个都没选中时，创建会得到零 target 计划；
	// dry-run 依赖该 issue 返回 ok=false，正式创建据此返回预检失败。
	if in.Scope.Type == inventory.ScopeTypePercent && sel.eligible > 0 && len(endpoints) == 0 {
		result.Issues = append(result.Issues, Issue{
			Code: IssueNoSelectedEndpoints,
			Message: fmt.Sprintf("候选端点均未被稳定哈希选中；请提高 scope.percent（当前 %d）或更换目标版本",
				in.Scope.Percent),
		})
	}
	waves, err := ComputeWaves(endpoints, in.Waves)
	if err != nil {
		return nil, PreflightResult{}, err
	}
	result.Waves = waves
	return endpoints, result, nil
}

func (s *Service) orderedReleases() ([]inventory.AgentRelease, error) {
	if s.releases == nil {
		return nil, nil
	}
	return s.releases()
}

// Create 预检通过后快照端点并创建计划。dry_run 只返回预检与预览；
// RollbackOf 非空时改写为反向计划创建，复用同一预检/快照/创建流程。
func (s *Service) Create(ctx context.Context, orgID, createdBy string, in CreateInput) (CreateResult, error) {
	if orgID == "" {
		return CreateResult{}, fmt.Errorf("%w: orgID 必填", ErrInvalidInput)
	}
	if in.RollbackOf != "" {
		return s.createRollback(ctx, orgID, createdBy, in)
	}
	_, preview, err := s.preflight(ctx, orgID, in)
	if err != nil {
		return CreateResult{}, err
	}
	if len(preview.Issues) > 0 && !in.DryRun {
		return CreateResult{Preview: preview}, &PreflightError{Issues: preview.Issues}
	}
	if in.DryRun {
		return CreateResult{Preview: preview}, nil
	}

	waveRows := make([]inventory.RolloutWave, 0, len(preview.Waves))
	var drafts []inventory.RolloutTargetDraft
	for _, wave := range preview.Waves {
		waveRows = append(waveRows, inventory.RolloutWave{
			Seq: wave.Seq, Percent: wave.Percent, Status: inventory.WavePending,
		})
		for _, ep := range wave.Targets {
			drafts = append(drafts, inventory.RolloutTargetDraft{
				WaveSeq: wave.Seq, EndpointID: ep.ID,
				OS: ep.OS, Arch: ep.Architecture, FromVersion: ep.AgentVersion,
			})
		}
	}
	created, err := s.store.CreateRollout(ctx, orgID, inventory.AgentRollout{
		TargetVersion:    in.TargetVersion,
		RollbackVersion:  in.RollbackVersion,
		Status:           inventory.RolloutActive,
		Scope:            in.Scope,
		FailureThreshold: in.FailureThreshold,
		AutoAdvance:      in.AutoAdvance,
		WindowStart:      in.WindowStart,
		WindowEnd:        in.WindowEnd,
		CreatedBy:        createdBy,
		Rollback:         in.Rollback,
		ParentRolloutID:  in.ParentRolloutID,
	}, waveRows, drafts)
	if err != nil {
		return CreateResult{}, err
	}
	// 自动推进计划创建后立即启动：激活第一波并物化 upgrade action，不再要求
	// 管理员手工点击「启动」。执行窗口尚未开始或已结束的计划保持未启动：前者由
	// Worker 在窗口开始后自动调用 Start，后者由 Worker 按 window_elapsed 暂停。
	if in.AutoAdvance && autoAdvanceWindowOpen(in, s.now().UTC()) {
		started, startErr := s.Start(ctx, orgID, created.ID)
		if started.ID != "" {
			created = started
		}
		switch {
		case startErr == nil:
		case started.ID != "" && started.StartedAt != nil:
			// 波次状态已提交、仅物化 action 失败；下一轮 Worker 幂等补物化恢复，
			// 创建本身不应报失败，否则客户端会重试出冲突计划。
		case autoAdvanceNoop(startErr):
			// Worker 可能已并发启动同一计划；回读确认已启动即视为成功。
			if current, getErr := s.store.GetRollout(ctx, orgID, created.ID); getErr == nil && current.StartedAt != nil {
				created = current
			} else {
				return CreateResult{Rollout: created, Preview: preview}, startErr
			}
		default:
			return CreateResult{Rollout: created, Preview: preview}, startErr
		}
	}
	return CreateResult{Rollout: created, Preview: preview}, nil
}

// autoAdvanceWindowOpen 判断 now 是否处于计划自动推进允许的窗口内：窗口未配置或
// 已开始且未结束。与 AutoAdvance 的窗口判定保持一致。
func autoAdvanceWindowOpen(in CreateInput, now time.Time) bool {
	if in.WindowStart != nil && now.Before(in.WindowStart.UTC()) {
		return false
	}
	if in.WindowEnd != nil && !now.Before(in.WindowEnd.UTC()) {
		return false
	}
	return true
}

// TargetProgress 是传输层归一化后的 Agent 升级进度；
// Status 只允许 acknowledged|downloading|applying|restarted|failed|rolled_back。
type TargetProgress struct {
	Status      string
	Stage       string // offered|downloading|verifying|applying
	ErrorCode   string
	ErrorDetail string
}

// MarkTargetOffered 是投递层外观方法：把 action 解析回 target，再条件推进
// pending → offered。action 不属于升级计划时返回 false, nil。
func (s *Service) MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error) {
	target, ok, err := s.targetByAction(ctx, orgID, actionID)
	if err != nil || !ok {
		return false, err
	}
	return s.store.MarkTargetOffered(ctx, orgID, target.ID, actionID)
}

// RecordTargetResultByAction 是 Agent 结果回写外观方法：中间阶段只做单调
// 前进，终态委托 RecordTargetResult。终态 target 不会被复活。
func (s *Service) RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p TargetProgress) (bool, error) {
	target, ok, err := s.targetByAction(ctx, orgID, actionID)
	if err != nil || !ok {
		return false, err
	}
	switch p.Status {
	case string(inventory.RolloutTargetRestarted):
		return s.recordOutcomeByAction(ctx, orgID, target, OutcomeSucceeded, p)
	case string(inventory.RolloutTargetFailed):
		return s.recordOutcomeByAction(ctx, orgID, target, OutcomeFailed, p)
	case string(inventory.RolloutTargetRolledBack):
		return s.recordOutcomeByAction(ctx, orgID, target, OutcomeRolledBack, p)
	}
	status := inventory.RolloutTargetStatus(p.Status)
	if !progressTargetStatus(status) {
		return false, nil
	}
	return s.recordTargetProgress(ctx, orgID, target, status, p.Stage)
}

// ConfirmTargetVerifiedByEndpoint 是心跳/Hello 外观方法：按 endpoint_id 直接
// 读取 restarted target（部分唯一索引保证至多一条），版本匹配时转 verified，
// 返回确认数量。不能扫描整个组织的非终态 target。
func (s *Service) ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, observedVersion string) (int, error) {
	observed := strings.TrimSpace(observedVersion)
	if endpointID == "" || observed == "" {
		return 0, nil
	}
	target, ok, err := s.store.GetRestartedTargetByEndpoint(ctx, orgID, endpointID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	r, err := s.store.GetRollout(ctx, orgID, target.RolloutID)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			return 0, nil
		}
		return 0, err
	}
	// 心跳版本与计划目标版本按归一化后比较：端点可能上报 "v0.5.0" 或带空白的
	// 版本，控制面不得因此漏确认。
	if !versionsEqual(r.TargetVersion, observed) {
		return 0, nil
	}
	if err := s.ConfirmTargetVerified(ctx, orgID, target.RolloutID, endpointID, observed); err != nil {
		if errors.Is(err, inventory.ErrRolloutStateConflict) || errors.Is(err, ErrTargetNotRestarted) {
			// 并发心跳已确认或状态已变化，按幂等忽略。
			return 0, nil
		}
		return 0, err
	}
	return 1, nil
}

// targetByAction 用 upgrade action 的 Parameters["rollout_id"] 与 TargetID
// （端点 ID）反查 target。非升级 action 或找不到 target 返回 false, nil。
func (s *Service) targetByAction(ctx context.Context, orgID, actionID string) (inventory.RolloutTarget, bool, error) {
	if strings.TrimSpace(actionID) == "" {
		return inventory.RolloutTarget{}, false, nil
	}
	action, err := s.store.GetAction(ctx, orgID, actionID)
	if errors.Is(err, runtime.ErrNotFound) {
		return inventory.RolloutTarget{}, false, nil
	}
	if err != nil {
		return inventory.RolloutTarget{}, false, err
	}
	if action.Type != "upgrade" {
		return inventory.RolloutTarget{}, false, nil
	}
	rolloutID := action.Parameters["rollout_id"]
	if rolloutID == "" || action.TargetID == "" {
		return inventory.RolloutTarget{}, false, nil
	}
	target, err := s.store.GetRolloutTarget(ctx, orgID, rolloutID, action.TargetID)
	if errors.Is(err, inventory.ErrNotFound) {
		return inventory.RolloutTarget{}, false, nil
	}
	if err != nil {
		return inventory.RolloutTarget{}, false, err
	}
	return target, true, nil
}

func (s *Service) recordOutcomeByAction(ctx context.Context, orgID string, target inventory.RolloutTarget, outcome TargetOutcome, p TargetProgress) (bool, error) {
	if inventory.RolloutTargetTerminal(target.Status) {
		return false, nil
	}
	err := s.RecordTargetResult(ctx, orgID, target.RolloutID, target.EndpointID, outcome, p.Stage, p.ErrorCode, p.ErrorDetail)
	if errors.Is(err, ErrInvalidTransition) {
		// 已被更早的终态报告或心跳推进，重复/迟到结果按幂等忽略。
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) recordTargetProgress(ctx context.Context, orgID string, target inventory.RolloutTarget, to inventory.RolloutTargetStatus, stage string) (bool, error) {
	if inventory.RolloutTargetTerminal(target.Status) || !progressAllowed(target.Status, to) {
		return false, nil
	}
	r, err := s.store.GetRollout(ctx, orgID, target.RolloutID)
	if err != nil {
		return false, err
	}
	err = s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: r.Status, PauseReason: r.PauseReason,
		Targets: []inventory.TargetTransition{{TargetID: target.ID, From: target.Status, To: to, Stage: stage}},
	})
	if errors.Is(err, inventory.ErrRolloutStateConflict) {
		// 并发报告已推进 target，按幂等忽略。
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// progressTargetStatus 限定 Agent 报告可写入的中间状态；restarted 与终态
// 走 RecordTargetResult，verified 只能由 ConfirmTargetVerified 写入。
func progressTargetStatus(status inventory.RolloutTargetStatus) bool {
	switch status {
	case inventory.RolloutTargetAcknowledged, inventory.RolloutTargetDownloading, inventory.RolloutTargetApplying:
		return true
	default:
		return false
	}
}

// progressAllowed 保证 Agent 进度只单调前进；重复的同一阶段按幂等接受。
func progressAllowed(from, to inventory.RolloutTargetStatus) bool {
	if from == to {
		return true
	}
	switch to {
	case inventory.RolloutTargetAcknowledged:
		return from == inventory.RolloutTargetOffered
	case inventory.RolloutTargetDownloading:
		return from == inventory.RolloutTargetOffered || from == inventory.RolloutTargetAcknowledged
	case inventory.RolloutTargetApplying:
		return from == inventory.RolloutTargetOffered || from == inventory.RolloutTargetAcknowledged ||
			from == inventory.RolloutTargetDownloading
	default:
		return false
	}
}
