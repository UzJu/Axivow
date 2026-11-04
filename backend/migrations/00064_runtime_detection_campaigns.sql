-- +goose Up
-- 跨会话活动：同一组织、同一家族、同一实体在窗口内出现在多个会话。
CREATE TABLE IF NOT EXISTS runtime_detection_campaigns (
    campaign_id    text NOT NULL,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    family         text NOT NULL,
    dedup_key      text NOT NULL,
    session_count  integer NOT NULL DEFAULT 0,
    finding_count  integer NOT NULL DEFAULT 0,
    risk_score     integer NOT NULL DEFAULT 0,
    session_ids    jsonb NOT NULL DEFAULT '[]',
    first_seen     timestamptz NOT NULL,
    last_seen      timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, campaign_id)
);
CREATE INDEX IF NOT EXISTS runtime_detection_campaigns_recent_idx
    ON runtime_detection_campaigns (organization_id, last_seen DESC);

-- +goose Down
DROP TABLE IF EXISTS runtime_detection_campaigns;
