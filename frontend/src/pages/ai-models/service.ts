import { request } from '@umijs/max';

/** One AI Agent product's share of a model identity's usage. */
export type ModelUsageProduct = {
  agent_product: string;
  endpoint_count: number;
  asset_count: number;
};

/**
 * One model identity aggregated by the backend across every terminal that
 * reported it. Counts replace per-terminal enumeration so thousands of
 * terminals stay a few rows.
 */
export type ModelUsageItem = {
  key: string;
  name: string;
  /** model = declared model; endpoint = bare address/env; provider = config without a declaration. */
  kind: 'model' | 'endpoint' | 'provider';
  metadata?: Record<string, unknown>;
  asset_count: number;
  endpoint_count: number;
  approved_count: number;
  coverage_count: number;
  first_seen_at?: string;
  last_seen_at?: string;
  products: ModelUsageProduct[];
};

export type ModelUsageSummary = {
  model_count: number;
  endpoint_count: number;
  product_count: number;
  pending_assets: number;
  coverage_count: number;
};

export type ModelUsagePage = {
  items: ModelUsageItem[];
  page: number;
  limit: number;
  summary: ModelUsageSummary;
};

export type ModelUsageObservation = {
  endpoint_id: string;
  endpoint_hostname: string;
  endpoint_os: string;
  endpoint_status: string;
  agent_product: string;
  source_scope: string;
  source_key: string;
  source_path: string;
  permission_state: string;
  state: string;
  metadata?: Record<string, unknown>;
  first_seen_at: string;
  last_seen_at: string;
};

export type ModelUsageQuery = {
  query?: string;
  agent_product?: string;
  endpoint_id?: string;
  page?: number;
  limit?: number;
};

export type ModelUsageObservationPage = {
  items: ModelUsageObservation[];
  total: number;
  page: number;
  limit: number;
};

export async function listModelUsage(params: ModelUsageQuery = {}) {
  return request<ModelUsagePage>('/api/v1/model-endpoints', {
    method: 'GET',
    params: { ...params, page: params.page ?? 1, limit: params.limit ?? 20 },
  });
}

export async function listModelUsageObservations(
  key: string,
  params: {
    agent_product?: string;
    query?: string;
    page?: number;
    limit?: number;
  } = {},
) {
  return request<ModelUsageObservationPage>(
    `/api/v1/model-endpoints/${encodeURIComponent(key)}/endpoints`,
    {
      method: 'GET',
      params: { ...params, page: params.page ?? 1, limit: params.limit ?? 20 },
    },
  );
}
