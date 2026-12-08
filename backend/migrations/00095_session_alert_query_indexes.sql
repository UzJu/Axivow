-- +goose Up
-- +goose StatementBegin
-- 会话树按 Agent 实例分组计数并按活动时间取 Top-N。索引列顺序与分组/排序
-- 完全一致，分组计数可走 index-only scan，Top-N 用同一索引有序扫描，避免
-- 对全组织会话做窗口排序；INCLUDE(status) 让 instance_active 过滤不回表。
CREATE INDEX IF NOT EXISTS agent_sessions_instance_activity_idx
    ON agent_sessions (
        organization_id, endpoint_id, os_user_id, agent_product, agent_instance_id,
        (COALESCE(last_event_at, started_at)) DESC, id DESC
    ) INCLUDE (status);

-- 会话游标列表按活动时间倒序的 keyset 分页。
CREATE INDEX IF NOT EXISTS agent_sessions_org_activity_idx
    ON agent_sessions (organization_id, (COALESCE(last_event_at, started_at)) DESC, id DESC);

-- 默认 id 升序游标。
CREATE INDEX IF NOT EXISTS agent_sessions_org_id_idx
    ON agent_sessions (organization_id, id);

-- 会话风险分只取恶意/可疑研判的最高分；部分索引把排序键放在 session 之后，
-- 每个会话一次有序索引探测即可得到 MAX(risk_score)。
CREATE INDEX IF NOT EXISTS runtime_judgments_risk_session_idx
    ON runtime_judgments (organization_id, session_id, risk_score DESC, created_at DESC)
    WHERE verdict IN ('malicious', 'suspicious');

-- 策略决定经 event_id 关联事件。runtime_events 只有
-- (installation_id, event_id) 唯一索引，缺少组织前缀的比较无法走索引；
-- 该索引让会话风险统计与告警判定按组织 + event_id 直接探测事件。
CREATE INDEX IF NOT EXISTS runtime_events_org_event_idx
    ON runtime_events (organization_id, event_id);

-- AxivowCoverageGap 只占事件表很小一部分；部分索引让端点级与会话级缺口
-- 计数只扫描缺口事件，而不是整个会话/端点事件窗口。
CREATE INDEX IF NOT EXISTS runtime_events_coverage_gap_endpoint_idx
    ON runtime_events (organization_id, endpoint_id)
    WHERE native_event_name = 'AxivowCoverageGap';
CREATE INDEX IF NOT EXISTS runtime_events_coverage_gap_session_idx
    ON runtime_events (organization_id, session_id, observed_at)
    WHERE native_event_name = 'AxivowCoverageGap';

-- 风险动作决定（denied/would_block/redacted/would_redact）是会话风险计数、
-- 风险摘要与风险筛选的唯一输入；部分索引把组织内风险决定与普通 allow
-- 决定分开，避免扫描全部策略决定。
CREATE INDEX IF NOT EXISTS policy_decisions_org_risk_event_idx
    ON policy_decisions (organization_id, event_id)
    WHERE action IN ('denied', 'would_block', 'redacted', 'would_redact');

-- Skill 运行时调用推断按端点扫描 PreToolUse；部分索引限定事件类型。
CREATE INDEX IF NOT EXISTS runtime_events_org_endpoint_pretool_idx
    ON runtime_events (organization_id, endpoint_id)
    WHERE native_event_name = 'PreToolUse';

-- 告警列表默认按 last_seen DESC, id DESC 分页；状态/端点过滤也保持同一
-- 排序，避免每次列表都排序全部告警。活动告警 dedup 唯一索引与此无关。
CREATE INDEX IF NOT EXISTS runtime_alerts_org_last_seen_idx
    ON runtime_alerts (organization_id, last_seen DESC, id DESC);
CREATE INDEX IF NOT EXISTS runtime_alerts_org_status_last_seen_idx
    ON runtime_alerts (organization_id, status, last_seen DESC, id DESC);
CREATE INDEX IF NOT EXISTS runtime_alerts_org_endpoint_last_seen_idx
    ON runtime_alerts (organization_id, (scope->>'endpoint_id'), last_seen DESC, id DESC);

-- 检测实例历史按 (created_at DESC, id DESC) 全序分页；旧索引缺少 id
-- 列，同时间戳的实例仍需额外排序。
CREATE INDEX IF NOT EXISTS runtime_alert_detections_alert_order_idx
    ON runtime_alert_detections (organization_id, alert_id, created_at DESC, id DESC);
DROP INDEX IF EXISTS runtime_alert_detections_alert_idx;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_alert_detections_alert_order_idx;
CREATE INDEX IF NOT EXISTS runtime_alert_detections_alert_idx
    ON runtime_alert_detections (organization_id, alert_id, created_at DESC);

DROP INDEX IF EXISTS runtime_alerts_org_endpoint_last_seen_idx;
DROP INDEX IF EXISTS runtime_alerts_org_status_last_seen_idx;
DROP INDEX IF EXISTS runtime_alerts_org_last_seen_idx;

DROP INDEX IF EXISTS runtime_events_org_endpoint_pretool_idx;
DROP INDEX IF EXISTS policy_decisions_org_risk_event_idx;
DROP INDEX IF EXISTS runtime_events_coverage_gap_session_idx;
DROP INDEX IF EXISTS runtime_events_coverage_gap_endpoint_idx;
DROP INDEX IF EXISTS runtime_events_org_event_idx;
DROP INDEX IF EXISTS runtime_judgments_risk_session_idx;
DROP INDEX IF EXISTS agent_sessions_org_id_idx;
DROP INDEX IF EXISTS agent_sessions_org_activity_idx;
DROP INDEX IF EXISTS agent_sessions_instance_activity_idx;
-- +goose StatementEnd
