package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// ValidateScope 校验创建请求的 scope。allowInternal 为 true 时接受内部
// endpoints 类型（仅计划级回滚用于携带已解析的端点快照）；创建 API 必须
// 以 false 调用，显式拒绝 endpoints。
func ValidateScope(scope inventory.RolloutScope, allowInternal bool) error {
	switch scope.Type {
	case inventory.ScopeTypeGroup:
		if len(scope.GroupIDs) == 0 {
			return errors.New("scope.group_ids 不能为空")
		}
	case inventory.ScopeTypeLabels:
		if len(scope.Match) == 0 || len(scope.Match) > 10 {
			return errors.New("scope.match 必须包含 1-10 个键值")
		}
		for k, v := range scope.Match {
			if k == "" || len(k) > 64 || v == "" || len(v) > 64 {
				return fmt.Errorf("scope.match 键或值非法: %q", k)
			}
		}
	case inventory.ScopeTypePercent:
		if scope.Percent < 1 || scope.Percent > 100 {
			return errors.New("scope.percent 必须在 1-100 之间")
		}
	case inventory.ScopeTypeEndpoints:
		if !allowInternal || len(scope.EndpointIDs) == 0 {
			return errors.New("scope.type=endpoints 仅供回滚内部使用")
		}
	default:
		return fmt.Errorf("不支持的 scope.type: %q", scope.Type)
	}
	return nil
}

// ScopeStore 是 labels/percent scope 的候选端点查询端口，由
// backend/internal/storage/postgres.Store 实现。返回的端点已排除已撤销、
// 卸载中/已卸载和已在目标版本的端点，并按 endpoint_id 升序稳定排序。
type ScopeStore interface {
	ListEndpointsForScope(ctx context.Context, orgID, targetVersion string, scope inventory.RolloutScope) ([]inventory.Endpoint, error)
}

// WithScopeStore 显式注入 scope 候选查询存储；生产由 NewService 自动从
// store 能力注入，测试可覆盖。
func WithScopeStore(store ScopeStore) Option {
	return func(s *Service) {
		if store != nil {
			s.scope = store
		}
	}
}

// PercentSelected 用 target_version 作为种子：同一目标版本、同一端点永远落在
// 同一桶，dry_run 与创建、重试与重启结果一致；不同目标版本选择不同样本。
func PercentSelected(targetVersion, endpointID string, percent int) bool {
	if percent <= 0 {
		return false
	}
	if percent >= 100 {
		return true
	}
	sum := sha256.Sum256([]byte("axivow-rollout-percent:" + targetVersion + ":" + endpointID))
	bucket := binary.BigEndian.Uint64(sum[:8]) % 10000 // 0-9999，对应 0.01%
	return bucket < uint64(percent)*100
}

func hasIssueCode(issues []Issue, code IssueCode) bool {
	for _, issue := range issues {
		if issue.Code == code {
			return true
		}
	}
	return false
}

// scopeSelection 是一个 scope 的创建时选择结果。endpoints 是最终快照；
// eligible 是版本排除后、percent 哈希前的候选数；excluded 是因当前版本已不
// 低于目标版本而被排除的端点数（回滚计划恒为 0）。
type scopeSelection struct {
	endpoints []inventory.Endpoint
	eligible  int
	excluded  int
}

// scopeEndpoints 解析 scope 的创建时端点快照。endpoints scope 是回滚内部
// 类型：端点已删除/不属于本组织时返回 ErrInvalidInput，不能静默当成可通过。
func (s *Service) scopeEndpoints(ctx context.Context, orgID string, in CreateInput) ([]inventory.Endpoint, scopeSelection, error) {
	switch in.Scope.Type {
	case inventory.ScopeTypeLabels, inventory.ScopeTypePercent:
		return s.scopeSnapshot(ctx, orgID, in)
	case inventory.ScopeTypeEndpoints:
		return s.endpointSnapshot(ctx, orgID, in)
	default:
		endpoints, err := s.store.ListGroupEndpoints(ctx, orgID, in.Scope.GroupIDs)
		if err != nil {
			return nil, scopeSelection{}, err
		}
		return endpoints, scopeSelection{
			endpoints: endpoints,
			eligible:  len(endpoints),
			excluded:  countAtOrAbove(endpoints, in),
		}, nil
	}
}

