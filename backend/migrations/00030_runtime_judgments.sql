-- +goose Up
-- +goose StatementBegin
CREATE TABLE runtime_judgments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    alert_id uuid REFERENCES runtime_alerts(id) ON DELETE CASCADE,
    event_id text NOT NULL,
    session_id text,
    endpoint_id uuid,
    rule_id text,
    control_point text,
    status text NOT NULL,
    verdict text,
    risk_score integer NOT NULL DEFAULT 0,
    confidence double precision NOT NULL DEFAULT 0,
    categories jsonb NOT NULL DEFAULT '[]',
    evidence jsonb NOT NULL DEFAULT '[]',
    rationale text NOT NULL DEFAULT '',
    recommended_action text NOT NULL DEFAULT '',
    model_profile text NOT NULL DEFAULT '',
    model_name text NOT NULL DEFAULT '',
    model_revision text NOT NULL DEFAULT '',
    prompt_version text NOT NULL DEFAULT '',
    context_version text NOT NULL DEFAULT '',
    policy_version text NOT NULL DEFAULT '',
    context_hash text NOT NULL DEFAULT '',
    trigger_kind text NOT NULL,
    shadow boolean NOT NULL DEFAULT false,
    cache_hit boolean NOT NULL DEFAULT false,
    input_tokens integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    latency_ms integer NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (status IN ('succeeded','failed','undetermined','skipped_budget')),
    CHECK (verdict IS NULL OR verdict IN ('benign','suspicious','malicious','undetermined')),
    CHECK (risk_score BETWEEN 0 AND 100),
    CHECK (confidence BETWEEN 0 AND 1)
);
CREATE UNIQUE INDEX runtime_judgments_unique
    ON runtime_judgments (organization_id, event_id, COALESCE(rule_id, ''), COALESCE(model_profile, ''), COALESCE(prompt_version, ''));
CREATE INDEX runtime_judgments_alert_idx ON runtime_judgments (organization_id, alert_id, created_at DESC);
CREATE INDEX runtime_judgments_session_idx ON runtime_judgments (organization_id, session_id, created_at DESC);

CREATE TABLE runtime_judgment_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    judgment_id uuid REFERENCES runtime_judgments(id) ON DELETE SET NULL,
    alert_id uuid NOT NULL REFERENCES runtime_alerts(id) ON DELETE CASCADE,
    event_id text NOT NULL,
    session_id text,
    trigger_kind text NOT NULL,
    policy_version text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'pending',
    attempt integer NOT NULL DEFAULT 0,
    shadow boolean NOT NULL DEFAULT false,
    available_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (status IN ('pending','running','succeeded','failed','skipped')),
    CHECK (attempt BETWEEN 0 AND 10)
);
CREATE UNIQUE INDEX runtime_judgment_jobs_unique
    ON runtime_judgment_jobs (organization_id, event_id, trigger_kind, COALESCE(policy_version, ''));
CREATE INDEX runtime_judgment_jobs_claim_idx ON runtime_judgment_jobs (status, available_at);
CREATE INDEX runtime_judgment_jobs_alert_idx ON runtime_judgment_jobs (organization_id, alert_id);

CREATE TABLE runtime_judgment_feedback (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    judgment_id uuid NOT NULL REFERENCES runtime_judgments(id) ON DELETE CASCADE,
    actor_id uuid NOT NULL,
    verdict text NOT NULL,
    note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (verdict IN ('confirmed','false_positive','needs_review','inconclusive'))
);
CREATE INDEX runtime_judgment_feedback_idx
    ON runtime_judgment_feedback (organization_id, judgment_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS runtime_judgment_feedback;
DROP TABLE IF EXISTS runtime_judgment_jobs;
DROP TABLE IF EXISTS runtime_judgments;
