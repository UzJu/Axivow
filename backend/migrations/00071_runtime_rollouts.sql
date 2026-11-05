-- +goose Up
-- +goose StatementBegin
-- Runtime 检测灰度：按稳定分桶键 sha256(org + native_session_id + experiment_id)
-- 选择 arm，不能使用 event_id。arm 语义见计划 4.5：
-- control_no_alert 落库不告警；shadow 只标记 would_block；canary 按百分比执行；
-- primary 全量告警与执行。
CREATE TABLE runtime_detection_rollouts (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL,
    experiment_id    text        NOT NULL,
    scope_kind       text        NOT NULL,
    scope_value      text        NOT NULL DEFAULT '',
    arm              text        NOT NULL,
    percentage       integer     NOT NULL DEFAULT 0,
    operating_point  text        NOT NULL DEFAULT '',
    plan_overrides   jsonb       NOT NULL DEFAULT '{}',
    alert_projection text        NOT NULL DEFAULT 'on',
    enabled          boolean     NOT NULL DEFAULT true,
    effective_from   timestamptz NOT NULL DEFAULT now(),
    effective_to     timestamptz,
    created_by       text        NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, experiment_id, scope_kind, scope_value),
    CONSTRAINT runtime_detection_rollouts_arm_check
        CHECK (arm IN ('control_no_alert', 'shadow', 'canary', 'primary')),
    CONSTRAINT runtime_detection_rollouts_percentage_check
        CHECK (percentage BETWEEN 0 AND 100),
    CONSTRAINT runtime_detection_rollouts_alert_projection_check
        CHECK (alert_projection IN ('off', 'count_only', 'on'))
);

-- 研判结果、告警与 findings 记录产生时的实验归属；空串表示实验之外，
-- 已产生的实验数据必须带 experiment_id，不能事后推断。
ALTER TABLE runtime_judgments
    ADD COLUMN IF NOT EXISTS experiment_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS arm           text NOT NULL DEFAULT '';

ALTER TABLE runtime_alerts
    ADD COLUMN IF NOT EXISTS experiment_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS arm           text NOT NULL DEFAULT '';

ALTER TABLE runtime_detection_findings
    ADD COLUMN IF NOT EXISTS experiment_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS arm           text NOT NULL DEFAULT '';

CREATE INDEX runtime_judgments_experiment_idx
    ON runtime_judgments (organization_id, experiment_id, arm, created_at DESC);
CREATE INDEX runtime_alerts_experiment_idx
    ON runtime_alerts (organization_id, experiment_id, arm, last_seen DESC);
CREATE INDEX runtime_detection_findings_experiment_idx
    ON runtime_detection_findings (organization_id, experiment_id, arm, last_seen DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_detection_findings_experiment_idx;
DROP INDEX IF EXISTS runtime_alerts_experiment_idx;
DROP INDEX IF EXISTS runtime_judgments_experiment_idx;

ALTER TABLE runtime_detection_findings
    DROP COLUMN IF EXISTS arm,
    DROP COLUMN IF EXISTS experiment_id;

ALTER TABLE runtime_alerts
    DROP COLUMN IF EXISTS arm,
    DROP COLUMN IF EXISTS experiment_id;

ALTER TABLE runtime_judgments
    DROP COLUMN IF EXISTS arm,
    DROP COLUMN IF EXISTS experiment_id;

DROP TABLE IF EXISTS runtime_detection_rollouts;
-- +goose StatementEnd
