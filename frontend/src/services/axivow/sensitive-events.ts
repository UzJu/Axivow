import { request } from '@umijs/max';
import type {
  EndpointOwner,
  SensitiveDetection,
  SensitiveEvent,
  SensitiveEventPage,
} from '@/services/ant-design-pro/api';

/** 当前筛选范围内的一个分类或事件计数。 */
export type SensitiveFacet = {
  value: string;
  count: number;
};

/** 命中位置：相对字段原文的 0-based rune 偏移，end 不含；旧 Agent 不上报。 */
export type SensitiveSpan = {
  start: number;
  end: number;
};

/** detections[] 的扩展：spans 尚未进入生成的 api.ts。 */
export type SensitiveDetectionView = SensitiveDetection & {
  spans?: SensitiveSpan[];
};

/** 列表事件的扩展：user_id 与 spans 尚未进入生成的 api.ts。 */
export type SensitiveEventRecord = Omit<SensitiveEvent, 'detections'> & {
  user_id?: string;
  detections: SensitiveDetectionView[];
};

/** 按终端聚合的敏感事件命中概况。 */
export type SensitiveEndpointGroup = {
  endpoint_id: string;
  hostname: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  agent_products: string[];
  event_count: number;
  categories: SensitiveFacet[];
  first_seen: string;
  last_seen: string;
};

/** 终端维度的汇总；unassigned_count 是不归属任何终端的事件数。 */
export type SensitiveEventSummary = {
  total: number;
  categories: SensitiveFacet[];
  endpoint_count: number;
  unassigned_count: number;
  endpoint_limit: number;
  endpoint_offset: number;
  endpoints: SensitiveEndpointGroup[];
};

/** 列表响应：facets.events 是按原生事件名的命中事件数。 */
export type SensitiveEventFacets = {
  categories: SensitiveFacet[];
  actions: SensitiveFacet[];
  events: SensitiveFacet[];
};

export type SensitiveEventListPage = Omit<
  SensitiveEventPage,
  'items' | 'facets'
> & {
  items: SensitiveEventRecord[];
  facets: SensitiveEventFacets;
};

/** 汇总与列表共用的筛选条件（不含处置维度）。 */
export type SensitiveEventFilter = {
  endpoint_id?: string;
  agent_product?: string;
  category?: string;
  event?: string;
  q?: string;
  from?: string;
  to?: string;
};

export type SensitiveEventListParams = SensitiveEventFilter & {
  action?: 'applied' | 'detected';
  page?: number;
  page_size?: number;
};

export type SensitiveEventSummaryParams = SensitiveEventFilter & {
  endpoint_page?: number;
  endpoint_page_size?: number;
};

const FILTER_KEYS = [
  'endpoint_id',
  'agent_product',
  'category',
  'event',
  'q',
  'from',
  'to',
] as const;

/** GET /api/v1/sensitive-events：已命中并脱敏后上报的运行时事件。 */
export async function listSensitiveEvents(params: SensitiveEventListParams = {}) {
  const query = new URLSearchParams();
  for (const key of FILTER_KEYS) {
    const value = params[key];
    if (value) query.set(key, value);
  }
  if (params.action) query.set('action', params.action);
  if (params.page) query.set('page', String(params.page));
  if (params.page_size) query.set('page_size', String(params.page_size));
  const suffix = query.toString() ? `?${query.toString()}` : '';
  return request<SensitiveEventListPage>(`/api/v1/sensitive-events${suffix}`, {
    method: 'GET',
  });
}

/** GET /api/v1/sensitive-events/summary：按终端聚合的敏感事件命中。 */
export async function getSensitiveEventSummary(
  params: SensitiveEventSummaryParams = {},
) {
  const query = new URLSearchParams();
  for (const key of FILTER_KEYS) {
    const value = params[key];
    if (value) query.set(key, value);
  }
  if (params.endpoint_page) {
    query.set('endpoint_page', String(params.endpoint_page));
  }
  if (params.endpoint_page_size) {
    query.set('endpoint_page_size', String(params.endpoint_page_size));
  }
  const suffix = query.toString() ? `?${query.toString()}` : '';
  return request<SensitiveEventSummary>(
    `/api/v1/sensitive-events/summary${suffix}`,
    { method: 'GET' },
  );
}
