import { request } from '@umijs/max';
import type { Endpoint } from '@/services/ant-design-pro/api';
import type { AssetRiskSummary } from '@/services/axivow/asset-risk';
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
  /** Attach each row's inventory projection in the same response. */
  include_inventory?: boolean;
  /** Attach each row's permission-filtered risk summaries in the same response. */
  include_risk?: boolean;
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

/** 列表行内嵌的清单投影；只在 include_inventory 时返回。 */
export type EndpointRowInventory = {
  assets: EndpointAsset[];
  coverage: EndpointAsset[];
  scopes: DiscoveryScope[];
};

/** 列表行：端点基础字段 + 升级目标版本 + 组织归属 + 可选的清单/风险投影。 */
export type EndpointRow = Endpoint & {
  target_agent_version?: string | null;
  upgrade?: EndpointUpgrade | null;
  department?: EndpointDepartmentRef | null;
  owner?: EndpointOwner | null;
  /** include_inventory=true 时由列表响应内嵌，避免逐列二次请求。 */
  inventory?: EndpointRowInventory;
  /** include_risk=true 时返回该行 Skill/MCP 资产的风险摘要。 */
  risk?: AssetRiskSummary[];
};

/** 列表响应的聚合状态；失败或无权不得渲染成“无数据”。 */
export type EndpointListMeta = {
  inventoryError: string;
  riskError: string;
  riskDenied: boolean;
};

export async function listEndpointsPage(params: EndpointListParams): Promise<{
  items: EndpointRow[];
  next_cursor: string | null;
  total: number;
  meta: EndpointListMeta;
}> {
  const response = await request<{
    items: EndpointRow[];
    next_cursor: string | null;
    total: number;
    inventory_error?: string;
    risk_error?: string;
    risk_denied?: boolean;
  }>('/api/v1/endpoints', {
    method: 'GET',
    params: { ...params, cursor: params.cursor ?? undefined },
  });
  return {
    items: response.items ?? [],
    next_cursor: response.next_cursor ?? null,
    total: response.total,
    meta: {
      inventoryError: response.inventory_error ?? '',
      riskError: response.risk_error ?? '',
      riskDenied: Boolean(response.risk_denied),
    },
  };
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
