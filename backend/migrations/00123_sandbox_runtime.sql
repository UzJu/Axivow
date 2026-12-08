-- +goose Up
-- +goose StatementBegin
CREATE SCHEMA IF NOT EXISTS sandbox;

CREATE TABLE sandbox.sandboxes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    type text NOT NULL CHECK (type IN ('task','session','persistent')),
    state text NOT NULL CHECK (state IN (
        'requested','scheduled','creating','running','completed','failed',
        'timed_out','cancelled','destroying','destroyed','degraded','stopped')),
    runtime text NOT NULL DEFAULT 'runc' CHECK (runtime IN ('runc','kata')),
    worker_id text NOT NULL DEFAULT '',
    image_ref text NOT NULL,
    image_digest text NOT NULL,
    resource_profile text NOT NULL DEFAULT 'small',
    cpu_milli bigint NOT NULL,
    memory_mb bigint NOT NULL,
    pids_limit integer NOT NULL,
    disk_mb bigint NOT NULL DEFAULT 0,
    timeout_seconds integer NOT NULL,
    network_policy_id text NOT NULL DEFAULT '',
    owner_user_id text NOT NULL DEFAULT '',
    owner_agent_id text NOT NULL DEFAULT '',
    session_id text NOT NULL DEFAULT '',
    workspace_mb bigint NOT NULL DEFAULT 0,
    workspace_ref text NOT NULL DEFAULT '',
    labels jsonb NOT NULL DEFAULT '{}',
    idempotency_key text NOT NULL,
    failure_reason text NOT NULL DEFAULT '',
    guest_kernel text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    expires_at timestamptz,
    last_activity_at timestamptz,
    stopped_at timestamptz,
    UNIQUE (organization_id, idempotency_key)
);
CREATE INDEX sandboxes_org_state_idx ON sandbox.sandboxes (organization_id, state, created_at DESC);
CREATE INDEX sandboxes_worker_idx ON sandbox.sandboxes (worker_id, state);
CREATE INDEX sandboxes_expiry_idx ON sandbox.sandboxes (state, expires_at);
CREATE INDEX sandboxes_labels_idx ON sandbox.sandboxes USING gin (labels);

CREATE TABLE sandbox.sandbox_workers (
    id text PRIMARY KEY,
    node_name text NOT NULL,
    address text NOT NULL,
    cert_fingerprint text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'unknown',
    runtime text NOT NULL DEFAULT '',
    runtimes jsonb NOT NULL DEFAULT '{}',
    kata_version text NOT NULL DEFAULT '',
    guest_kernel text NOT NULL DEFAULT '',
    docker_version text NOT NULL DEFAULT '',
    qemu_version text NOT NULL DEFAULT '',
    kvm boolean NOT NULL DEFAULT false,
    nested_virt boolean NOT NULL DEFAULT false,
    capabilities jsonb NOT NULL DEFAULT '[]',
    max_sandboxes integer NOT NULL DEFAULT 0,
    active_sandboxes integer NOT NULL DEFAULT 0,
    last_heartbeat_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sandbox.sandbox_executions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL REFERENCES sandbox.sandboxes(id) ON DELETE CASCADE,
    argv_summary text NOT NULL DEFAULT '',
    exit_code integer NOT NULL DEFAULT 0,
    stdout_summary text NOT NULL DEFAULT '',
    stderr_summary text NOT NULL DEFAULT '',
    truncated boolean NOT NULL DEFAULT false,
    resource_usage jsonb NOT NULL DEFAULT '{}',
    started_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz
);
CREATE INDEX sandbox_executions_sandbox_idx
    ON sandbox.sandbox_executions (sandbox_id, started_at DESC);

CREATE TABLE sandbox.sandbox_lifecycle_events (
    id bigserial PRIMARY KEY,
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL,
    event text NOT NULL,
    actor text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',
    detail jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandbox_lifecycle_sandbox_idx
    ON sandbox.sandbox_lifecycle_events (sandbox_id, created_at);

CREATE TABLE sandbox.sandbox_network_events (
    id bigserial PRIMARY KEY,
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL REFERENCES sandbox.sandboxes(id) ON DELETE CASCADE,
    direction text NOT NULL CHECK (direction IN ('egress','ingress')),
    protocol text NOT NULL DEFAULT 'tcp',
    host text NOT NULL DEFAULT '',
    port integer NOT NULL DEFAULT 0,
    decision text NOT NULL CHECK (decision IN ('allow','deny')),
    reason text NOT NULL DEFAULT '',
    observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandbox_network_events_sandbox_idx
    ON sandbox.sandbox_network_events (sandbox_id, observed_at DESC);

CREATE TABLE sandbox.egress_policies (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name text NOT NULL,
    rules jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX egress_policies_org_idx ON sandbox.egress_policies (organization_id, name);

INSERT INTO permissions (code) VALUES
    ('sandboxes:read'), ('sandboxes:manage'), ('sandboxes:exec'), ('sandbox_workers:read')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin'
  AND p.code IN ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'security_admin'
  AND p.code IN ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'security_analyst' AND p.code IN ('sandboxes:read','sandboxes:exec')
ON CONFLICT DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM role_permissions WHERE permission_id IN
    (SELECT id FROM permissions WHERE code IN
        ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read'));
DELETE FROM permissions WHERE code IN
    ('sandboxes:read','sandboxes:manage','sandboxes:exec','sandbox_workers:read');
DROP SCHEMA IF EXISTS sandbox CASCADE;
-- +goose StatementEnd
