-- +goose Up
-- 模型报告的上下文缺口，作为研判结果的一部分持久化；平台 coverage 仍是
-- 权威来源，此列只保存模型自身的 missing_context。
ALTER TABLE runtime_judgments
    ADD COLUMN IF NOT EXISTS model_missing_context jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE runtime_judgments DROP COLUMN IF EXISTS model_missing_context;
