package rollout

import (
	"context"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const (
	// PauseReasonFailureRate / PauseReasonWindowElapsed 写入
	// agent_rollouts.pause_reason；具体数值只进 Worker 审计 diff。
	PauseReasonFailureRate   = "failure_threshold_exceeded"
	PauseReasonWindowElapsed = "window_elapsed"
)

// ErrAutoAdvanceUnavailable 表示 Service 没有配置 AutoAdvanceStore。
var ErrAutoAdvanceUnavailable = errors.New("rollout: auto advance store is not configured")

// AutoAdvanceCandidate 是一个待自动推进的升级计划。
type AutoAdvanceCandidate struct {
	OrgID     string
	RolloutID string
}

// AutoAdvanceResult 是一次自动推进扫描的结论。所有 bool 均为 false 表示
// no-op：条件未满足，或另一个 Worker 已完成同一迁移。
type AutoAdvanceResult struct {
	OrgID        string
	RolloutID    string
	Started      bool
	Advanced     bool
	PromotedWave int
	Paused       bool
	PauseReason  string
	Completed    bool
	Failed       int
	Finished     int
	FailureRate  float64
}

// AutoAdvanceStore 是 Service 追加的可选持久化能力，由 postgres.Store 实现。
// NewService 在 store 实现该接口时自动注入；测试可用 WithAutoAdvanceStore 显式注入。
type AutoAdvanceStore interface {
	ListAutoAdvanceRollouts(ctx context.Context, now time.Time, limit int) ([]AutoAdvanceCandidate, error)
	// ListMaterializationCandidates 返回 active、已 start、当前波仍有 pending
	// 且无 action 的 target 的计划；覆盖手动计划，但不用于自动推进。
	ListMaterializationCandidates(ctx context.Context, limit int) ([]AutoAdvanceCandidate, error)
	// RolloutTargetCounts 返回计划级 failed 与已结束 target 数；分母只含
	// failed/verified/rolled_back/skipped（restarted 不算结束）。
	RolloutTargetCounts(ctx context.Context, orgID, rolloutID string) (failed, finished int, err error)
}

// autoAdvanceLimit bounds the candidates returned per scan.
const autoAdvanceLimit = 200

// WithAutoAdvanceInterval 设置上一波结束后到激活下一波的最小停留时间；
// 非正值表示不等待。传入 nil store 给 WithAutoAdvanceStore 会显式禁用自动
// 推进持久化能力（测试用）。
func WithAutoAdvanceInterval(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.advanceInterval = d
		}
	}
}

// WithAutoAdvanceStore 显式覆盖自动推进存储；nil 表示禁用。
func WithAutoAdvanceStore(store AutoAdvanceStore) Option {
	return func(s *Service) {
		s.auto = store
	}
}

// ListAutoAdvance 返回当前应扫描的自动推进候选（窗口未开始的不返回）。
func (s *Service) ListAutoAdvance(ctx context.Context, now time.Time) ([]AutoAdvanceCandidate, error) {
	if s.auto == nil {
		return nil, ErrAutoAdvanceUnavailable
	}
	return s.auto.ListAutoAdvanceRollouts(ctx, now.UTC(), autoAdvanceLimit)
}

