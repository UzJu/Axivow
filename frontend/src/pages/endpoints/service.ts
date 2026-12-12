import { request } from '@umijs/max';
import type { Endpoint, Finding } from '@/services/ant-design-pro/api';
import { mutationHeaders } from '@/services/axivow/mutations';

export type AgentReleasePublishResult = {
  published: Array<{ version: string; os: string; arch: string }>;
};

export type InstallSettings = {
  key: string;
  prefix: string;
  name: string;
  department_id?: string;
  department_name?: string;
  created_at: string;
  last_used_at?: string;
};

/** 读取安装密钥与元数据；按部门获取时设备注册后自动归入该部门。 */
export async function getInstallSettings(departmentId?: string) {
  return request<InstallSettings>('/api/v1/install-settings', {
    method: 'GET',
    params: departmentId ? { department_id: departmentId } : undefined,
  });
}

/** 轮换安装密钥；已注册设备不受影响，旧密钥立即失效。 */
export async function rotateInstallKey(departmentId?: string) {
  const headers = await mutationHeaders();
  return request<InstallSettings>('/api/v1/install-keys/rotate', {
    method: 'POST',
    headers,
    data: departmentId ? { department_id: departmentId } : {},
  });
}

/**
 * 上传 tar.gz 发布包（根目录包含 release-index.yaml 与制品）。服务端校验
 * 结构与每个制品的 SHA-256（配置发布公钥时还校验签名）后才落盘。
 * 需要 agent_releases:write。
 */
export async function publishAgentReleaseBundle(file: File) {
  const headers = await mutationHeaders();
  const form = new FormData();
  form.append('bundle', file);
  return request<AgentReleasePublishResult>('/api/v1/agent-releases', {
    method: 'POST',
    data: form,
    headers,
  });
}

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

/** Physical distribution entry returned inside InventoryProduct.installations. */
export type InventoryProductInstallation = {
  surface: string;
  version: string;
  install_path: string;
};

/** Per-product inventory summary returned by the endpoint inventory API. */
export type InventoryProduct = {
  agent_product: string;
  product_version?: string;
  adapter_version?: string;
  asset_count?: number;
  coverage_count?: number;
  installations?: InventoryProductInstallation[];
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
  outcome?: 'complete' | 'partial' | 'unsupported' | 'not_applicable';
};

export type RuntimeVersion = {
  agent_product: string;
  surface: string;
  session_id: string;
  run_id?: string;
  agent_instance_id: string;
  product_version?: string;
  version_source?: string;
  protocol_version?: string;
  launch_instance_id?: string;
  launch_path?: string;
  launch_source?: string;
  launch_observed_at?: string;
  launch_conflict?: boolean;
  truncated?: boolean;
  observed_at: string;
};

export type ChannelVersion = {
  agent_product: string;
  distribution: string;
  channel: string;
  version?: string;
  status: 'confirmed' | 'cached' | 'unknown';
  source_url?: string;
  checked_at?: string;
  confirmed_at?: string;
};

export type InstallVersion = {
  id: string;
  agent_product: string;
  location: string;
  canonical: boolean;
  surface: string;
  identity_source: string;
  product_version?: string;
  version_source?: string;
  observed_at?: string;
  time_source?: 'endpoint' | 'backend';
  conflict?: boolean;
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
  install_versions?: InstallVersion[];
  runtime_versions?: RuntimeVersion[];
  runtime_versions_page?: { number: number; size: number; total: number; until: string };
  runtime_versions_status?: 'observed' | 'unavailable';
  channel_versions?: ChannelVersion[];
};

export async function getEndpointInventory(
  id: string,
  includeVersions?: boolean,
  runtimePage?: { number: number; until?: string },
) {
  let query =
    includeVersions === undefined
      ? ''
      : includeVersions
        ? '?include_versions=true&include_probes=false'
        : '?include_versions=false';
  if (includeVersions && runtimePage) {
    query += `&runtime_versions_page=${runtimePage.number}`;
    if (runtimePage.until)
      query += `&runtime_versions_until=${encodeURIComponent(runtimePage.until)}`;
  }
  return request<EndpointInventory>(
    `/api/v1/endpoints/${encodeURIComponent(id)}/inventory${query}`,
    { method: 'GET' },
  );
}

/**
 * Findings belonging to assets currently observed on this endpoint. The
 * endpoint returns `{items, next_cursor}` without a total, so callers page
 * forward with the cursor instead of relying on a count.
 */
export async function listEndpointFindings(
  endpointId: string,
  options: { cursor?: string | null; limit?: number } = {},
) {
  const params = new URLSearchParams({
    endpoint_id: endpointId,
    limit: String(options.limit ?? 10),
  });
  if (options.cursor) params.set('cursor', options.cursor);
  const page = await request<{
    items?: Finding[];
    next_cursor?: string | null;
  }>(`/api/v1/findings?${params}`, { method: 'GET' });
  return { items: page.items ?? [], next_cursor: page.next_cursor ?? null };
}
