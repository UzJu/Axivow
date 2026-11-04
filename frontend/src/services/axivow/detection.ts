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

export type DetectionFindingList = {
  findings: RuntimeDetectionFinding[];
};

export function listDetectionFindings(params: {
  session_id?: string;
  family?: string;
  status?: string;
  limit?: number;
}) {
  return request<DetectionFindingList>('/api/v1/runtime/detection-findings', {
    method: 'GET',
    params,
  });
}

export type DetectionQualityBucket = {
  family?: string;
  family_label?: string;
  verdict?: string;
  status?: string;
  coverage_state?: string;
  count: number;
  avg_risk_score: number;
  avg_confidence: number;
};

export type DetectionQualityReport = {
  generated_at: string;
  since: string;
  total: number;
  positive: number;
  needs_review: number;
  insufficient_context: number;
  conflict: number;
  open: number;
  by_family: DetectionQualityBucket[];
  by_coverage: DetectionQualityBucket[];
};

export function getDetectionQuality(days = 30) {
  return request<DetectionQualityReport>('/api/v1/runtime/detection-quality', {
    method: 'GET',
    params: { days },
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

