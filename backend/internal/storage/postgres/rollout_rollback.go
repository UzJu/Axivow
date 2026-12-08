package postgres

import (
	"context"
	"encoding/json"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// currentAgentVersionJoin 取端点最近一条安装记录的当前 Agent 版本；回滚资格
// 必须使用实际运行版本，而不是源计划创建时的历史快照。
const currentAgentVersionJoin = `
LEFT JOIN LATERAL (
    SELECT agent_version
    FROM agent_installations
    WHERE endpoint_id = e.id
    ORDER BY created_at DESC
    LIMIT 1
) i ON true`

// eligibleRollbackPredicate 与 ListVerifiedRollbackTargets 的可回滚定义保持
// 一致：端点属于本组织、未撤销/卸载、且当前版本不等于回滚版本。
const eligibleRollbackPredicate = `
  AND e.status NOT IN ('revoked', 'uninstalled', 'uninstalling')
  AND COALESCE(i.agent_version, '') <> $3`

// ListVerifiedRollbackTargets 返回源计划中可回滚的 verified target，按端点 ID
// 稳定排序；已撤销/卸载和已在回滚版本的端点被排除，并通过同一条件的反向统计
// 返回排除数量。
func (s *Store) ListVerifiedRollbackTargets(ctx context.Context, orgID, rolloutID, rollbackVersion string) ([]inventory.RolloutTarget, int, error) {
	if !isUUIDText(rolloutID) {
		return nil, 0, inventory.ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `
SELECT t.endpoint_id::text, t.os, t.arch, COALESCE(i.agent_version, '')
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
JOIN endpoints e ON e.id = t.endpoint_id`+currentAgentVersionJoin+`
WHERE r.organization_id = $2
  AND r.id = $1::uuid
  AND t.status = 'verified'`+eligibleRollbackPredicate+`
ORDER BY t.endpoint_id ASC`, rolloutID, orgID, rollbackVersion)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	targets := []inventory.RolloutTarget{}
	for rows.Next() {
		target := inventory.RolloutTarget{
			RolloutID: rolloutID,
			Status:    inventory.RolloutTargetVerified,
		}
		if err := rows.Scan(&target.EndpointID, &target.OS, &target.Arch, &target.FromVersion); err != nil {
			return nil, 0, err
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	// 同一条件的反向统计：verified 总数减去可回滚数即 excluded。
	var eligible, verifiedTotal int
	if err := s.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE e.status NOT IN ('revoked', 'uninstalled', 'uninstalling')
                          AND COALESCE(i.agent_version, '') <> $3) AS eligible,
       count(*) AS verified_total
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
JOIN endpoints e ON e.id = t.endpoint_id`+currentAgentVersionJoin+`
WHERE r.organization_id = $2
  AND r.id = $1::uuid
  AND t.status = 'verified'`,
		rolloutID, orgID, rollbackVersion).Scan(&eligible, &verifiedTotal); err != nil {
		return nil, 0, err
	}
	return targets, verifiedTotal - eligible, nil
}

// ListEndpointsByIDs 返回内部 endpoints scope 的端点快照（含 capabilities，
// 供计划级回滚过滤 v2 offer 能力）。所有请求 ID 必须存在且属于本组织：缺失任一
// ID 返回 inventory.ErrNotFound，由调用方转成 ErrInvalidInput，避免把已删除端点
// 静默当作可通过预检。
func (s *Store) ListEndpointsByIDs(ctx context.Context, orgID string, endpointIDs []string) ([]inventory.Endpoint, error) {
	if len(endpointIDs) == 0 {
		return []inventory.Endpoint{}, nil
	}
	wanted := make([]string, 0, len(endpointIDs))
	seen := make(map[string]bool, len(endpointIDs))
	for _, id := range endpointIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		wanted = append(wanted, id)
	}
	rows, err := s.pool.Query(ctx, `
SELECT e.id, e.organization_id, e.os, e.architecture,
       COALESCE(i.agent_version, ''), e.status, e.capabilities
FROM endpoints e`+currentAgentVersionJoin+`
WHERE e.organization_id = $1
  AND e.id = ANY($2::uuid[])
ORDER BY e.id ASC`, orgID, wanted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inventory.Endpoint{}
	for rows.Next() {
		var ep inventory.Endpoint
		var status string
		var caps []byte
		if err := rows.Scan(&ep.ID, &ep.OrganizationID, &ep.OS, &ep.Architecture,
			&ep.AgentVersion, &status, &caps); err != nil {
			return nil, err
		}
		ep.Status = inventory.EndpointStatus(status)
		if len(caps) > 0 {
			if err := json.Unmarshal(caps, &ep.Capabilities); err != nil {
				return nil, err
			}
		}
		if ep.Capabilities == nil {
			ep.Capabilities = []inventory.Capability{}
		}
		out = append(out, ep)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(wanted) {
		return nil, inventory.ErrNotFound
	}
	return out, nil
}
