import { request } from '@umijs/max';
import { mutationHeaders } from '@/services/axivow/mutations';

type SandboxRequestOptions = {
  method?: string;
  headers?: Record<string, string>;
  data?: unknown;
  params?: Record<string, unknown>;
  [key: string]: unknown;
};

// Sandbox 页面自行展示加载错误；关闭全局错误 toast，避免同一失败重复弹出。
function sandboxRequest<T>(url: string, options?: SandboxRequestOptions): Promise<T> {
  return request<T>(url, { ...options, skipErrorHandler: true });
}

export type SandboxRuntime = 'runc' | 'kata';
export type SandboxType = 'task' | 'session' | 'persistent';

export type Sandbox = {
  id: string;
  organization_id: string;
  type: SandboxType;
  state: string;
  runtime: SandboxRuntime;
  worker_id: string;
  image_ref: string;
  image_digest: string;
  guest_kernel: string;
  failure_reason: string;
  network_policy_id: string;
  workspace_mb: number;
  created_at: string;
  started_at?: string;
  expires_at?: string;
  stopped_at?: string;
  last_activity_at?: string;
};

export type SandboxExecution = {
  id: string;
  sandbox_id: string;
  argv_summary: string;
  exit_code: number;
  stdout_summary: string;
  stderr_summary: string;
  truncated: boolean;
  started_at: string;
  ended_at?: string;
};

export type SandboxEvent = {
  id?: number;
  event: string;
  actor?: string;
  reason?: string;
  created_at: string;
  detail?: Record<string, unknown>;
};

export type SandboxNetworkEvent = {
  id: number;
  direction: string;
  protocol: string;
  host: string;
  port: number;
  decision: string;
  reason: string;
  observed_at: string;
};

export type SandboxWorker = {
  id: string;
  kind?: 'skill_runner';
  node_name: string;
  address: string;
  state: string;
  runtime: { name: string; guest_kernel?: string; kvm?: boolean };
  runtimes?: Record<string, { name: string; guest_kernel?: string; kvm?: boolean }>;
  capabilities?: string[];
  max_sandboxes: number;
  active_sandboxes: number;
  last_heartbeat_at: string;
};

export type SandboxFile = {
  path: string;
  name: string;
  type: string;
  size: number;
  mode: string;
  mod_time: string;
};

export type SandboxEgressRule = {
  host: string;
  port?: number;
  protocol?: 'tcp' | 'udp' | 'any';
  action?: 'allow' | 'deny';
};

export type SandboxEgressPolicy = {
  id: string;
  organization_id: string;
  name: string;
  rules: SandboxEgressRule[];
  created_at: string;
  updated_at: string;
};

export const listSandboxes = (params: {
  type?: string;
  state?: string;
  limit?: number;
  before?: string;
}) =>
  sandboxRequest<{ items: Sandbox[]; next_cursor: string | null }>('/api/v1/sandboxes', {
    params,
  });

export const getSandbox = (id: string) =>
  sandboxRequest<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(id)}`);

export const getRuntimeOptions = () =>
  sandboxRequest<{
    runtimes: SandboxRuntime[];
    default: SandboxRuntime;
    manager_configured?: boolean;
    skill_runner_configured?: boolean;
  }>('/api/v1/sandboxes/runtime-options');

export async function createSandbox(body: {
  type: 'session' | 'persistent';
  runtime: SandboxRuntime;
  workspace_mb: number;
  network_policy_id?: string;
}) {
  return sandboxRequest<Sandbox>('/api/v1/sandboxes', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: body,
  });
}

export async function deleteSandbox(id: string, reason: string) {
  return sandboxRequest<void>(`/api/v1/sandboxes/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: await mutationHeaders(),
    data: { reason },
  });
}

export type SandboxPagedList<T> = {
  items: T[];
  next_cursor: string | null;
};

export type SandboxCursorParams = {
  cursor?: string | null;
  limit?: number;
};

export const listExecutions = (
  id: string,
  params: SandboxCursorParams = {},
) =>
  sandboxRequest<SandboxPagedList<SandboxExecution>>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/executions`,
    { params: { cursor: params.cursor ?? undefined, limit: params.limit } },
  );

export const listEvents = (id: string, params: SandboxCursorParams = {}) =>
  sandboxRequest<SandboxPagedList<SandboxEvent>>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/events`,
    { params: { cursor: params.cursor ?? undefined, limit: params.limit } },
  );

export const listNetworkEvents = (
  id: string,
  params: SandboxCursorParams = {},
) =>
  sandboxRequest<SandboxPagedList<SandboxNetworkEvent>>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/network-events`,
    { params: { cursor: params.cursor ?? undefined, limit: params.limit } },
  );

export async function execInSandbox(
  id: string,
  body: { argv: string[]; cwd?: string; timeout_seconds: number },
) {
  return sandboxRequest<{
    exit_code: number;
    stdout: string;
    stderr: string;
    truncated: boolean;
    duration_ms: number;
  }>(`/api/v1/sandboxes/${encodeURIComponent(id)}/exec`, {
    method: 'POST',
    headers: await mutationHeaders(),
    data: body,
  });
}

export async function stopSandbox(id: string) {
  return sandboxRequest<void>(`/api/v1/sandboxes/${encodeURIComponent(id)}/stop`, {
    method: 'POST',
    headers: await mutationHeaders(),
  });
}

export async function startSandbox(id: string) {
  return sandboxRequest<Sandbox>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/start`,
    { method: 'POST', headers: await mutationHeaders() },
  );
}

export const listFiles = (
  id: string,
  params: { path?: string; offset?: number; limit?: number } = {},
) =>
  sandboxRequest<{ items: SandboxFile[]; total: number }>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/files`,
    {
      params: {
        path: params.path,
        offset: params.offset,
        limit: params.limit,
      },
    },
  );

export const readFile = (id: string, path: string) =>
  sandboxRequest<{ path: string; content: string; sha256: string; size: number }>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/files/content`,
    { params: { path } },
  );

export async function writeFile(id: string, path: string, content: string) {
  return sandboxRequest<{ path: string; sha256: string; size: number }>(
    `/api/v1/sandboxes/${encodeURIComponent(id)}/files/content`,
    {
      method: 'PUT',
      headers: await mutationHeaders(),
      data: { path, content: btoa(unescape(encodeURIComponent(content))) },
    },
  );
}

export const listWorkers = () =>
  sandboxRequest<SandboxWorker[]>('/api/v1/sandbox-workers');

export const listEgressPolicies = () =>
  sandboxRequest<SandboxEgressPolicy[]>('/api/v1/sandbox-egress-policies');

export async function createEgressPolicy(body: {
  name: string;
  rules: SandboxEgressRule[];
}) {
  return sandboxRequest<SandboxEgressPolicy>('/api/v1/sandbox-egress-policies', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: body,
  });
}

export async function updateEgressPolicy(
  id: string,
  body: { name: string; rules: SandboxEgressRule[] },
) {
  return sandboxRequest<SandboxEgressPolicy>(
    `/api/v1/sandbox-egress-policies/${encodeURIComponent(id)}`,
    {
      method: 'PUT',
      headers: await mutationHeaders(),
      data: body,
    },
  );
}

export async function deleteEgressPolicy(id: string) {
  return sandboxRequest<void>(
    `/api/v1/sandbox-egress-policies/${encodeURIComponent(id)}`,
    { method: 'DELETE', headers: await mutationHeaders() },
  );
}
