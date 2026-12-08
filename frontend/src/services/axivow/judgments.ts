import { getIntl, request } from '@umijs/max';
import type { AlertJudgmentSummary } from './alerts';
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
  /** 有界上下文覆盖声明；不包含 prompt/tool 原文。 */
  context_coverage?: Record<string, unknown>;
  missing_context?: string[];
  effective_action?: 'allow' | 'review' | 'block' | '';
  enforceable?: boolean;
  semantics_version?: string;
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

/** 会话级研判摘要；count 为后端统计的研判总数，可能大于返回的 items。 */
export type SessionJudgmentSummary = {
  count: number;
  max_risk_score: number;
  latest_verdict?: string;
  latest_at?: string;
};

export type SessionJudgmentsResponse = {
  items: RuntimeJudgment[];
  summary: SessionJudgmentSummary;
};

/** 触发方式中文表达；未知值原样保留，不推断。 */
export const judgmentTriggerLabels: Record<string, string> = {
  get policy_decision() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.policyDecision',
      defaultMessage: '策略命中',
    });
  },
  get session_event() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.sessionEvent',
      defaultMessage: '会话事件',
    });
  },
  get user_prompt() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.userPrompt',
      defaultMessage: '用户输入',
    });
  },
  get sampling() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.sampling',
      defaultMessage: '抽样',
    });
  },
  get interval() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.interval',
      defaultMessage: '周期',
    });
  },
  get session_end() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.sessionEnd',
      defaultMessage: '会话结束',
    });
  },
  get session_timeout() {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.sessionTimeout',
      defaultMessage: '会话超时',
    });
  },
};

export function judgmentTriggerKindLabel(kind?: string): string {
  if (!kind) {
    return getIntl().formatMessage({
      id: 'service.judgment.trigger.unreported',
      defaultMessage: '未上报',
    });
  }
  return judgmentTriggerLabels[kind] ?? kind;
}

/**
 * 同会话同步研判由 Agent gRPC 的 JudgeRuntimeEvent 直接产生，没有告警 ID
 * （SaveDirect 不写 alert_id）；异步告警研判一定挂在告警上。列表按
 * created_at 倒序混排，因此用 alert_id 区分来源。
 */
export function isSynchronousJudgment(
  judgment: Pick<RuntimeJudgment, 'alert_id'>,
): boolean {
  return !judgment.alert_id;
}

export function judgmentOriginLabel(
  judgment: Pick<RuntimeJudgment, 'alert_id'>,
): '同步兜底' | '告警研判' {
  return isSynchronousJudgment(judgment)
    ? (getIntl().formatMessage({
        id: 'service.judgment.origin.syncFallback',
        defaultMessage: '同步兜底',
      }) as '同步兜底')
    : (getIntl().formatMessage({
        id: 'service.judgment.origin.alertJudgment',
        defaultMessage: '告警研判',
      }) as '告警研判');
}

/** 把完整研判结果裁剪为列表/摘要使用的形状。 */
export function judgmentToSummary(
  judgment: RuntimeJudgment,
): AlertJudgmentSummary {
  return {
    judgment_id: judgment.judgment_id,
    status: judgment.status,
    verdict: judgment.verdict,
    risk_score: judgment.risk_score,
    confidence: judgment.confidence,
    recommended_action: judgment.recommended_action,
    trigger_kind: judgment.trigger_kind,
    error_code: judgment.error_code,
    shadow: judgment.shadow,
    created_at: judgment.created_at,
    stale: false,
  };
}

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

function nonNegativeNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
    ? value
    : undefined;
}

/**
 * 会话级研判结果：items 与后端 summary 一并返回。summary 缺失或非法时按
 * items 推导，避免把“没有摘要”渲染成 0 次研判；总数仍以返回条数为下限。
 */
export function normalizeSessionJudgments(
  raw: Partial<SessionJudgmentsResponse> | null | undefined,
): SessionJudgmentsResponse {
  const items = Array.isArray(raw?.items) ? raw.items : [];
  const maxFromItems = items.reduce(
    (max, item) => Math.max(max, nonNegativeNumber(item?.risk_score) ?? 0),
    0,
  );
  const summary = raw?.summary;
  return {
    items,
    summary: {
      count: nonNegativeNumber(summary?.count) ?? items.length,
      max_risk_score:
        nonNegativeNumber(summary?.max_risk_score) ?? maxFromItems,
      latest_verdict:
        typeof summary?.latest_verdict === 'string' && summary.latest_verdict
          ? summary.latest_verdict
          : undefined,
      latest_at:
        typeof summary?.latest_at === 'string' && summary.latest_at
          ? summary.latest_at
          : undefined,
    },
  };
}

/**
 * 当前会话的 AI 研判。只读取一页（默认最多 100 条），不做逐事件补取。
 */
export async function listSessionJudgments(
  sessionId: string,
  limit = 100,
): Promise<SessionJudgmentsResponse> {
  const data = await request<Partial<SessionJudgmentsResponse>>(
    `/api/v1/runtime/sessions/${encodeURIComponent(sessionId)}/judgments`,
    { method: 'GET', params: { limit } },
  );
  return normalizeSessionJudgments(data);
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
