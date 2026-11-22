package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// scopeEligiblePredicate 是 labels/percent scope 的公共资格条件：本组织且
// 未撤销/卸载中/已卸载。版本排除（当前版本 >= 目标版本）统一由
// rollout.Service 用 CompareVersions 在 Go 侧执行，避免 SQL 版本比较语义与
// 预检 already_on_version 判定漂移；$1 是组织 ID。
const scopeEligiblePredicate = `
  AND e.status NOT IN ('revoked', 'uninstalled', 'uninstalling')`

// ListEndpointsForScope 返回 labels/percent scope 的状态/标签候选端点快照，
// 按 endpoint_id 升序稳定排序。labels 要求端点所属设备组与端点同组织且组
// labels 包含全部 match 键值（jsonb @>）；percent 返回全部状态合格端点。
// targetVersion 由 Service 用于 Go 侧版本排除与稳定哈希种子，存储层不过滤
// 版本。group 类型继续走 ListGroupEndpoints。
func (s *Store) ListEndpointsForScope(ctx context.Context, orgID, _ string, scope inventory.RolloutScope) ([]inventory.Endpoint, error) {
	switch scope.Type {
	case inventory.ScopeTypeLabels:
		labels, err := json.Marshal(scope.Match)
		if err != nil {
			return nil, err
		}
		return s.queryScopeEndpoints(ctx, orgID, `
JOIN endpoint_groups g ON g.id = e.group_id AND g.organization_id = e.organization_id
WHERE e.organization_id = $1`+scopeEligiblePredicate+`
  AND g.labels @> $2::jsonb
ORDER BY e.id ASC`, labels)
	case inventory.ScopeTypePercent:
		return s.queryScopeEndpoints(ctx, orgID, `
WHERE e.organization_id = $1`+scopeEligiblePredicate+`
ORDER BY e.id ASC`)
	default:
		return nil, fmt.Errorf("rollout scope: 不支持的类型 %q（group 走 ListGroupEndpoints）", scope.Type)
	}
}

func (s *Store) queryScopeEndpoints(ctx context.Context, orgID, clause string, extra ...any) ([]inventory.Endpoint, error) {
	args := []any{orgID}
	args = append(args, extra...)
	rows, err := s.pool.Query(ctx, endpointSelect+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inventory.Endpoint{}
	for rows.Next() {
		ep, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ep)
	}
	return out, rows.Err()
}
