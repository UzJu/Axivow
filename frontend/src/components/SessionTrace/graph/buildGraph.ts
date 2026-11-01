import { lookupEvent, selectProfiles } from '../profiles';
import type {
  BuildGraphResult,
  GraphEdge,
  GraphNode,
  GraphNodeData,
  PairingConfidence,
  SessionTrace,
  TraceEvent,
  TraceNodeKind,
  TraceSpan,
} from '../types';
import { aggregateToolSpans } from './aggregate';

/** 内部探针事件前缀：不进入节点，也不计入未知事件。 */
const INTERNAL_EVENT_PREFIX = 'Axivow';

const DERIVED_EDGE_LABEL = '按时间归属';

/** 点事件归属父节点时的类型优先级：tool > subagent > turn > session。 */
const PARENT_PRIORITY: Partial<Record<TraceNodeKind, number>> = {
  tool: 4,
  subagent: 3,
  turn: 2,
  session: 1,
};

const SPAN_NODE_KINDS: readonly TraceNodeKind[] = [
  'session',
  'turn',
  'tool',
  'subagent',
  'policy',
];

function parseTime(value?: string): number | undefined {
  if (!value) {
    return undefined;
  }
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

function durationBetween(
  startedAt?: string,
  endedAt?: string,
): number | undefined {
  const start = parseTime(startedAt);
  const end = parseTime(endedAt);
  if (start === undefined || end === undefined) {
    return undefined;
  }
  return Math.max(0, end - start);
}

function isInternalEvent(nativeEventName: string): boolean {
  return nativeEventName.startsWith(INTERNAL_EVENT_PREFIX);
}

function isSpanKind(kind: string): kind is TraceNodeKind {
  return (SPAN_NODE_KINDS as readonly string[]).includes(kind);
}

function sortedSpans(spans: TraceSpan[]): TraceSpan[] {
  return spans
    .map((span, index) => ({ span, index }))
    .sort((left, right) => {
      const leftStart = parseTime(left.span.started_at);
      const rightStart = parseTime(right.span.started_at);
      if (
        leftStart !== undefined &&
        rightStart !== undefined &&
        leftStart !== rightStart
      ) {
        return leftStart - rightStart;
      }
      if (leftStart === undefined && rightStart !== undefined) {
        return 1;
      }
      if (leftStart !== undefined && rightStart === undefined) {
        return -1;
      }
      const byId = left.span.span_id.localeCompare(right.span.span_id);
      return byId !== 0 ? byId : left.index - right.index;
    })
    .map((entry) => entry.span);
}

function policyLabel(span: TraceSpan): string {
  const action = span.attributes?.action;
  if (typeof action === 'string' && action.length > 0) {
    return `policy:${action}`;
  }
  const separator = span.name.lastIndexOf(':');
  if (separator >= 0 && separator < span.name.length - 1) {
    return `policy:${span.name.slice(separator + 1)}`;
  }
  return `policy:${span.name}`;
}

function spanLabel(span: TraceSpan): string {
  switch (span.kind) {
    case 'session':
      return 'Session';
    case 'turn':
      return 'Turn';
    case 'tool':
      return span.name;
    case 'subagent':
      return 'Subagent';
    case 'policy':
      return policyLabel(span);
    default:
      return span.name;
  }
}

function toolPairingConfidence(span: TraceSpan): PairingConfidence {
  const attributes = span.attributes ?? {};
  if (attributes.pairing === 'native_id') {
    return 'exact';
  }
  if (
    typeof attributes.tool_name === 'string' &&
    attributes.tool_name.trim() !== ''
  ) {
    return 'inferred';
  }
  return 'none';
}

function spanData(span: TraceSpan, product: string): GraphNodeData {
  const kind: TraceNodeKind = isSpanKind(span.kind) ? span.kind : 'unknown';
  return {
    kind,
    label: spanLabel(span),
    status: span.status,
    product,
    pairingConfidence: kind === 'tool' ? toolPairingConfidence(span) : 'none',
    startedAt: span.started_at,
    endedAt: span.ended_at,
    durationMs: durationBetween(span.started_at, span.ended_at),
    attributes: span.attributes ?? {},
  };
}

function containsTime(span: TraceSpan, time: number): boolean {
  const start = parseTime(span.started_at);
  if (start === undefined || start > time) {
    return false;
  }
  const end = parseTime(span.ended_at);
  return end === undefined || end >= time;
}

/**
 * 取包含该时刻的 span 中优先级最高、且 start 最晚的一个。
 */
function pickParentSpan(
  spans: TraceSpan[],
  observedAt: string,
): TraceSpan | undefined {
  const time = parseTime(observedAt);
  if (time === undefined) {
    return undefined;
  }
  let best: TraceSpan | undefined;
  let bestPriority = -1;
  let bestStart = Number.NEGATIVE_INFINITY;
  for (const span of spans) {
    if (!containsTime(span, time)) {
      continue;
    }
    const priority = PARENT_PRIORITY[span.kind] ?? 0;
    const start = parseTime(span.started_at) ?? Number.NEGATIVE_INFINITY;
    if (
      priority > bestPriority ||
      (priority === bestPriority && start >= bestStart)
    ) {
      best = span;
      bestPriority = priority;
      bestStart = start;
    }
  }
  return best;
}

function sortedEvents(events: TraceEvent[]): TraceEvent[] {
  return [...events].sort((left, right) => {
    if (left.sequence !== right.sequence) {
      return left.sequence - right.sequence;
    }
    return left.event_id.localeCompare(right.event_id);
  });
}

/**
 * 将 SessionTrace 转换为可渲染的执行图（纯数据，无 React、无副作用）。
 *
 * 规则：
 * 1. spans 生成节点，parent_span_id 生成 hierarchy 边；
 * 2. profile 中声明为 point 的原始事件，按 observed_at 归属到包含它的 span，
 *    生成 event 节点与 derived 边；
 * 3. 不在任何 profile 中、且不是 Axivow* 内部事件的事件进入 unknownEvents；
 * 4. aggregate 为 true 时折叠重复的成功 tool 节点。
 *
 * 返回的节点/边顺序稳定：span 按 started_at（同时间按 span_id），
 * 事件按 sequence（同序按 event_id）。
 */
export function buildGraph(
  trace: SessionTrace,
  options: { aggregate?: boolean } = {},
): BuildGraphResult {
  const product = trace.session?.agent_product ?? '';
  const spans = sortedSpans(trace.spans ?? []);
  const spanIds = new Set(spans.map((span) => span.span_id));

  const nodes: GraphNode[] = [];
  const edges: GraphEdge[] = [];

  for (const span of spans) {
    const data = spanData(span, product);
    nodes.push({
      id: span.span_id,
      type: data.kind,
      position: { x: 0, y: 0 },
      data,
      parentId: span.parent_span_id,
    });
    if (span.parent_span_id && spanIds.has(span.parent_span_id)) {
      edges.push({
        id: `h:${span.parent_span_id}->${span.span_id}`,
        source: span.parent_span_id,
        target: span.span_id,
        type: 'hierarchy',
      });
    }
  }

  const profiles = selectProfiles(trace);
  const sessionSpan = spans.find((span) => span.kind === 'session');
  const unknownEvents: TraceEvent[] = [];
  let points = 0;

  for (const event of sortedEvents(trace.events ?? [])) {
    if (isInternalEvent(event.native_event_name)) {
      continue;
    }
    const match = lookupEvent(profiles, event.native_event_name);
    if (!match) {
      unknownEvents.push(event);
      continue;
    }
    if (match.event.role !== 'point') {
      continue;
    }

    const parent = pickParentSpan(spans, event.observed_at) ?? sessionSpan;
    const nodeId = `evt:${event.event_id}`;
    nodes.push({
      id: nodeId,
      type: 'event',
      position: { x: 0, y: 0 },
      data: {
        kind: 'event',
        label: event.native_event_name,
        nativeEventName: event.native_event_name,
        status: match.event.end_status,
        product: event.agent_product || product,
        profileId: match.profile.profile_id,
        fidelity: match.profile.fidelity,
        pairingConfidence: 'none',
        startedAt: event.observed_at,
        attributes: event.normalized_fields ?? {},
      },
    });
    points += 1;

    if (parent) {
      edges.push({
        id: `d:${parent.span_id}->${nodeId}`,
        source: parent.span_id,
        target: nodeId,
        type: 'derived',
        label: DERIVED_EDGE_LABEL,
      });
    }
  }

  let resultNodes = nodes;
  let resultEdges = edges;
  let collapsed = 0;
  if (options.aggregate) {
    const aggregated = aggregateToolSpans(nodes, edges);
    resultNodes = aggregated.nodes;
    resultEdges = aggregated.edges;
    collapsed = aggregated.collapsed;
  }

  return {
    nodes: resultNodes,
    edges: resultEdges,
    unknownEvents,
    stats: {
      spans: trace.spans?.length ?? 0,
      events: trace.events?.length ?? 0,
      points,
      unknown: unknownEvents.length,
      collapsed,
    },
  };
}
