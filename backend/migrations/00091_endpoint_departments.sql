-- +goose Up
-- +goose StatementBegin
-- 企业组织目录：复用 endpoint_groups 作为多级部门树。旧扁平组继续作为
-- 一级部门，ID 不变，策略/发布/注册码的 group_id 引用保持有效。
ALTER TABLE endpoint_groups
    ADD COLUMN parent_id uuid REFERENCES endpoint_groups(id) ON DELETE RESTRICT,
    ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE endpoint_groups
    DROP CONSTRAINT endpoint_groups_organization_id_name_key;

-- 同级名称唯一。根部门 parent_id 为 NULL，需要 NULLS NOT DISTINCT 才能阻止
-- 同一组织下出现两个同名根部门（PostgreSQL 15+）。
CREATE UNIQUE INDEX endpoint_groups_sibling_name_uniq
    ON endpoint_groups (organization_id, parent_id, name) NULLS NOT DISTINCT;

CREATE INDEX endpoint_groups_parent_idx
    ON endpoint_groups (organization_id, parent_id);

-- 运行时代码通过显式删除策略处理终端归属，数据库不再静默置空。
ALTER TABLE endpoints
    DROP CONSTRAINT endpoints_group_id_fkey;

ALTER TABLE endpoints
    ADD CONSTRAINT endpoints_group_id_fkey
    FOREIGN KEY (group_id) REFERENCES endpoint_groups(id) ON DELETE RESTRICT;

ALTER TABLE endpoints
    ADD COLUMN owner_name text NOT NULL DEFAULT '',
    ADD COLUMN owner_account text NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE endpoints DROP COLUMN owner_account, DROP COLUMN owner_name;
ALTER TABLE endpoints DROP CONSTRAINT endpoints_group_id_fkey;
ALTER TABLE endpoints ADD CONSTRAINT endpoints_group_id_fkey
    FOREIGN KEY (group_id) REFERENCES endpoint_groups(id) ON DELETE SET NULL;
DROP INDEX IF EXISTS endpoint_groups_parent_idx;
DROP INDEX IF EXISTS endpoint_groups_sibling_name_uniq;
ALTER TABLE endpoint_groups
    ADD CONSTRAINT endpoint_groups_organization_id_name_key UNIQUE (organization_id, name);
ALTER TABLE endpoint_groups DROP COLUMN updated_at, DROP COLUMN parent_id;
-- +goose StatementEnd
