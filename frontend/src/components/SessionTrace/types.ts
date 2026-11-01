/**
 * SessionTrace 执行图的纯数据类型定义。
 * 本文件不依赖 React，也不依赖具体的 Agent 产品实现。
 */

export type TraceSpanKind = 'session' | 'turn' | 'tool' | 'subagent' | 'policy';

export type TraceSpanStatus =
  | 'ok'
  | 'error'
  | 'incomplete'
  | 'running'
  | 'interrupted';

/** 后端返回的执行节点（Span）。 */
export type TraceSpan = {
  span_id: string;
  trace_id: string;
  session_id: string;
  parent_span_id?: string;
  name: string;
  kind: TraceSpanKind;
  status: TraceSpanStatus;
  started_at: string;
  ended_at?: string;
  attributes?: Record<string, unknown>;
  incomplete?: boolean;
};

/** 后端返回的原始运行时事件。 */
export type TraceEvent = {
  event_id: string;
  sequence: number;
  agent_product: string;
  surface: string;
  native_event_name: string;
  normalized_fields?: Record<string, unknown>;
  observed_at: string;
  native_tool_id?: string;
  native_agent_id?: string;
};

/** 后端返回的策略决定。 */
export type PolicyDecision = {
  event_id: string;
  policy_id?: string;
  rule_id?: string;
  action: string;
  control_point?: string;
  reason?: string;
  execution_status?: string;
  observed_at: string;
};

export type ProfileEventRole =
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

export type ProfileNodeKind =
  | 'session'
  | 'turn'
  | 'tool'
  | 'subagent'
  | 'policy'
  | 'event';

/** Profile 中声明的单个原生事件及其在图上的角色。 */
export type ProfileEvent = {
  name: string;
  role: ProfileEventRole;
  pair_with?: string;
  node_kind: ProfileNodeKind;
  end_status?: string;
};

/** Agent 产品的 trace profile（事件命名与配对能力声明）。 */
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

export type TraceSession = {
  id: string;
  agent_product: string;
  status?: string;
  started_at?: string;
  ended_at?: string;
};

/** GET /api/v1/sessions/{id}/trace 的响应结构。 */
export type SessionTrace = {
  session: TraceSession;
  spans: TraceSpan[];
  events: TraceEvent[];
  policy_decisions: PolicyDecision[];
  trace_profiles?: TraceProfile[];
  interval_profile_id?: string;
  runs?: unknown[];
};

/* ------------------------------------------------------------------ */
/* 执行图模型                                                          */
/* ------------------------------------------------------------------ */

export type TraceNodeKind =
  | 'session'
  | 'turn'
  | 'tool'
  | 'subagent'
  | 'policy'
  | 'event'
  | 'unknown';

export type PairingConfidence = 'exact' | 'inferred' | 'none';

export type GraphNodeData = {
  kind: TraceNodeKind;
  label: string;
  nativeEventName?: string;
  status?: string;
  product: string;
  profileId?: string;
  fidelity?: string;
  pairingConfidence: PairingConfidence;
  startedAt?: string;
  endedAt?: string;
  durationMs?: number;
  attributes: Record<string, unknown>;
  members?: string[];
  isAggregate?: boolean;
};

export type GraphNode = {
  id: string;
  type: TraceNodeKind;
  position: { x: number; y: number };
  data: GraphNodeData;
  parentId?: string;
  extent?: 'parent';
};

export type GraphEdge = {
  id: string;
  source: string;
  target: string;
  type: 'hierarchy' | 'derived' | 'aggregate';
  label?: string;
  animated?: boolean;
};

export type BuildGraphStats = {
  spans: number;
  events: number;
  points: number;
  unknown: number;
  collapsed: number;
};

export type BuildGraphResult = {
  nodes: GraphNode[];
  edges: GraphEdge[];
  unknownEvents: TraceEvent[];
  stats: BuildGraphStats;
};
