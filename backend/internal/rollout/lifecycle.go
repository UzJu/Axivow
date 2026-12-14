package rollout

import (
	"context"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// TargetOutcome 是 UpgradeResult 归一化后的目标结局。
type TargetOutcome string

const (
	OutcomeSucceeded  TargetOutcome = "succeeded"
	OutcomeFailed     TargetOutcome = "failed"
	OutcomeRolledBack TargetOutcome = "rolled_back"
	OutcomeExpired    TargetOutcome = "expired"
)

const targetPageLimit = 200

func (s *Service) load(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, []inventory.RolloutWave, error) {
	r, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, nil, err
	}
	waves, err := s.store.ListRolloutWaves(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, nil, err
	}
	return r, waves, nil
}

func activeWave(waves []inventory.RolloutWave) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WaveActive {
			return &waves[i]
		}
	}
	return nil
}

func pausedWave(waves []inventory.RolloutWave) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WavePaused {
			return &waves[i]
		}
	}
	return nil
}

func firstPendingWave(waves []inventory.RolloutWave) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WavePending {
			return &waves[i]
		}
	}
	return nil
}

func nextPendingWave(waves []inventory.RolloutWave, afterSeq int) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WavePending && waves[i].Seq > afterSeq {
			return &waves[i]
		}
	}
	return nil
}

func (s *Service) allTargets(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutTarget, error) {
	var out []inventory.RolloutTarget
	cursor := ""
	for {
		page, next, err := s.store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{Cursor: cursor, Limit: targetPageLimit})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		cursor = next
	}
}

func waveTargets(ctx context.Context, store Store, orgID, rolloutID, waveID string) ([]inventory.RolloutTarget, error) {
	var out []inventory.RolloutTarget
	cursor := ""
	for {
		page, next, err := store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{WaveID: waveID, Cursor: cursor, Limit: targetPageLimit})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		cursor = next
	}
}

func validateReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", fmt.Errorf("%w: reason 必填", ErrInvalidInput)
	}
	if len(reason) > MaxPauseReasonLength {
		return "", fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidInput, MaxPauseReasonLength)
	}
	return reason, nil
}

// Start 把第一波从 pending 推进到 active；计划必须已创建且从未启动。
func (s *Service) Start(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive || r.StartedAt != nil {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 计划已启动或不在 active 状态", ErrInvalidTransition)
	}
	first := firstPendingWave(waves)
	if first == nil {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 没有待启动的波次", ErrInvalidTransition)
	}
	now := s.now().UTC()
	if err := s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutActive, PauseReason: r.PauseReason, StartedAt: &now,
		Waves: []inventory.WaveTransition{{WaveID: first.ID, From: first.Status, To: inventory.WaveActive, StartedAt: &now}},
	}); err != nil {
		return inventory.AgentRollout{}, err
	}
	updated, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	// 激活第一波后立即物化为 upgrade action；物化失败返回错误但波次状态已提交，
	// 不回滚。重复 Start/重试由幂等键与状态 CAS 保证不会重复创建 action。
	if err := s.materializeActiveWave(ctx, orgID, rolloutID); err != nil {
		return updated, err
	}
	return updated, nil
}

// Promote 在当前波所有 target 终态后推进下一波；没有下一波时结束计划。
// 失败阈值自动暂停属于 P2，本方法只做手动推进。
func (s *Service) Promote(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 计划不在 active 状态", ErrInvalidTransition)
	}
	current := activeWave(waves)
	if current == nil {
		return inventory.AgentRollout{}, ErrNoActiveWave
	}
	targets, err := waveTargets(ctx, s.store, orgID, rolloutID, current.ID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	for _, target := range targets {
		if !inventory.RolloutTargetTerminal(target.Status) {
			return inventory.AgentRollout{}, fmt.Errorf("%w: %s 仍有非终态 target", ErrWaveNotFinished, current.ID)
		}
	}

	now := s.now().UTC()
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutActive, PauseReason: r.PauseReason,
		Waves: []inventory.WaveTransition{{WaveID: current.ID, From: inventory.WaveActive, To: inventory.WaveCompleted, CompletedAt: &now}},
	}
	if next := nextPendingWave(waves, current.Seq); next != nil {
		transition.Waves = append(transition.Waves,
			inventory.WaveTransition{WaveID: next.ID, From: next.Status, To: inventory.WaveActive, StartedAt: &now})
	} else {
		transition.To = inventory.RolloutCompleted
		transition.CompletedAt = &now
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	updated, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	// 激活下一波后立即物化该波的 upgrade action，自动推进复用本方法因此同样
	// 覆盖。最后一波完成时没有下一波，不调用物化，也不报 ErrNoActiveWave。
	if transition.To == inventory.RolloutActive {
		if err := s.materializeActiveWave(ctx, orgID, rolloutID); err != nil {
			return updated, err
		}
	}
	return updated, nil
}

