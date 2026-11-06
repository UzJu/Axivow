-- +goose Up
-- +goose StatementBegin
-- 工具动作审批上下文（计划 19 的 4.1.1/4.2）。Authorize 返回 require_approval
-- 时，Backend 创建真实 ApprovalRequest，并把 principal/product/tool/action/
-- resource/params_hash 存入 tool_context。tool_context 只保存标识与参数摘要，
-- 不保存完整工具参数或凭证原文。
ALTER TABLE approval_requests
    ADD COLUMN tool_context jsonb NOT NULL DEFAULT '{}'::jsonb;

-- 审批产生的 ToolGrant 必须绑定参数摘要，改参数后旧 grant 不能继续使用。
ALTER TABLE tool_grants
    ADD COLUMN params_hash text NOT NULL DEFAULT '';

-- 记录产生该 grant 的审批请求；审批删除时保留 grant 但清空引用。
ALTER TABLE tool_grants
    ADD COLUMN approval_request_id uuid REFERENCES approval_requests(id) ON DELETE SET NULL;

-- 同一 tuple 的 pending 审批复用查询。
CREATE INDEX IF NOT EXISTS approval_requests_pending_tool_idx
    ON approval_requests (organization_id, action_type, params_hash)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS tool_grants_approval_request_idx
    ON tool_grants (approval_request_id)
    WHERE approval_request_id IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS tool_grants_approval_request_idx;
DROP INDEX IF EXISTS approval_requests_pending_tool_idx;
ALTER TABLE tool_grants DROP COLUMN IF EXISTS approval_request_id;
ALTER TABLE tool_grants DROP COLUMN IF EXISTS params_hash;
ALTER TABLE approval_requests DROP COLUMN IF EXISTS tool_context;
-- +goose StatementEnd
