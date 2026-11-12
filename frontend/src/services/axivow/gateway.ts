import { request } from '@umijs/max';

export type GatewayKey = {
  key_id: string;
  tenant_id?: string;
  app_id?: string;
  name?: string;
  group?: string;
  allowed_models?: string[];
  disabled?: boolean;
  expires_at?: string;
};

export type GatewayFindingSummary = {
  rule_id?: string;
  detector?: string;
  field_path?: string;
  action?: string;
  count?: number;
};

export type GatewayAudit = {
  event_id: string;
  request_id?: string;
  occurred_at: string;
  app_id?: string;
  model?: string;
  decision?: string;
  protocol?: string;
  http_status?: number;
  latency_ms?: number;
  ttft_ms?: number;
  stream?: boolean;
  findings?: GatewayFindingSummary[];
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
  findings?: {
    rule_id: string;
    detector: string;
    action: string;
    field_path?: string;
    count: number;
  }[];
};

export type GatewayTraceContent = { request?: string; response?: string };

export type GatewayRequestLog = {
  request?: string;
  response?: string;
  truncated?: boolean;
};

export async function listKeys(): Promise<{ items: GatewayKey[] }> {
  return request('/api/v1/gateway/keys');
}

export async function createKey(body: {
  tenant_id?: string;
  app_id: string;
  name?: string;
  group?: string;
  models?: string[];
  ttl_seconds?: number;
}): Promise<{ key: GatewayKey; secret: string; published?: boolean }> {
  return request('/api/v1/gateway/keys', { method: 'POST', data: body });
}

export async function disableKey(
  keyID: string,
): Promise<{ published?: boolean }> {
  return request(`/api/v1/gateway/keys/${encodeURIComponent(keyID)}/disable`, {
    method: 'POST',
  });
}

export async function listAudit(params?: {
  q?: string;
  decision?: string;
  from?: string;
  to?: string;
  limit?: number;
  offset?: number;
}): Promise<{ items: GatewayAudit[]; has_more?: boolean }> {
  return request('/api/v1/gateway/audit', { params });
}

export type GatewayProvider = {
  id: string;
  base_url: string;
  auth_header?: string;
  credential_ref?: string;
};

export type GatewayRoute = {
  hosts: string[];
  paths: string[];
  protocol?: string;
  provider: string;
  streaming_profile?: string;
  auth_mode?: 'virtual' | 'passthrough';
};

export async function listProviders(): Promise<{ items: GatewayProvider[] }> {
  return request('/api/v1/gateway/providers');
}

export async function replaceRoutes(items: GatewayRoute[]): Promise<{ items: GatewayRoute[] }> {
  return request('/api/v1/gateway/routes', { method: 'PUT', data: { items } });
}

export async function replaceProviders(
  items: GatewayProvider[],
): Promise<{ items: GatewayProvider[] }> {
  return request('/api/v1/gateway/providers', { method: 'PUT', data: { items } });
}

export async function getCredentialStatus(
  providerID: string,
): Promise<{ configured: boolean }> {
  return request(`/api/v1/gateway/credentials/${encodeURIComponent(providerID)}`);
}

export async function putCredential(providerID: string, credential: string): Promise<void> {
  return request(`/api/v1/gateway/credentials/${encodeURIComponent(providerID)}`, {
    method: 'PUT',
    data: { credential },
  });
}

export type GatewaySeriesPoint = {
  bucket: string;
  requests: number;
  blocked: number;
  tokens: number;
  ttft_ms: number;
};

export type GatewayModelUsage = { model: string; requests: number; tokens: number };

export type GatewayPolicyStatus = {
  version: string;
  published_at: string | null;
  dirty: boolean;
};

export async function publishPolicy(): Promise<{
  revision: number;
  version: string;
  signature: string;
}> {
  return request('/api/v1/gateway/policy/publish', { method: 'POST' });
}

export async function getPolicyStatus(): Promise<GatewayPolicyStatus> {
  return request('/api/v1/gateway/policy/status');
}

export async function getTraceContent(id: string): Promise<GatewayTraceContent | null> {
  try {
    return await request(`/api/v1/gateway/traces/${encodeURIComponent(id)}/content`);
  } catch {
    return null;
  }
}

/** 读取原始请求/响应；403 等错误交给调用方区分展示，不在此吞掉。 */
export async function getRequestLog(id: string): Promise<GatewayRequestLog> {
  return request(`/api/v1/gateway/request-logs/${encodeURIComponent(id)}`, {
    skipErrorHandler: true,
  });
}

export async function getUsageSeries(params?: {
  from?: string;
}): Promise<{ items: GatewaySeriesPoint[] }> {
  return request('/api/v1/gateway/usage/series', { params });
}

export async function getUsageModels(params?: {
  from?: string;
}): Promise<{ items: GatewayModelUsage[] }> {
  return request('/api/v1/gateway/usage/models', { params });
}

export async function listTraces(params?: {
  q?: string;
  status?: 'blocked' | 'error';
  from?: string;
  to?: string;
  app?: string;
  model?: string;
  limit?: number;
  offset?: number;
  cursor?: string;
}): Promise<{
  items: GatewayTrace[];
  next_cursor?: string | null;
  has_more?: boolean;
}> {
  return request('/api/v1/gateway/traces', { params });
}

export type GatewayUsageHealth = {
  requests: number;
  success_rate: number;
  p50_ms: number;
  p95_ms: number;
  p99_ms: number;
  latency: {
    inspect_avg_ms: number;
    upstream_avg_ms: number;
    stream_avg_ms: number;
  };
  coverage: {
    inspected: number;
    unchecked: number;
    parse_failed: number;
    skipped_large: number;
  };
  pipeline: {
    blocked: number;
    errors: number;
  };
};

export async function getUsageHealth(params?: {
  from?: string;
}): Promise<GatewayUsageHealth> {
  return request('/api/v1/gateway/usage/health', { params });
}

export async function getUsage(params?: {
  from?: string;
}): Promise<{
  requests: number;
  tokens: number;
  ttft_ms: number;
  blocked: number;
}> {
  return request('/api/v1/gateway/usage', { params });
}
