import { getIntl, getLocale } from '@umijs/max';
import type { GatewayAudit } from '@/services/axivow/gateway';

export const HOUR_MS = 60 * 60 * 1000;
export const DAY_MS = 24 * HOUR_MS;

export type RecordKind = 'request' | 'management' | 'body_read' | 'other';
export type KindFilter = RecordKind | 'all';
export type RangeKey = '1h' | '24h' | '7d';

export type QueryInput = {
  search: string;
  decision: string;
  status: string;
  kind: KindFilter;
  rangeKey: RangeKey;
  custom?: { from: string; to: string };
  scope?: string;
  routeId?: string;
  routeLabel?: string;
};

export type AppliedRange = {
  from?: string;
  to?: string;
  label: string;
  custom: boolean;
};

export const RANGE_PRESETS: {
  value: RangeKey;
  labelId: string;
  label: string;
  spanMs: number;
}[] = [
  {
    value: '1h',
    labelId: 'pages.gateway.requests.range.last1h',
    label: '最近 1 小时',
    spanMs: HOUR_MS,
  },
  {
    value: '24h',
    labelId: 'pages.gateway.requests.range.last24h',
    label: '最近 24 小时',
    spanMs: DAY_MS,
  },
  {
    value: '7d',
    labelId: 'pages.gateway.requests.range.last7d',
    label: '最近 7 天',
    spanMs: 7 * DAY_MS,
  },
];

const BODY_READ_ACTIONS = new Set(['request_log_read', 'trace_content_read']);

const ACTION_COVERAGE_GAPS = new Set([
  'rejected_content_type',
  'skipped_content_type',
  'rejected_large_body',
  'skipped_large_body',
  'no_protocol_match',
  'incomplete_inspection',
  'parse_failed',
  'redact_failed',
]);

/**
 * 网关审计混合了数据面请求、管理操作正文读取。真实请求由服务端生成的
 * Request ID 作为 event_id（两者相等）识别；管理/读取事件带 action 或
 * event_id 前缀。缺少模型、状态码或正文不影响请求判定。
 */
export function recordKind(row: GatewayAudit): RecordKind {
  const action = (row.action || '').toLowerCase();
  if (BODY_READ_ACTIONS.has(action)) return 'body_read';
  if (action.startsWith('gateway.')) return 'management';
  if (row.event_id.startsWith('trace-content:')) return 'body_read';
  if (row.event_id.startsWith('reqlog:')) return 'body_read';
  if (row.event_id.startsWith('gateway.')) return 'management';
  if (row.request_id && row.request_id === row.event_id) return 'request';
  if (action === 'request_logged') return 'request';
  if (
    !action &&
    (row.model || row.protocol || row.http_status != null || row.findings)
  ) {
    return 'request';
  }
  return 'other';
}

const KIND_MESSAGES: Record<
  RecordKind,
  { id: string; defaultMessage: string }
> = {
  request: {
    id: 'pages.gateway.requests.kind.request',
    defaultMessage: '网关请求',
  },
  management: {
    id: 'pages.gateway.requests.kind.management',
    defaultMessage: '管理操作',
  },
  body_read: {
    id: 'pages.gateway.requests.kind.bodyRead',
    defaultMessage: '正文读取',
  },
  other: {
    id: 'pages.gateway.requests.kind.other',
    defaultMessage: '其他审计',
  },
};

export function recordKindLabel(kind: RecordKind): string {
  return getIntl().formatMessage(KIND_MESSAGES[kind]);
}

