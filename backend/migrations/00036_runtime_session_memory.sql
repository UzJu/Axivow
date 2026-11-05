-- +goose Up
-- +goose StatementBegin
-- P0 会话记忆：确定性、无模型调用的长会话记忆骨架。
-- 所有表按 organization_id 隔离，session_id 随 agent_sessions 级联删除；
-- retention_until 默认与 runtime_events 一致（90 天）。

-- 每会话一行的记忆状态。total_event_count 统计摄入事件总数，
-- covered_event_count 统计真正进入投影/摘要的事件数。
CREATE TABLE runtime_session_memory (
    organization_id     uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id          uuid        NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    status              text        NOT NULL DEFAULT 'pending',
    total_event_count   bigint      NOT NULL DEFAULT 0,
    covered_event_count bigint      NOT NULL DEFAULT 0,
    summary_source      text        NOT NULL DEFAULT 'none',
    degraded_reasons    jsonb       NOT NULL DEFAULT '[]'::jsonb,
    last_error_code     text        NOT NULL DEFAULT '',
    updated_at          timestamptz NOT NULL DEFAULT now(),
    retention_until     timestamptz NOT NULL DEFAULT (now() + interval '90 days'),
    PRIMARY KEY (organization_id, session_id)
);

-- 固定关键标记：用户目标、约束、拒绝、敏感、高风险与工具错误。
-- 只保存脱敏/有界 excerpt；同一事件同一 kind 只保留一条。
CREATE TABLE runtime_session_memory_keys (
    organization_id   uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id        uuid        NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    event_id          text        NOT NULL,
    kind              text        NOT NULL CHECK (kind IN
                          ('user_goal', 'constraint', 'deny', 'sensitive', 'high_risk', 'tool_error')),
    severity          text        NOT NULL DEFAULT '',
    source            text        NOT NULL DEFAULT '',
    excerpt           text        NOT NULL DEFAULT '',
    evidence_event_ids jsonb      NOT NULL DEFAULT '[]'::jsonb,
    observed_at       timestamptz NOT NULL,
    sequence          bigint      NOT NULL DEFAULT 0,
    retention_until   timestamptz NOT NULL DEFAULT (now() + interval '90 days'),
    PRIMARY KEY (organization_id, session_id, event_id, kind)
);

-- prompt/tool/decision 事件的有界投影，不复制 native_payload 原文。
CREATE TABLE runtime_session_memory_events (
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid        NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    event_id        text        NOT NULL,
    observed_at     timestamptz NOT NULL,
    sequence        bigint      NOT NULL DEFAULT 0,
    event_kind      text        NOT NULL DEFAULT '',
    tool_name       text        NOT NULL DEFAULT '',
    path_dir        text        NOT NULL DEFAULT '',
    url_host        text        NOT NULL DEFAULT '',
    command_digest  text        NOT NULL DEFAULT '',
    excerpt         text        NOT NULL DEFAULT '',
    coverage        jsonb       NOT NULL DEFAULT '[]'::jsonb,
    retention_until timestamptz NOT NULL DEFAULT (now() + interval '90 days'),
    PRIMARY KEY (organization_id, session_id, event_id)
);

CREATE INDEX runtime_session_memory_keys_time_idx
    ON runtime_session_memory_keys (organization_id, session_id, observed_at DESC, sequence DESC);
CREATE INDEX runtime_session_memory_keys_kind_idx
    ON runtime_session_memory_keys (organization_id, session_id, kind);
CREATE INDEX runtime_session_memory_events_time_idx
    ON runtime_session_memory_events (organization_id, session_id, observed_at DESC, sequence DESC);
CREATE INDEX runtime_session_memory_events_tool_idx
    ON runtime_session_memory_events (organization_id, session_id, tool_name)
    WHERE tool_name <> '';
CREATE INDEX runtime_session_memory_events_path_idx
    ON runtime_session_memory_events (organization_id, session_id, path_dir)
    WHERE path_dir <> '';
CREATE INDEX runtime_session_memory_events_host_idx
    ON runtime_session_memory_events (organization_id, session_id, url_host)
    WHERE url_host <> '';

-- 有界 recent 查询与增量窗口按时间倒序取数。
CREATE INDEX runtime_events_org_session_recent_idx
    ON runtime_events (organization_id, session_id, observed_at DESC, sequence DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_events_org_session_recent_idx;
DROP TABLE IF EXISTS runtime_session_memory_events;
DROP TABLE IF EXISTS runtime_session_memory_keys;
DROP TABLE IF EXISTS runtime_session_memory;
-- +goose StatementEnd
