import { request } from '@umijs/max';

import { mutationHeaders } from '@/services/axivow/mutations';

export type EgressRule = {
  id: string;
  action: string;
  hosts: string[];
  ports: number[];
  address_classes?: string[];
  products?: string[];
  /** Installation IDs; empty means every endpoint in the organization. */
  endpoints?: string[];
  processes?: string[];
  reason?: string;
};

export type EgressEnforcement = {
  config: string;
  dns: string;
  ip_rules: string;
  proxy: string;
  fail_mode: string;
};

export type EgressPolicyDoc = {
  revision: string;
  default_action: string;
  unknown_class_action: string;
  /** Optional endpoint-side interception message; empty uses the built-in text. */
  notice?: { blocked?: string };
  rules: EgressRule[];
  enforcement: EgressEnforcement;
};

export type EgressPublishedPolicy = {
  revision: number;
  hash: string;
  status: string;
  mode: string;
  /** When this revision was published; older terminal evidence predates it. */
  published_at: string;
  policy: EgressPolicyDoc;
  yaml: string;
};

/**
 * Live terminals grouped by their reported `policy:egress:v1` capability.
 * Only `supported` terminals receive the egress section; every other state is
 * withheld at delivery time.
 */
export type EgressDeliveryReadiness = {
  total: number;
  supported: number;
  pending_review: number;
  unsupported: number;
};

export type EgressPolicyResponse = {
  policy_id?: string;
  policy_name: string;
  revision: number;
  hash?: string;
  status: string;
  mode: string;
  /** Latest organization revision; may be an unpublished draft. */
  policy: EgressPolicyDoc;
  /** Revision agents currently receive; 0 means never published. */
  published_revision: number;
  /** Document behind published_revision, omitted when never published. */
  published?: EgressPublishedPolicy;
  /** Omitted when the endpoint store cannot aggregate capabilities. */
  delivery_readiness?: EgressDeliveryReadiness;
  yaml: string;
};

export type EgressSaveResponse = {
  policy_id: string;
  revision: number;
  hash: string;
  yaml: string;
};

export async function getEgressPolicy() {
  return request<EgressPolicyResponse>('/api/v1/egress-policy', {
    method: 'GET',
  });
}

export async function saveEgressPolicy(
  yaml: string,
  expectedRevision?: number,
) {
  return request<EgressSaveResponse>('/api/v1/egress-policy', {
    method: 'PUT',
    data: { yaml, expected_revision: expectedRevision },
    headers: await mutationHeaders(),
  });
}

export async function saveEgressPolicyDocument(
  policy: EgressPolicyDoc,
  expectedRevision?: number,
) {
  return request<EgressSaveResponse>('/api/v1/egress-policy', {
    method: 'PUT',
    data: { policy, expected_revision: expectedRevision },
    headers: await mutationHeaders(),
  });
}

export type EgressLayerSummary = {
  layer: string;
  applied: number;
  partial: number;
  failed: number;
  unsupported: number;
};

export type ModelAddressEgress = {
  endpoint_count: number;
  blocked: number;
  unenforced: number;
  observe: number;
  allowed: number;
  withheld: number;
  expectation: string;
  applied_layers: string[];
  observed_state: string;
  observed_at?: string;
};

export type ModelAddressEntry = {
  address: string;
  host: string;
  port: number;
  address_class: string;
  products: string[];
  models: string[];
  model_count: number;
  egress?: ModelAddressEgress;
};

export type ModelAddressList = {
  items: ModelAddressEntry[];
  total: number;
  page: number;
  limit: number;
  scanned_models: number;
  truncated: boolean;
};

/** One terminal's latest egress row for one URL under a host:port authority. */
export type ModelAddressEndpointEvidence = {
  endpoint_id: string;
  endpoint_hostname: string;
  endpoint_os: string;
  endpoint_status: string;
  installation_id: string;
  agent_version: string;
  last_seen_at?: string;
  /** Policy bundle version the endpoint last acknowledged (no -eg- = no egress section). */
  endpoint_policy_version?: string;
  /** Reported policy:egress:v1 state; empty when never reported. */
  egress_capability_state?: string;
  egress_capability_reason?: string;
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
  enforcement: Array<{ layer: string; state: string; reason?: string }>;
  observed: {
    state?: string;
    evidence_source?: string;
    at_unix_nano?: number;
  };
  drift?: string[];
  snapshot_seq: number;
  observed_at: string;
};

