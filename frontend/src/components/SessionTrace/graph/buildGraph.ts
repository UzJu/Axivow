import { getIntl } from '@umijs/max';
import { lookupEvent, primaryProfile, selectProfiles } from '../profiles';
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
  TurnPromptState,
  UnknownEventGroup,
} from '../types';
import { aggregateToolSpans } from './aggregate';

/** 内部探针事件前缀：不进入节点，也不计入未知事件。 */
const INTERNAL_EVENT_PREFIX = 'Axivow';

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

const UNKNOWN_REASON_ORDER: Record<UnknownEventGroup['reason'], number> = {
  other_family: 0,
  unmapped: 1,
  unplaced: 2,
};

function sortUnknownGroups(
  groups: Iterable<UnknownEventGroup>,
): UnknownEventGroup[] {
  return [...groups].sort(
    (a, b) =>
      UNKNOWN_REASON_ORDER[a.reason] - UNKNOWN_REASON_ORDER[b.reason] ||
      b.count - a.count ||
      a.name.localeCompare(b.name),
  );
}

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

const POLICY_ACTION_LABELS: Record<string, string> = {
  block: '阻断',
  deny: '阻断',
  denied: '阻断',
  would_block: '建议阻断',
  redact: '改写',
  redacted: '改写',
  rewrite: '改写',
  would_redact: '建议改写',
  allow: '放行',
  observe: '观察',
  observed: '观察',
  alert: '告警',
  detected: '仅检测',
  not_applied: '未应用',
};

function policySuffix(value: string): string {
  const separator = value.lastIndexOf(':');
  return separator >= 0 && separator < value.length - 1
    ? value.slice(separator + 1)
    : value;
}

function policyActionLabel(value: string): string {
  return POLICY_ACTION_LABELS[value.trim().toLowerCase()] ?? value;
}

function policyLabel(span: TraceSpan): string {
  const action = span.attributes?.action;
  if (typeof action === 'string' && action.length > 0) {
    return `策略 · ${policyActionLabel(action)}`;
  }
  return `策略 · ${policyActionLabel(policySuffix(span.name))}`;
}

const TURN_PROMPT_LIMIT = 40;

function compactText(value: unknown): string | undefined {
  if (typeof value !== 'string') {
    return undefined;
  }
  const compact = value.replace(/\s+/g, ' ').trim();
  return compact || undefined;
}

/** 按字符截断 prompt 摘要，避免把多字节字符切断。 */
export function promptExcerpt(
  value: unknown,
  limit = TURN_PROMPT_LIMIT,
): string | undefined {
  const text = compactText(value);
  if (!text) return undefined;
  const chars = Array.from(text);
  return chars.length > limit ? `${chars.slice(0, limit).join('')}…` : text;
}

function declaredPromptState(value: unknown): TurnPromptState | undefined {
  if (
    value === 'observed' ||
    value === 'not_observed' ||
    value === 'permission_denied' ||
    value === 'not_loaded'
  ) {
    return value;
  }
  return undefined;
}

/**
 * Agent 实际观测到 prompt（field_coverage=observed/truncated），但响应里没有正文，
 * 说明被敏感投影剥离，而不是未采集。field_coverage 本身不改写。
 */
function promptStrippedByPermission(event: TraceEvent): boolean {
  const entry = (event.field_coverage ?? []).find(
    (item) => item.field_path === 'prompt',
  );
  return entry?.state === 'observed' || entry?.state === 'truncated';
}

export type TurnPromptSummary = {
  state: TurnPromptState;
  excerpt?: string;
};

/**
 * Turn 节点摘要来自其起始事件（UserPromptSubmit）的 normalized_fields.prompt。
 * 产品差异由 Profile 的 span attributes.event_id 承载，前端不解析事件名。
 * - 跨窗口未返回事件时标 not_loaded；
 * - 事件在窗口内但无 prompt 时标 not_observed；
 * - 敏感投影剥离时按响应标记 permission_denied。
 */
