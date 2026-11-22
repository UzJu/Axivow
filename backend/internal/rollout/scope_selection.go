package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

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
