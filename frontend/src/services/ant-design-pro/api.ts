// Axivow 类型化 API 客户端。基于 @umijs/max 的 request，后端用 HTTP 状态码表达错误，
// 响应体错误信封为 {code, message, request_id}；列表为 {items, next_cursor}。
import { request } from '@umijs/max';

// 跨请求的内存 CSRF token（仅存内存，不落 localStorage）。
let csrfToken: string | null = null;
export function setCsrfToken(token: string) {
  csrfToken = token;
}
export function getCsrfToken() {
  return csrfToken;
}

function csrfHeaders() {
  const csrf = getCsrfToken();
  return csrf ? { 'X-CSRF-Token': csrf } : undefined;
}

// ensureCsrf 在整页刷新后（模块内 token 丢失）重新从 /auth/me 取得 CSRF，
// 否则变更请求会被服务端以 403 拒绝。
async function ensureCsrf() {
  if (csrfToken) return;
  try {
    const resp = await fetch('/api/v1/auth/me', { credentials: 'include', headers: { Accept: 'application/json' } });
    if (resp.ok) {
      const data = (await resp.json()) as { csrf_token?: string };
      if (data.csrf_token) csrfToken = data.csrf_token;
    }
  } catch {
    /* 未登录时保持空 token，由后端返回 401 */
  }
}

export type CurrentUser = {
  id: string;
  username: string;
  display_name: string;
  role: string;
  disabled: boolean;
  must_change_password: boolean;
  permissions: string[];
  organization: { id: string; name: string };
  csrf_token: string;
};

export type List<T> = { items: T[]; next_cursor: string | null };

export type User = {
  id: string;
  username: string;
  display_name: string;
  role: string;
  disabled: boolean;
  must_change_password: boolean;
  created_at: string;
};

export type Role = {
  id: string;
  name: string;
  display_name: string;
  is_builtin: boolean;
  user_count: number;
  permissions: string[];
};

export type RoleList = List<Role> & { available_permissions?: string[] };

/**
 * 端点归属人：组织登记的终端使用人姓名与可选账号/工号。
 * 属于组织元数据，不是 Axivow 登录账号；null 表示尚未登记。
 */
export type EndpointOwner = {
  name: string;
  account: string;
};

export type Endpoint = {
  id: string;
  hostname: string;
  os: string;
  architecture: string;
  group_id: string | null;
  status: string;
  installation_id: string;
  agent_version: string;
  policy_version: string;
  last_heartbeat_at: string | null;
  last_seen_at: string | null;
  spool_depth: number;
  owner?: EndpointOwner | null;
  // 列表接口默认不下发能力矩阵（体积大），详情接口在已上报时返回；
  // 需要能力信息的调用方显式传 include_capabilities=true。
  capabilities?: unknown[];
  created_at: string;
};

export type AgentRelease = {
  version: string;
  os: string;
  arch: string;
  artifact: string;
  file_sha256: string;
  signing_identity: string;
  min_agent_version: string;
  release_notes: string;
};

export type Asset = {
  id: string;
  asset_type: string;
  name: string;
  observed: boolean;
  approved: boolean;
  created_at: string;
};

export type Finding = {
  id: string;
  assessment_run_id: string;
  asset_id: string;
  asset_version_id: string | null;
  content_hash: string;
  category: string;
  severity: string;
  confidence: number;
  detector: string;
  detector_version: string;
  file: string;
  line: number | null;
  rule_id: string;
  quote: string;
  column_start: number | null;
  column_end: number | null;
  context: string;
  evidence_redacted: boolean;
  evidence_hash: string;
  trigger: string;
  impact: string;
  recommendation: string;
  state: string;
  created_at: string;
};

export type Session = {
  id: string;
  agent_product: string;
  status: string;
  os_user_id: string;
  cwd: string;
  started_at: string;
};

export type Policy = {
  id: string;
  name: string;
  mode: string;
  status: string;
  current_revision: number;
};

export type ControlAction = {
  id: string;
  type: string;
  target_type: string;
  target_id: string;
  status: string;
  reason: string;
  created_at: string;
};

export type AuditRecord = {
  id: string;
  action: string;
  target_type: string;
  target_id: string;
  actor_id: string;
  result: string;
  created_at: string;
};

/** 当前用户 GET /api/v1/auth/me */
export async function currentUser(options?: { [key: string]: any }) {
  const resp = await request<CurrentUser>('/api/v1/auth/me', {
    method: 'GET',
    ...(options || {}),
  });
  if (resp?.csrf_token) setCsrfToken(resp.csrf_token);
  return resp;
}