export type ModelAddressEvidence = {
  host: string;
  port: number;
  page: number;
  limit: number;
  /** Distinct terminals across every page, not the current page size. */
  endpoint_count: number;
  /** Raw egress rows before per-terminal deduplication. */
  row_count: number;
  delivery: {
    delivered: number;
    withheld: number;
    not_applicable: number;
    unknown: number;
  };
  execution: {
    blocked: number;
    unenforced: number;
    observe: number;
    allowed: number;
    no_evidence: number;
  };
  policy_versions: Array<{ version: string; count: number }>;
  items: ModelAddressEndpointEvidence[];
};

export async function listModelAddresses(
  params: { page?: number; limit?: number; query?: string } = {},
) {
  return request<ModelAddressList>('/api/v1/model-endpoints/addresses', {
    method: 'GET',
    params: {
      page: params.page ?? 1,
      limit: params.limit ?? 20,
      query: params.query || undefined,
    },
  });
}

export async function listModelAddressEvidence(
  host: string,
  port: number,
  params: { page?: number; limit?: number } = {},
) {
  return request<ModelAddressEvidence>(
    '/api/v1/model-endpoints/addresses/evidence',
    {
      method: 'GET',
      params: {
        host,
        port,
        page: params.page ?? 1,
        limit: params.limit ?? 20,
      },
    },
  );
}

export type EgressSummary = {
  blocked: number;
  allowed: number;
  observe_only: number;
  unenforced: number;
  withheld: number;
  by_layer: EgressLayerSummary[];
};

export async function getEgressSummary() {
  return request<EgressSummary>('/api/v1/model-endpoints/egress-summary', {
    method: 'GET',
  });
}

export async function validateEgressPolicy(yaml: string) {
  return request<{
    valid: boolean;
    has_block: boolean;
    yaml: string;
    policy: EgressPolicyDoc;
  }>('/api/v1/egress-policy/validate', {
    method: 'POST',
    data: { yaml },
    headers: await mutationHeaders(),
  });
}

export async function validateEgressPolicyDocument(policy: EgressPolicyDoc) {
  return request<{
    valid: boolean;
    has_block: boolean;
    yaml: string;
    policy: EgressPolicyDoc;
  }>('/api/v1/egress-policy/validate', {
    method: 'POST',
    data: { policy },
    headers: await mutationHeaders(),
  });
}

export async function publishEgressPolicy(
  revision: number,
  mode: 'observe' | 'block',
) {
  return request('/api/v1/egress-policy/publish', {
    method: 'POST',
    data: { revision, mode },
    headers: await mutationHeaders(),
  });
}

export async function rollbackEgressPolicy(
  toRevision: number,
  mode: 'observe' | 'block',
) {
  return request('/api/v1/egress-policy/rollback', {
    method: 'POST',
    data: { to_revision: toRevision, mode },
    headers: await mutationHeaders(),
  });
}

/** One model identity, used to resolve an address to its terminals. */
export type ModelUsageItem = {
  key: string;
  name: string;
  kind: 'model' | 'endpoint' | 'provider';
  metadata?: Record<string, unknown>;
  endpoint_count: number;
  products: Array<{ agent_product: string; endpoint_count: number }>;
};

export type ModelUsagePage = {
  items: ModelUsageItem[];
  page: number;
  limit: number;
};

export type ModelObservationEgress = {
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
  enforcement: Array<{ layer: string; state: string; reason?: string }>;
  observed: {
    state?: string;
    evidence_source?: string;
    at_unix_nano?: number;
  };
  drift?: string[];
  snapshot_seq: number;
  observed_at: string;
};

/** One terminal's observation of a model identity, with its latest egress row. */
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
  address_class: string;
  egress?: ModelObservationEgress;
  first_seen_at: string;
  last_seen_at: string;
};

export type ModelUsageObservationPage = {
  items: ModelUsageObservation[];
  total: number;
  page: number;
  limit: number;
};

export async function listModelUsage(
  params: { query?: string; page?: number; limit?: number } = {},
) {
  return request<ModelUsagePage>('/api/v1/model-endpoints', {
    method: 'GET',
    params: {
      query: params.query || undefined,
      page: params.page ?? 1,
      limit: params.limit ?? 20,
    },
  });
}

export async function listModelUsageObservations(
  key: string,
  params: { query?: string; page?: number; limit?: number } = {},
) {
  return request<ModelUsageObservationPage>(
    `/api/v1/model-endpoints/${encodeURIComponent(key)}/endpoints`,
    {
      method: 'GET',
      params: {
        query: params.query || undefined,
        page: params.page ?? 1,
        limit: params.limit ?? 50,
      },
    },
  );
}
