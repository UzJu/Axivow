-- +goose Up
-- AI 语义全链路检测：事实/边/状态是 reconstructible cache，原始事件仍是证据。
CREATE TABLE IF NOT EXISTS runtime_detection_facts (
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    fact_id         text NOT NULL,
    raw_event_id    text NOT NULL,
    kind            text NOT NULL,
    actor           text NOT NULL,
    integrity       text NOT NULL,
    observed_at     timestamptz NOT NULL,
    fact            jsonb NOT NULL,
    coverage        jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (organization_id, session_id, fact_id)
);
CREATE INDEX IF NOT EXISTS runtime_detection_facts_event_idx
    ON runtime_detection_facts (organization_id, session_id, raw_event_id);

CREATE TABLE IF NOT EXISTS runtime_detection_edges (
    organization_id  uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id       uuid NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    edge_key         text NOT NULL,
    from_fact_id     text NOT NULL,
    to_fact_id       text NOT NULL,
    kind             text NOT NULL,
    integrity        text NOT NULL,
    evidence_event_id text NOT NULL DEFAULT '',
    PRIMARY KEY (organization_id, session_id, edge_key)
);

CREATE TABLE IF NOT EXISTS runtime_detection_state (
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    state_version   text NOT NULL,
    state           jsonb NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, session_id)
);

CREATE TABLE IF NOT EXISTS runtime_detection_findings (
    detection_id    text NOT NULL,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    family          text NOT NULL,
    verdict         text NOT NULL,
    status          text NOT NULL,
    severity        text NOT NULL,
    confidence      double precision NOT NULL,
    risk_score      integer NOT NULL,
    detection_name  text NOT NULL DEFAULT '',
    summary         text NOT NULL DEFAULT '',
    rationale       text NOT NULL DEFAULT '',
    dedup_key       text NOT NULL,
    evidence        jsonb NOT NULL DEFAULT '[]',
    missing_context jsonb NOT NULL DEFAULT '[]',
    coverage        jsonb NOT NULL DEFAULT '{}',
    state_version   text NOT NULL DEFAULT '',
    model_profile   text NOT NULL DEFAULT '',
    model_name      text NOT NULL DEFAULT '',
    prompt_version  text NOT NULL DEFAULT '',
    context_version text NOT NULL DEFAULT '',
    version         integer NOT NULL DEFAULT 1,
    first_seen      timestamptz NOT NULL,
    last_seen       timestamptz NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, detection_id)
);
CREATE INDEX IF NOT EXISTS runtime_detection_findings_session_idx
    ON runtime_detection_findings (organization_id, session_id, risk_score DESC, last_seen DESC);
CREATE INDEX IF NOT EXISTS runtime_detection_findings_family_idx
    ON runtime_detection_findings (organization_id, family, status);

ALTER TABLE runtime_judgment_settings
    ADD COLUMN IF NOT EXISTS semantic_detection_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS detection_plan jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE runtime_judgment_settings
    DROP COLUMN IF EXISTS detection_plan,
    DROP COLUMN IF EXISTS semantic_detection_enabled;
DROP TABLE IF EXISTS runtime_detection_findings;
DROP TABLE IF EXISTS runtime_detection_state;
DROP TABLE IF EXISTS runtime_detection_edges;
DROP TABLE IF EXISTS runtime_detection_facts;
