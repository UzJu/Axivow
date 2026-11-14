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
  rules: EgressRule[];
  enforcement: EgressEnforcement;
};

export type EgressPolicyResponse = {
  policy_id?: string;
  policy_name: string;
  revision: number;
  hash?: string;
  status: string;
  mode: string;
  policy: EgressPolicyDoc;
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
