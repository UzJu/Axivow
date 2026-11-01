-- +goose Up
-- 为 finding 增加示例/文档上下文：code_fence、blockquote、docs_file。
-- 旧数据使用空字符串，保持兼容；空值表示普通正文或无法判断。
ALTER TABLE findings
    ADD COLUMN context text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE findings
    DROP COLUMN IF EXISTS context;
