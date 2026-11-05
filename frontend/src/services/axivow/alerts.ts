import { request } from '@umijs/max';
import { mutationHeaders } from '@/services/axivow/mutations';

/**
 * 运行时告警契约（M1，见 docs/superpowers/plans/security/08-runtime-m1-contract.md）。
 * 告警是“需要人处理的检测”按去重键聚合后的对象；effect_status 只描述端点
 * 回报的执行效果，未回报或仅写出时不得当作已拦截。
 *
 * 规则上下文字段（rule_severity/category/control_point/decision_action/rule_mode/
 * reason/evidence）由 M3 策略决定补充；旧数据可能为空，页面必须显示“未上报”，
 * 不得推断。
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

export type AlertDetectionSource = 'rule' | 'ai' | 'rule+ai' | 'unknown';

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
  rule_id?: string;
  rule_title?: string;
  reason?: string;
  hit_object: string;
  evidence_label: string;
  empty_evidence_note?: string;
  reason_label: string;
  explanation: string;
};

export type RuntimeAlert = {
  alert_id: string;
  protection_id: string;
  rule_id: string;
  /** 后端派生的检测来源、依据与解释；前端不重新推导。 */
  detection?: RuntimeAlertDetection;
  /** 有效严重度：规则严重度与动作严重度取较高者；旧数据可能为空。 */
  severity: string;
  /** 规则自身严重度（critical|high|medium|low）；旧数据可能为空。 */
  rule_severity?: string;
  /** 命中类别，如 command/path/injection；旧数据可能为空。 */
  category?: string;
  /** 命中控制点，如 PreToolUse/UserPromptSubmit；旧数据可能为空。 */
  control_point?: string;
  /** 策略动作：denied|redacted|would_block|would_redact；旧数据可能为空。 */
  decision_action?: string;
  /** 规则执行模式：observe|block；旧数据可能为空。 */
  rule_mode?: string;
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
  protection_id?: string;
  limit?: number;
  offset?: number;
};

export type RuntimeAlertTriage = {
  status: RuntimeAlertStatus;
  assignee_id?: string;
  comment?: string;
};

/** 规则检测逻辑（GET /sensitive-protection 的 builtin_rules[].detection）。 */
export type RuntimeAlertRuleDetection = {
  method: 'deterministic' | 'heuristic';
  signals: string[];
  limitations: string[];
};

/** 告警页展示所需的规则目录子集；目录不可用时整段缺失，由页面回退。 */
export type RuntimeAlertRuleInfo = {
  id: string;
  title: string;
  description?: string;
  category: string;
  severity: string;
  detection?: RuntimeAlertRuleDetection;
};

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is string => typeof item === 'string');
}

function normalizeRuleDetection(
  value: unknown,
): RuntimeAlertRuleDetection | undefined {
  if (!value || typeof value !== 'object') return undefined;
  const raw = value as Record<string, unknown>;
  if (raw.method !== 'deterministic' && raw.method !== 'heuristic') {
    return undefined;
  }
  return {
    method: raw.method,
    signals: stringList(raw.signals),
    limitations: stringList(raw.limitations),
  };
}

/**
 * GET /api/v1/runtime-protection 的 builtin_rules 映射为告警页规则目录。
 *
 * 运行时内置规则只在 /runtime-protection 返回；/sensitive-protection 不再
 * 提供 builtin_rules。旧后端字段（title/category/severity/detection 缺失）
 * 仍按原规则回退，不吞请求错误，由调用方回退到 rule_id。
 */
export async function listAlertRuleCatalog(): Promise<RuntimeAlertRuleInfo[]> {
  const data = (await request<unknown>('/api/v1/runtime-protection', {
    method: 'GET',
  })) as unknown as {
    builtin_rules?: unknown;
  };
  if (!Array.isArray(data?.builtin_rules)) return [];
  const rules: RuntimeAlertRuleInfo[] = [];
  for (const entry of data.builtin_rules) {
    if (!entry || typeof entry !== 'object') continue;
    const raw = entry as Record<string, unknown>;
    if (typeof raw.id !== 'string' || !raw.id) continue;
    const detection = normalizeRuleDetection(raw.detection);
    rules.push({
      id: raw.id,
      title:
        typeof raw.title === 'string' && raw.title.trim()
          ? raw.title
          : raw.id,
      description:
        typeof raw.description === 'string' && raw.description.trim()
          ? raw.description
          : undefined,
      category: typeof raw.category === 'string' ? raw.category : '',
      severity: typeof raw.severity === 'string' ? raw.severity : '',
      ...(detection ? { detection } : {}),
    });
  }
  return rules;
}

function buildQuery(params?: RuntimeAlertQuery) {
  const query = new URLSearchParams();
  for (const key of [
    'status',
    'severity',
    'endpoint_id',
    'session_id',
    'protection_id',
  ] as const) {
    const value = params?.[key];
    if (value) query.set(key, String(value));
  }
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
