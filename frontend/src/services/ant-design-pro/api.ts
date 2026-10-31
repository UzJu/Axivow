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

export type Role = { name: string; display_name: string; permissions: string[] };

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
  capabilities: unknown[];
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
  category: string;
  severity: string;
  detector: string;
  file: string;
  state: string;
  impact: string;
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
export async function login(body: { username: string; password: string }, options?: { [key: string]: any }) {
  const resp = await request<{ user: User; must_change_password: boolean; csrf_token: string }>(
    '/api/v1/auth/login',
    { method: 'POST', data: body, ...(options || {}) },
  );
  if (resp?.csrf_token) setCsrfToken(resp.csrf_token);
  return resp;
}

/** 退出登录 POST /api/v1/auth/logout */
export async function outLogin(options?: { [key: string]: any }) {
  return request<void>('/api/v1/auth/logout', { method: 'POST', ...(options || {}) });
}

/** 修改密码 POST /api/v1/auth/change-password */
export async function changePassword(body: { current_password: string; new_password: string }) {
  return request<void>('/api/v1/auth/change-password', { method: 'POST', data: body, headers: csrfHeaders() });
}

export async function listUsers() {
  return request<List<User>>('/api/v1/users', { method: 'GET' });
}
export async function createUser(body: { username: string; display_name?: string; role: string }) {
  return request<{ user: User; initial_password: string }>('/api/v1/users', { method: 'POST', data: body, headers: csrfHeaders() });
}
export async function listRoles() {
  return request<List<Role>>('/api/v1/roles', { method: 'GET' });
}
export async function listEndpoints() {
  return request<List<Endpoint>>('/api/v1/endpoints', { method: 'GET' });
}
export async function createEnrollmentToken(body?: { os?: string }) {
  return request<{ code: string; expires_at: string }>('/api/v1/enrollment-tokens', { method: 'POST', data: body ?? {}, headers: csrfHeaders() });
}
export async function listAgentReleases() {
  return request<List<AgentRelease>>('/api/v1/agent-releases', { method: 'GET' });
}
export async function revokeEndpoint(id: string, reason: string) {
  return request<void>(`/api/v1/endpoints/${id}/revoke`, {
    method: 'POST',
    data: { reason, idempotency_key: `revoke-${id}-${Date.now()}` },
    headers: csrfHeaders(),
  });
}
export async function createUpgradeJob(id: string, releaseVersion: string) {
  return request<ControlAction>(`/api/v1/endpoints/${id}/upgrade-jobs`, {
    method: 'POST',
    data: { release_version: releaseVersion },
    headers: csrfHeaders(),
  });
}
export async function createUninstallJob(id: string, reason: string) {
  return request<ControlAction>(`/api/v1/endpoints/${id}/uninstall-jobs`, {
    method: 'POST',
    data: { reason, idempotency_key: `uninstall-${id}-${Date.now()}` },
    headers: csrfHeaders(),
  });
}
export async function listAssets() {
  return request<List<Asset>>('/api/v1/assets', { method: 'GET' });
}
export async function approveAsset(id: string, approved: boolean) {
  return request<Asset>(`/api/v1/assets/${id}/approval`, { method: 'PATCH', data: { approved }, headers: csrfHeaders() });
}
export async function listFindings(assetId?: string) {
  return request<List<Finding>>(`/api/v1/findings${assetId ? `?asset_id=${encodeURIComponent(assetId)}` : ''}`, {
    method: 'GET',
  });
}
export async function listSessions() {
  return request<List<Session>>('/api/v1/sessions', { method: 'GET' });
}
export async function listPolicies() {
  return request<List<Policy>>('/api/v1/policies', { method: 'GET' });
}
export async function createPolicy(name: string) {
  return request<Policy>('/api/v1/policies', { method: 'POST', data: { name }, headers: csrfHeaders() });
}
export async function listActions() {
  return request<List<ControlAction>>('/api/v1/actions', { method: 'GET' });
}
export async function issueKillSwitch(body: { target_type: string; target_id: string; reason: string; idempotency_key: string }) {
  return request<ControlAction>('/api/v1/actions/kill-switch', { method: 'POST', data: body, headers: csrfHeaders() });
}
export async function listAudit() {
  return request<List<AuditRecord>>('/api/v1/audit', { method: 'GET' });
}
