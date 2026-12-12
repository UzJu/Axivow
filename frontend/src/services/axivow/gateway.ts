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
  tenant_id?: string;
  app_id?: string;
  key_id?: string;
  route_id?: string;
  provider?: string;
  model?: string;
  decision?: string;
  action?: string;
  matched_rule_ids?: string[];
  protocol?: string;
  http_status?: number;
  latency_ms?: number;
  ttft_ms?: number;
  stream?: boolean;
  findings?: GatewayFindingSummary[];
  actor_type?: string;
  actor_id?: string;
  actor_name?: string;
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

export type GatewayKeyStatus = 'enabled' | 'disabled' | 'expired';

export type GatewayKeyListParams = {
  page?: number;
  page_size?: number;
  q?: string;
  group?: string;
  status?: GatewayKeyStatus;
};

export type GatewayKeyPage = {
  items: GatewayKey[];
  total?: number;
  page?: number;
  page_size?: number;
};

/** 服务端分页与筛选（q/group/status）；page_size 默认 20、上限 200。 */
export async function listKeys(
  params?: GatewayKeyListParams,
): Promise<GatewayKeyPage> {
  return request('/api/v1/gateway/keys', { params });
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

export type GatewayAuditKindCounts = {
  request: number;
  body_read: number;
  management: number;
  other: number;
};

export async function listAudit(params?: {
  q?: string;
  route_id?: string;
  decision?: string;
  kind?: string;
  http_status?: string;
  from?: string;
  to?: string;
  limit?: number;
  offset?: number;
}): Promise<{
  items: GatewayAudit[];
  has_more?: boolean;
  total?: number;
  kind_counts?: Partial<GatewayAuditKindCounts>;
}> {
  return request('/api/v1/gateway/audit', { params });
}

/**
 * 导出当前审计筛选范围（CSV，后端上限 10000 行）。与列表使用同一组筛选
 * 参数，不受分页影响；截断状态通过响应头返回。
 */
export async function exportGatewayAudit(params?: {
  q?: string;
  route_id?: string;
  decision?: string;
  kind?: string;
  http_status?: string;
  from?: string;
  to?: string;
}): Promise<{ blob: Blob; truncated: boolean }> {
  const res = await request<Blob>('/api/v1/gateway/audit/export', {
    params,
    responseType: 'blob',
    getResponse: true,
  });
  return {
    blob: res.data,
    truncated: String(res.headers['x-axivow-export-truncated']) === 'true',
  };
}

/** 按权威 Request ID 列出关联审计事件（请求自身、正文读取与派生事件）。 */
export async function listRelatedEvents(
  requestID: string,
  params?: { limit?: number; offset?: number },
): Promise<{ items: GatewayAudit[]; has_more?: boolean; total?: number }> {
  return request(
    `/api/v1/gateway/requests/${encodeURIComponent(requestID)}/events`,
    { params },
  );
}

export type GatewayRequestLogMetadata = {
  request_id: string;
  state: 'available' | 'expired' | 'not_captured' | 'not_found';
  retention_days: number;
  readable: boolean;
};

/** 正文可用性元数据：不返回正文，也不产生正文读取审计。 */
export async function getRequestLogMetadata(
  id: string,
): Promise<GatewayRequestLogMetadata> {
  return request(
    `/api/v1/gateway/request-logs/${encodeURIComponent(id)}/metadata`,
  );
}

export type GatewayProvider = {
  id: string;
  base_url: string;
  auth_header?: string;
  credential_ref?: string;
};

export type GatewayRoute = {
  id?: string;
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

export async function listRoutes(): Promise<{ items: GatewayRoute[] }> {
  return request('/api/v1/gateway/routes');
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
  input_tokens: number;
  output_tokens: number;
  ttft_ms: number;
};

export type GatewayModelUsage = {
  model: string;
  requests: number;
  tokens: number;
  input_tokens: number;
  output_tokens: number;
};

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

export async function getUsageSeries(
  params?: { from?: string } & GatewayUsageFilter,
): Promise<{ items: GatewaySeriesPoint[] }> {
  return request('/api/v1/gateway/usage/series', { params });
}

export async function getUsageModels(
  params?: { from?: string } & GatewayUsageFilter,
): Promise<{ items: GatewayModelUsage[] }> {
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
  ttft_ms: number;
  ttft_samples: number;
  latency: {
    inspect_avg_ms: number;
    upstream_avg_ms: number;
    stream_avg_ms: number;
  };
  coverage: {
    inspected: number;
    unchecked: number;
    hit: number;
    no_hit: number;
    parse_failed: number;
    skipped_large: number;
  };
  pipeline: {
    blocked: number;
    errors: number;
  };
  heartbeat?: {
    instances: number;
    last_reported_at?: string | null;
  } | null;
};

export type GatewayUsageFilter = {
  app_id?: string;
  model?: string;
  key_id?: string;
  provider?: string;
};

export async function getUsageHealth(
  params?: { from?: string } & GatewayUsageFilter,
): Promise<GatewayUsageHealth> {
  return request('/api/v1/gateway/usage/health', { params });
}

export async function getUsage(
  params?: { from?: string } & GatewayUsageFilter,
): Promise<{
  requests: number;
  tokens: number;
  input_tokens: number;
  output_tokens: number;
  ttft_ms: number;
  ttft_samples: number;
  blocked: number;
}> {
  return request('/api/v1/gateway/usage', { params });
}
