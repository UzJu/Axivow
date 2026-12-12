import { request } from '@umijs/max';
import type { EndpointOwner } from '@/services/ant-design-pro/api';
import { mutationHeaders } from '@/services/axivow/mutations';

/**
 * 运行时告警契约（M1，见 docs/superpowers/plans/security/08-runtime-m1-contract.md）。
 * 告警是“需要人处理的检测”按去重键聚合后的对象；effect_status 只描述端点
 * 回报的执行效果，未回报或仅写出时不得当作已拦截。
 *
 * 告警由 AI 检测产生；检测来源、依据与解释由后端在 detection 字段中给出，
 * 旧数据可能缺失，页面必须显示“未上报”，不得推断。
 */
export const RUNTIME_ALERT_STATUSES = [
  'open',
  'triaged',
  'remediation_requested',
  'accepted_risk',
  'false_positive',
  'resolved',
] as const;

export type RuntimeAlertStatus = (typeof RUNTIME_ALERT_STATUSES)[number];

/** 告警作用域：M1 只有端点与会话；保留未知键以免丢弃扩展字段。 */
export type RuntimeAlertScope = {
  endpoint_id?: string;
  /** 适配器原生会话 ID，仅用于展示，不能当作后端内部 Session UUID。 */
  session_id?: string;
  /** 后端内部 Session UUID；存在时才能下钻到会话 trace。 */
  runtime_session_id?: string;
  [key: string]: unknown;
};

export type AlertJudgmentStatus =
  | 'succeeded'
  | 'failed'
  | 'undetermined'
  | 'skipped_budget';

export type AlertJudgmentVerdict =
  | 'benign'
  | 'suspicious'
  | 'malicious'
  | 'undetermined';

/**
 * 告警上随附的最新 AI 研判摘要（GET /runtime/alerts 与详情）。
 *
 * 后端按权限裁剪：调用方缺少 `runtime:judgment_read` 时该字段被省略
 * （omitempty，等价 undefined）；前端不得把它当成“未研判”，也不得自行
 * 补请求。`stale` 表示研判早于最近一次命中；`shadow` 表示影子研判，
 * 不参与策略决定。
 */
export type AlertJudgmentSummary = {
  judgment_id: string;
  status: AlertJudgmentStatus;
  verdict?: AlertJudgmentVerdict;
  risk_score: number;
  confidence: number;
  recommended_action?: 'allow' | 'review' | 'block' | '';
  trigger_kind?: string;
  error_code?: string;
  shadow: boolean;
  created_at: string;
  stale: boolean;
};

export type AlertDetectionSource = 'ai' | 'self_protection' | 'unknown';

/**
 * 后端生成的检测依据展示字段。前端只渲染这些字符串，不再自行推断来源、
 * 类别或命中理由，避免与后端判定漂移。
 */
export type RuntimeAlertDetection = {
  source: AlertDetectionSource;
  shadow: boolean;
  source_label: string;
  source_note: string;
  display_title: string;
  basis_title: string;
  name: string;
  category?: string;
  category_label?: string;
  reason?: string;
  hit_object: string;
  evidence_label: string;
  empty_evidence_note?: string;
  reason_label: string;
  explanation: string;
};

export type RuntimeAlert = {
  alert_id: string;
  /** 后端保护项标识；runtime.ai-context 表示会话级 AI 上下文研判。 */
  protection_id?: string;
  /** 后端派生的检测来源、依据与解释；前端不重新推导。 */
  detection?: RuntimeAlertDetection;
  /** 有效严重度；旧数据可能为空。 */
  severity: string;
  /** 命中控制点，如 PreToolUse/UserPromptSubmit；旧数据可能为空。 */
  control_point?: string;
  /** 策略动作：denied|redacted|would_block|would_redact；旧数据可能为空。 */
  decision_action?: string;
  /** 已脱敏的命中原因；旧数据可能为空。 */
  reason?: string;
  /** 已脱敏的有界证据片段；旧数据可能为空数组。 */
  evidence?: string[];
  status: string;
  assignee_id?: string | null;
  count: number;
  first_seen: string;
  last_seen: string;
  evidence_event_ids: string[];
  effect_status: string;
  policy_version?: string;
  model_version?: string;
  scope?: RuntimeAlertScope;
  /** 后端按 scope.endpoint_id 装饰的终端归属人；null 表示未知或未登记。 */
  endpoint_owner?: EndpointOwner | null;
  dedup_key?: string;
  exception_id?: string | null;
  comment?: string;
  created_at?: string;
  updated_at?: string;
  /**
   * 最新 AI 研判摘要；权限不足时后端省略该字段（也可能返回 null）。
   * 页面必须先按权限判断，不能把缺失提示成“未研判”或安全。
   */
  judgment?: AlertJudgmentSummary | null;
};

