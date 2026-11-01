-- +goose Up
-- 为 AST finding 增加有界数据流图（source→赋值/函数→sink）。
-- 使用内联 jsonb 列：trace 与 finding 一一对应、规模有界（≤50 节点），
-- 列表查询显式不选择该列，按 finding 读取时无需额外 join。
-- 旧数据使用空对象，表示无 trace。
ALTER TABLE findings
    ADD COLUMN trace jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
ALTER TABLE findings
    DROP COLUMN IF EXISTS trace;
