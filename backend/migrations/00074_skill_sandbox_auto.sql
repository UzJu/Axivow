-- +goose Up
-- +goose StatementBegin
-- Skill 自动评估与沙箱任务队列。origin 区分人工提交、自动回填与其它来源；
-- policy_revision 绑定自动策略版本，便于按版本判断候选是否已评估。
ALTER TABLE assessment_runs ADD COLUMN origin text NOT NULL DEFAULT 'manual';
ALTER TABLE assessment_runs ADD COLUMN policy_revision text NOT NULL DEFAULT '';
CREATE INDEX assessment_runs_policy_idx
  ON assessment_runs (organization_id, asset_version_id, policy_revision);
CREATE INDEX assessment_runs_auto_rate_idx
  ON assessment_runs (organization_id, origin, created_at);

CREATE TABLE skill_assessment_settings (
    organization_id uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    auto_enabled boolean NOT NULL DEFAULT true,
    sandbox_enabled boolean NOT NULL DEFAULT false,
    sandbox_trigger text NOT NULL DEFAULT 'all',
    sandbox_min_severity text NOT NULL DEFAULT 'medium',
    updated_by text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (sandbox_trigger IN ('all','risk_findings')),
    CHECK (sandbox_min_severity IN ('critical','high','medium','low','info'))
);

CREATE TABLE sandbox_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    assessment_run_id uuid NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    content_hash text NOT NULL,
    policy_revision text NOT NULL,
    trigger_mode text NOT NULL DEFAULT 'all',
    origin text NOT NULL DEFAULT 'auto',
    priority integer NOT NULL DEFAULT 0,
    state text NOT NULL DEFAULT 'queued',
    attempt integer NOT NULL DEFAULT 0,
    failures integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    claimed_at timestamptz,
    lease_expires_at timestamptz,
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assessment_run_id, policy_revision)
);
CREATE INDEX sandbox_tasks_claim_idx
  ON sandbox_tasks (state, available_at, priority, created_at);
CREATE INDEX sandbox_tasks_org_idx
  ON sandbox_tasks (organization_id, state, created_at);

CREATE TABLE sandbox_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    assessment_run_id uuid NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    content_hash text NOT NULL,
    policy_revision text NOT NULL,
    attempt integer NOT NULL,
    state text NOT NULL,
    activation text NOT NULL,
    scenario_id text NOT NULL DEFAULT '',
    scenario_revision text NOT NULL DEFAULT '',
    harness_product text NOT NULL DEFAULT '',
    harness_version text NOT NULL DEFAULT '',
    image_digest text NOT NULL DEFAULT '',
    model_profile text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    termination_reason text NOT NULL DEFAULT '',
    coverage jsonb NOT NULL DEFAULT '{}',
    evidence jsonb NOT NULL DEFAULT '{}',
    evidence_hash text NOT NULL DEFAULT '',
    duration_ms bigint NOT NULL DEFAULT 0,
    model_requests integer NOT NULL DEFAULT 0,
    input_tokens bigint NOT NULL DEFAULT 0,
    output_tokens bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assessment_run_id, policy_revision, attempt)
);
CREATE INDEX sandbox_runs_org_content_idx
  ON sandbox_runs (organization_id, content_hash, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS sandbox_runs;
DROP TABLE IF EXISTS sandbox_tasks;
DROP TABLE IF EXISTS skill_assessment_settings;
DROP INDEX IF EXISTS assessment_runs_auto_rate_idx;
DROP INDEX IF EXISTS assessment_runs_policy_idx;
ALTER TABLE assessment_runs DROP COLUMN policy_revision;
ALTER TABLE assessment_runs DROP COLUMN origin;
-- +goose StatementEnd
