package rollout

import (
	"context"
	"errors"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var (
	// ErrNoVerifiedTargets 表示源计划中没有任何可回滚的 verified target
	// （已撤销/卸载或已在回滚版本）。REST 层映射 409 no_verified_targets。
	ErrNoVerifiedTargets = errors.New("rollout: no verified targets to roll back")
	// ErrRollbackUnavailable 表示部署未装配回滚存储；创建 API 不暴露该错误。
	ErrRollbackUnavailable = errors.New("rollout: rollback store is not configured")
)

// RollbackStore 是计划级回滚所需的最小持久化端口，由
// backend/internal/storage/postgres.Store 实现。
type RollbackStore interface {
	// ListVerifiedRollbackTargets 返回源计划中可回滚的 verified target
	// （已排除撤销/卸载/已在回滚版本），并返回被排除的数量。
	ListVerifiedRollbackTargets(ctx context.Context, orgID, rolloutID, rollbackVersion string) (targets []inventory.RolloutTarget, excluded int, err error)
	// ListEndpointsByIDs 用于内部 endpoints scope 的预检与快照。
	ListEndpointsByIDs(ctx context.Context, orgID string, endpointIDs []string) ([]inventory.Endpoint, error)
}

// WithRollbackStore 显式注入回滚存储；生产由 NewService 自动从 store 能力
// 注入，测试可覆盖。
func WithRollbackStore(store RollbackStore) Option {
	return func(s *Service) {
		if store != nil {
			s.rollback = store
		}
	}
}

// createRollback 为源计划中已 verified 的 target 生成反向计划：目标版本取源
// 计划的 rollback_version，单波 100%，rollback=true，parent_rollout_id 指向源
// 计划。源计划状态不被修改，回滚结果由新计划的 target 状态表达。
// 反向计划随后复用普通 Create 的预检、快照与创建流程。
func (s *Service) createRollback(ctx context.Context, orgID, createdBy string, in CreateInput) (CreateResult, error) {
	if s.rollback == nil {
		return CreateResult{}, ErrRollbackUnavailable
	}
	src, err := s.store.GetRollout(ctx, orgID, in.RollbackOf)
	if err != nil {
		return CreateResult{}, err
	}
	if strings.TrimSpace(src.RollbackVersion) == "" {
		return CreateResult{}, &PreflightError{Issues: []Issue{{
			Code: IssueRollbackVersionMissing, Message: "源计划未配置 rollback_version",
		}}}
	}
	targets, excluded, err := s.rollback.ListVerifiedRollbackTargets(ctx, orgID, src.ID, src.RollbackVersion)
	if err != nil {
		return CreateResult{}, err
	}
	if len(targets) == 0 {
		return CreateResult{}, ErrNoVerifiedTargets
	}
	ids := make([]string, 0, len(targets))
	for _, target := range targets {
		ids = append(ids, target.EndpointID)
	}
	rbIn := CreateInput{
		TargetVersion:   src.RollbackVersion,
		RollbackVersion: src.TargetVersion, // 允许对该回滚计划再做一次“回正”
		Scope:           inventory.RolloutScope{Type: inventory.ScopeTypeEndpoints, EndpointIDs: ids},
		Waves:           []WaveSpec{{Percent: 100}},
		// 回滚是纠偏动作，固定手动启动且不自动推进下一波。
		FailureThreshold: src.FailureThreshold,
		AutoAdvance:      false,
		WindowStart:      src.WindowStart,
		WindowEnd:        src.WindowEnd,
		Rollback:         true,
		ParentRolloutID:  src.ID,
	}
	// 复用普通 Create：endpoints scope 的端点快照与预检由其内部解析；已被
	// ListVerifiedRollbackTargets 排除的端点不会进入反向计划。
	res, err := s.Create(ctx, orgID, createdBy, rbIn)
	if err != nil {
		return CreateResult{}, err
	}
	res.ExcludedTargets = excluded
	return res, nil
}
