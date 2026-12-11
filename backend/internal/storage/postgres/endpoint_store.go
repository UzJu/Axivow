package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// RecordHeartbeat 记录一次 Agent 心跳。last_seen_at 与 last_heartbeat_at 使用
// 数据库时间，避免依赖 Agent 或 Backend 主机时钟。policy_version 与
// spool_depth 按上报值落库；空字符串表示尚未应用任何策略。
func (s *Store) RecordHeartbeat(ctx context.Context, orgID, endpointID string, hb inventory.EndpointHeartbeat) error {
	if hb.SpoolDepth < 0 {
		hb.SpoolDepth = 0
	}
	// 组织与端点联合过滤，心跳只能更新本组织内的目标端点。空 hostname 表示
	// Agent 未上报或旧版本，保留已登记的名称。
	if _, err := s.pool.Exec(ctx, `
UPDATE endpoints
SET status = $1, policy_version = $2, spool_depth = $3,
    hostname = COALESCE(NULLIF($6, ''), hostname),
    last_heartbeat_at = now(), last_seen_at = now()
WHERE organization_id = $4 AND id = $5`,
		string(hb.Status), hb.PolicyVersion, hb.SpoolDepth, orgID, endpointID,
		inventory.NormalizeHostname(hb.Hostname),
	); err != nil {
		return err
	}
	if hb.AgentVersion == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
UPDATE agent_installations SET agent_version = $1, last_seen_at = now()
WHERE organization_id = $2 AND endpoint_id = $3`,
		hb.AgentVersion, orgID, endpointID)
	return err
}

// MarkStaleEndpointsOffline 把组织内超过 threshold 未心跳的 online 端点置为
// offline。只修改 status，保留 last_seen_at 作为最后在线时间；已离线、
// 撤销、卸载中以及升级过程中的端点不会被这里的巡检改写。
// threshold 以参数化秒数传入，SQL 不使用字符串拼接。
func (s *Store) MarkStaleEndpointsOffline(ctx context.Context, orgID string, threshold time.Duration) (int64, error) {
	if threshold <= 0 {
		return 0, fmt.Errorf("离线阈值必须为正数，得到 %s", threshold)
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE endpoints
SET status = $1
WHERE organization_id = $2 AND status = $3
  AND (last_heartbeat_at IS NULL OR last_heartbeat_at < now() - ($4 * interval '1 second'))`,
		string(inventory.EndpointOffline), orgID, string(inventory.EndpointOnline), threshold.Seconds(),
	)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
