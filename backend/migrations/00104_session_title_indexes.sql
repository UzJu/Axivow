-- +goose Up
-- +goose StatementBegin
-- 会话标题投影（storage.SessionTitles）取每个会话最早的一条带 prompt 的
-- 运行时事件：
--
--   SELECT DISTINCT ON (session_id) ... FROM runtime_events
--   WHERE organization_id = $1
--     AND session_id IS NOT NULL
--     AND session_id = ANY($2::uuid[])
--     AND COALESCE(normalized_fields->>'prompt', '') <> ''
--   ORDER BY session_id, observed_at, sequence
--
-- 大多数运行时事件（AxivowOSProbe 等）没有 prompt，全表扫描要在数百万行上
-- 逐行提取 jsonb。部分索引只收录带 prompt 的事件行，键序与 DISTINCT ON /
-- ORDER BY 对齐（organization_id、session_id、observed_at、sequence），
-- 规划器按会话定位索引区间并按 observed_at、sequence 顺序扫描；多个会话
-- 数组时仍可能对少量命中行做排序，但扫描量已从全表降到 prompt 行。
--
-- 谓词与查询逐字一致，规划器才能用查询条件推出部分索引可用；不要改成
-- jsonb_exists(normalized_fields, 'prompt') 之类的近似条件，查询谓词无法
-- 证明其蕴含关系。
--
-- 前置 `session_id IS NOT NULL` 让海量无会话事件（AxivowOSProbe 等）在每次
-- 插入时短路，不提取 jsonb；查询侧保留同一条冗余的 IS NOT NULL 条件，否则
-- 规划器无法证明谓词蕴含。当前数据中没有 session_id 为空的 prompt 事件，
-- 也不会有查询按会话 id 匹配到它们。
--
-- 不额外 INCLUDE / 键列保存 prompt 文本：部分索引只含少量事件行，按索引
-- 定位后回表读取 prompt 的代价可以忽略；把 prompt 放进索引会为每次事件写入
-- 增加冗余存储，收益不成比例。
CREATE INDEX IF NOT EXISTS runtime_events_session_title_idx
    ON runtime_events (organization_id, session_id, observed_at, sequence)
    WHERE session_id IS NOT NULL
      AND COALESCE(normalized_fields->>'prompt', '') <> '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_events_session_title_idx;
-- +goose StatementEnd