// scopeSnapshot 读取 labels/percent 的候选端点（存储按状态与标签过滤，版本
// 规则统一在 Go 侧用 CompareVersions 执行，和预检的 already_on_version 判定
// 保持一致），按 endpoint_id 升序稳定排序；percent 再按稳定哈希过滤。
func (s *Service) scopeSnapshot(ctx context.Context, orgID string, in CreateInput) ([]inventory.Endpoint, scopeSelection, error) {
	if s.scope == nil {
		return nil, scopeSelection{}, ErrScopeUnavailable
	}
	candidates, err := s.scope.ListEndpointsForScope(ctx, orgID, in.TargetVersion, in.Scope)
	if err != nil {
		return nil, scopeSelection{}, err
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
	eligible, excluded := splitAtOrAbove(candidates, in)
	sel := scopeSelection{endpoints: eligible, eligible: len(eligible), excluded: excluded}
	if in.Scope.Type == inventory.ScopeTypePercent {
		selected := make([]inventory.Endpoint, 0, len(eligible))
		for _, ep := range eligible {
			if PercentSelected(in.TargetVersion, ep.ID, in.Scope.Percent) {
				selected = append(selected, ep)
			}
		}
		sel.endpoints = selected
	}
	return sel.endpoints, sel, nil
}

func (s *Service) endpointSnapshot(ctx context.Context, orgID string, in CreateInput) ([]inventory.Endpoint, scopeSelection, error) {
	if s.rollback == nil {
		return nil, scopeSelection{}, ErrRollbackUnavailable
	}
	endpoints, err := s.rollback.ListEndpointsByIDs(ctx, orgID, in.Scope.EndpointIDs)
	if errors.Is(err, inventory.ErrNotFound) {
		return nil, scopeSelection{}, fmt.Errorf("%w: endpoints scope 含不存在或已删除端点", ErrInvalidInput)
	}
	if err != nil {
		return nil, scopeSelection{}, err
	}
	if len(endpoints) != len(in.Scope.EndpointIDs) {
		return nil, scopeSelection{}, fmt.Errorf("%w: endpoints scope 端点快照数量与请求不一致", ErrInvalidInput)
	}
	// 回滚计划的目标版本按设计低于当前版本，版本排除不适用。
	return endpoints, scopeSelection{endpoints: endpoints, eligible: len(endpoints)}, nil
}

// splitAtOrAbove 把候选端点分成“可升级”（当前版本低于目标版本）与“已不低于
// 目标版本”两组；回滚计划不做版本排除，全部视为可升级。
func splitAtOrAbove(candidates []inventory.Endpoint, in CreateInput) ([]inventory.Endpoint, int) {
	if in.Rollback {
		return candidates, 0
	}
	eligible := make([]inventory.Endpoint, 0, len(candidates))
	excluded := 0
	for _, ep := range candidates {
		if CompareVersions(ep.AgentVersion, in.TargetVersion) >= 0 {
			excluded++
			continue
		}
		eligible = append(eligible, ep)
	}
	return eligible, excluded
}

// countAtOrAbove 统计候选端点中当前版本已不低于目标版本的数量。group scope
// 的快照仍保留这些端点并交由 EvaluatePreflight 报 already_on_version，因此
// 只计数、不排除。
func countAtOrAbove(endpoints []inventory.Endpoint, in CreateInput) int {
	if in.Rollback {
		return 0
	}
	count := 0
	for _, ep := range endpoints {
		if CompareVersions(ep.AgentVersion, in.TargetVersion) >= 0 {
			count++
		}
	}
	return count
}
