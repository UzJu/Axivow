import { request } from '@umijs/max';
import type { EndpointOwner } from '@/services/ant-design-pro/api';
import type {
  NewSessionCount,
  SessionPage,
  SessionSummary,
} from '@/pages/runtime/sessions/types';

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
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  owner?: EndpointOwner | null;
  /** Agent 安装标识。 */
  installation_id?: string;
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
  /** 首条用户消息的有界摘要；由后端查询时投影，无权限或事件过期时缺失。 */
  title?: string;
  /** 首条用户消息的观测时间。 */
  first_prompt_at?: string;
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

export type FieldCoverage = {
  field_path?: string;
  state?: string;
  reason?: string;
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
  field_coverage?: FieldCoverage[];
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
  /** 按最近活动倒序分页；cursor 传上一页最后一个会话 id。 */
  order?: 'recent';
  cursor?: string;
  limit?: number;
};

export type ConversationItemKind =
  | 'user_message'
  | 'assistant_message'
  | 'tool_call'
  | 'policy'
  | 'system_event';

export type ConversationActor = 'user' | 'assistant' | 'tool' | 'policy';

export type ConversationTextState =
  | 'observed'
  | 'redacted'
  | 'permission_denied'
  | 'not_observed'
  | 'truncated';

export type ConversationSource = 'normalized' | 'native_payload';

export type ConversationToolStatus = 'ok' | 'error' | 'unpaired' | 'inferred';

export type ConversationTool = {
  name: string;
  input_summary?: string;
  output_summary?: string;
  status?: ConversationToolStatus;
  /** 后端可选返回的耗时；缺失时前端不推断。 */
  duration_ms?: number;
};

export type ConversationItem = {
  id: string;
  kind: ConversationItemKind;
  turn_id?: string;
  actor?: ConversationActor;
  observed_at: string;
  text?: string;
  text_state?: ConversationTextState;
  source?: ConversationSource;
  event_ids?: string[];
  tool?: ConversationTool;
  attrs?: Record<string, unknown>;
};

export type ConversationCoverage = {
  prompt?: string;
  assistant_text?: string;
  tool_io?: string;
  [key: string]: string | undefined;
};

export type ConversationPage = {
  session_id: string;
  items: ConversationItem[];
  next_cursor?: string | null;
  coverage?: ConversationCoverage;
  /** 事件窗口或字节预算触发截断；结果不完整。 */
  truncated?: boolean;
};

export type AlertConversationBodyAccess = 'full' | 'permission_denied';

export type AlertConversationEmptyState = {
  state: 'no_events' | 'no_items' | 'no_more_events' | string;
  message: string;
};

/**
 * GET /api/v1/runtime/alerts/{alertID}/conversation 的分页响应。
 * 后端在无下一页时返回空串 next_cursor；`has_more` 与游标相互独立，
 * 事件窗口截断时可能 `has_more=true` 但没有可续页游标。
 */
export type AlertConversationPage = {
  alert_id: string;
  session_id: string;
  items: ConversationItem[];
  next_cursor?: string | null;
  has_more: boolean;
  coverage: ConversationCoverage;
  truncated?: boolean;
  /** `permission_denied` 表示调用方缺少 runtime:read_sensitive，正文未返回。 */
  body_access: AlertConversationBodyAccess;
  /** 仅在 items 为空时返回，用于渲染明确的空状态。 */
  empty_state?: AlertConversationEmptyState | null;
  /** 同一原生会话被拆分的内部 runtime session UUID 列表。 */
  session_ids?: string[];
  /** 合并的内部会话片段数；兼容计数与片段 ID 列表两种形状。 */
  merged_fragments?: number | string[] | null;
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
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  status: string;
  os?: string;
  agent_version?: string;
  last_seen_at?: string | null;
  users: SessionTreeUser[];
  session_count: number;
  active_count: number;
  risk_count?: number;
  blocked_count?: number;
  coverage_gap_count?: number;
};

export type SessionTreeResponse = {
  endpoints: SessionTreeEndpoint[];
  total_endpoints?: number;
  total_sessions: number;
  active_sessions: number;
  risk_count?: number;
  blocked_count?: number;
  /** 组织内终端覆盖缺口之和，不受终端分页影响。 */
  coverage_gap_count?: number;
  generated_at: string;
};

export async function listRuntimeEndpoints() {
  // 运行时视图依赖能力矩阵判断 Hook 覆盖与阻断状态；列表接口默认
  // 不返回 capabilities（体积大），这里显式要求下发。
  return request<ListResponse<RuntimeEndpoint>>('/api/v1/endpoints', {
    method: 'GET',
    params: { include_capabilities: true },
  });
}

