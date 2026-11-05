-- +goose Up
-- +goose StatementBegin
-- 同一 experiment/scope 下允许多个 arm 共存：唯一键加入 arm，并用稳定分桶范围
-- [bucket_start, bucket_end] 把会话分配给 arm。旧唯一键不含 arm，同组织同 scope
-- 的多次 POST 会退化为 upsert，只保留最后一行。
ALTER TABLE runtime_detection_rollouts
    ADD COLUMN IF NOT EXISTS bucket_start integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS bucket_end   integer NOT NULL DEFAULT 99;

-- 00071 的 UNIQUE 是表约束且未命名，PostgreSQL 会按表名/列名生成并截断名称。
-- 这里按列集合查找实际约束名，避免依赖截断规则。
DO $$
DECLARE
    old_constraint text;
BEGIN
    SELECT con.conname
    INTO old_constraint
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace
    WHERE rel.relname = 'runtime_detection_rollouts'
      AND nsp.nspname = current_schema()
      AND con.contype = 'u'
      AND (
            SELECT array_agg(att.attname::text ORDER BY att.attname)
            FROM unnest(con.conkey) AS k(attnum)
            JOIN pg_attribute att
              ON att.attrelid = con.conrelid AND att.attnum = k.attnum
          ) = ARRAY['experiment_id', 'organization_id', 'scope_kind', 'scope_value']::text[]
    LIMIT 1;
    IF old_constraint IS NOT NULL THEN
        EXECUTE format('ALTER TABLE runtime_detection_rollouts DROP CONSTRAINT %I', old_constraint);
    END IF;
END
$$;

ALTER TABLE runtime_detection_rollouts
    ADD CONSTRAINT runtime_detection_rollouts_bucket_range_check
        CHECK (bucket_start BETWEEN 0 AND 99 AND bucket_end BETWEEN 0 AND 99
               AND bucket_start <= bucket_end),
    ADD CONSTRAINT runtime_detection_rollouts_org_experiment_scope_arm_key
        UNIQUE (organization_id, experiment_id, scope_kind, scope_value, arm);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE runtime_detection_rollouts
    DROP CONSTRAINT IF EXISTS runtime_detection_rollouts_org_experiment_scope_arm_key,
    DROP CONSTRAINT IF EXISTS runtime_detection_rollouts_bucket_range_check;

-- 旧唯一键不允许同 scope 多 arm。若已存在多 arm 配置，回滚会因唯一冲突失败，
-- 需要人工先合并或删除多余配置；这里不做静默数据删除。
ALTER TABLE runtime_detection_rollouts
    ADD CONSTRAINT runtime_detection_rollouts_org_experiment_scope_value_key
        UNIQUE (organization_id, experiment_id, scope_kind, scope_value);

ALTER TABLE runtime_detection_rollouts
    DROP COLUMN IF EXISTS bucket_end,
    DROP COLUMN IF EXISTS bucket_start;
-- +goose StatementEnd
