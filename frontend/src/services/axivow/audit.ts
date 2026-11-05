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

/* ------------------------------------------------------- append-only ledger */

/** 账本结果码；后端保留原始值，前端只负责展示。 */
export type AuditLedgerOutcome =
  | 'requested'
  | 'approved'
  | 'denied'
  | 'dispatched'
  | 'acknowledged'
  | 'executing'
  | 'succeeded'
  | 'partial'
  | 'failed'
  | 'unsupported'
  | 'expired'
  | 'recovered'
  | 'verified';

/** 单条 append-only 账本事件；字段与 audit_events 列一一对应。 */
export type AuditLedgerEntry = {
  id: string;
  seq: number;
  occurred_at: string;
  recorded_at: string;
  source: string;
  actor_type: string;
  actor_id: string;
  actor_snapshot?: Record<string, unknown>;
  on_behalf_of?: string;
  action: string;
  action_version?: string;
  target_type: string;
  target_id: string;
  target_snapshot?: Record<string, unknown>;
  outcome: AuditLedgerOutcome | string;
  reason_code?: string;
  reason?: string;
  request_id?: string;
  trace_id?: string;
  command_id?: string;
  approval_id?: string;
  payload?: Record<string, unknown>;
  redaction_version?: string;
  chain_id?: string;
  prev_hash?: string;
  hash?: string;
  signature?: string;
  key_id?: string;
};

export type AuditChainHead = {
  next_seq: number;
  last_hash: string;
  updated_at: string;
};

export type AuditLedgerList = {
  items: AuditLedgerEntry[];
  next_cursor?: string | null;
  chain_head: AuditChainHead;
};

export type AuditLedgerQuery = {
  cursor?: string;
  limit?: number;
  action?: string;
  target_type?: string;
  target_id?: string;
  request_id?: string;
  command_id?: string;
  approval_id?: string;
  chain_id?: string;
  outcome?: AuditLedgerOutcome | string;
  since?: string;
  until?: string;
};

export type AuditVerifyResult = {
  ok: boolean;
  valid: boolean;
  checked: number;
  first_seq: number;
  last_seq: number;
  failure_index?: number;
  failure_seq?: number;
  reason?: string;
  chain_id: string;
  head_seq: number;
  head_hash: string;
  verified_at: string;
  note?: string;
};

export type AuditExportRequest = {
  format?: 'jsonl';
  chain_id?: string;
  from_seq?: number;
  to_seq?: number;
  since?: string;
  until?: string;
  action?: string;
  target_type?: string;
  target_id?: string;
  request_id?: string;
  command_id?: string;
  approval_id?: string;
  outcome?: AuditLedgerOutcome | string;
};

/** 按 seq 升序分页读取账本事件；cursor 是本页最后一条的 seq。 */
export async function listAuditEvents(query: AuditLedgerQuery = {}) {
  return request<AuditLedgerList>('/api/v1/audit/events', {
    method: 'GET',
    params: query,
  });
}

/** 校验组织账本的连续区间；不传范围时校验整条链。 */
export async function verifyAuditChain(
  params: { from_seq?: number; to_seq?: number; chain_id?: string } = {},
) {
  return request<AuditVerifyResult>('/api/v1/audit/verify', {
    method: 'GET',
    params,
  });
}

/**
 * 同步有界导出 JSONL。返回 Blob，由页面触发下载；超过 10000 条时后端
 * 返回 413，调用方应缩小时间或动作范围。
 */
export async function exportAudit(filter: AuditExportRequest = {}) {
  return request<Blob>('/api/v1/audit/export', {
    method: 'POST',
    data: { format: 'jsonl', ...filter },
    responseType: 'blob',
  });
}
