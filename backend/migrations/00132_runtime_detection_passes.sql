-- +goose Up
-- 每次语义检测 pass 的可观测记录：预算结果、错误码和覆盖缺口。这里只保存
-- 覆盖/截断摘要，不复制事实或事件正文；原始 runtime_events 仍是唯一证据。
CREATE TABLE IF NOT EXISTS runtime_detection_passes (
    id                 bigserial PRIMARY KEY,
    organization_id    uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id         uuid REFERENCES agent_sessions(id) ON DELETE CASCADE,
    event_id           text NOT NULL DEFAULT '',
    mode               text NOT NULL,
    window_index       integer NOT NULL DEFAULT 0,
    window_total       integer NOT NULL DEFAULT 0,
    status             text NOT NULL,
    error_code         text NOT NULL DEFAULT '',
    coverage           jsonb NOT NULL DEFAULT '{}',
    truncation_reasons text[] NOT NULL DEFAULT '{}',
    context_overflow   boolean NOT NULL DEFAULT false,
    input_tokens       integer NOT NULL DEFAULT 0,
    output_tokens      integer NOT NULL DEFAULT 0,
    latency_ms         bigint NOT NULL DEFAULT 0,
    context_hash       text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS runtime_detection_passes_session_idx
    ON runtime_detection_passes (organization_id, session_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS runtime_detection_passes;
