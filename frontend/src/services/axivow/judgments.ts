import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

export type RuntimeJudgmentVerdict =
  | 'benign'
  | 'suspicious'
  | 'malicious'
  | 'undetermined';

export type RuntimeJudgmentStatus =
  | 'succeeded'
  | 'failed'
  | 'undetermined'
  | 'skipped_budget';

export type RuntimeJudgmentEvidence = {
  event_id: string;
  quote: string;
};

export type RuntimeJudgment = {
  judgment_id: string;
  alert_id?: string | null;
  event_id: string;
  session_id?: string;
  endpoint_id?: string | null;
  rule_id?: string;
  control_point?: string;
  status: RuntimeJudgmentStatus;
  verdict?: RuntimeJudgmentVerdict;
  risk_score: number;
  confidence: number;
  categories: string[];
  evidence: RuntimeJudgmentEvidence[];
  rationale?: string;
  recommended_action?: 'allow' | 'review' | 'block' | '';
  model_profile?: string;
  model_name?: string;
  model_revision?: string;
  prompt_version?: string;
  context_version?: string;
  policy_version?: string;
  context_hash?: string;
  trigger_kind: string;
  shadow: boolean;
  cache_hit: boolean;
  input_tokens: number;
  output_tokens: number;
  latency_ms: number;
  error_code?: string;
  created_at: string;
  updated_at: string;
};

export type RuntimeJudgmentFeedback = {
  verdict: 'confirmed' | 'false_positive' | 'needs_review' | 'inconclusive';
  note?: string;
};

export async function listAlertJudgments(
  alertId: string,
  limit = 20,
): Promise<RuntimeJudgment[]> {
  const data = await request<{ items: RuntimeJudgment[] }>(
    `/api/v1/runtime/alerts/${encodeURIComponent(alertId)}/judgments`,
    { method: 'GET', params: { limit } },
  );
  return data.items ?? [];
}

export async function getRuntimeJudgment(
  judgmentId: string,
): Promise<RuntimeJudgment> {
  return request<RuntimeJudgment>(
    `/api/v1/runtime/judgments/${encodeURIComponent(judgmentId)}`,
    { method: 'GET' },
  );
}

export async function runAlertJudgment(alertId: string): Promise<void> {
  await request(`/api/v1/runtime/alerts/${encodeURIComponent(alertId)}/judgments`, {
    method: 'POST',
    headers: await mutationHeaders(),
  });
}

export async function submitJudgmentFeedback(
  judgmentId: string,
  feedback: RuntimeJudgmentFeedback,
): Promise<void> {
  await request(
    `/api/v1/runtime/judgments/${encodeURIComponent(judgmentId)}/feedback`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: feedback,
    },
  );
}