export function summarizeTurnPrompt(
  span: TraceSpan,
  eventsById: Map<string, TraceEvent>,
): TurnPromptSummary {
  const attrs = span.attributes ?? {};
  if (declaredPromptState(attrs.prompt_state) === 'permission_denied') {
    return { state: 'permission_denied' };
  }
  // 跨窗口时后端可选的 prompt_excerpt 作为补充，不作为 P0 硬依赖。
  const attrExcerpt = promptExcerpt(attrs.prompt_excerpt);
  if (attrExcerpt) {
    return { state: 'observed', excerpt: attrExcerpt };
  }
  const eventId =
    typeof attrs.event_id === 'string' ? attrs.event_id.trim() : '';
  if (!eventId) {
    return { state: 'not_observed' };
  }
  const event = eventsById.get(eventId);
  if (!event) {
    return { state: 'not_loaded' };
  }
  const excerpt = promptExcerpt(event.normalized_fields?.prompt);
  if (excerpt) {
    return { state: 'observed', excerpt };
  }
  if (promptStrippedByPermission(event)) {
    return { state: 'permission_denied' };
  }
  const declared = declaredPromptState(attrs.prompt_state);
  return { state: declared === 'not_loaded' ? 'not_loaded' : 'not_observed' };
}

function spanLabel(span: TraceSpan): string {
  switch (span.kind) {
    case 'session':
      // Harness v2 把每个 run 画成 kind=session 的子节点，用 scope 区分；
      // 它不是持久会话本身，显示为“运行”。
      if (span.attributes?.scope === 'run') return '运行';
      if (span.attributes?.scope === 'legacy') return '历史会话';
      return '会话';
    case 'turn':
      return '轮次';
    case 'tool':
      return span.name;
    case 'subagent':
      return '子 Agent';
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

function spanData(
  span: TraceSpan,
  product: string,
  eventsById: Map<string, TraceEvent>,
): GraphNodeData {
  const kind: TraceNodeKind = isSpanKind(span.kind) ? span.kind : 'unknown';
  const data: GraphNodeData = {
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
  if (kind === 'turn') {
    const summary = summarizeTurnPrompt(span, eventsById);
    data.promptState = summary.state;
    if (summary.excerpt) {
      data.promptExcerpt = summary.excerpt;
      data.label = summary.excerpt;
    }
  }
  return data;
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

type SpanIndex = {
  byId: Map<string, TraceSpan>;
  children: Map<string, TraceSpan[]>;
  descendantCount: Map<string, number>;
  descendantKinds: Map<string, Map<string, number>>;
};

function buildSpanIndex(spans: TraceSpan[]): SpanIndex {
  const byId = new Map(spans.map((span) => [span.span_id, span]));
  const children = new Map<string, TraceSpan[]>();
  for (const span of spans) {
    if (!span.parent_span_id) continue;
    const list = children.get(span.parent_span_id);
    if (list) list.push(span);
    else children.set(span.parent_span_id, [span]);
  }
  const descendantCount = new Map<string, number>();
  const descendantKinds = new Map<string, Map<string, number>>();
  const visit = (id: string) => {
    const cached = descendantCount.get(id);
    if (cached !== undefined) return cached;
    let total = 0;
    const kinds = new Map<string, number>();
    for (const child of children.get(id) ?? []) {
      total += 1 + visit(child.span_id);
      kinds.set(child.kind, (kinds.get(child.kind) ?? 0) + 1);
      for (const [kind, count] of descendantKinds.get(child.span_id) ?? []) {
        kinds.set(kind, (kinds.get(kind) ?? 0) + count);
      }
    }
    descendantCount.set(id, total);
    descendantKinds.set(id, kinds);
    return total;
  };
  for (const span of spans) visit(span.span_id);
  return { byId, children, descendantCount, descendantKinds };
}

function descendantsOf(index: SpanIndex, rootId: string): Set<string> {
  const keep = new Set<string>([rootId]);
  const stack = [rootId];
  while (stack.length) {
    const id = stack.pop() as string;
    for (const child of index.children.get(id) ?? []) {
      if (keep.has(child.span_id)) continue;
      keep.add(child.span_id);
      stack.push(child.span_id);
    }
  }
  return keep;
}

/**
 * Pick the spans rendered for a graph view.
 *
 * - Overview: session and turn intervals only. Their tool/subagent descendants
 *   are represented by a child count on the interval node, not as hundreds of
 *   siblings. Root spans are kept so orphaned runs remain visible.
 * - Focus: the selected interval plus its full subtree.
 */
function viewSpans(
  allSpans: TraceSpan[],
  index: SpanIndex,
  focus?: string,
): TraceSpan[] {
  if (focus) {
    const root = index.byId.get(focus);
    if (root) {
      const keep = descendantsOf(index, root.span_id);
      return allSpans.filter((span) => keep.has(span.span_id));
    }
  }
  const keep = new Set<string>();
  for (const span of allSpans) {
    if (span.kind === 'session' || span.kind === 'turn') {
      keep.add(span.span_id);
    }
  }
  for (const span of allSpans) {
    if (!span.parent_span_id && !keep.has(span.span_id)) {
      keep.add(span.span_id);
    }
  }
  for (const span of allSpans) {
    if (
      span.kind === 'policy' &&
      span.parent_span_id &&
      keep.has(span.parent_span_id)
    ) {
      keep.add(span.span_id);
    }
  }
  return allSpans.filter((span) => keep.has(span.span_id));
}

/**
 * Turn options for optional navigation. The default graph is complete; this
 * selector only narrows it when an operator wants to study one turn.
 */
export function turnOptions(trace: SessionTrace) {
  const spans = sortedSpans(trace.spans ?? []);
  const index = buildSpanIndex(spans);
  return spans
    .filter((span) => span.kind === 'turn')
    .map((span, position) => ({
      id: span.span_id,
      label: `轮次 ${position + 1}`,
      startedAt: span.started_at,
      spanCount: (index.descendantCount.get(span.span_id) ?? 0) + 1,
    }));
}

/**
 * React Flow 要求父节点出现在子节点之前。区间按开始时间排序时，父子同刻
 * 可能因 span_id 字典序把子节点排在前面；这里做一次稳定的父先于子排序，
 * 不改变同层节点的相对顺序。
 */
function orderParentsFirst(nodes: GraphNode[]): GraphNode[] {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const state = new Map<string, 1 | 2>();
  const ordered: GraphNode[] = [];
  const visit = (node: GraphNode) => {
    const current = state.get(node.id);
    if (current === 2 || current === 1) return;
    state.set(node.id, 1);
    const parent = node.parentId ? byId.get(node.parentId) : undefined;
    if (parent) visit(parent);
    state.set(node.id, 2);
    ordered.push(node);
  };
  for (const node of nodes) visit(node);
  return ordered;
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
  options: { aggregate?: boolean; focus?: string; points?: boolean } = {},
): BuildGraphResult {
  const product = trace.session?.agent_product ?? '';
  const allSpans = sortedSpans(trace.spans ?? []);
  const eventsById = new Map(
    (trace.events ?? []).map((event) => [event.event_id, event]),
  );
  const spanIndex = buildSpanIndex(allSpans);
  // The default graph is complete. A focus only narrows the canvas when the
  // operator explicitly picks one turn; nothing is collapsed automatically.
  const spans = options.focus
    ? viewSpans(allSpans, spanIndex, options.focus)
    : allSpans;
  const spanIds = new Set(spans.map((span) => span.span_id));

  const nodes: GraphNode[] = [];
  const edges: GraphEdge[] = [];

  for (const span of spans) {
    const data = spanData(span, product, eventsById);
    const descendants = spanIndex.descendantCount.get(span.span_id) ?? 0;
    if (descendants > 0) {
      const kinds = spanIndex.descendantKinds.get(span.span_id);
      data.attributes = {
        ...data.attributes,
        child_count: descendants,
        tool_count: kinds?.get('tool') ?? 0,
        subagent_count: kinds?.get('subagent') ?? 0,
        policy_count: kinds?.get('policy') ?? 0,
      };
    }
    nodes.push({
      id: span.span_id,
      type: data.kind,
      position: { x: 0, y: 0 },
      data,
      // Focus views can exclude the parent span (for example the session root
      // when focusing one turn). A dangling parentId makes React Flow warn and
      // can hide the node, so keep the hierarchy only when the parent is present.
      parentId:
        span.parent_span_id && spanIds.has(span.parent_span_id)
          ? span.parent_span_id
          : undefined,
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
  const primary = primaryProfile(trace);
  const sessionSpan = spans.find((span) => span.kind === 'session');
  const unknownEvents: TraceEvent[] = [];
  const unknownGroups = new Map<string, UnknownEventGroup>();
  // 记录未纳入主图的原因，使提示能说明具体是哪些事件、为什么没进图，
  // 而不是只给出一个无法核对的笼统原因。
  const noteUnknown = (
    event: TraceEvent,
    reason: UnknownEventGroup['reason'],
  ) => {
    unknownEvents.push(event);
    const name =
      event.native_event_name ||
      getIntl().formatMessage({
        id: 'component.sessionTrace.buildGraph.unnamedEvent',
        defaultMessage: '(未命名事件)',
      });
    const key = `${reason}\u0000${name}`;
    const existing = unknownGroups.get(key);
    if (existing) {
      existing.count += 1;
      return;
    }
    unknownGroups.set(key, { reason, name, count: 1 });
  };
  const pointGroups = new Map<
    string,
    {
      parent: TraceSpan;
      name: string;
      events: TraceEvent[];
      match: NonNullable<ReturnType<typeof lookupEvent>>;
    }
  >();
  const pointCounts = new Map<string, number>();
  let points = 0;

  for (const event of sortedEvents(trace.events ?? [])) {
    if (isInternalEvent(event.native_event_name)) {
      continue;
    }
    const match = lookupEvent(profiles, event.native_event_name);
    if (!match) {
      noteUnknown(event, 'unmapped');
      continue;
    }
    // Only the dominant family may contribute nodes. Events from a parallel
    // family (Claude Hooks + Mods in one session) are kept in the event tabs
    // instead of creating a second, disconnected tree.
    if (primary && match.profile.profile_id !== primary.profile_id) {
      noteUnknown(event, 'other_family');
      continue;
    }
    if (match.event.role !== 'point') {
      continue;
    }

    const parent = pickParentSpan(spans, event.observed_at) ?? sessionSpan;
    // A point event with no containing interval cannot be placed without
    // inventing a parent; keep it out of the canvas rather than stacking
    // unconnected nodes in a column.
    if (!parent) {
      if (!options.focus) noteUnknown(event, 'unplaced');
      continue;
    }
    points += 1;
    if (options.points === false) {
      // Explicitly turning points off reports their volume on the parent; the
      // event tab still lists every raw record.
      pointCounts.set(
        parent.span_id,
        (pointCounts.get(parent.span_id) ?? 0) + 1,
      );
      continue;
    }
    const key = `${parent.span_id}\u0000${event.native_event_name}`;
    const group = pointGroups.get(key);
    if (group) {
      group.events.push(event);
    } else {
      pointGroups.set(key, {
        parent,
        name: event.native_event_name,
        events: [event],
        match,
      });
    }
  }

  for (const [spanId, count] of pointCounts) {
    const node = nodes.find((candidate) => candidate.id === spanId);
    if (node) {
      node.data.attributes = {
        ...node.data.attributes,
        point_count: count,
      };
    }
  }

  // High-frequency Mods events (telemetry, UI, tool.check) would otherwise
  // produce hundreds of sibling nodes. Collapse equal events under the same
  // parent into one counted node; members stay addressable in the details.
  for (const group of pointGroups.values()) {
    const first = group.events[0];
    const count = group.events.length;
    // A lone event keeps its own id so existing links and detail lookups stay
    // stable; only repeated events under one parent become a counted node.
    const nodeId =
      count > 1
        ? `evtgrp:${group.parent.span_id}:${group.name}`
        : `evt:${first.event_id}`;
    nodes.push({
      id: nodeId,
      type: 'event',
      position: { x: 0, y: 0 },
      data: {
        kind: 'event',
        label: count > 1 ? `${group.name} ×${count}` : group.name,
        nativeEventName: group.name,
        status: count > 1 ? undefined : group.match.event.end_status,
        product: first.agent_product || product,
        profileId: group.match.profile.profile_id,
        fidelity: group.match.profile.fidelity,
        pairingConfidence: 'none',
        startedAt: first.observed_at,
        attributes: count > 1 ? { count } : (first.normalized_fields ?? {}),
        members:
          count > 1 ? group.events.map((event) => event.event_id) : undefined,
        isAggregate: count > 1,
      },
      parentId: group.parent.span_id,
    });
    edges.push({
      id: `d:${group.parent.span_id}->${nodeId}`,
      source: group.parent.span_id,
      target: nodeId,
      type: 'derived',
    });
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
    nodes: orderParentsFirst(resultNodes),
    edges: resultEdges,
    unknownEvents,
    unknownGroups: sortUnknownGroups(unknownGroups.values()),
    stats: {
      spans: trace.spans?.length ?? 0,
      events: trace.events?.length ?? 0,
      points,
      unknown: unknownEvents.length,
      collapsed,
    },
  };
}
