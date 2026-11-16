import { request } from '@umijs/max';
import type {
  EndpointAddressClass,
  EndpointClassCount,
} from '@/components/AIInventory/address-class';

export type { EndpointAddressClass, EndpointClassCount };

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
  /** Primary address class; mixed when the identity uses several classes. */
  address_class: EndpointAddressClass;
  /** Distinct-address counts per class, most concerning first. */
  address_classes: EndpointClassCount[];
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
  /** Class of this observation's own endpoint or base_url evidence. */
  address_class: EndpointAddressClass;
  /** Latest model-egress state for this address. Absent means no evidence. */
  egress?: ModelEgressState;
  first_seen_at: string;
  last_seen_at: string;
};

export type EgressLayerResult = {
  layer: string;
  state: string;
  reason?: string;
};

export type ModelEgressState = {
  endpoint_id: string;
  agent_product: string;
  address_key: string;
  host: string;
  port: number;
  policy_version: string;
  policy_revision: string;
  policy_source: string;
  delivery_state: string;
  expectation: string;
  effective_action: string;
  enforcement: EgressLayerResult[];
  observed: {
    state?: string;
    evidence_source?: string;
    at_unix_nano?: number;
  };
  drift?: string[];
  snapshot_seq: number;
  observed_at: string;
};

export type ModelUsageQuery = {
  query?: string;
  agent_product?: string;
  endpoint_id?: string;
  address_class?: EndpointAddressClass;
  /** Opaque key token from a list row; restores a deep-linked detail drawer. */
  key?: string;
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
