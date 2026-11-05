-- +goose Up
-- +goose StatementBegin
-- 持续研判任务不依赖告警：每个会话事件都可入队一条 session_event 任务，
-- alert_id 为空，结果只写 runtime_judgments 与会话风险，不改变告警状态。
ALTER TABLE runtime_judgment_jobs ALTER COLUMN alert_id DROP NOT NULL;
CREATE INDEX runtime_judgment_jobs_session_idx
    ON runtime_judgment_jobs (organization_id, session_id)
    WHERE alert_id IS NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_judgment_jobs_session_idx;
-- 回滚前必须清理无告警的持续研判任务，否则 SET NOT NULL 会失败。
DELETE FROM runtime_judgment_jobs WHERE alert_id IS NULL;
ALTER TABLE runtime_judgment_jobs ALTER COLUMN alert_id SET NOT NULL;
-- +goose StatementEnd
