import { request } from '@umijs/max';
import type { EndpointOwner } from '@/services/ant-design-pro/api';

export type McpServerRow = {
  asset_id: string;
  name: string;
  transport: string;
  target: string;
  endpoint_count: number;
  product_count: number;
  products: string[];
  coverage_count: number;
  observed: boolean;
  approved: boolean;
  updated_at: string;
};

export type McpProductFacet = {
  agent_product: string;
  count: number;
};

export type McpSummary = {
  servers: number;
  endpoints: number;
  products: number;
  coverage: number;
  product_breakdown: McpProductFacet[];
};

export type McpUsageRow = {
  endpoint_id: string;
  hostname: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  endpoint_status: string;
  agent_product: string;
  source_scope: string;
  source_path: string;
  permission_state: string;
  state: string;
  last_seen_at: string;
};

export type McpListResponse = {
  items: McpServerRow[];
  total: number;
  limit: number;
  offset: number;
  summary: McpSummary;
};

export type McpUsageResponse = {
  items: McpUsageRow[];
  total: number;
  limit: number;
  offset: number;
};

export type McpListParams = {
  q?: string;
  agent_product?: string;
  endpoint_hostname?: string;
  asset_id?: string;
  limit?: number;
  offset?: number;
};

/** Server-side aggregation: one row per MCP Server, safe for large estates. */
export async function loadMcpServers(params: McpListParams) {
  return request<McpListResponse>('/api/v1/mcp-servers', {
    method: 'GET',
    params,
  });
}

export async function loadMcpUsage(
  assetId: string,
  params: { q?: string; limit?: number; offset?: number },
) {
  return request<McpUsageResponse>(`/api/v1/mcp-servers/${assetId}/usage`, {
    method: 'GET',
    params,
  });
}
