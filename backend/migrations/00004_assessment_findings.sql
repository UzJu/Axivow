-- +goose Up
-- +goose StatementBegin
-- 评估任务：以 (asset_version_id, request_hash) 幂等去重。
CREATE TABLE assessment_runs (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    asset_version_id uuid        NOT NULL REFERENCES asset_versions(id) ON DELETE CASCADE,
    request_hash     text        NOT NULL,
    state            text        NOT NULL DEFAULT 'queued',
    detectors        jsonb       NOT NULL DEFAULT '[]'::jsonb,
    provider         text        NOT NULL DEFAULT '',
    model            text        NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    completed_at     timestamptz,
    UNIQUE (asset_version_id, request_hash)
);
CREATE INDEX assessment_runs_org_idx ON assessment_runs (organization_id);

-- 检测发现：证据精确到内容哈希与文件/行。
CREATE TABLE findings (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    assessment_run_id uuid       NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    asset_id         uuid        NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    asset_version_id uuid        REFERENCES asset_versions(id) ON DELETE SET NULL,
    content_hash     text        NOT NULL,
    category         text        NOT NULL,
    severity         text        NOT NULL,
    confidence       real        NOT NULL DEFAULT 0,
    detector         text        NOT NULL,
    detector_version text        NOT NULL DEFAULT '',
    file             text        NOT NULL DEFAULT '',
    line             integer,
    evidence_hash    text        NOT NULL DEFAULT '',
    trigger          text        NOT NULL DEFAULT '',
    impact           text        NOT NULL DEFAULT '',
    recommendation   text        NOT NULL DEFAULT '',
    state            text        NOT NULL DEFAULT 'open',
    assignee_id      uuid,
    comment          text        NOT NULL DEFAULT '',
    due_date         date,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX findings_org_severity_idx ON findings (organization_id, asset_id, severity, state);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS findings;
DROP TABLE IF EXISTS assessment_runs;
-- +goose StatementEnd