// Pause 暂停计划与当前 active 波；reason 必填。
func (s *Service) Pause(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error) {
	reason, err := validateReason(reason)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 只有 active 计划可以暂停", ErrInvalidTransition)
	}
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutPaused, PauseReason: reason,
	}
	if current := activeWave(waves); current != nil {
		transition.Waves = []inventory.WaveTransition{{WaveID: current.ID, From: inventory.WaveActive, To: inventory.WavePaused}}
	} else if r.StartedAt == nil {
		// 未启动计划没有波次可迁移；要求 started_at 仍为空，避免与并发 Start
		// 交错提交后留下 paused 计划下存在 active 波次。
		transition.RequireStartedAtNil = true
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// Resume 恢复被暂停的计划与波次，并清空暂停原因。
func (s *Service) Resume(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutPaused {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 只有 paused 计划可以恢复", ErrInvalidTransition)
	}
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutActive,
	}
	if current := pausedWave(waves); current != nil {
		transition.Waves = []inventory.WaveTransition{{WaveID: current.ID, From: inventory.WavePaused, To: inventory.WaveActive}}
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// Abort 中止计划：不再物化新 offer；所有 pending target 置 skipped，所有仍在
// offered 的 target（无论 action 是否已投递）同样置 skipped 并记录中止原因，
// 释放端点占用。已进入 acknowledged/downloading/applying 的 target 保持现状，
// 已开始的升级由 Agent 继续完成或回报。
func (s *Service) Abort(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error) {
	reason, err := validateReason(reason)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive && r.Status != inventory.RolloutPaused {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 只有 active/paused 计划可以中止", ErrInvalidTransition)
	}
	targets, err := s.allTargets(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	now := s.now().UTC()
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutAborted,
		PauseReason: reason, CompletedAt: &now,
	}
	for _, wave := range waves {
		if wave.Status == inventory.WaveCompleted {
			continue
		}
		transition.Waves = append(transition.Waves,
			inventory.WaveTransition{WaveID: wave.ID, From: wave.Status, To: inventory.WaveCompleted, CompletedAt: &now})
	}
	for _, target := range targets {
		if target.Status == inventory.RolloutTargetPending {
			transition.Targets = append(transition.Targets,
				inventory.TargetTransition{TargetID: target.ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetSkipped})
		}
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	// 计划已终态后再收敛 offered target：投递层在发送前会复核计划状态，
	// 因此此后的新投递会被 withheld。offered 尚未开始执行，统一置 skipped
	// （含已投递但未执行的情况），并记录中止原因；迟到的 Agent 结果按终态
	// 幂等忽略。
	if s.abortStore != nil {
		if _, err := s.abortStore.SkipOfferedTargets(ctx, orgID, rolloutID, reason); err != nil {
			return inventory.AgentRollout{}, err
		}
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// ConfirmTargetVerified 是 verified 的唯一入口：target 必须已处于
// restarted，且心跳上报版本等于计划目标版本。
func (s *Service) ConfirmTargetVerified(ctx context.Context, orgID, rolloutID, endpointID, observedVersion string) error {
	r, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return err
	}
	// 心跳版本按归一化后比较：允许端点上报 "v0.5.0" 或带首尾空白的形式，
	// 但空版本永远不匹配目标版本。
	if !versionsEqual(observedVersion, r.TargetVersion) {
		return fmt.Errorf("%w: 心跳版本 %q，目标版本 %q", ErrVersionMismatch, observedVersion, r.TargetVersion)
	}
	target, err := s.store.GetRolloutTarget(ctx, orgID, rolloutID, endpointID)
	if err != nil {
		return err
	}
	if target.Status != inventory.RolloutTargetRestarted {
		return fmt.Errorf("%w: 当前状态 %s", ErrTargetNotRestarted, target.Status)
	}
	now := s.now().UTC()
	return s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: rolloutID, From: r.Status, To: r.Status, PauseReason: r.PauseReason,
		Targets: []inventory.TargetTransition{{
			TargetID: target.ID, From: inventory.RolloutTargetRestarted,
			To: inventory.RolloutTargetVerified, VerifiedAt: &now,
		}},
	})
}

// RecordTargetResult 归一化 UpgradeResult：SUCCEEDED 只推进到 restarted，
// 不得直接 verified；FAILED/ROLLED_BACK/EXPIRED 进入对应终态。
func (s *Service) RecordTargetResult(ctx context.Context, orgID, rolloutID, endpointID string, outcome TargetOutcome, stage, errorCode, errorDetail string) error {
	r, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return err
	}
	target, err := s.store.GetRolloutTarget(ctx, orgID, rolloutID, endpointID)
	if err != nil {
		return err
	}
	switch target.Status {
	case inventory.RolloutTargetOffered, inventory.RolloutTargetAcknowledged,
		inventory.RolloutTargetDownloading, inventory.RolloutTargetApplying:
	default:
		return fmt.Errorf("%w: target 状态 %s 不接受结果", ErrInvalidTransition, target.Status)
	}
	now := s.now().UTC()
	transition := inventory.TargetTransition{TargetID: target.ID, From: target.Status}
	switch outcome {
	case OutcomeSucceeded:
		transition.To = inventory.RolloutTargetRestarted
		transition.Stage = stage
		transition.RestartedAt = &now
	case OutcomeFailed:
		transition.To = inventory.RolloutTargetFailed
		transition.Stage = stage
		transition.ErrorCode = errorCode
		transition.ErrorDetail = truncateDetail(errorDetail)
	case OutcomeRolledBack:
		transition.To = inventory.RolloutTargetRolledBack
		transition.Stage = stage
		// 回滚结局必须带非空 error_code：优先保留调用方提供的值，
		// 未提供时回落到稳定码 rolled_back（transport 通常已传入）。
		transition.ErrorCode = strings.TrimSpace(errorCode)
		if transition.ErrorCode == "" {
			transition.ErrorCode = "rolled_back"
		}
		transition.ErrorDetail = truncateDetail(errorDetail)
	case OutcomeExpired:
		transition.To = inventory.RolloutTargetSkipped
	default:
		return fmt.Errorf("%w: 未知 outcome %q", ErrInvalidInput, outcome)
	}
	return s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: rolloutID, From: r.Status, To: r.Status, PauseReason: r.PauseReason,
		Targets: []inventory.TargetTransition{transition},
	})
}

// maxErrorDetailLength 限制 error_detail，避免把文件系统路径或正文写入。
const maxErrorDetailLength = 512

func truncateDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	if len(detail) <= maxErrorDetailLength {
		return detail
	}
	return detail[:maxErrorDetailLength]
}
