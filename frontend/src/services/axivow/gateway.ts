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

export async function listKeys(): Promise<{ items: GatewayKey[] }> {
  return request('/api/v1/gateway/keys');
}

export async function disableKey(keyID: string): Promise<void> {
  return request(`/api/v1/gateway/keys/${encodeURIComponent(keyID)}/disable`, {
    method: 'POST',
  });
}

export async function listAudit(): Promise<{ items: GatewayAudit[] }> {
  return request('/api/v1/gateway/audit');
}

export async function listTraces(): Promise<{ items: any[] }> {
  return request('/api/v1/gateway/traces');
}

export async function getUsage(): Promise<{
  requests: number;
  tokens: number;
  ttft_ms: number;
  blocked: number;
}> {
  return request('/api/v1/gateway/usage');
}
