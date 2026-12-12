import type { GraphNode, TraceSpan } from '@/components/SessionTrace/types';
import type { EndpointOwner } from '@/services/ant-design-pro/api';
import type {
  RuntimeJudgmentStatus,
  RuntimeJudgmentVerdict,
} from '@/services/axivow/judgments';
import type { SessionTrace } from '@/services/axivow/runtime';

/** Agent 会话重设计原型的数据类型。数据集中在 data.ts，页面只依赖这些类型。 */

/** 产品标识沿用后端 `agent_product`，不限定具体 Agent 实现。 */
export type AgentProduct = string;

export type TerminalStatus = 'online' | 'offline' | 'degraded';

export type SessionRunStatus = 'active' | 'ended';

/** 未定不是低危：没有确定结论时单独使用 unknown，不计入风险等级排序。 */
export type SecurityLevel = 'high' | 'medium' | 'low' | 'unknown';

export type ReceiptState = 'confirmed' | 'pending' | 'not-required';

/** 采集状态只反映实际观测：收到事件即已上报，未收到即未触发。 */
export type CollectionState =
  | 'reported'
  | 'not-reported'
  | 'not-triggered'
  | 'unrecognized';

export type ReplayItemKind =
  | 'user'
  | 'assistant'
  | 'tool'
  | 'subagent'
  | 'judgment'
  | 'policy'
  | 'receipt'
  | 'telemetry';

export type ItemStatus =
  | 'ok'
  | 'error'
  | 'blocked'
  | 'pending'
  | 'running'
  | 'observed';

export type EventSource = {
  eventId: string;
  sequence: number;
  nativeEventName: string;
  product: AgentProduct;
  surface: string;
  observedAt: string;
  recognized: boolean;
  payload: Record<string, unknown>;
};

/** 证据引用既可指向回放节点，也可指向一条原始事件。 */
export type EvidenceRef = {
  id: string;
  label: string;
  itemId?: string;
  eventId?: string;
};

export type DecisionInfo = {
  id: string;
  ruleId: string;
  action: 'block' | 'alert' | 'allow' | 'redact';
  at: string;
  detail: string;
};

export type ReceiptInfo = {
  state: ReceiptState;
  at?: string;
  detail: string;
};

export type ReplayItem = {
  id: string;
  kind: ReplayItemKind;
  at: string;
  title: string;
  summary?: string;
  status?: ItemStatus;
  target?: string;
  args?: Record<string, unknown>;
  result?: string;
  event?: EventSource;
  evidence?: EvidenceRef[];
  judgmentId?: string;
  decision?: DecisionInfo;
  receipt?: ReceiptInfo;
};

export type ReplayTurn = {
  id: string;
  index: number;
  prompt: string;
  startedAt: string;
  endedAt?: string;
  items: ReplayItem[];
  riskLevel?: SecurityLevel;
};

export type Judgment = {
  id: string;
  title: string;
  severity: SecurityLevel;
  status?: RuntimeJudgmentStatus;
  verdict?: RuntimeJudgmentVerdict;
  shadow?: boolean;
  summary: string;
  observedAt: string;
  turnIndex: number;
  relatedItemIds: string[];
  evidence: EvidenceRef[];
  decision?: DecisionInfo;
  receipt?: ReceiptInfo;
};

export type CoverageRow = {
  key: string;
  source: string;
  state: CollectionState;
  lastReportAt?: string;
  rawCount?: number;
  unrecognizedCount?: number;
  note?: string;
};

export type SessionListItem = {
  id: string;
  shortId: string;
  title: string;
  product: AgentProduct;
  productVersion: string;
  terminalId: string;
  terminalName: string;
  terminalStatus: TerminalStatus;
  terminalLastReportAt: string;
  /** 组织登记的终端归属人；null/undefined 表示未登记。 */
  terminalOwner?: EndpointOwner | null;
  osUser: string;
  status: SessionRunStatus;
  startedAt: string;
  lastEventAt: string;
  endedAt?: string;
  riskCount: number;
  blockedCount: number;
  anomalyCount: number;
  rawEventCount: number;
  unrecognizedCount: number;
  summary: string;
  highestRisk?: SecurityLevel;
};

export type SessionDetail = {
  session: SessionListItem;
  turns: ReplayTurn[];
  judgments: Judgment[];
  coverage: CoverageRow[];
  trace: SessionTrace;
  collectionNote?: string;
  /** AI 研判读取失败或不可用时的显式说明；空态不能等同于“没有风险”。 */
  judgmentNote?: string;
  reportDelay?: boolean;
  lastRefreshedAt: string;
};

export type Terminal = {
  id: string;
  hostname: string;
  os: string;
  arch: string;
  ip: string;
  status: TerminalStatus;
  lastReportAt: string;
  products: AgentProduct[];
  /** 组织登记的终端归属人；null 表示未登记。 */
  owner?: EndpointOwner | null;
};

export type SessionView = 'replay' | 'trace' | 'judgment' | 'coverage';

export type TraceMode = 'graph' | 'waterfall' | 'events';

export type BrowserView = 'sessions' | 'terminals';

export type QuickFilter = 'all' | 'active' | 'ended' | 'risky' | 'anomaly';

export type EvidenceSelection =
  | { type: 'item'; item: ReplayItem; turnIndex: number; event?: EventSource }
  | { type: 'event'; event: EventSource }
  | { type: 'judgment'; judgment: Judgment; event?: EventSource }
  | { type: 'node'; node: GraphNode; event?: EventSource }
  | { type: 'span'; span: TraceSpan; event?: EventSource };
