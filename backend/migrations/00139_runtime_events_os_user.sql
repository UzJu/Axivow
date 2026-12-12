-- +goose Up
-- 事件行携带 OS 用户，使无原生 Session 的 spool 级覆盖缺口能按
-- endpoint + os_user 归属到真实用户会话；空串表示机器级缺口（影响该端点
-- 所有用户）。
ALTER TABLE runtime_events ADD COLUMN os_user_id text NOT NULL DEFAULT '';

-- 覆盖缺口查询：按端点与时间窗扫描未绑定/其他会话的缺口事件。
CREATE INDEX runtime_events_endpoint_coverage_gaps_idx
    ON runtime_events (organization_id, endpoint_id, observed_at)
    WHERE native_event_name IN ('AxivowCoverageGap', 'spool.skipped', 'spool.ack_rejected');

-- +goose Down
DROP INDEX IF EXISTS runtime_events_endpoint_coverage_gaps_idx;
ALTER TABLE runtime_events DROP COLUMN os_user_id;
