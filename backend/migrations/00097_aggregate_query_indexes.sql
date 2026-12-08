-- +goose Up
-- +goose StatementBegin
-- 聚合读路径索引：覆盖控制台/指标端点的分组统计、按 run 聚合与队列快照。
-- 所有索引都限定在对应查询的过滤集合上，避免为全表写放大。

-- 评估任务列表默认按创建时间倒序分页，COUNT 与列表共用同一组织过滤。
CREATE INDEX assessment_runs_org_created_idx
    ON assessment_runs (organization_id, created_at DESC, id DESC);

-- 单个 run 的 findings 聚合（分类 top-3 与严重度计数）只读取分类/严重度；
-- 原 (organization_id, assessment_run_id) 索引被本索引前缀完全覆盖。
CREATE INDEX findings_run_category_severity_idx
    ON findings (organization_id, assessment_run_id, category, severity);
DROP INDEX IF EXISTS findings_assessment_idx;

-- 组织级窗口配额统计按 origin + created_at 过滤沙箱任务。
CREATE INDEX sandbox_tasks_org_origin_created_idx
    ON sandbox_tasks (organization_id, origin, created_at);

-- 沙箱队列快照统计 deferred run 数；只索引 deferred 行，保持索引很小。
CREATE INDEX assessment_runs_sandbox_deferred_idx
    ON assessment_runs (organization_id)
    WHERE execution_details->'stage_states'->>'sandbox' = 'deferred';

-- 跨会话 campaign 聚合：同一 family/dedup_key 的恶意/可疑 findings
-- 按会话分组并取最近时间，部分索引直接匹配 verdict 过滤。
CREATE INDEX runtime_detection_findings_campaign_idx
    ON runtime_detection_findings (organization_id, family, dedup_key, last_seen DESC, session_id)
    WHERE verdict IN ('malicious','suspicious');

-- 活跃实验列表只对 enabled 灰度行做 experiment_id 分组与 MAX(effective_from)。
CREATE INDEX runtime_detection_rollouts_enabled_idx
    ON runtime_detection_rollouts (organization_id, experiment_id, effective_from DESC)
    WHERE enabled;

-- 审批指标：窗口内按角色分组与延迟分位数；pending 快照独立于时间窗。
CREATE INDEX approval_requests_org_created_metrics_idx
    ON approval_requests (organization_id, created_at)
    INCLUDE (approver_role, status, decided_at, expires_at);
CREATE INDEX approval_requests_org_pending_metrics_idx
    ON approval_requests (organization_id, approver_role, created_at)
    INCLUDE (expires_at)
    WHERE status = 'pending';

-- 升级计划指标的状态分组与 verified 耗时分位数。
CREATE INDEX agent_rollouts_status_idx ON agent_rollouts (status);
CREATE INDEX agent_rollout_waves_status_idx ON agent_rollout_waves (status);
CREATE INDEX agent_rollout_targets_status_idx ON agent_rollout_targets (status);
CREATE INDEX agent_rollout_targets_verified_duration_idx
    ON agent_rollout_targets (EXTRACT(EPOCH FROM (verified_at - offered_at)))
    WHERE status = 'verified' AND offered_at IS NOT NULL AND verified_at IS NOT NULL;

-- Skill 调用关联事实抽取：只为两类来源事件建部分索引，避免按组织扫描
-- 全部运行时事件。谓词与 skillInvocationFacts 的两个分支逐字一致。
CREATE INDEX runtime_events_skill_pretooluse_idx
    ON runtime_events (organization_id, observed_at DESC)
    WHERE native_event_name = 'PreToolUse' AND normalized_fields->>'tool_name' = 'Skill';
CREATE INDEX runtime_events_skill_invocation_idx
    ON runtime_events (organization_id, observed_at DESC)
    WHERE jsonb_typeof(normalized_fields->'skill_invocation') = 'object';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_events_skill_invocation_idx;
DROP INDEX IF EXISTS runtime_events_skill_pretooluse_idx;
DROP INDEX IF EXISTS agent_rollout_targets_verified_duration_idx;
DROP INDEX IF EXISTS agent_rollout_targets_status_idx;
DROP INDEX IF EXISTS agent_rollout_waves_status_idx;
DROP INDEX IF EXISTS agent_rollouts_status_idx;
DROP INDEX IF EXISTS approval_requests_org_pending_metrics_idx;
DROP INDEX IF EXISTS approval_requests_org_created_metrics_idx;
DROP INDEX IF EXISTS runtime_detection_rollouts_enabled_idx;
DROP INDEX IF EXISTS runtime_detection_findings_campaign_idx;
DROP INDEX IF EXISTS assessment_runs_sandbox_deferred_idx;
DROP INDEX IF EXISTS sandbox_tasks_org_origin_created_idx;
CREATE INDEX IF NOT EXISTS findings_assessment_idx ON findings (organization_id, assessment_run_id);
DROP INDEX IF EXISTS findings_run_category_severity_idx;
DROP INDEX IF EXISTS assessment_runs_org_created_idx;
-- +goose StatementEnd
