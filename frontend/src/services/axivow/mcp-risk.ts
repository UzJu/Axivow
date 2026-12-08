import { request } from '@umijs/max';

export type McpRiskSeverity = 'high' | 'medium' | 'low' | 'info';
export type McpRiskLevel = McpRiskSeverity | 'none';
export type McpToolInventoryState = 'observed' | 'not_observed';

export type McpRiskTool = {
  asset_id: string;
  name: string;
  scope: string;
  endpoint_count: number;
};

export type McpRiskFinding = {
  rule_id: string;
  title: string;
  severity: McpRiskSeverity;
  tool?: string;
  scope?: string;
  evidence: Record<string, string>;
  rationale: string;
  limitations: string;
};

export type McpServerRisk = {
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
  tool_inventory: McpToolInventoryState;
  tool_count: number;
  tools?: McpRiskTool[];
  risk_level: McpRiskLevel;
  finding_count: number;
  findings: McpRiskFinding[];
  limitations: string[];
  assessed_at: string;
};

export type McpRiskListResponse = {
  items: McpServerRisk[];
  total: number;
  limit: number;
  offset: number;
};

export type McpRiskListParams = {
  q?: string;
  agent_product?: string;
  endpoint_id?: string;
  endpoint_hostname?: string;
  limit?: number;
  offset?: number;
};

/** Configuration/catalogue risk check; not a code-level static scan. */
export async function loadMcpServerRisks(params: McpRiskListParams) {
  return request<McpRiskListResponse>('/api/v1/mcp-servers/risk', {
    method: 'GET',
    params,
  });
}

export async function loadMcpServerRisk(assetId: string) {
  return request<McpServerRisk>(
    `/api/v1/mcp-servers/${encodeURIComponent(assetId)}/risk`,
    { method: 'GET' },
  );
}