/** 登录 POST /api/v1/auth/login */
// login 用原生 fetch，确保 401/423 等状态码以可捕获的错误返回，
// 登录页能展示明确失败原因（umi request 在部分错误配置下不会 reject）。
export async function login(body: { username: string; password: string }, _options?: { [key: string]: any }) {
  const resp = await fetch('/api/v1/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    credentials: 'include',
  });
  let data: { user?: User; must_change_password?: boolean; csrf_token?: string; code?: string; message?: string } = {};
  try {
    data = await resp.json();
  } catch {
    /* 非 JSON 错误体 */
  }
  if (!resp.ok) {
    const unreachable = resp.status >= 500 && !data.message;
    const err = new Error(data.message || (unreachable ? '无法连接控制面' : `登录失败（${resp.status}）`)) as Error & {
      response?: { status: number; data: typeof data };
    };
    err.response = { status: resp.status, data };
    throw err;
  }
  if (data.csrf_token) setCsrfToken(data.csrf_token);
  return data as { user: User; must_change_password: boolean; csrf_token: string };
}

/** 退出登录 POST /api/v1/auth/logout */
export async function outLogin(options?: { [key: string]: any }) {
  return request<void>('/api/v1/auth/logout', { method: 'POST', ...(options || {}) });
}

/** 修改密码 POST /api/v1/auth/change-password */
export async function changePassword(body: { current_password: string; new_password: string }) {
  await ensureCsrf();
  return request<void>('/api/v1/auth/change-password', { method: 'POST', data: body, headers: csrfHeaders() });
}

export async function listUsers() {
  return request<List<User>>('/api/v1/users', { method: 'GET' });
}
export async function createUser(body: { username: string; display_name?: string; role: string }) {
  await ensureCsrf();
  return request<{ user: User; initial_password: string }>('/api/v1/users', { method: 'POST', data: body, headers: csrfHeaders() });
}
export async function listRoles(
  params: { page?: number; page_size?: number } = { page: 1, page_size: 200 },
) {
  return request<{
    items: Role[];
    total: number;
    page: number;
    page_size: number;
    available_permissions?: string[];
  }>('/api/v1/roles', { method: 'GET', params });
}
export async function createRole(body: {
  name: string;
  display_name: string;
  permissions: string[];
}) {
  await ensureCsrf();
  return request<Role>('/api/v1/roles', {
    method: 'POST',
    data: body,
    headers: csrfHeaders(),
  });
}
export async function updateRole(
  id: string,
  body: { display_name?: string; permissions?: string[] },
) {
  await ensureCsrf();
  return request<Role>(`/api/v1/roles/${id}`, {
    method: 'PATCH',
    data: body,
    headers: csrfHeaders(),
  });
}
export async function deleteRole(id: string) {
  await ensureCsrf();
  return request<void>(`/api/v1/roles/${id}`, {
    method: 'DELETE',
    headers: csrfHeaders(),
  });
}
export async function listEndpoints() {
  return request<List<Endpoint>>('/api/v1/endpoints', { method: 'GET' });
}
export async function createEnrollmentToken(body?: { os?: string }) {
  await ensureCsrf();
  return request<{ code: string; expires_at: string }>('/api/v1/enrollment-tokens', { method: 'POST', data: body ?? {}, headers: csrfHeaders() });
}
export async function listAgentReleases() {
  return request<List<AgentRelease>>('/api/v1/agent-releases', { method: 'GET' });
}
export async function revokeEndpoint(id: string, reason: string) {
  await ensureCsrf();
  return request<void>(`/api/v1/endpoints/${id}/revoke`, {
    method: 'POST',
    data: { reason, idempotency_key: `revoke-${id}-${Date.now()}` },
    headers: csrfHeaders(),
  });
}
export async function createUpgradeJob(id: string, releaseVersion: string) {
  await ensureCsrf();
  return request<ControlAction>(`/api/v1/endpoints/${id}/upgrade-jobs`, {
    method: 'POST',
    data: { release_version: releaseVersion },
    headers: csrfHeaders(),
  });
}
export async function createUninstallJob(id: string, reason: string) {
  await ensureCsrf();
  return request<ControlAction>(`/api/v1/endpoints/${id}/uninstall-jobs`, {
    method: 'POST',
    data: { reason, idempotency_key: `uninstall-${id}-${Date.now()}` },
    headers: csrfHeaders(),
  });
}
export async function createScanJob(id: string) {
  await ensureCsrf();
  return request<ControlAction>(`/api/v1/endpoints/${id}/scan-jobs`, {
    method: 'POST',
    data: { idempotency_key: `scan-${id}-${Date.now()}` },
    headers: csrfHeaders(),
  });
}
export async function listAssets() {
  return request<List<Asset>>('/api/v1/assets', { method: 'GET' });
}
export async function approveAsset(id: string, approved: boolean) {
  await ensureCsrf();
  return request<Asset>(`/api/v1/assets/${id}/approval`, { method: 'PATCH', data: { approved }, headers: csrfHeaders() });
}
export async function listFindings(assetId?: string) {
  return request<List<Finding>>(`/api/v1/findings${assetId ? `?asset_id=${encodeURIComponent(assetId)}` : ''}`, {
    method: 'GET',
  });
}
/** GET /api/v1/findings：游标分页列表（按 id 升序）。 */
export async function listFindingsPage(params: { cursor?: string | null; limit?: number } = {}) {
  return request<List<Finding>>('/api/v1/findings', {
    method: 'GET',
    params: { cursor: params.cursor ?? undefined, limit: params.limit },
  });
}
export async function listSessions() {
  return request<List<Session>>('/api/v1/sessions', { method: 'GET' });
}
export async function listPolicies() {
  return request<List<Policy>>('/api/v1/policies', { method: 'GET' });
}
/** GET /api/v1/policies：游标分页列表（按 id 升序）。 */
export async function listPoliciesPage(params: { cursor?: string | null; limit?: number } = {}) {
  return request<List<Policy>>('/api/v1/policies', {
    method: 'GET',
    params: { cursor: params.cursor ?? undefined, limit: params.limit },
  });
}
export async function createPolicy(name: string) {
  await ensureCsrf();
  return request<Policy>('/api/v1/policies', { method: 'POST', data: { name }, headers: csrfHeaders() });
}
export async function listActions() {
  return request<List<ControlAction>>('/api/v1/actions', { method: 'GET' });
}
export async function issueKillSwitch(body: { target_type: string; target_id: string; reason: string; idempotency_key: string }) {
  await ensureCsrf();
  return request<ControlAction>('/api/v1/actions/kill-switch', { method: 'POST', data: body, headers: csrfHeaders() });
}
export async function listAudit() {
  return request<List<AuditRecord>>('/api/v1/audit', { method: 'GET' });
}

