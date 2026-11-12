-- +goose Up
-- +goose StatementBegin
-- Gateway 多租户基础：控制面与数据面数据统一归属组织。
-- 当前部署仍是单组织 bootstrap，但表结构按多组织设计；所有查询必须带
-- organization_id。回填只使用现有 bootstrap 组织，不写死 UUID；没有任何
-- 组织时回填结果为 NULL，迁移不会失败。
ALTER TABLE gateway_keys ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_config ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_policy_revisions ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_traces ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_trace_content ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_request_logs ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_audit ADD COLUMN IF NOT EXISTS organization_id uuid;
ALTER TABLE gateway_provider_credentials ADD COLUMN IF NOT EXISTS organization_id uuid;

UPDATE gateway_keys SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_config SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_policy_revisions SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_traces SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_trace_content SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_request_logs SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_audit SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
UPDATE gateway_provider_credentials SET organization_id = (SELECT id FROM organizations ORDER BY created_at LIMIT 1)
WHERE organization_id IS NULL;
-- +goose StatementEnd

-- 只有在没有 NULL 行时才收紧为 NOT NULL（空表同样满足）。若部署尚无组织且
-- 已有历史行，迁移保留可空状态，避免失败；应用启动 bootstrap 组织后可另行补
-- 齐。
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM gateway_keys WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_keys ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_config WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_config ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_policy_revisions WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_policy_revisions ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_traces WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_traces ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_trace_content WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_trace_content ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_request_logs WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_request_logs ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_audit WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_audit ALTER COLUMN organization_id SET NOT NULL;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM gateway_provider_credentials WHERE organization_id IS NULL) THEN
        ALTER TABLE gateway_provider_credentials ALTER COLUMN organization_id SET NOT NULL;
    END IF;
END $$;
-- +goose StatementEnd

-- 每个组织一行配置。原单行实现用 id=1 主键和 CHECK 限制，多组织下必须移除。
ALTER TABLE gateway_config DROP CONSTRAINT IF EXISTS gateway_config_id_check;
ALTER TABLE gateway_config DROP CONSTRAINT IF EXISTS gateway_config_pkey;
CREATE UNIQUE INDEX IF NOT EXISTS gateway_config_organization_uidx
    ON gateway_config (organization_id);

-- 凭证按 (organization_id, provider_id) 唯一；不同组织可以使用相同 provider id。
ALTER TABLE gateway_provider_credentials DROP CONSTRAINT IF EXISTS gateway_provider_credentials_pkey;
CREATE UNIQUE INDEX IF NOT EXISTS gateway_provider_credentials_org_provider_uidx
    ON gateway_provider_credentials (organization_id, provider_id);

-- Key 标识在组织内唯一；保留原 key_id 主键以防跨组织覆盖。
CREATE UNIQUE INDEX IF NOT EXISTS gateway_keys_org_key_uidx
    ON gateway_keys (organization_id, key_id);

CREATE INDEX IF NOT EXISTS gateway_policy_revisions_org_id_idx
    ON gateway_policy_revisions (organization_id, id DESC);
CREATE INDEX IF NOT EXISTS gateway_traces_org_started_idx
    ON gateway_traces (organization_id, started_at DESC, id);
CREATE INDEX IF NOT EXISTS gateway_request_logs_org_captured_idx
    ON gateway_request_logs (organization_id, captured_at DESC);
CREATE INDEX IF NOT EXISTS gateway_audit_org_occurred_idx
    ON gateway_audit (organization_id, occurred_at DESC);

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS gateway_audit_org_occurred_idx;
DROP INDEX IF EXISTS gateway_request_logs_org_captured_idx;
DROP INDEX IF EXISTS gateway_traces_org_started_idx;
DROP INDEX IF EXISTS gateway_policy_revisions_org_id_idx;
DROP INDEX IF EXISTS gateway_keys_org_key_uidx;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'gateway_provider_credentials'::regclass AND contype = 'p'
    ) THEN
        DELETE FROM gateway_provider_credentials
        WHERE ctid NOT IN (
            SELECT min(ctid) FROM gateway_provider_credentials GROUP BY provider_id
        );
        ALTER TABLE gateway_provider_credentials
            ADD CONSTRAINT gateway_provider_credentials_pkey PRIMARY KEY (provider_id);
    END IF;
END $$;
-- +goose StatementEnd

DROP INDEX IF EXISTS gateway_provider_credentials_org_provider_uidx;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'gateway_config'::regclass AND contype = 'p'
    ) THEN
        DELETE FROM gateway_config
        WHERE ctid NOT IN (SELECT min(ctid) FROM gateway_config);
        ALTER TABLE gateway_config ADD CONSTRAINT gateway_config_pkey PRIMARY KEY (id);
        ALTER TABLE gateway_config ADD CONSTRAINT gateway_config_id_check CHECK (id = 1);
    END IF;
END $$;
-- +goose StatementEnd

DROP INDEX IF EXISTS gateway_config_organization_uidx;

ALTER TABLE gateway_provider_credentials DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_audit DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_request_logs DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_trace_content DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_traces DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_policy_revisions DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_config DROP COLUMN IF EXISTS organization_id;
ALTER TABLE gateway_keys DROP COLUMN IF EXISTS organization_id;
