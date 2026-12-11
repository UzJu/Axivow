-- +goose Up
-- +goose StatementBegin
-- 端点撤销或卸载后不会再认证、也不会回报升级结果。此前版本撤销端点时没有
-- 收敛它在升级计划中的非终态 target，当前波会一直等待这些 target，手动
-- Promote 报 "active wave has unfinished targets"，计划永久卡住。这里一次性
-- 按撤销/卸载原因收敛存量数据；此后由 SetEndpointStatus 在撤销/卸载事务内
-- 完成同样的收敛。
UPDATE agent_rollout_targets t
SET status = 'skipped',
    error_code = CASE e.status
        WHEN 'revoked' THEN 'endpoint_revoked'
        ELSE 'endpoint_uninstalled'
    END,
    error_detail = CASE e.status
        WHEN 'revoked' THEN '端点已撤销，未完成的升级目标不再执行'
        ELSE '端点已卸载，未完成的升级目标不再执行'
    END,
    updated_at = now()
FROM endpoints e
WHERE e.id = t.endpoint_id
  AND e.status IN ('revoked', 'uninstalled')
  AND t.status NOT IN ('verified', 'failed', 'rolled_back', 'skipped');
-- +goose StatementEnd

-- +goose Down
-- 数据修复不可逆：target 的原始中间状态没有保留，无法安全恢复。
-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd
