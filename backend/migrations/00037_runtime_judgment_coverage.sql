-- +goose Up
-- +goose StatementBegin
-- 研判上下文覆盖声明：记录构建该次研判时上下文的覆盖/截断/缺失情况。
-- 只保存有界 JSON（计数、缺失字段名、截断段落名），不保存事件或提示词原文。
ALTER TABLE runtime_judgments
    ADD COLUMN context_coverage jsonb NOT NULL DEFAULT '{}'::jsonb;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE runtime_judgments
    DROP COLUMN IF EXISTS context_coverage;
-- +goose StatementEnd
