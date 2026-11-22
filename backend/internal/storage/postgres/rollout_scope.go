package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// scopeEligiblePredicate 是 labels/percent scope 的公共资格条件：本组织、
// 未撤销/卸载中/已卸载、且当前 Agent 版本不等于目标版本（升级无意义）。
// $2 是目标版本，$1 是组织 ID。
const scopeEligiblePredicate = `
  AND e.status NOT IN ('revoked', 'uninstalled', 'uninstalling')
  AND COALESCE(i.agent_version, '') <> $2`

// ListEndpointsForScope 返回 labels/percent scope 的候选端点快照，按
// endpoint_id 升序稳定排序。labels 要求端点所属设备组与端点同组织且组
// labels 包含全部 match 键值（jsonb @>）；percent 返回全部合格端点，稳定哈希
// 选择在 rollout.Service 中完成。group 类型继续走 ListGroupEndpoints。
func (s *Store) ListEndpointsForScope(ctx context.Context, orgID, targetVersion string, scope inventory.RolloutScope) ([]inventory.Endpoint, error) {
	switch scope.Type {
	case inventory.ScopeTypeLabels:
		labels, err := json.Marshal(scope.Match)
		if err != nil {
			return nil, err
		}
		return s.queryScopeEndpoints(ctx, orgID, targetVersion, `
JOIN endpoint_groups g ON g.id = e.group_id AND g.organization_id = e.organization_id
WHERE e.organization_id = $1`+scopeEligiblePredicate+`
  AND g.labels @> $3::jsonb
ORDER BY e.id ASC`, labels)
	case inventory.ScopeTypePercent:
		return s.queryScopeEndpoints(ctx, orgID, targetVersion, `
WHERE e.organization_id = $1`+scopeEligiblePredicate+`
ORDER BY e.id ASC`)
	default:
		return nil, fmt.Errorf("rollout scope: 不支持的类型 %q（group 走 ListGroupEndpoints）", scope.Type)
	}
}

func (s *Store) queryScopeEndpoints(ctx context.Context, orgID, targetVersion, clause string, extra ...any) ([]inventory.Endpoint, error) {
	args := []any{orgID, targetVersion}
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