export type RuntimeEvent = {
  event_id: string;
  sequence: number;
  agent_product: string;
  surface: string;
  native_event_name: string;
  normalized_fields?: Record<string, unknown>;
  observed_at: string;
};

export type PolicyDecision = {
  event_id: string;
  policy_id?: string;
  policy_version?: string;
  rule_id?: string;
  action: string;
  control_point?: string;
  reason?: string;
  execution_status?: string;
  observed_at: string;
};

export type SessionTrace = {
  session: Session;
  spans: unknown[];
  events: RuntimeEvent[];
  policy_decisions: PolicyDecision[];
};

export type PolicyRevision = {
  revision: number;
  hash: string;
  policy_yaml: string;
  status: string;
  created_at: string;
};

/** 会话 Trace GET /api/v1/sessions/{id}/trace */
export async function getSessionTrace(id: string) {
  return request<SessionTrace>(`/api/v1/sessions/${id}/trace`, { method: 'GET' });
}

/** 策略详情 GET /api/v1/policies/{id} */
export async function getPolicy(id: string) {
  return request<Policy>(`/api/v1/policies/${id}`, { method: 'GET' });
}

/** 保存策略版本 PUT /api/v1/policies/{id}/revisions/{n}（application/yaml） */
export async function putPolicyRevision(id: string, revision: number, yaml: string) {
  await ensureCsrf();
  return request<PolicyRevision>(`/api/v1/policies/${id}/revisions/${revision}`, {
    method: 'PUT',
    data: yaml,
    headers: { ...(csrfHeaders() ?? {}), 'Content-Type': 'application/yaml' },
  });
}

/** 发布策略 POST /api/v1/policies/{id}/publish */
export async function publishPolicy(id: string, mode: 'observe' | 'block', revisionHash: string) {
  await ensureCsrf();
  return request<Policy>(`/api/v1/policies/${id}/publish`, {
    method: 'POST',
    data: { mode, revision_hash: revisionHash },
    headers: csrfHeaders(),
  });
}

/** 回滚策略 POST /api/v1/policies/{id}/rollback */
export async function rollbackPolicy(id: string, revision: number) {
  await ensureCsrf();
  return request<PolicyRevision>(`/api/v1/policies/${id}/rollback`, {
    method: 'POST',
    data: { revision },
    headers: csrfHeaders(),
  });
}

export type AssessmentRun = {
  id: string;
  asset_version_id: string;
  request_hash: string;
  state: string;
  detectors: string[];
  provider: string;
  model: string;
  created_at: string;
  completed_at: string | null;
};

export async function listAssessments() {
  return request<List<AssessmentRun>>('/api/v1/assessments', { method: 'GET' });
}
/** GET /api/v1/assessments：游标分页列表（按创建时间倒序）。 */
export async function listAssessmentsPage(params: { cursor?: string | null; limit?: number } = {}) {
  return request<List<AssessmentRun>>('/api/v1/assessments', {
    method: 'GET',
    params: { cursor: params.cursor ?? undefined, limit: params.limit },
  });
}

