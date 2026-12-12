import { request } from '@umijs/max';
import { mutationHeaders } from '@/services/axivow/mutations';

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
  outcome?: AuditLedgerOutcome | string;
};

/** 按 seq 升序分页读取账本事件；cursor 是本页最后一条的 seq。 */
export async function listAuditEvents(query: AuditLedgerQuery = {}) {
  return request<AuditLedgerList>('/api/v1/audit/events', {
    method: 'GET',
    params: query,
  });
}

/** 只读取链头，用于健康摘要；失败不弹全局 toast。 */
export async function getAuditChainHead() {
  const data = await request<AuditLedgerList>('/api/v1/audit/events', {
    method: 'GET',
    params: { limit: 1 },
    skipErrorHandler: true,
  });
  return data.chain_head;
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

/* ------------------------------------------------ integrity & checkpoints */

/** 巡检状态只存在 API 进程内，重启后为 unknown，不是历史结果回放。 */
export type AuditIntegrityState = 'unknown' | 'ok' | 'failed';

export type AuditIntegrityStatus = {
  state: AuditIntegrityState;
  last_checked_at?: string | null;
  last_ok?: boolean | null;
  organizations?: number;
  failed_organizations?: number;
  checked_entries?: number;
  failure_seq?: number;
  failure_reason?: string;
  failure_organization_id?: string;
  note?: string;
};

/** 最近一次定时巡检状态；不触发校验，也不写账本。 */
export async function getAuditIntegrity() {
  return request<AuditIntegrityStatus>('/api/v1/audit/integrity', {
    method: 'GET',
    skipErrorHandler: true,
  });
}

/** 签名锚点：把当前链头 (seq, hash) 存到账本行流之外。 */
export type AuditCheckpoint = {
  id: string;
  seq: number;
  hash: string;
  signature?: string;
  key_id?: string;
  signed: boolean;
  created_at: string;
};

export type AuditCheckpointVerifyResult = {
  ok: boolean;
  seq: number;
  checkpoint_hash?: string;
  chain_hash?: string;
  signature_valid: boolean;
  hash_match: boolean;
  key_id?: string;
  reason?: string;
  pruned_through?: number;
  verified_at_unix_ms?: number;
};

export async function listAuditCheckpoints(params: { cursor?: string | null; limit?: number } = {}) {
  return request<{ items: AuditCheckpoint[]; next_cursor: string | null }>('/api/v1/audit/checkpoints', {
    method: 'GET',
    params: { cursor: params.cursor ?? undefined, limit: params.limit },
  });
}

/** 幂等：同一 seq 重复创建返回已有 checkpoint。 */
export async function createAuditCheckpoint() {
  return request<AuditCheckpoint>('/api/v1/audit/checkpoints', {
    method: 'POST',
    headers: await mutationHeaders(),
  });
}

export async function verifyAuditCheckpoint(seq: number) {
  return request<AuditCheckpointVerifyResult>(
    `/api/v1/audit/checkpoints/${seq}/verify`,
    { method: 'GET' },
  );
}

/* ------------------------------------------------------------ export jobs */

export type AuditExportJobStatus =
  | 'pending'
  | 'retry'
  | 'running'
  | 'completed'
  | 'failed';

export type AuditExportJob = {
  id: string;
  status: AuditExportJobStatus | string;
  format: string;
  filter?: Record<string, unknown>;
  record_count?: number;
  artifact_sha256?: string;
  size_bytes?: number;
  head_hash?: string;
  key_id?: string;
  signature?: string;
  download_url?: string;
  signature_url?: string;
  error?: string;
  attempts?: number;
  created_by?: string;
  created_at: string;
  started_at?: string;
  completed_at?: string;
  expires_at?: string;
};

/** 入队异步签名导出；需要 audit.export_dir，否则 503。 */
export async function createAuditExportJob(filter: AuditExportRequest = {}) {
  return request<AuditExportJob>('/api/v1/audit/export-jobs', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: { format: 'jsonl', ...filter },
  });
}

/** 轮询任务状态；轮询失败不弹全局 toast，由面板显示。 */
export async function getAuditExportJob(id: string) {
  return request<AuditExportJob>(
    `/api/v1/audit/export-jobs/${encodeURIComponent(id)}`,
    { method: 'GET', skipErrorHandler: true },
  );
}

/** 下载完成的 JSONL 产物或分离签名（kind=signature）。 */
export async function downloadAuditExportJob(
  id: string,
  kind?: 'signature',
) {
  return request<Blob>(
    `/api/v1/audit/export-jobs/${encodeURIComponent(id)}/download`,
    {
      method: 'GET',
      params: kind ? { kind } : undefined,
      responseType: 'blob',
      skipErrorHandler: true,
    },
  );
}

/* ----------------------------------------------------------- legal holds */

export type AuditLegalHoldScope = 'global' | 'action' | 'target' | 'range';

export type AuditLegalHoldRequest = {
  scope: AuditLegalHoldScope;
  action?: string;
  target_type?: string;
  target_id?: string;
  from_seq?: number;
  to_seq?: number;
  reason: string;
};

export type AuditLegalHold = AuditLegalHoldRequest & {
  id: string;
  created_by?: string;
  created_at: string;
  released_at?: string;
  released_by?: string;
  active: boolean;
};

export type AuditLegalHoldPage = {
  items: AuditLegalHold[];
  next_cursor: string | null;
  /** 组织内保留总数与生效数，覆盖全部保留，不随分页变化。 */
  total?: number;
  active_total?: number;
};

export async function listAuditLegalHolds(
  params: { cursor?: string | null; limit?: number } = {},
) {
  return request<AuditLegalHoldPage>('/api/v1/audit/legal-holds', {
    method: 'GET',
    params: { cursor: params.cursor ?? undefined, limit: params.limit },
  });
}

export async function createAuditLegalHold(body: AuditLegalHoldRequest) {
  return request<AuditLegalHold>('/api/v1/audit/legal-holds', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: body,
  });
}

/**
 * 释放法律保留。接口不接收释放原因：确认弹窗中的说明只用于操作人复核，
 * 不随请求提交，也不会写入审计记录。
 */
export async function releaseAuditLegalHold(id: string) {
  return request<AuditLegalHold>(
    `/api/v1/audit/legal-holds/${encodeURIComponent(id)}/release`,
    { method: 'POST', headers: await mutationHeaders() },
  );
}
