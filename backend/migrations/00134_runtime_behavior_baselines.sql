-- +goose Up
-- 跨会话行为基线：按 (organization_id, endpoint_id, agent_product, role) 聚合
-- fast/slow 两个窗口。只保存计数、分位与有界标签（tool 名、host、路径类别），
-- 不保存事件正文、完整路径或命令原文。角色为空串表示未知。
CREATE TABLE IF NOT EXISTS runtime_behavior_baselines (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    endpoint_id     uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    agent_product   text        NOT NULL DEFAULT '',
    role            text        NOT NULL DEFAULT '',
    fast_window     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    slow_window     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    latest_features jsonb       NOT NULL DEFAULT '{}'::jsonb,
    sample_sessions integer     NOT NULL DEFAULT 0,
    window_start    timestamptz NOT NULL DEFAULT now(),
    window_end      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, endpoint_id, agent_product, role)
);
CREATE INDEX IF NOT EXISTS runtime_behavior_baselines_scope_idx
    ON runtime_behavior_baselines (organization_id, endpoint_id, agent_product);

-- Worker 幂等标记：同一会话只进入一次基线，避免重复扫描放大样本。
CREATE TABLE IF NOT EXISTS runtime_behavior_baseline_sessions (
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid        NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    endpoint_id     uuid        NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    processed_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, session_id)
);
CREATE INDEX IF NOT EXISTS runtime_behavior_baseline_sessions_endpoint_idx
    ON runtime_behavior_baseline_sessions (organization_id, endpoint_id);

-- +goose Down
DROP TABLE IF EXISTS runtime_behavior_baseline_sessions;
DROP TABLE IF EXISTS runtime_behavior_baselines;