export type RuntimeAlertPage = {
  items: RuntimeAlert[];
  total: number;
  limit: number;
  offset: number;
};

export type RuntimeAlertQuery = {
  status?: string;
  severity?: string;
  endpoint_id?: string;
  session_id?: string;
  /** 端点上报的 Agent 产品标识，按告警 scope.agent_product 精确匹配。 */
  agent_product?: string;
  /** 端点实例标识，按告警 scope.agent_instance_id 精确匹配。 */
  agent_instance_id?: string;
  /** 服务端快捷筛选；可多选，全部满足才算命中。 */
  quick?: RuntimeAlertQuickFilter[];
  /** 命中时间下界（包含 last_seen），RFC3339。 */
  from?: string;
  /** 命中时间上界（包含 last_seen），RFC3339。 */
  to?: string;
  /** 关键词搜索；后端在标识、检测名、理由与 scope 字段中做子串匹配。 */
  q?: string;
  limit?: number;
  offset?: number;
};

/** 与后端 AlertQuickFilter 保持一致。 */
export const RUNTIME_ALERT_QUICK_FILTERS = [
  'open',
  'malicious',
  'execution_pending',
] as const;

export type RuntimeAlertQuickFilter =
  (typeof RUNTIME_ALERT_QUICK_FILTERS)[number];

export type RuntimeAlertTriage = {
  status: RuntimeAlertStatus;
  assignee_id?: string;
  comment?: string;
};

function buildQuery(params?: RuntimeAlertQuery) {
  const query = new URLSearchParams();
  for (const key of [
    'status',
    'severity',
    'endpoint_id',
    'session_id',
    'agent_product',
    'agent_instance_id',
    'from',
    'to',
    'q',
  ] as const) {
    const value = params?.[key];
    if (value) query.set(key, String(value));
  }
  if (params?.quick?.length) query.set('quick', params.quick.join(','));
  if (params?.limit !== undefined) query.set('limit', String(params.limit));
  if (params?.offset !== undefined) query.set('offset', String(params.offset));
  return query.toString();
}

/** GET /api/v1/runtime/alerts：按组织作用域列出告警。 */
export async function listRuntimeAlerts(params?: RuntimeAlertQuery) {
  const suffix = buildQuery(params);
  return request<RuntimeAlertPage>(
    `/api/v1/runtime/alerts${suffix ? `?${suffix}` : ''}`,
    { method: 'GET' },
  );
}

/** POST /api/v1/runtime/alerts/{alertID}/triage：更新告警处置状态。 */
export async function triageRuntimeAlert(
  alertId: string,
  body: RuntimeAlertTriage,
): Promise<RuntimeAlert> {
  return request<RuntimeAlert>(
    `/api/v1/runtime/alerts/${encodeURIComponent(alertId)}/triage`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: body,
    },
  );
}

export type RuntimeAlertDetectionEvent = {
  detection_id: string;
  alert_id: string;
  judgment_id?: string;
  detection_name?: string;
  category?: string;
  category_label?: string;
  severity?: string;
  shadow: boolean;
  reason?: string;
  created_at: string;
};

/** GET /api/v1/runtime/alerts/{alertID}/detections：不可变的检测历史。 */
export async function listAlertDetections(alertId: string) {
  return request<{ items: RuntimeAlertDetectionEvent[] }>(
    `/api/v1/runtime/alerts/${encodeURIComponent(alertId)}/detections`,
    { method: 'GET' },
  );
}
