-- +goose Up
-- ScanScopeOutcome 分类：区分本次真实缺口与平台/实现限制。
-- 空值表示旧 Agent/旧数据，消费方需结合 complete 布尔字段判断（空值不表示 complete）。
ALTER TABLE endpoint_discovery_scopes
    ADD COLUMN outcome text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE endpoint_discovery_scopes DROP COLUMN IF EXISTS outcome;
