-- +goose Up
-- +goose StatementBegin
-- Agent 升级计划：rollout -> wave -> target 三层。target 的 verified 只能由
-- restarted + 心跳版本匹配推进（服务层不变量）；数据库用部分唯一索引保证
-- 一个端点同一时间最多属于一个非终态 target。
CREATE TABLE agent_rollouts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    target_version text NOT NULL,
    rollback_version text NOT NULL DEFAULT '',
    status text NOT NULL,              -- active|paused|completed|aborted|rolled_back
    scope jsonb NOT NULL,              -- 创建时快照 {"type":"group","group_ids":[...]}
    failure_threshold numeric NOT NULL, -- 0..1
    auto_advance boolean NOT NULL DEFAULT false,
    window_start timestamptz,
    window_end timestamptz,
    pause_reason text NOT NULL DEFAULT '',
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    completed_at timestamptz
);

CREATE TABLE agent_rollout_waves (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rollout_id uuid NOT NULL REFERENCES agent_rollouts(id) ON DELETE CASCADE,
    seq integer NOT NULL,
    percent numeric NOT NULL,          -- 0..100，最后一波可为剩余
    status text NOT NULL,              -- pending|active|paused|completed|failed
    started_at timestamptz,
    completed_at timestamptz,
    UNIQUE (rollout_id, seq)
);

CREATE TABLE agent_rollout_targets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rollout_id uuid NOT NULL REFERENCES agent_rollouts(id) ON DELETE CASCADE,
    wave_id uuid NOT NULL REFERENCES agent_rollout_waves(id) ON DELETE CASCADE,
    endpoint_id uuid NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    os text NOT NULL,
    arch text NOT NULL,
    from_version text NOT NULL,
    status text NOT NULL,              -- pending|offered|acknowledged|downloading|applying|restarted|verified|failed|rolled_back|skipped
    stage text NOT NULL DEFAULT '',
    error_code text NOT NULL DEFAULT '',
    error_detail text NOT NULL DEFAULT '',
    action_id text NOT NULL DEFAULT '',
    offered_at timestamptz,
    restarted_at timestamptz,
    verified_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (rollout_id, endpoint_id)
);

CREATE INDEX agent_rollout_targets_wave_status_idx ON agent_rollout_targets (wave_id, status);
CREATE INDEX agent_rollout_targets_endpoint_idx ON agent_rollout_targets (endpoint_id);
CREATE INDEX agent_rollouts_org_created_idx ON agent_rollouts (organization_id, created_at DESC, id DESC);

-- 服务层不变量：一个端点同一时间最多一个非终态 target。终态集合与服务层
-- RolloutTargetTerminal 保持一致。
CREATE UNIQUE INDEX agent_rollout_targets_endpoint_active_uniq
    ON agent_rollout_targets (endpoint_id)
    WHERE status NOT IN ('verified', 'failed', 'rolled_back', 'skipped');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS agent_rollout_targets;
DROP TABLE IF EXISTS agent_rollout_waves;
DROP TABLE IF EXISTS agent_rollouts;
-- +goose StatementEnd
