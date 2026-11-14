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
export async function testModelProfile(id: string) {
  return request<{
    status: string;
    latency_ms: number;
    input_tokens: number;
    output_tokens: number;
  }>(`/api/v1/system/model-profiles/${encodeURIComponent(id)}/test`, {
    method: 'POST',
    headers: await mutationHeaders(),
  });
}
