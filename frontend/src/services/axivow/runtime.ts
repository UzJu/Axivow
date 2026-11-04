import { request } from '@umijs/max';

export type ListResponse<T> = {
  items: T[];
  next_cursor?: string | null;
};

export type RuntimeEndpoint = {
  id: string;
  hostname: string;
  os: string;
  architecture: string;
  status: string;
  agent_version?: string;
  last_heartbeat_at?: string;
  last_seen_at?: string;
  capabilities?: Capability[];
};

export type Capability = {
  agent_product?: string;
  product_version?: string;
  adapter_version?: string;
  surface?: string;
  capability: string;
  state: string;
  actions?: string[];
  reason?: string;
};

export type RuntimeSession = {
  id: string;
  endpoint_id: string;
  os_user_id: string;
  agent_instance_id: string;
  agent_product: string;
  native_session_id?: string;
  session_id_source?: 'native' | 'synthetic';
  status: 'active' | 'resumed' | 'ended' | 'stale' | string;
  cwd?: string;
  transcript_path?: string;
  parent_session_id?: string | null;
  started_at: string;
  ended_at?: string;
  last_event_at?: string;
  product_version?: string;
  surface?: string;
};

export type TraceSpan = {
  span_id: string;
  trace_id: string;
  session_id: string;
  parent_span_id?: string;
  name: string;
  kind: 'session' | 'turn' | 'tool' | 'subagent' | 'policy';
  status: 'ok' | 'error' | 'incomplete' | 'running' | 'interrupted';
  started_at: string;
  ended_at?: string;
  attributes?: Record<string, unknown>;
  incomplete?: boolean;
};

export type TraceEvent = {
  product_version?: string;
  adapter_version?: string;
  event_id: string;
  sequence: number;
  agent_product: string;
  surface: string;
  native_event_name: string;
  normalized_fields?: Record<string, unknown>;
  native_payload?: Record<string, unknown> | null;
  observed_at: string;
  received_at?: string;
  session_run_id?: string;
  native_tool_id?: string;
  native_agent_id?: string;
};

export type PolicyDecision = {
  id?: string;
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

export type ProfileEvent = {
  name: string;
  role:
    | 'session_start'
    | 'session_end'
    | 'turn_start'
    | 'turn_end'
    | 'tool_start'
    | 'tool_end'
    | 'subagent_start'
    | 'subagent_end'
    | 'point'
    | 'decision';
  pair_with?: string;
  node_kind: 'session' | 'turn' | 'tool' | 'subagent' | 'policy' | 'event';
  end_status?: 'ok' | 'error' | 'interrupted' | string;
};

export type TraceProfile = {
  profile_id: string;
  agent_product: string;
  family: string;
  verified: boolean;
  fidelity: 'L1' | 'L2' | 'L3';
  hook_surface?: string;
  profile_version?: string;
  point_fallback?: boolean;
  pairing: {
    turn_boundary: string;
    tool_pairing: string;
    subagent_pairing: string;
  };
  events: ProfileEvent[];
};

export type SessionRun = {
  id: string;
  run_id: string;
  status: string;
  started_at: string;
  ended_at?: string;
  parent_run_id?: string;
  reason?: string;
};

export type SessionTrace = {
  session: RuntimeSession;
  runs?: SessionRun[];
  spans: TraceSpan[];
  events: TraceEvent[];
  event_total?: number;
  events_truncated?: boolean;
  policy_decisions: PolicyDecision[];
  trace_profiles?: TraceProfile[];
  interval_profile_id?: string;
};

export type SessionQuery = {
  endpoint_id?: string;
  agent_product?: string;
  agent_instance_id?: string;
  os_user_id?: string;
  status?: string;
  cursor?: string;
  limit?: number;
};

export type SessionTreeAgent = {
  agent_product: string;
  agent_instance_id: string;
  sessions: RuntimeSession[];
  session_count: number;
  active_count: number;
  risk_count?: number;
  blocked_count?: number;
};

export type SessionTreeUser = {
  os_user_id: string;
  agents: SessionTreeAgent[];
  session_count: number;
  active_count: number;
};

export type SessionTreeEndpoint = {
  endpoint_id: string;
  hostname: string;
  status: string;
  users: SessionTreeUser[];
  session_count: number;
  active_count: number;
  risk_count?: number;
  blocked_count?: number;
  coverage_gap_count?: number;
};

export type SessionTreeResponse = {
  endpoints: SessionTreeEndpoint[];
  total_sessions: number;
  active_sessions: number;
  risk_count?: number;
  blocked_count?: number;
  generated_at: string;
};

export async function listRuntimeEndpoints() {
  return request<ListResponse<RuntimeEndpoint>>('/api/v1/endpoints', {
    method: 'GET',
  });
}

export async function listRuntimeSessions(params?: SessionQuery) {
  return request<ListResponse<RuntimeSession>>('/api/v1/sessions', {
    method: 'GET',
    params,
  });
}

export async function getSessionTree(limit = 20) {
  return request<SessionTreeResponse>('/api/v1/sessions/tree', {
    method: 'GET',
    params: { limit },
  });
}

export async function getSessionTrace(sessionId: string) {
  return request<SessionTrace>(`/api/v1/sessions/${sessionId}/trace`, {
    method: 'GET',
  });
}

export async function getSessionEvent(sessionId: string, eventId: string) {
  return request<TraceEvent>(
    `/api/v1/sessions/${sessionId}/events/${encodeURIComponent(eventId)}`,
    { method: 'GET' },
  );
}

/** Subscribe to new runtime events for an active session. Returns a cleanup. */
/**
 * openSessionStream subscribes to one session's SSE feed.
 *
 * 浏览器重连会自动带上 Last-Event-ID（服务端游标）。锚点被保留期清理时服务端
 * 发 cursor_expired 并关流：调用方必须完整重查后重新订阅，不能把“缺口”当成
 * “没有新事件”。end 事件同样立即关闭，不自动重连。
 */
export function openSessionStream(
  sessionId: string,
  onEvent: () => void,
  onEnd?: () => void,
  onCursorExpired?: () => void,
) {
  const source = new EventSource(`/api/v1/sessions/${sessionId}/stream`);
  source.addEventListener('runtime-event', onEvent);
  if (onEnd) {
    source.addEventListener('end', () => {
      onEnd();
      source.close();
    });
  }
  if (onCursorExpired) {
    source.addEventListener('cursor_expired', () => {
      onCursorExpired();
      source.close();
    });
  }
  return () => source.close();
}
