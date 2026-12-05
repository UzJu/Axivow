import { request } from '@umijs/max';

/** 当前筛选范围内的一个分类计数。 */
export type SensitiveFacet = {
  value: string;
  count: number;
};

/** 按终端聚合的敏感事件命中概况。 */
export type SensitiveEndpointGroup = {
  endpoint_id: string;
  hostname: string;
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
  endpoints: SensitiveEndpointGroup[];
};

/** 汇总与列表共用的筛选条件（不含处置维度）。 */
export type SensitiveEventFilter = {
  endpoint_id?: string;
  category?: string;
  event?: string;
  q?: string;
  from?: string;
  to?: string;
};

/** GET /api/v1/sensitive-events/summary：按终端聚合的敏感事件命中。 */
export async function getSensitiveEventSummary(
  params: SensitiveEventFilter = {},
) {
  const query = new URLSearchParams();
  for (const key of [
    'endpoint_id',
    'category',
    'event',
    'q',
    'from',
    'to',
  ] as const) {
    const value = params[key];
    if (value) query.set(key, value);
  }
  const suffix = query.toString() ? `?${query.toString()}` : '';
  return request<SensitiveEventSummary>(
    `/api/v1/sensitive-events/summary${suffix}`,
    { method: 'GET' },
  );
}
