-- +goose Up
-- +goose StatementBegin
-- 工具与数据授权扩展（计划 19 的 4.1.1）：新增 data:read / data:egress 动作。
-- resource_scope 仍是 jsonb，data_classes/hosts/paths 无需改列；这里只追加
-- allowed_actions 取值约束和按组织+工具前缀的匹配索引，不修改 00075 的列。
ALTER TABLE tool_grants
    ADD CONSTRAINT tool_grants_allowed_actions_valid
    CHECK (allowed_actions <@ ARRAY['execute', 'read', 'write', 'network', 'data:read', 'data:egress']::text[]);

CREATE INDEX IF NOT EXISTS tool_grants_org_pattern_prefix_idx
    ON tool_grants (organization_id, tool_pattern text_pattern_ops);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS tool_grants_org_pattern_prefix_idx;
ALTER TABLE tool_grants DROP CONSTRAINT IF EXISTS tool_grants_allowed_actions_valid;
-- +goose StatementEnd
