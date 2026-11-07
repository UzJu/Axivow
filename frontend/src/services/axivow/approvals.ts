import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/**
 * 审批中心 API：对应 api/openapi/axivow.yaml 的 approval-requests、
 * approval-requests/metrics、approve/deny 与 approval-grants revoke。
 * 授权始终由 Backend 校验；这里的类型只描述 wire 契约。
 */

export type ApprovalRequestStatus =
  | 'pending'
  | 'approved'
  | 'denied'
  | 'expired'
  | 'revoked';

export type ApprovalGrant = {
  id: string;
  request_id: string;
  organization_id?: string;
  params_hash: string;
  approved_by: string;
  granted_at: string;
  expires_at: string;
  consumed_at?: string;
  consumed_by_command_id?: string;
  revoked_at?: string;
  revoked_by?: string;
  revoke_reason?: string;
};

export type ApprovalToolContext = {
  principal_type?: 'agent' | 'user' | 'system';
  principal_id?: string;
  product?: string;
  tool?: string;
  action?: string;
  resource?: Record<string, unknown>;
  params_hash?: string;
};

export type ApprovalRequest = {
  id: string;
  organization_id?: string;
  action: string;
  action_version?: string;
  target_type: string;
  target_id: string;
  product?: string;
  params_hash: string;
  intent_hash?: string;
  requested_by: string;
  required_approvals: number;
  approver_role?: string;
  status: ApprovalRequestStatus;
  reason?: string;
  tool_context?: ApprovalToolContext;
  /** 列表响应不加载 grants；批准/拒绝响应会带回完整 grants。 */
  decided_by?: string[];
  grants?: ApprovalGrant[];
  expires_at: string;
  decided_at?: string;
  created_at: string;
};

export type ApprovalRequestList = {
  items: ApprovalRequest[];
  next_cursor?: string | null;
};

export type ApprovalRequestQuery = {
  cursor?: string;
  limit?: number;
  status?: ApprovalRequestStatus | string;
  action?: string;
  target_type?: string;
  target_id?: string;
  requested_by?: string;
};

export type ApprovalMetricsGroup = {
  approver_role: string;
  pending: number;
  oldest_pending_age_seconds?: number | null;
  approved: number;
  denied: number;
  revoked: number;
  expired: number;
  decided: number;
  denied_ratio?: number | null;
  revoked_ratio?: number | null;
  latency_p50_seconds?: number | null;
  latency_p95_seconds?: number | null;
};

/**
 * 指标语义：pending 为当前未过期数量，不受 since 限制；decided、延迟与
 * 比例只统计窗口内创建的请求。无样本时比例/延迟为 null，前端必须显示
 * “—”，不能把 null 当成 0。
 */
export type ApprovalMetricsReport = {
  since: string;
  generated_at: string;
  pending: number;
  oldest_pending_age_seconds?: number | null;
  approved: number;
  denied: number;
  revoked: number;
  expired: number;
  decided: number;
  denied_ratio?: number | null;
  revoked_ratio?: number | null;
  latency_p50_seconds?: number | null;
  latency_p95_seconds?: number | null;
  latency_samples: number;
  groups: ApprovalMetricsGroup[];
  metric_notes?: string[];
};

export type ApprovalDecisionInput = {
  reason: string;
  /** 授予的 grant 有效期，60–3600 秒；控制台限制为 1–15 分钟。 */
  ttl_seconds?: number;
};

export type ApprovalRevokeInput = {
  reason: string;
};

export function apiErrorMessage(error: unknown, fallback = '请求失败') {
  const candidate = error as {
    response?: { data?: { message?: string } };
    message?: string;
  };
  return candidate?.response?.data?.message || candidate?.message || fallback;
}

function buildQuery(params?: ApprovalRequestQuery) {
  const query = new URLSearchParams();
  if (!params) return '';
  const stringKeys = [
    'cursor',
    'status',
    'action',
    'target_type',
    'target_id',
    'requested_by',
  ] as const;
  for (const key of stringKeys) {
    const value = params[key];
    if (value) query.set(key, String(value));
  }
  if (params.limit !== undefined) query.set('limit', String(params.limit));
  return query.toString();
}

/** GET /api/v1/approval-requests：组织范围的审批收件箱，cursor 分页。 */
export async function listApprovalRequests(params?: ApprovalRequestQuery) {
  const suffix = buildQuery(params);
  return request<ApprovalRequestList>(
    `/api/v1/approval-requests${suffix ? `?${suffix}` : ''}`,
    { method: 'GET' },
  );
}

/** GET /api/v1/approval-requests/metrics：审批瓶颈与滥用指标。 */
export async function getApprovalMetrics(since?: string) {
  const query = new URLSearchParams();
  if (since) query.set('since', since);
  const suffix = query.toString();
  return request<ApprovalMetricsReport>(
    `/api/v1/approval-requests/metrics${suffix ? `?${suffix}` : ''}`,
    { method: 'GET' },
  );
}

/** POST /api/v1/approval-requests/{id}/approve：批准并签发单次 grant。 */
export async function approveApprovalRequest(
  requestId: string,
  input: ApprovalDecisionInput,
) {
  return request<ApprovalRequest>(
    `/api/v1/approval-requests/${encodeURIComponent(requestId)}/approve`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}

/** POST /api/v1/approval-requests/{id}/deny：拒绝待审批请求。 */
export async function denyApprovalRequest(
  requestId: string,
  input: ApprovalDecisionInput,
) {
  return request<ApprovalRequest>(
    `/api/v1/approval-requests/${encodeURIComponent(requestId)}/deny`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}

/** POST /api/v1/approval-grants/{id}/revoke：在消费前撤销 grant。 */
export async function revokeApprovalGrant(
  grantId: string,
  input: ApprovalRevokeInput,
) {
  return request<ApprovalGrant>(
    `/api/v1/approval-grants/${encodeURIComponent(grantId)}/revoke`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}
