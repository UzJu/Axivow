import { request } from '@umijs/max';
import type { Endpoint, List } from '@/services/ant-design-pro/api';
import type { CatalogEndpoint } from './model';

// Cursor traversal is complete, with bounded concurrency for host inventory.
// Any failed host rejects the load rather than presenting partial totals as zero.
export async function loadCatalog(): Promise<CatalogEndpoint[]> {
  const endpoints: Endpoint[] = [];
  const seen = new Set<string>();
  let cursor: string | null = null;
  do {
    const res: List<Endpoint> = await request('/api/v1/endpoints', {
      params: { limit: 200, ...(cursor ? { cursor } : {}) },
    });
    endpoints.push(...(res.items ?? []));
    cursor = res.next_cursor;
    if (cursor && seen.has(cursor))
      throw new Error('端点分页游标重复，请刷新重试');
    if (cursor) seen.add(cursor);
  } while (cursor);
  const result: CatalogEndpoint[] = [];
  let index = 0;
  await Promise.all(
    Array.from({ length: Math.min(6, endpoints.length) }, async () => {
      while (index < endpoints.length) {
        const endpoint = endpoints[index++];
        const inventory = await request<{
          assets?: CatalogEndpoint['assets'];
          coverage?: CatalogEndpoint['coverage'];
          products?: CatalogEndpoint['products'];
          discovery_scopes?: CatalogEndpoint['scopes'];
        }>(`/api/v1/endpoints/${endpoint.id}/inventory`, {
          params: { include_probes: false },
        });
        result.push({
          endpoint,
          assets: inventory.assets ?? [],
          coverage: inventory.coverage ?? [],
          products: inventory.products ?? [],
          scopes: inventory.discovery_scopes ?? [],
        });
      }
    }),
  );
  return result.sort((a, b) =>
    a.endpoint.hostname.localeCompare(b.endpoint.hostname),
  );
}