// AutoAdvance 只做“是否该启动/推进/暂停”的判断，真正迁移复用 P1 的 Start/Promote/Pause，
// 因而继续受 ApplyRolloutTransition 的 CAS 保护；重复扫描或并发 Worker 中
// 失败的一方得到状态冲突/波次未完成，按 no-op 处理，不重复写审计。
// 当前波未结束时还会对 pending 且无 action 的 target 做一次幂等补物化，
// 恢复 Start/Promote 提交后物化失败留下的现场。
func (s *Service) AutoAdvance(ctx context.Context, orgID, rolloutID string) (AutoAdvanceResult, error) {
	res := AutoAdvanceResult{OrgID: orgID, RolloutID: rolloutID}
	if s.auto == nil {
		return res, ErrAutoAdvanceUnavailable
	}
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return res, err
	}
	if r.Status != inventory.RolloutActive || !r.AutoAdvance {
		return res, nil
	}
	now := s.now().UTC()

	if r.WindowEnd != nil && !now.Before(*r.WindowEnd) {
		if _, err := s.Pause(ctx, orgID, rolloutID, PauseReasonWindowElapsed); err != nil {
			if autoAdvanceNoop(err) {
				return res, nil
			}
			return res, err
		}
		res.Paused, res.PauseReason = true, PauseReasonWindowElapsed
		return res, nil
	}
	if r.WindowStart != nil && now.Before(*r.WindowStart) {
		return res, nil
	}
	if r.StartedAt == nil {
		// 自动计划尚未激活第一波（例如创建时执行窗口未开始，或旧版本创建后从未
		// 手工 Start）：窗口开始后由 Worker 自动启动并物化当前波的 action。
		started, err := s.Start(ctx, orgID, rolloutID)
		if err != nil {
			if autoAdvanceNoop(err) {
				return res, nil
			}
			// 波次状态已提交但物化失败：仍算已启动，下一轮补物化恢复，避免漏写
			// start 审计或每轮重复报错。
			if started.ID == "" || started.StartedAt == nil {
				return res, err
			}
		}
		res.Started = true
		return res, nil
	}

	failed, finished, err := s.auto.RolloutTargetCounts(ctx, orgID, rolloutID)
	if err != nil {
		return res, err
	}
	res.Failed, res.Finished = failed, finished
	res.FailureRate = FailureRate(failed, finished)
	// 严格“超过”阈值；阈值 0 时第一次失败即暂停。
	if finished > 0 && res.FailureRate > r.FailureThreshold {
		if _, err := s.Pause(ctx, orgID, rolloutID, PauseReasonFailureRate); err != nil {
			if autoAdvanceNoop(err) {
				return res, nil
			}
			return res, err
		}
		res.Paused, res.PauseReason = true, PauseReasonFailureRate
		return res, nil
	}

	current := activeWave(waves)
	if current == nil {
		return res, nil
	}
	targets, err := waveTargets(ctx, s.store, orgID, rolloutID, current.ID)
	if err != nil {
		return res, err
	}
	var finishedAt time.Time
	unfinished := false
	needsMaterialize := false
	for _, target := range targets {
		if !inventory.RolloutTargetTerminal(target.Status) {
			unfinished = true
			if target.Status == inventory.RolloutTargetPending && target.ActionID == "" {
				needsMaterialize = true
			}
			continue
		}
		if target.UpdatedAt.After(finishedAt) {
			finishedAt = target.UpdatedAt
		}
	}
	if unfinished {
		// 物化失败（或进程在 Start/Promote 提交波次后崩溃）会留下 active 波中
		// pending 且无 action 的 target；这里每轮幂等补物化，避免计划永久卡死。
		// 并发完成/暂停造成的状态竞争按 no-op 处理；真正的物化错误返回给
		// Worker 记录 WARN 并继续扫描其他计划。
		if needsMaterialize {
			if err := s.materializeActiveWave(ctx, orgID, rolloutID); err != nil && !autoAdvanceNoop(err) {
				return res, err
			}
		}
		return res, nil // 当前波未结束
	}
	// 停留间隔从当前波最后一个 target 进入终态算起；UpdatedAt 是终态回写的
	// 事务时间，重启/重扫不会把它提前或延后。
	if s.advanceInterval > 0 && now.Sub(finishedAt) < s.advanceInterval {
		return res, nil
	}

	next := nextPendingWave(waves, current.Seq)
	updated, err := s.Promote(ctx, orgID, rolloutID)
	if err != nil {
		if autoAdvanceNoop(err) {
			return res, nil
		}
		return res, err
	}
	res.Advanced = true
	if next != nil {
		res.PromotedWave = next.Seq
	} else {
		res.Completed = updated.Status == inventory.RolloutCompleted
	}
	return res, nil
}

// autoAdvanceNoop 把并发竞争与状态已变化的错误视为“别的 Worker 已处理”。
func autoAdvanceNoop(err error) bool {
	return errors.Is(err, ErrWaveNotFinished) ||
		errors.Is(err, ErrNoActiveWave) ||
		errors.Is(err, ErrInvalidTransition) ||
		errors.Is(err, inventory.ErrRolloutStateConflict)
}

// BackfillMaterialization 对所有 active 计划（含 auto_advance=false）做一次
// 幂等补物化：只处理当前波中 status=pending 且 action_id 为空的 target。
// 它绝不自动推进波次或更新计划状态，因此手动计划仍由管理员显式 promote。
func (s *Service) BackfillMaterialization(ctx context.Context) (int, error) {
	if s.auto == nil {
		return 0, ErrAutoAdvanceUnavailable
	}
	candidates, err := s.auto.ListMaterializationCandidates(ctx, autoAdvanceLimit)
	if err != nil {
		return 0, err
	}
	filled := 0
	var errs []error
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return filled, err
		}
		r, waves, err := s.load(ctx, c.OrgID, c.RolloutID)
		if err != nil {
			if !errors.Is(err, inventory.ErrNotFound) {
				errs = append(errs, err)
			}
			continue
		}
		if r.Status != inventory.RolloutActive {
			continue
		}
		current := activeWave(waves)
		if current == nil {
			continue
		}
		targets, err := waveTargets(ctx, s.store, c.OrgID, c.RolloutID, current.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		needsMaterialize := false
		for _, target := range targets {
			if target.Status == inventory.RolloutTargetPending && target.ActionID == "" {
				needsMaterialize = true
				break
			}
		}
		if !needsMaterialize {
			continue
		}
		if err := s.materializeActiveWave(ctx, c.OrgID, c.RolloutID); err != nil {
			if !autoAdvanceNoop(err) {
				errs = append(errs, err)
			}
			continue
		}
		filled++
	}
	return filled, errors.Join(errs...)
}

// FailureRate 只统计已结束 target；分母为 0 时返回 0。
func FailureRate(failed, finished int) float64 {
	if finished == 0 {
		return 0
	}
	return float64(failed) / float64(finished)
}