const ACTION_MESSAGES: Record<string, { id: string; defaultMessage: string }> =
  {
    'gateway.key.create': {
      id: 'pages.gateway.requests.action.keyCreate',
      defaultMessage: '创建 Key',
    },
    'gateway.key.disable': {
      id: 'pages.gateway.requests.action.keyDisable',
      defaultMessage: '停用 Key',
    },
    'gateway.policy.publish': {
      id: 'pages.gateway.requests.action.policyPublish',
      defaultMessage: '发布策略',
    },
    'gateway.policy.rollback': {
      id: 'pages.gateway.requests.action.policyRollback',
      defaultMessage: '回滚策略',
    },
    request_log_read: {
      id: 'pages.gateway.requests.action.requestLogRead',
      defaultMessage: '读取请求原文',
    },
    trace_content_read: {
      id: 'pages.gateway.requests.action.traceContentRead',
      defaultMessage: '读取 Trace 正文',
    },
    request_logged: {
      id: 'pages.gateway.requests.action.requestLogged',
      defaultMessage: '请求已记录',
    },
    allow: {
      id: 'pages.gateway.requests.action.allow',
      defaultMessage: '放行',
    },
    alert: {
      id: 'pages.gateway.requests.action.alert',
      defaultMessage: '告警',
    },
    redact: {
      id: 'pages.gateway.requests.action.redact',
      defaultMessage: '脱敏',
    },
    would_redact: {
      id: 'pages.gateway.requests.action.wouldRedact',
      defaultMessage: '仅记录（脱敏）',
    },
    block: {
      id: 'pages.gateway.requests.action.block',
      defaultMessage: '阻断',
    },
    would_block: {
      id: 'pages.gateway.requests.action.wouldBlock',
      defaultMessage: '仅记录（阻断）',
    },
    deny: {
      id: 'pages.gateway.requests.action.deny',
      defaultMessage: '拒绝',
    },
    no_rules: {
      id: 'pages.gateway.requests.action.noRules',
      defaultMessage: '未命中规则',
    },
    rejected_content_type: {
      id: 'pages.gateway.requests.action.rejectedContentType',
      defaultMessage: '内容类型不支持，已拒绝',
    },
    skipped_content_type: {
      id: 'pages.gateway.requests.action.skippedContentType',
      defaultMessage: '内容类型不支持，未检测',
    },
    rejected_large_body: {
      id: 'pages.gateway.requests.action.rejectedLargeBody',
      defaultMessage: '请求体过大，已拒绝',
    },
    skipped_large_body: {
      id: 'pages.gateway.requests.action.skippedLargeBody',
      defaultMessage: '请求体过大，未检测',
    },
    model_not_allowed: {
      id: 'pages.gateway.requests.action.modelNotAllowed',
      defaultMessage: '模型不在允许列表',
    },
    no_protocol_match: {
      id: 'pages.gateway.requests.action.noProtocolMatch',
      defaultMessage: '协议未匹配',
    },
    parse_failed: {
      id: 'pages.gateway.requests.action.parseFailed',
      defaultMessage: '请求解析失败',
    },
    incomplete_inspection: {
      id: 'pages.gateway.requests.action.incompleteInspection',
      defaultMessage: '检测不完整',
    },
    redact_failed: {
      id: 'pages.gateway.requests.action.redactFailed',
      defaultMessage: '脱敏失败',
    },
    truncated: {
      id: 'pages.gateway.requests.action.truncated',
      defaultMessage: '仅扫描部分内容',
    },
  };

export function actionLabel(action?: string): string {
  const key = (action || '').toLowerCase();
  const message = ACTION_MESSAGES[key];
  if (message) return getIntl().formatMessage(message);
  return action || '—';
}

export function isInspectionIncomplete(action?: string): boolean {
  return ACTION_COVERAGE_GAPS.has((action || '').toLowerCase());
}

export function findingActionColor(action?: string): string {
  switch ((action || '').toLowerCase()) {
    case 'block':
    case 'blocked':
      return 'red';
    case 'redact':
    case 'would_redact':
      return 'blue';
    case 'alert':
      return 'orange';
    case 'truncated':
      return 'gold';
    case 'allow':
    case 'pass':
      return 'green';
    default:
      return 'default';
  }
}

export function findingLabels(findings?: GatewayAudit['findings']): string[] {
  const labels = new Set<string>();
  for (const finding of findings ?? []) {
    if (finding.rule_id) labels.add(finding.rule_id);
    else if (finding.detector) labels.add(finding.detector);
  }
  return [...labels];
}

export function findingCount(findings?: GatewayAudit['findings']): number {
  return (findings ?? []).reduce((sum, item) => sum + (item.count || 0), 0);
}

export function matchHttpStatus(row: GatewayAudit, filter: string): boolean {
  if (!filter) return true;
  if (row.http_status == null) return false;
  if (filter.endsWith('xx')) {
    return String(row.http_status).startsWith(filter[0]);
  }
  return String(row.http_status) === filter;
}

