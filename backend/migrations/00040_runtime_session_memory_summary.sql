-- +goose Up
-- +goose StatementBegin
-- P1 会话语义摘要：有界、可验证、只追加的模型摘要版本。
-- 摘要只做索引，不替代 runtime_session_memory_events / runtime_events 原始证据。
-- versions/jobs 通过 (organization_id, session_id) 关联记忆状态行；删除记忆行
-- 时级联清理，retention 清理 runtime_session_memory 即可覆盖新表。

ALTER TABLE runtime_session_memory
    ADD COLUMN summary_through_sequence bigint NOT NULL DEFAULT 0,
    ADD COLUMN summary_through_observed_at timestamptz,
    ADD COLUMN summary_version int NOT NULL DEFAULT 0,
    ADD COLUMN summary_updated_at timestamptz;

-- 每次成功摘要追加一个版本；同一 (kind, to_sequence, prompt_version, source_hash)
-- 只允许一行，保证同一输入不重复调用模型。失败/预算跳过只记录在 jobs 表，
-- 不写入部分摘要。
CREATE TABLE runtime_session_memory_versions (
    organization_id   uuid        NOT NULL,
    session_id        uuid        NOT NULL,
    version           int         NOT NULL,
    kind              text        NOT NULL DEFAULT 'segment',
    from_sequence     bigint      NOT NULL DEFAULT 0,
    to_sequence       bigint      NOT NULL DEFAULT 0,
    from_observed_at  timestamptz,
    to_observed_at    timestamptz,
    source_hash       text        NOT NULL,
    summary           text        NOT NULL,
    claims            jsonb       NOT NULL DEFAULT '[]'::jsonb,
    coverage          jsonb       NOT NULL DEFAULT '{}'::jsonb,
    model_profile     text        NOT NULL DEFAULT '',
    model_name        text        NOT NULL DEFAULT '',
    prompt_version    text        NOT NULL DEFAULT '',
    status            text        NOT NULL DEFAULT 'succeeded'
                          CHECK (status IN ('succeeded', 'failed', 'skipped_budget')),
    error_code        text        NOT NULL DEFAULT '',
    input_tokens      int         NOT NULL DEFAULT 0,
    output_tokens     int         NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    retention_until   timestamptz NOT NULL DEFAULT (now() + interval '90 days'),
    PRIMARY KEY (organization_id, session_id, version),
    CONSTRAINT runtime_session_memory_versions_memory_fk
        FOREIGN KEY (organization_id, session_id)
        REFERENCES runtime_session_memory (organization_id, session_id)
        ON DELETE CASCADE,
    UNIQUE (organization_id, session_id, kind, to_sequence, prompt_version, source_hash)
);

-- 每会话最多一个 pending/running 任务；已结束任务保留审计记录。
CREATE TABLE runtime_session_memory_jobs (
    id                 uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    uuid        NOT NULL,
    session_id         uuid        NOT NULL,
    trigger            text        NOT NULL DEFAULT 'segment',
    status             text        NOT NULL DEFAULT 'pending'
                           CHECK (status IN ('pending', 'running', 'succeeded', 'degraded', 'skipped_budget')),
    target_sequence    bigint      NOT NULL DEFAULT 0,
    target_observed_at timestamptz,
    attempt            int         NOT NULL DEFAULT 0,
    available_at       timestamptz NOT NULL DEFAULT now(),
    locked_by          text        NOT NULL DEFAULT '',
    locked_at          timestamptz,
    last_error         text        NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    retention_until    timestamptz NOT NULL DEFAULT (now() + interval '90 days'),
    CONSTRAINT runtime_session_memory_jobs_memory_fk
        FOREIGN KEY (organization_id, session_id)
        REFERENCES runtime_session_memory (organization_id, session_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX runtime_session_memory_jobs_active_idx
    ON runtime_session_memory_jobs (organization_id, session_id)
    WHERE status IN ('pending', 'running');
CREATE INDEX runtime_session_memory_jobs_claim_idx
    ON runtime_session_memory_jobs (status, available_at, created_at);
CREATE INDEX runtime_session_memory_jobs_session_idx
    ON runtime_session_memory_jobs (organization_id, session_id, created_at DESC);
CREATE INDEX runtime_session_memory_jobs_retention_idx
    ON runtime_session_memory_jobs (retention_until);

CREATE INDEX runtime_session_memory_versions_session_idx
    ON runtime_session_memory_versions (organization_id, session_id, version DESC);
CREATE INDEX runtime_session_memory_versions_created_idx
    ON runtime_session_memory_versions (organization_id, session_id, created_at DESC);
CREATE INDEX runtime_session_memory_versions_retention_idx
    ON runtime_session_memory_versions (retention_until);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_session_memory_versions_retention_idx;
DROP INDEX IF EXISTS runtime_session_memory_versions_created_idx;
DROP INDEX IF EXISTS runtime_session_memory_versions_session_idx;
DROP INDEX IF EXISTS runtime_session_memory_jobs_retention_idx;
DROP INDEX IF EXISTS runtime_session_memory_jobs_session_idx;
DROP INDEX IF EXISTS runtime_session_memory_jobs_claim_idx;
DROP INDEX IF EXISTS runtime_session_memory_jobs_active_idx;
DROP TABLE IF EXISTS runtime_session_memory_jobs;
DROP TABLE IF EXISTS runtime_session_memory_versions;
ALTER TABLE runtime_session_memory
    DROP COLUMN IF EXISTS summary_updated_at,
    DROP COLUMN IF EXISTS summary_version,
    DROP COLUMN IF EXISTS summary_through_observed_at,
    DROP COLUMN IF EXISTS summary_through_sequence;
-- +goose StatementEnd
