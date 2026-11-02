import { request } from '@umijs/max';

/** 审计结果归类；后端保留原始 result 码，列表按此归类展示与筛选。 */
export type AuditOutcome = 'success' | 'requested' | 'unavailable' | 'failed';

export type AuditRecord = {
  id: string;
  actor_id: string;
  actor_type: string;
  actor_name?: string;
  actor_username?: string;
  action: string;
  target_type: string;
  target_id: string;
  request_id: string;
  result: string;
  diff?: Record<string, unknown> | null;
  created_at: string;
};

export type AuditActorSummary = {
  actor_id: string;
  actor_name?: string;
  actor_username?: string;
  count: number;
};

export type AuditSummary = {
  total: number;
  actors: AuditActorSummary[];
  outcomes: Record<AuditOutcome, number>;
};

export type AuditList = {
  items: AuditRecord[];
  next_cursor?: string | null;
  summary?: AuditSummary | null;
};

export type AuditQuery = {
  cursor?: string;
  limit?: number;
  actor_id?: string;
  action?: string;
  target_type?: string;
  outcome?: AuditOutcome;
  since?: string;
  until?: string;
};

/**
 * 审计台账：后端按时间倒序返回，cursor 翻页；首屏附带时间范围内的
 * 操作人分布汇总，翻页不重复计算。
 */
export async function listAudit(query: AuditQuery = {}) {
  return request<AuditList>('/api/v1/audit', { method: 'GET', params: query });
}
