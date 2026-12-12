import { request } from '@umijs/max';
import { mutationHeaders } from '@/services/axivow/mutations';
export type Provider = {
  id: string;
  name?: string;
  protocol: 'openai_compatible' | 'anthropic';
  base_url: string;
  secret_file: string;
  allowed_private_cidrs?: string[];
  credential_configured?: boolean;
  credential_updated_at?: string;
};
export type ModelProfile = {
  id: string;
  name?: string;
  provider: string;
  model: string;
  /** text（默认）用于生成；embedding 用于 /embeddings。 */
  kind?: 'text' | 'embedding';
  timeout_seconds: number;
  max_output_tokens: number;
  /** 模型总上下文窗口；0/省略时尝试从 Provider /models 自动探测。 */
  context_window?: number;
  max_concurrency: number;
  daily_token_budget?: number;
};
export type Catalog = {
  providers: Provider[];
  profiles: ModelProfile[];
  default_profile: string;
  credentials?: Record<string, string>;
};
export type ModelConfiguration = Catalog & {
  revision: string;
  etag: string;
  editable: boolean;
};
export const getModelConfiguration = () =>
  request<ModelConfiguration>('/api/v1/system/model-configuration');

export type ModelTestRecord = {
  profile_id: string;
  status: 'passed' | 'failed';
  latency_ms: number;
  input_tokens: number;
  output_tokens: number;
  error_code?: string;
  error_message?: string;
  fingerprint: string;
  tested_at: string;
  /** 由服务端按当前模型配置计算：配置或凭据变更后旧结果失效。 */
  stale: boolean;
};

export async function getModelProfileTests() {
  const response = await request<{ items: ModelTestRecord[] }>(
    '/api/v1/system/model-profile-tests',
    { skipErrorHandler: true },
  );
  return response.items;
}

export type ModelProfileUsage = {
  scope:
    | 'runtime_judgment'
    | 'session_memory_summary'
    | 'detection_embedding'
    | 'detection_embedding_product'
    | 'assessment_auto';
  product?: string;
};

export async function getModelProfileUsages(id: string) {
  const response = await request<{ items: ModelProfileUsage[] }>(
    `/api/v1/references/model-profiles/${encodeURIComponent(id)}/usages`,
    { skipErrorHandler: true },
  );
  return response.items;
}
export async function saveModelConfiguration(
  catalog: Catalog,
  expected_etag: string,
) {
  return request<ModelConfiguration>('/api/v1/system/model-configuration', {
    method: 'PUT',
    headers: await mutationHeaders(),
    data: { catalog, expected_etag },
  });
}
export async function testModelProfile(id: string, signal?: AbortSignal) {
  return request<{
    status: string;
    latency_ms: number;
    input_tokens: number;
    output_tokens: number;
  }>(`/api/v1/system/model-profiles/${encodeURIComponent(id)}/test`, {
    method: 'POST',
    headers: await mutationHeaders(),
    signal,
    skipErrorHandler: true,
  });
}

/** 取消服务端仍在执行的测试；断开浏览器请求本身无法穿透开发/生产代理。 */
export async function cancelModelTest(id: string) {
  return request<{ status: 'canceled' | 'not_running' }>(
    `/api/v1/system/model-profiles/${encodeURIComponent(id)}/test/cancel`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      skipErrorHandler: true,
    },
  );
}