export type AssetVersion = {
  id: string;
  asset_id: string;
  version: string;
  content_hash: string;
  content_state: string;
  byte_size: number;
  created_at: string;
};

export type AssetDetail = Asset & {
  versions: AssetVersion[];
  relationships: { src_asset_id: string; dst_asset_id: string; relation: string; version?: string }[];
  observations: {
    endpoint_id: string;
    source_scope: string;
    source_key: string;
    state: string;
    source_path?: string;
    permission_state?: string;
    first_seen_at: string;
    last_seen_at: string;
  }[];
};

export async function getAsset(id: string) {
  return request<AssetDetail>(`/api/v1/assets/${id}`, { method: 'GET' });
}

// ---- 敏感信息防护 ----
// 识别规则由控制台配置、后端版本化保存，并随签名策略快照下发到 Agent；
// Agent 内置分类只是未收到策略时的默认兜底。
export type SensitiveDetector = {
  category: string;
  name: string;
  description: string;
  pattern: string;
  validator: '' | 'none' | 'luhn' | 'phone_digits';
  enabled: boolean;
  builtin: boolean;
  sample?: string;
  counter_example?: string;
};

export type SensitiveRule = {
  id: string;
  priority: number;
  event: string;
  field: string;
  detector: string;
  action: 'deny' | 'redact';
  replacement?: string;
};

export type SensitiveProtection = {
  policy_id: string;
  policy_name: string;
  mode: 'observe' | 'block';
  status: string;
  current_revision: number;
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
};

export type SensitiveProtectionSaveResult = {
  policy_id: string;
  revision: number;
  hash: string;
  yaml: string;
};

/** GET /api/v1/sensitive-protection */
export async function getSensitiveProtection() {
  return request<SensitiveProtection>('/api/v1/sensitive-protection', { method: 'GET' });
}

/** PUT /api/v1/sensitive-protection：保存新的策略版本（草稿） */
export async function saveSensitiveProtection(body: {
  mode: 'observe' | 'block';
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
}) {
  await ensureCsrf();
  return request<SensitiveProtectionSaveResult>('/api/v1/sensitive-protection', {
    method: 'PUT',
    data: body,
    headers: csrfHeaders(),
  });
}

/** POST /api/v1/sensitive-protection/publish */
export async function publishSensitiveProtection(mode: 'observe' | 'block') {
  await ensureCsrf();
  return request<Policy>('/api/v1/sensitive-protection/publish', {
    method: 'POST',
    data: { mode },
    headers: csrfHeaders(),
  });
}

/** POST /api/v1/sensitive-protection/validate：服务端正则语法与样例验证 */
export async function validateSensitivePattern(body: {
  pattern: string;
  sample?: string;
  counter_example?: string;
}) {
  await ensureCsrf();
  return request<{ valid: boolean; sample_matches: boolean; counter_matches: boolean }>(
    '/api/v1/sensitive-protection/validate',
    { method: 'POST', data: body, headers: csrfHeaders() },
  );
}

export type SensitiveDetection = {
  category: string;
  field: string;
  count: number;
};

export type SensitiveExcerpt = {
  field: string;
  text: string;
};

export type SensitiveEvent = {
  event_id: string;
  endpoint_id: string;
  hostname: string;
  endpoint_owner?: EndpointOwner | null;
  agent_product: string;
  session_id: string;
  native_event_name: string;
  categories: string[];
  detections: SensitiveDetection[];
  excerpts: SensitiveExcerpt[];
  scrubbed: boolean;
  applied: boolean;
  observed_at: string;
};

export type SensitiveFacet = {
  value: string;
  count: number;
};

export type SensitiveEventPage = {
  items: SensitiveEvent[];
  total: number;
  limit: number;
  offset: number;
  facets: {
    categories: SensitiveFacet[];
    actions: SensitiveFacet[];
  };
};

/** GET /api/v1/sensitive-events：已命中并脱敏后上报的运行时事件 */
export async function listSensitiveEvents(params?: {
  endpoint_id?: string;
  category?: string;
  event?: string;
  action?: 'applied' | 'detected';
  q?: string;
  from?: string;
  to?: string;
  page?: number;
  page_size?: number;
}) {
  const query = new URLSearchParams();
  for (const key of [
    'endpoint_id',
    'category',
    'event',
    'action',
    'q',
    'from',
    'to',
  ] as const) {
    const value = params?.[key];
    if (value) query.set(key, String(value));
  }
  if (params?.page) query.set('page', String(params.page));
  if (params?.page_size) query.set('page_size', String(params.page_size));
  const suffix = query.toString() ? `?${query.toString()}` : '';
  return request<SensitiveEventPage>(`/api/v1/sensitive-events${suffix}`, {
    method: 'GET',
  });
}
