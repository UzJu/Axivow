-- +goose Up
-- 告警是调查对象，检测是一次研判。把两者分开，避免后续命中覆盖首次名称、
-- 理由和证据。旧告警标记为 aggregation_version=1，保持可读。
ALTER TABLE runtime_alerts
    ADD COLUMN IF NOT EXISTS aggregation_version smallint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS detection_key text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS shadow boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS peak_severity text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS first_detection_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS latest_detection_name text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS latest_judgment_id uuid REFERENCES runtime_judgments(id) ON DELETE SET NULL;

CREATE OR REPLACE FUNCTION axivow_severity_rank(value text) RETURNS integer AS $$
    SELECT CASE lower(value)
        WHEN 'critical' THEN 4
        WHEN 'high' THEN 3
        WHEN 'medium' THEN 2
        WHEN 'low' THEN 1
        WHEN 'info' THEN 0
        ELSE -1
    END
$$ LANGUAGE SQL IMMUTABLE;

CREATE TABLE IF NOT EXISTS runtime_alert_detections (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    alert_id        uuid NOT NULL REFERENCES runtime_alerts(id) ON DELETE CASCADE,
    judgment_id     uuid REFERENCES runtime_judgments(id) ON DELETE SET NULL,
    detection_name  text NOT NULL DEFAULT '',
    category        text NOT NULL DEFAULT '',
    severity        text NOT NULL DEFAULT '',
    shadow          boolean NOT NULL DEFAULT false,
    reason          text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS runtime_alert_detections_alert_idx
    ON runtime_alert_detections (organization_id, alert_id, created_at DESC);

UPDATE runtime_alerts
SET first_detection_name = detection_name,
    latest_detection_name = detection_name,
    peak_severity = severity
WHERE protection_id = 'runtime.ai-context';

-- +goose Down
DROP TABLE IF EXISTS runtime_alert_detections;
DROP FUNCTION IF EXISTS axivow_severity_rank(text);
ALTER TABLE runtime_alerts
    DROP COLUMN IF EXISTS latest_judgment_id,
    DROP COLUMN IF EXISTS latest_detection_name,
    DROP COLUMN IF EXISTS first_detection_name,
    DROP COLUMN IF EXISTS peak_severity,
    DROP COLUMN IF EXISTS shadow,
    DROP COLUMN IF EXISTS detection_key,
    DROP COLUMN IF EXISTS aggregation_version;
