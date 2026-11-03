import { request } from '@umijs/max';

export type GatewayKey = {
  key_id: string;
  tenant_id?: string;
  app_id?: string;
  allowed_models?: string[];
  disabled?: boolean;
  expires_at?: string;
};

export type GatewayAudit = {
  event_id: string;
  occurred_at: string;
  app_id?: string;
  model?: string;
  decision?: string;
  http_status?: number;
  latency_ms?: number;
};

export type GatewayTrace = {
  id: string;
  session_id?: string;
  app_id?: string;
  model?: string;
  status?: string;
  started_at: string;
  latency_ms?: number;
  ttft_ms?: number;
  input_tokens?: number;
  output_tokens?: number;
  spans?: { name: string; start_ms: number; duration_ms: number; status: string }[];
};

export async function listKeys(): Promise<{ items: GatewayKey[] }> {
  return request('/api/v1/gateway/keys');
}

export async function createKey(body: {
  tenant_id?: string;
  app_id: string;
  models?: string[];
  ttl_seconds?: number;
}): Promise<{ key: GatewayKey; secret: string }> {
  return request('/api/v1/gateway/keys', { method: 'POST', data: body });
}

export async function disableKey(keyID: string): Promise<void> {
  return request(`/api/v1/gateway/keys/${encodeURIComponent(keyID)}/disable`, {
    method: 'POST',
  });
}

export async function listAudit(): Promise<{ items: GatewayAudit[] }> {
  return request('/api/v1/gateway/audit');
}

export async function listTraces(params?: {
  from?: string;
  to?: string;
  app?: string;
  model?: string;
  limit?: number;
}): Promise<{ items: GatewayTrace[] }> {
  return request('/api/v1/gateway/traces', { params });
}

export async function getUsage(): Promise<{
  requests: number;
  tokens: number;
  ttft_ms: number;
  blocked: number;
}> {
  return request('/api/v1/gateway/usage');
}