export function formatDuration(ms?: number): string {
  if (ms == null || ms < 0) return '—';
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`;
  return `${ms}ms`;
}

export function formatDateTime(value?: string): string {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString(getLocale(), { hour12: false });
}

export function formatRangeLabel(from?: string, to?: string): string {
  if (!from && !to) return '—';
  return `${formatDateTime(from)} ~ ${formatDateTime(to)}`;
}

function validDate(value?: string | null): value is string {
  return Boolean(value) && !Number.isNaN(new Date(value as string).getTime());
}

export function resolveRange(input: QueryInput): AppliedRange {
  if (validDate(input.custom?.from) && validDate(input.custom?.to)) {
    return {
      from: input.custom?.from,
      to: input.custom?.to,
      label: formatRangeLabel(input.custom?.from, input.custom?.to),
      custom: true,
    };
  }
  const preset =
    RANGE_PRESETS.find((item) => item.value === input.rangeKey) ??
    RANGE_PRESETS[1];
  return {
    from: new Date(Date.now() - preset.spanMs).toISOString(),
    label: getIntl().formatMessage({
      id: preset.labelId,
      defaultMessage: preset.label,
    }),
    custom: false,
  };
}

export function presetRange(key: RangeKey): AppliedRange {
  return resolveRange({
    search: '',
    decision: '',
    status: '',
    kind: 'request',
    rangeKey: key,
  });
}

export function parseSearchParams(params: URLSearchParams): {
  input: QueryInput;
  page: number;
  pageSize: number;
} {
  const rawKind = params.get('kind');
  const kind: KindFilter =
    rawKind === 'all' ||
    rawKind === 'request' ||
    rawKind === 'management' ||
    rawKind === 'body_read' ||
    rawKind === 'other'
      ? rawKind
      : 'request';
  const rawRange = params.get('range');
  const rangeKey: RangeKey =
    rawRange === '1h' || rawRange === '24h' || rawRange === '7d'
      ? rawRange
      : '24h';
  const from = params.get('from');
  const to = params.get('to');
  const custom = validDate(from) && validDate(to) ? { from, to } : undefined;
  const page = Math.max(1, Number(params.get('page')) || 1);
  const rawSize = Number(params.get('size'));
  const pageSize = [50, 100, 200].includes(rawSize) ? rawSize : 50;
  return {
    input: {
      search: params.get('q')?.trim() ?? '',
      decision: params.get('decision') ?? '',
      status: params.get('status') ?? '',
      kind,
      rangeKey,
      custom,
      scope: params.get('scope') ?? '',
      routeId: params.get('route_id')?.trim() ?? '',
      routeLabel: params.get('route_label')?.trim() ?? '',
    },
    page,
    pageSize,
  };
}

export function buildQueryString(
  input: QueryInput,
  page: number,
  pageSize: number,
): string {
  const params = new URLSearchParams();
  if (input.search) params.set('q', input.search);
  if (input.scope) params.set('scope', input.scope);
  if (input.routeId) params.set('route_id', input.routeId);
  if (input.routeLabel) params.set('route_label', input.routeLabel);
  if (input.decision) params.set('decision', input.decision);
  if (input.status) params.set('status', input.status);
  if (input.kind !== 'request') params.set('kind', input.kind);
  if (input.custom) {
    params.set('from', input.custom.from);
    params.set('to', input.custom.to);
  } else if (input.rangeKey !== '24h') {
    params.set('range', input.rangeKey);
  }
  if (page > 1) params.set('page', String(page));
  if (pageSize !== 50) params.set('size', String(pageSize));
  const search = params.toString();
  return search ? `?${search}` : '';
}

export type RawLogFailureKind =
  | 'forbidden'
  | 'expired'
  | 'not_captured'
  | 'missing'
  | 'disabled'
  | 'failed';

export type RawLogFailure = {
  kind: RawLogFailureKind;
  code?: string;
  message: string;
};

/**
 * 请求正文接口的错误语义：
 * - 403：缺少 gateway:body_read；
 * - 404 request_log_expired：请求早于正文保留期，已清理；
 * - 404 request_log_not_captured：保留期内但没采集到；
 * - 404 request_log_not_found：没有该请求的审计证据；
 * - 503：正文存储或 KEK 未配置；
 * - 其他：读取失败，可重试。
 */
export function describeRawLogFailure(err: unknown): RawLogFailure {
  const error = err as {
    response?: {
      status?: number;
      data?: { message?: string; error?: string; code?: string };
    };
    status?: number;
    message?: string;
  };
  const status = error?.response?.status ?? error?.status;
  const body = error?.response?.data;
  const code = typeof body?.error === 'string' ? body.error : body?.code;
  const intl = getIntl();
  if (status === 403) {
    return {
      kind: 'forbidden',
      code,
      message: intl.formatMessage({
        id: 'pages.gateway.requests.rawLogForbidden',
        defaultMessage: '缺少查看正文的权限',
      }),
    };
  }
  if (status === 404) {
    if (code === 'request_log_expired') {
      return {
        kind: 'expired',
        code,
        message: intl.formatMessage({
          id: 'pages.gateway.requests.bodyExpiredTitle',
          defaultMessage: '正文已过保留期',
        }),
      };
    }
    if (code === 'request_log_not_captured') {
      return {
        kind: 'not_captured',
        code,
        message: intl.formatMessage({
          id: 'pages.gateway.requests.bodyNotCapturedTitle',
          defaultMessage: '未采集到正文',
        }),
      };
    }
    return {
      kind: 'missing',
      code: code ?? 'request_log_not_found',
      message: intl.formatMessage({
        id: 'pages.gateway.requests.bodyMissingTitle',
        defaultMessage: '没有该请求的正文记录',
      }),
    };
  }
  if (status === 503) {
    return {
      kind: 'disabled',
      code,
      message: intl.formatMessage({
        id: 'pages.gateway.requests.bodyDisabledTitle',
        defaultMessage: '正文存储未启用',
      }),
    };
  }
  return {
    kind: 'failed',
    code,
    message:
      body?.message ||
      body?.error ||
      (err instanceof Error ? err.message : undefined) ||
      intl.formatMessage({
        id: 'pages.gateway.requests.rawLogLoadFailed',
        defaultMessage: '加载正文失败',
      }),
  };
}

export function bodyReadTarget(row: GatewayAudit): string {
  if (row.request_id) return row.request_id;
  if (recordKind(row) === 'request') return row.event_id;
  return '';
}

export function relatedEventsQueryTarget(row: GatewayAudit): string {
  return bodyReadTarget(row);
}

export function belongsToRequest(
  candidate: GatewayAudit,
  target: string,
): boolean {
  if (!target) return false;
  if (candidate.request_id === target) return true;
  if (candidate.event_id === target) return true;
  return (
    candidate.event_id.includes(`:${target}:`) ||
    candidate.event_id.startsWith(`${target}:`)
  );
}
