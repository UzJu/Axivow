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
	// 组织与端点联合过滤，心跳只能更新本组织内的目标端点。
	// Lock endpoint before installation, as endpoint-wide revocation does.
	// Both timestamps are committed only while the stream credential is active.
	tag, err := s.pool.Exec(ctx, `
WITH endpoint AS (SELECT id FROM endpoints WHERE organization_id = $4 AND id = $5 FOR UPDATE),
 installation AS (
    UPDATE agent_installations SET agent_version = COALESCE(NULLIF($6, ''), agent_version),
        last_seen_at = now(), last_heartbeat_at = now()
    WHERE endpoint_id = (SELECT id FROM endpoint) AND organization_id = $4
        AND installation_id = $7 AND token_hash = $8 RETURNING endpoint_id
 )
UPDATE endpoints
SET status = CASE
      WHEN status = 'uninstall_lost' THEN 'uninstalling'
      WHEN status IN ('uninstalling', 'uninstall_partial', 'uninstall_failed', 'uninstall_unconfirmed', 'uninstalled', 'revoked') THEN status
      ELSE $1 END,
    policy_version = $2, spool_depth = $3,
    hostname = COALESCE(NULLIF($9, ''), hostname),
    last_heartbeat_at = now(), last_seen_at = now()
WHERE id = (SELECT id FROM endpoint)
  AND ($7 = '' OR id = (SELECT endpoint_id FROM installation))`, string(hb.Status), hb.PolicyVersion, hb.SpoolDepth, orgID, endpointID,
		hb.AgentVersion, hb.InstallationID, hb.TokenHash,
		inventory.NormalizeHostname(hb.Hostname))
	if err != nil {
		return err
	}
	if hb.InstallationID != "" {
		if tag.RowsAffected() != 1 {
			return inventory.ErrNotFound
		}
		return nil
	}
	if hb.AgentVersion == "" {
		return nil
	}
	_, err = s.pool.Exec(ctx, `
UPDATE agent_installations SET agent_version = $1, last_seen_at = now()
WHERE organization_id = $2 AND endpoint_id = $3`,
		hb.AgentVersion, orgID, endpointID)
	return err
}

// MarkStaleEndpointsOffline 把组织内超过 threshold 未心跳的 online 端点置为
// offline。只修改 status，保留 last_seen_at 作为最后在线时间；已离线、
// 撤销和升级过程中的端点不会被这里的巡检改写。卸载中失联单独标记。
// threshold 以参数化秒数传入，SQL 不使用字符串拼接。
func (s *Store) MarkStaleEndpointsOffline(ctx context.Context, orgID string, threshold time.Duration) (int64, error) {
	if threshold <= 0 {
		return 0, fmt.Errorf("离线阈值必须为正数，得到 %s", threshold)
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE endpoints
SET status = CASE WHEN status = 'uninstalling' THEN 'uninstall_lost' ELSE 'offline' END
WHERE organization_id = $1 AND status IN ('online', 'uninstalling')
  AND (last_heartbeat_at IS NULL OR last_heartbeat_at < now() - ($2 * interval '1 second'))`, orgID, threshold.Seconds(),
	)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
