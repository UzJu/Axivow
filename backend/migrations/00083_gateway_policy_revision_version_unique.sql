-- +goose Up
-- Bundle 版本标签在组织内唯一。
--
-- 历史版本：旧实现每次进程重启都从 1 重新计数，同一个组织可能出现重复的
-- version 标签。唯一索引无法在重复数据上创建，因此先把重复（保留每组最小
-- id 作为原始标签）重编号到当前最大值之上，再创建索引；所有 revision 行都
-- 保留，raw/signature 不变。
-- +goose StatementBegin
DO $$
DECLARE
    org  uuid;
    base bigint;
    next bigint;
    rec  RECORD;
BEGIN
    FOR org IN SELECT DISTINCT organization_id FROM gateway_policy_revisions LOOP
        SELECT COALESCE(MAX(CASE WHEN version ~ '^[0-9]+$' THEN version::bigint END), 0)
          INTO base
          FROM gateway_policy_revisions
         WHERE organization_id IS NOT DISTINCT FROM org;
        next := base;
        FOR rec IN
            SELECT p.id
              FROM gateway_policy_revisions p
             WHERE p.organization_id IS NOT DISTINCT FROM org
               AND p.id <> (
                   SELECT min(q.id)
                     FROM gateway_policy_revisions q
                    WHERE q.organization_id IS NOT DISTINCT FROM p.organization_id
                      AND q.version = p.version)
             ORDER BY p.id
        LOOP
            next := next + 1;
            UPDATE gateway_policy_revisions SET version = next::text WHERE id = rec.id;
        END LOOP;
    END LOOP;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX IF NOT EXISTS gateway_policy_revisions_org_version_uidx
    ON gateway_policy_revisions (organization_id, version);

-- +goose Down
DROP INDEX IF EXISTS gateway_policy_revisions_org_version_uidx;
