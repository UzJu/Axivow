import { request } from '@umijs/max';
import type { Asset, List } from '@/services/ant-design-pro/api';

// The generated listAssets() does not expose cursor pagination; the asset page
// needs every page so MCP/Skill/Plugin entries are not silently truncated at 50.
export async function listAllAssets(): Promise<Asset[]> {
  const all: Asset[] = [];
  let cursor: string | null = null;
  for (let page = 0; page < 20; page++) {
    const url: string = cursor
      ? `/api/v1/assets?cursor=${encodeURIComponent(cursor)}`
      : '/api/v1/assets';
    const res = (await request(url, { method: 'GET' })) as List<Asset>;
    all.push(...res.items);
    if (!res.next_cursor) {
      break;
    }
    cursor = res.next_cursor;
  }
  return all;
}