export async function listRuntimeSessions(params?: SessionQuery) {
  return request<ListResponse<RuntimeSession>>('/api/v1/sessions', {
    method: 'GET',
    params,
  });
}

/** 会话页码查询的 wire 参数；字段名与 OpenAPI 契约一致（snake_case）。 */
export type SessionPageParams = {
  page: number;
  page_size: 20 | 50 | 100;
  as_of?: string;
  from?: string;
  to?: string;
  endpoint_id?: string;
  os_user_id?: string;
  agent_product?: string;
  agent_instance_id?: string;
  status?: 'active' | 'resumed' | 'ended' | 'stale';
  order?: 'recent' | 'oldest';
  q?: string;
  /**
   * 服务端风险筛选（`risk` / `gap`）。OpenAPI 已声明该参数，
   * 由后端实现后生效；前端不得退化为客户端全量筛选。
   */
  risk?: 'risk' | 'gap';
};

/** 会话摘要的 wire 参数；筛选条件与列表一致（不含分页与快照）。 */
export type SessionSummaryParams = {
  from?: string;
  to?: string;
  endpoint_id?: string;
  os_user_id?: string;
  agent_product?: string;
  status?: 'active' | 'resumed' | 'ended' | 'stale';
  q?: string;
  /** 服务端风险筛选；OpenAPI 已声明，由后端实现后生效。 */
  risk?: 'risk' | 'gap';
};

/** 新会话计数的 wire 参数；`since` 是上一次列表查询的 as_of。 */
export type NewSessionCountParams = {
  since: string;
  endpoint_id?: string;
  os_user_id?: string;
  agent_product?: string;
};

/**
 * 固定快照的页码会话列表。翻页必须原样带回上一页返回的 `as_of`，
 * 否则后端会按新快照重新计算页码。`signal` 用于取消过期请求。
 */
export async function listSessionPage(
  params: SessionPageParams,
  signal?: AbortSignal,
) {
  return request<SessionPage>('/api/v1/sessions/page', {
    method: 'GET',
    params,
    signal,
  });
}

/** 当前查询范围内的近似会话计数；与列表快照相互独立。 */
export async function getSessionSummary(
  params: SessionSummaryParams,
  signal?: AbortSignal,
) {
  return request<SessionSummary>('/api/v1/sessions/summary', {
    method: 'GET',
    params,
    signal,
  });
}

/** 自 `since` 之后新入库的会话数；只返回计数，不返回行。 */
export async function getNewSessionCount(
  params: NewSessionCountParams,
  signal?: AbortSignal,
) {
  return request<NewSessionCount>('/api/v1/sessions/new-count', {
    method: 'GET',
    params,
    signal,
  });
}

export async function getSessionTree(limit = 20) {
  return request<SessionTreeResponse>('/api/v1/sessions/tree', {
    method: 'GET',
    params: { limit },
  });
}

/** 终端级分页的会话树；limit 仍是每个 Agent 实例的会话条数。 */
export async function getSessionTreePage(params: {
  limit?: number;
  endpoint_limit: number;
  endpoint_offset: number;
}) {
  return request<SessionTreeResponse>('/api/v1/sessions/tree', {
    method: 'GET',
    params,
  });
}

export async function getSessionTrace(sessionId: string) {
  return request<SessionTrace>(`/api/v1/sessions/${sessionId}/trace`, {
    method: 'GET',
  });
}

export async function getSessionConversation(
  sessionId: string,
  cursor?: string,
  limit = 20,
) {
  return request<ConversationPage>(
    `/api/v1/sessions/${sessionId}/conversation`,
    {
      method: 'GET',
      params: { cursor: cursor || undefined, limit },
    },
  );
}

/** 告警对话默认每页回合数；后端投影内部上限为 50。 */
export const ALERT_CONVERSATION_PAGE_LIMIT = 20;

/** 按告警读取其关联运行时会话的对话，不依赖产品原生 session ID。 */
export async function getAlertConversation(
  alertId: string,
  cursor?: string,
  limit = ALERT_CONVERSATION_PAGE_LIMIT,
) {
  return request<AlertConversationPage>(
    `/api/v1/runtime/alerts/${encodeURIComponent(alertId)}/conversation`,
    {
      method: 'GET',
      params: { cursor: cursor || undefined, limit },
    },
  );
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
