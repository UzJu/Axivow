import { getIntl } from '@umijs/max';
import type { EndpointOwner } from '@/services/ant-design-pro/api';
import type { RuntimeSession } from '@/services/axivow/runtime';

/**
 * 会话浏览器共享类型。数据层、列表壳与工作区都从这里取类型，
 * 避免各 agent 对分页/画像字段做出不同假设。
 */

export type SessionViewKey =
  | 'overview'
  | 'conversation'
  | 'graph'
  | 'waterfall'
  | 'timeline'
  | 'events'
  | 'policy'
  | 'assurance'
  | 'coverage';

export type SessionFidelity = 'L1' | 'L2' | 'L3';

export type SessionTrust = 'trusted' | 'untrusted' | 'unknown' | 'not-required';

export type SessionRange = '1h' | '24h' | '7d' | '30d';

export type SessionOrder = 'recent' | 'oldest';

export const SESSION_PAGE_SIZES = [20, 50, 100] as const;
export const SESSION_MAX_PAGES = 200;

export type SessionPageSize = (typeof SESSION_PAGE_SIZES)[number];

/** 列表行。后端页码接口在 Session 之上附加终端、风险与画像字段。 */
export type SessionPageItem = RuntimeSession & {
  hostname?: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  risk_count?: number;
  blocked_count?: number;
  coverage_gap_count?: number;
  profile_id?: string;
  fidelity?: SessionFidelity;
  trust?: SessionTrust;
};

export type SessionPage = {
  items: SessionPageItem[];
  page: number;
  page_size: SessionPageSize;
  approx_total?: number;
  page_count?: number;
  max_page: number;
  truncated: boolean;
  count_precision: 'approx' | 'exact';
  as_of: string;
  has_newer: boolean;
  query_id: string;
  server_time: string;
  range?: { from?: string; to?: string };
  retention?: { from?: string; to?: string };
};

export type SessionEndpointCount = {
  endpoint_id: string;
  approx_total: number;
  approx_active: number;
  approx_ended: number;
  approx_risky: number;
  approx_coverage_gaps: number;
};

export type SessionSummary = {
  approx_total: number;
  approx_active: number;
  approx_ended?: number;
  approx_risky: number;
  approx_coverage_gaps: number;
  online_endpoints: number;
  total_endpoints: number;
  as_of: string;
  count_precision: 'approx' | 'exact';
  query_id?: string;
  /** 同一筛选快照按终端分组的计数；旧后端可能不返回。 */
  endpoint_counts?: SessionEndpointCount[];
};

export type NewSessionCount = {
  count: number;
  since: string;
  latest_as_of: string;
};

export type SessionQuery = {
  page: number;
  pageSize: SessionPageSize;
  range: SessionRange;
  /** 自定义时间窗口（ISO）；提供时优先于 `range` 推导的窗口。 */
  from?: string;
  to?: string;
  asOf?: string;
  endpointId?: string;
  agentProduct?: string;
  osUserId?: string;
  status?: 'all' | 'active' | 'resumed' | 'ended';
  risk?: 'all' | 'risk' | 'gap';
  order: SessionOrder;
  search?: string;
};

export type SessionWorkspaceProps = {
  sessionId: string;
  /** 列表行提供的端点/用户/画像上下文；深链打开时可能为空。 */
  session?: SessionPageItem;
  initialView?: SessionViewKey;
};

const RANGE_LABEL_MESSAGES: Record<
  SessionRange,
  { id: string; defaultMessage: string }
> = {
  '1h': {
    id: 'pages.runtime.sessions.types.range.1h',
    defaultMessage: '最近 1 小时',
  },
  '24h': {
    id: 'pages.runtime.sessions.types.range.24h',
    defaultMessage: '最近 24 小时',
  },
  '7d': {
    id: 'pages.runtime.sessions.types.range.7d',
    defaultMessage: '最近 7 天',
  },
  '30d': {
    id: 'pages.runtime.sessions.types.range.30d',
    defaultMessage: '最近 30 天',
  },
};

export function rangeLabel(range: SessionRange): string {
  return getIntl().formatMessage(RANGE_LABEL_MESSAGES[range]);
}

export function rangeToWindow(range: SessionRange, asOf = new Date()) {
  const hours: Record<SessionRange, number> = {
    '1h': 1,
    '24h': 24,
    '7d': 24 * 7,
    '30d': 24 * 30,
  };
  return {
    from: new Date(asOf.getTime() - hours[range] * 3600_000).toISOString(),
    to: asOf.toISOString(),
  };
}
