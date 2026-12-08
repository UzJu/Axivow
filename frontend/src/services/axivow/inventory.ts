import { request } from '@umijs/max';
import type { Endpoint } from '@/services/ant-design-pro/api';
import { mutationHeaders } from '@/services/axivow/mutations';
import type {
  DepartmentPathNode,
  EndpointOwner,
} from '@/services/axivow/departments';
import type {
  DiscoveryScope,
  EndpointAsset,
} from '@/pages/endpoints/service';

/**
 * Console aggregation endpoints from `api/openapi/axivow.yaml`:
 * endpoint inventory summaries, organization stats and product summaries.
 * They exist so list pages do not load every endpoint's inventory client-side.
 */

export type EndpointInventorySummary = {
  endpoint_id: string;
  assets: EndpointAsset[];
  coverage: EndpointAsset[];
  scopes: DiscoveryScope[];
};

export type InventoryStats = {
  endpoints: number;
  status_counts: Record<string, number>;
  agent_products: string[];
  unattributed: number;
  components: Record<string, number>;
  component_total: number;
  model_total: number;
  model_relay: number;
  model_classes: Record<string, number>;
};

export type ProductSummary = {
  agent_product: string;
  endpoint_count: number;
  asset_count: number;
  coverage_count: number;
  versions: string[];
  components: Record<string, number>;
  install_surfaces: Record<string, number>;
  install_unreadable: number;
  model_total: number;
  model_relay: number;
  model_classes: Record<string, number>;
  risk_asset_ids: string[];
  risk_ids_truncated: boolean;
};

export async function listEndpointInventorySummaries(
  endpointIds: string[],
): Promise<EndpointInventorySummary[]> {
  if (endpointIds.length === 0) return [];
  const response = await request<{ items: EndpointInventorySummary[] }>(
    '/api/v1/endpoints/inventory-summary',
    {
      method: 'GET',
      params: { endpoint_ids: endpointIds.join(',') },
    },
  );
  return response.items ?? [];
}

export type EndpointListParams = {
  cursor?: string | null;
  limit?: number;
  q?: string;
  os?: string;
  status?: string;
  agent_product?: string;
  department_id?: string;
  include_descendants?: boolean;
  unassigned?: boolean;
};

/** 终端上的部门引用；未归属时为 null。 */
export type EndpointDepartmentRef = {
  id: string;
  name: string;
  path: DepartmentPathNode[];
};

/** 端点最近一次平台发起的升级动作（含 Agent 回报的阶段进度）。 */
export type EndpointUpgrade = {
  action_id: string;
  target_version: string;
  status: string;
  stage?: string | null;
  outcome?: string | null;
  reason?: string | null;
  updated_at?: string | null;
};

/** 列表行：端点基础字段 + 升级目标版本 + 组织归属。 */
export type EndpointRow = Endpoint & {
  target_agent_version?: string | null;
  upgrade?: EndpointUpgrade | null;
  department?: EndpointDepartmentRef | null;
  owner?: EndpointOwner | null;
};

export async function listEndpointsPage(
  params: EndpointListParams,
): Promise<{
  items: EndpointRow[];
  next_cursor: string | null;
  total: number;
}> {
  return request('/api/v1/endpoints', {
    method: 'GET',
    params: { ...params, cursor: params.cursor ?? undefined },
  });
}

export async function getInventoryStats(): Promise<InventoryStats> {
  return request<InventoryStats>('/api/v1/inventory/stats', { method: 'GET' });
}

export async function listProductsPage(params: {
  cursor?: string | null;
  limit?: number;
  q?: string;
  endpoint_id?: string;
}): Promise<{
  items: ProductSummary[];
  next_cursor: string | null;
  total: number;
}> {
  return request('/api/v1/inventory/products', {
    method: 'GET',
    params: { ...params, cursor: params.cursor ?? undefined },
  });
}

export async function listUnattributedAssetsPage(params: {
  cursor?: string | null;
  limit?: number;
}): Promise<{
  items: EndpointAsset[];
  next_cursor: string | null;
}> {
  return request('/api/v1/inventory/unattributed', {
    method: 'GET',
    params: { ...params, cursor: params.cursor ?? undefined },
  });
}

/**
 * 永久删除已撤销或已卸载的终端。仍在线/离线的在册终端会被服务端拒绝
 * （409 endpoint_not_deletable），必须先撤销或卸载。删除会级联清理该终端的
 * 资产、会话与运行时事件；审计与响应动作历史保留。
 */
export async function deleteEndpoint(id: string, reason?: string) {
  await request<void>(`/api/v1/endpoints/${id}`, {
    method: 'DELETE',
    data: reason ? { reason } : {},
    headers: await mutationHeaders(),
  });
}
