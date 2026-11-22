package rollout

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var (
	// ErrNoVerifiedTargets 表示源计划中没有任何可回滚的 verified target：
	// 已撤销/卸载、已在回滚版本，或端点上未上报 agent:upgrade_offer_v2。
	// REST 层映射 409 no_verified_targets。
	ErrNoVerifiedTargets = errors.New("rollout: no verified targets to roll back")
	// ErrRollbackUnavailable 表示部署未装配回滚存储；创建 API 不暴露该错误。
	ErrRollbackUnavailable = errors.New("rollout: rollback store is not configured")
)

// capabilityUpgradeOfferV2 与 agentgrpc/delivery.go 的 v2 offer 能力键一致：
// 只有上报 supported 的端点才能接收降级（rollback=true）offer。
const capabilityUpgradeOfferV2 = "agent:upgrade_offer_v2"

// RollbackStore 是计划级回滚所需的最小持久化端口，由
// backend/internal/storage/postgres.Store 实现。
type RollbackStore interface {
	// ListVerifiedRollbackTargets 返回源计划中可回滚的 verified target
	// （已排除撤销/卸载/已在回滚版本），并返回被排除的数量。
	ListVerifiedRollbackTargets(ctx context.Context, orgID, rolloutID, rollbackVersion string) (targets []inventory.RolloutTarget, excluded int, err error)
	// ListEndpointsByIDs 用于内部 endpoints scope 的预检与快照，并返回
	// endpoints.capabilities 供计划级回滚过滤 v2 offer 能力。
	ListEndpointsByIDs(ctx context.Context, orgID string, endpointIDs []string) ([]inventory.Endpoint, error)
}

// supportsUpgradeOfferV2 与投递层 endpointSupportsCapability 语义一致：只有
// capability 精确匹配且 state=supported（忽略大小写和空白）才通过。
func supportsUpgradeOfferV2(caps []inventory.Capability) bool {
	for _, c := range caps {
		if !strings.EqualFold(strings.TrimSpace(c.Capability), capabilityUpgradeOfferV2) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.State), "supported") {
			return true
		}
	}
	return false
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
	// 降级只能通过 v2 offer 表达；未上报 agent:upgrade_offer_v2=supported 的
	// 端点即使 target 已 verified 也不会被投递，必须排除出反向计划，否则计划
	// 永远无法完成。被排除数量并入审计口径。
	endpoints, err := s.rollback.ListEndpointsByIDs(ctx, orgID, ids)
	if err != nil {
		return CreateResult{}, err
	}
	if len(endpoints) != len(ids) {
		return CreateResult{}, fmt.Errorf("%w: endpoints scope 含不存在或已删除端点", ErrInvalidInput)
	}
	capable := make([]string, 0, len(endpoints))
	for _, ep := range endpoints {
		if supportsUpgradeOfferV2(ep.Capabilities) {
			capable = append(capable, ep.ID)
		}
	}
	capabilityExcluded := len(ids) - len(capable)
	if capabilityExcluded > 0 {
		excluded += capabilityExcluded
	}
	if len(capable) == 0 {
		return CreateResult{}, ErrNoVerifiedTargets
	}
	ids = capable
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
	res.CapabilityExcludedTargets = capabilityExcluded
	return res, nil
}
