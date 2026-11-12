import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

export type RuntimeDetectionFamily =
  | 'prompt_injection'
  | 'tool_abuse'
  | 'data_exfiltration'
  | 'credential_access'
  | 'memory_poisoning'
  | 'delegation_abuse'
  | 'policy_evasion';

export type RuntimeDetectionFinding = {
  detection_id: string;
  session_id: string;
  family: RuntimeDetectionFamily;
  family_label?: string;
  verdict: 'benign' | 'suspicious' | 'malicious' | 'undetermined';
  status:
    | 'open'
    | 'needs_review'
    | 'confirmed'
    | 'false_positive'
    | 'insufficient_context'
    | 'conflict';
  severity: string;
  confidence: number;
  risk_score: number;
  detection_name: string;
  summary?: string;
  rationale?: string;
  dedup_key?: string;
  evidence: { event_id: string; quote: string; integrity: string }[];
  missing_context?: string[];
  coverage: {
    state?: string;
    missing?: string[];
    truncation_reasons?: string[];
    fields?: Record<string, string>;
  };
  version: number;
  first_seen: string;
  last_seen: string;
};

export type RuntimeDetectionVerdict = RuntimeDetectionFinding['verdict'];
export type RuntimeDetectionStatus = RuntimeDetectionFinding['status'];

/** 后端拥有的检测枚举标签；前端不得硬编码家族、结论或状态语义。 */
export type DetectionLabelOption = {
  value: string;
  label: string;
};

export type DetectionMetadata = {
  families: DetectionLabelOption[];
  verdicts: DetectionLabelOption[];
  statuses: DetectionLabelOption[];
  coverage_states: DetectionLabelOption[];
};

/**
 * 全局检测结论查询。
 *
 * `verdict`、`coverage_state`、`q`、`offset`、`cursor` 由后端逐步接入：
 * 未支持时后端会忽略未知参数，前端类型保持可选，按 `findings` 回退展示。
 */
export type DetectionFindingQuery = {
  session_id?: string;
  family?: string;
  verdict?: string;
  status?: string;
  coverage_state?: string;
  q?: string;
  limit?: number;
  offset?: number;
  /** 游标分页：后端返回 next_cursor 时用它加载下一页。 */
  cursor?: string;
};

export type DetectionFindingList = {
  findings: RuntimeDetectionFinding[];
  /** 存在非空 next_cursor 时改用“加载更多”，忽略 offset 分页。 */
  next_cursor?: string;
  /** 后端返回总条数时用于分页器；缺失时按当前页回退。 */
  total?: number;
  limit?: number;
  offset?: number;
  /** 后端拥有的筛选枚举与显示标签。 */
  metadata?: DetectionMetadata;
};

export function listDetectionFindings(params?: DetectionFindingQuery) {
  return request<DetectionFindingList>('/api/v1/runtime/detection-findings', {
    method: 'GET',
    params,
  });
}

export type DetectionCampaign = {
  campaign_id: string;
  family: RuntimeDetectionFamily;
  family_label?: string;
  dedup_key: string;
  session_count: number;
  finding_count: number;
  risk_score: number;
  session_ids: string[];
  first_seen: string;
  last_seen: string;
};

export function listDetectionCampaigns(limit = 50) {
  return request<{ campaigns: DetectionCampaign[] }>(
    '/api/v1/runtime/detection-campaigns',
    { method: 'GET', params: { limit } },
  );
}

export function getDetectionFinding(detectionId: string) {
  return request<RuntimeDetectionFinding>(
    `/api/v1/runtime/detection-findings/${detectionId}`,
    { method: 'GET' },
  );
}

export async function triageDetectionFinding(
  detectionId: string,
  status: RuntimeDetectionFinding['status'],
) {
  return request<RuntimeDetectionFinding>(
    `/api/v1/runtime/detection-findings/${detectionId}`,
    {
      method: 'PATCH',
      headers: await mutationHeaders(),
      data: { status },
    },
  );
}

