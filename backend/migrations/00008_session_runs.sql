-- +goose Up
-- +goose StatementBegin
-- 每个 Session 可以有多次 run（首次启动、恢复、fork、compact 等边界）。
CREATE TABLE IF NOT EXISTS session_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id uuid NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    run_id text NOT NULL,
    started_at timestamptz NOT NULL,
    ended_at timestamptz,
    status text NOT NULL DEFAULT 'active',
    parent_run_id text,
    reason text,
    UNIQUE (session_id, run_id)
);

CREATE INDEX IF NOT EXISTS session_runs_session_idx
    ON session_runs (session_id, started_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS session_runs;
-- +goose StatementEnd
