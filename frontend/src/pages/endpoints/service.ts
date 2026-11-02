import { request } from '@umijs/max';
import type { Endpoint, Finding } from '@/services/ant-design-pro/api';

export type EndpointAsset = {
  asset_id: string;
  asset_type: string;
  name: string;
  source_scope: string;
  source_key: string;
  source_path: string;
  permission_state: string;
  state: string;
  metadata?: Record<string, unknown>;
  // Set by the backend for model_endpoint assets: who operates the reported
  // endpoint address (official, aggregator, self_hosted, relay, ...).
  address_class?: string;
  // Logical model identity; a model declaration and its provider
  // configuration share one identity so they count once.
  model_identity?: string;
  version?: string;
  content_hash?: string;
  // Newer backends expose the adapter envelope at the top level. Older
  // payloads only carry metadata.agent_product, so both stay optional and the
  // UI must fall back to metadata when these are absent.
  agent_product?: string;
  product_version?: string;
  adapter_version?: string;
};

export type ProbeEvent = {
  event_id: string;
  sequence: number;
  agent_product: string;
  surface: string;
  native_event_name: string;
  normalized_fields?: Record<string, unknown>;
  observed_at: string;
};

/** Per-product inventory summary returned by the endpoint inventory API. */
export type InventoryProduct = {
  agent_product: string;
  product_version?: string;
  adapter_version?: string;
  asset_count?: number;
  coverage_count?: number;
};

/** One scanned root (user home or project) reported by the Agent. */
export type DiscoveryScope = {
  agent_product: string;
  scope_key: string;
  kind: string;
  path: string;
  complete: boolean;
  asset_count: number;
  reason: string;
  observed_at: string;
};

export type EndpointInventory = {
  endpoint: Endpoint;
  // Successfully identified assets on the host. Coverage gaps (not_found,
  // unsupported, permission_denied, removed) are reported separately and never
  // count as assets.
  assets: EndpointAsset[];
  coverage: EndpointAsset[];
  probes: ProbeEvent[];
  // Optional until every backend version returns the product summary; the UI
  // derives products from assets + coverage when it is missing.
  products?: InventoryProduct[];
  // Roots the Agent actually scanned, including ones that produced no assets.
  discovery_scopes?: DiscoveryScope[];
};

export async function getEndpointInventory(id: string) {
  return request<EndpointInventory>(`/api/v1/endpoints/${id}/inventory`, {
    method: 'GET',
  });
}

/** Findings belonging to assets currently observed on this endpoint. */
export async function listEndpointFindings(endpointId: string, limit = 200) {
  return request<{ items: Finding[]; next_cursor?: string | null }>(
    `/api/v1/findings?endpoint_id=${encodeURIComponent(endpointId)}&limit=${limit}`,
    { method: 'GET' },
  );
}
