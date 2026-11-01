-- +goose Up
-- 运行时告警：按 (organization_id, dedup_key) 聚合同一防护命中的重复事件。
-- 只有活动状态占用 dedup_key；已关闭告警保留历史，重新命中时创建新告警。
CREATE TABLE runtime_alerts (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id     uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    dedup_key           text        NOT NULL,
    protection_id       text        NOT NULL DEFAULT '',
    rule_id             text        NOT NULL DEFAULT '',
    severity            text        NOT NULL,
    status              text        NOT NULL DEFAULT 'open',
    assignee_id         uuid        REFERENCES users(id) ON DELETE SET NULL,
    count               bigint      NOT NULL DEFAULT 1,
    first_seen          timestamptz NOT NULL DEFAULT now(),
    last_seen           timestamptz NOT NULL DEFAULT now(),
    evidence_event_ids  jsonb       NOT NULL DEFAULT '[]'::jsonb,
    effect_status       text        NOT NULL DEFAULT '',
    policy_version      text        NOT NULL DEFAULT '',
    model_version       text        NOT NULL DEFAULT '',
    scope               jsonb       NOT NULL DEFAULT '{}'::jsonb,
    exception_id        uuid,
    triage_comment      text        NOT NULL DEFAULT '',
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
-- 活动告警在同一组织内的 dedup_key 唯一；关闭后释放该键。
CREATE UNIQUE INDEX runtime_alerts_active_dedup_idx
    ON runtime_alerts (organization_id, dedup_key)
    WHERE status IN ('open', 'triaged', 'remediation_requested');
CREATE INDEX runtime_alerts_org_status_severity_last_seen_idx
    ON runtime_alerts (organization_id, status, severity, last_seen DESC);
-- +goose Down
DROP TABLE IF EXISTS runtime_alerts;
