import { describe, expect, it } from 'vitest';
import type {
  GraphEdge,
  GraphNode,
  SessionTrace,
  TraceEvent,
  TraceProfile,
  TraceSpan,
} from '../types';
import { buildGraph } from './buildGraph';
import { layoutGraph } from './layout';
import { absoluteRects } from './routing';

const BASE_TIME = Date.parse('2026-01-01T00:00:00.000Z');

function at(offsetSeconds: number): string {
  return new Date(BASE_TIME + offsetSeconds * 1000).toISOString();
}

function span(
  overrides: Partial<TraceSpan> & Pick<TraceSpan, 'span_id'>,
): TraceSpan {
  return {
    trace_id: 'trace-1',
    session_id: 'session-1',
    name: 'span',
    kind: 'turn',
    status: 'ok',
    started_at: at(0),
    ...overrides,
  };
}

function event(
  overrides: Partial<TraceEvent> &
    Pick<
      TraceEvent,
      'event_id' | 'sequence' | 'native_event_name' | 'observed_at'
    >,
): TraceEvent {
  return {
    agent_product: 'claude-code',
    surface: 'hook',
    ...overrides,
  };
}

const claudeProfile: TraceProfile = {
  profile_id: 'claude-classic',
  agent_product: 'claude-code',
  family: 'claude',
  verified: true,
  fidelity: 'L2',
  hook_surface: 'settings-hooks',
  profile_version: '1',
  pairing: {
    turn_boundary: 'prompt_stop',
    tool_pairing: 'native_id',
    subagent_pairing: 'task',
  },
  events: [
    { name: 'SessionStart', role: 'session_start', node_kind: 'session' },
    { name: 'UserPromptSubmit', role: 'turn_start', node_kind: 'turn' },
    {
      name: 'PreToolUse',
      role: 'tool_start',
      pair_with: 'PostToolUse',
      node_kind: 'tool',
    },
    { name: 'PostToolUse', role: 'tool_end', node_kind: 'tool' },
    { name: 'Stop', role: 'turn_end', node_kind: 'turn' },
    { name: 'SessionEnd', role: 'session_end', node_kind: 'session' },
    { name: 'Notification', role: 'point', node_kind: 'event' },
  ],
};

const codexProfile: TraceProfile = {
  profile_id: 'codex-v1',
  agent_product: 'codex',
  family: 'codex',
  verified: true,
  fidelity: 'L1',
  hook_surface: 'codex-hooks',
  profile_version: '2',
  pairing: {
    turn_boundary: 'prompt_interrupt',
    tool_pairing: 'call_id',
    subagent_pairing: 'none',
  },
  events: [
    { name: 'SessionStart', role: 'session_start', node_kind: 'session' },
    { name: 'UserPromptSubmit', role: 'turn_start', node_kind: 'turn' },
    { name: 'PermissionRequest', role: 'point', node_kind: 'event' },
    { name: 'Interrupt', role: 'turn_end', node_kind: 'turn' },
    { name: 'Stop', role: 'turn_end', node_kind: 'turn' },
    { name: 'SessionEnd', role: 'session_end', node_kind: 'session' },
  ],
};

function findNode(nodes: GraphNode[], id: string): GraphNode | undefined {
  return nodes.find((node) => node.id === id);
}

function findEdge(
  edges: GraphEdge[],
  source: string,
  target: string,
  type?: GraphEdge['type'],
): GraphEdge | undefined {
  return edges.find(
    (edge) =>
      edge.source === source &&
      edge.target === target &&
      (!type || edge.type === type),
  );
}

/** fixture A：Claude Code 会话，含一个点事件和一个未知事件。 */
function claudeTrace(): SessionTrace {
  return {
    session: { id: 'session-1', agent_product: 'claude-code' },
    spans: [
      span({
        span_id: 's1',
        name: 'session',
        kind: 'session',
        started_at: at(0),
        ended_at: at(60),
      }),
      span({
        span_id: 't1',
        parent_span_id: 's1',
        name: 'turn',
        kind: 'turn',
        started_at: at(1),
        ended_at: at(50),
        attributes: { event_id: 'e1' },
      }),
      span({
        span_id: 'tool1',
        parent_span_id: 't1',
        name: 'tool:Bash',
        kind: 'tool',
        started_at: at(10),
        ended_at: at(20),
        attributes: {
          tool_name: 'Bash',
          tool_input: { command: 'ls' },
          pairing: 'native_id',
        },
      }),
    ],
    events: [
      event({
        event_id: 'e1',
        sequence: 1,
        native_event_name: 'UserPromptSubmit',
        observed_at: at(1),
      }),
      event({
        event_id: 'e2',
        sequence: 2,
        native_event_name: 'PreToolUse',
        observed_at: at(10),
      }),
      event({
        event_id: 'e3',
        sequence: 3,
        native_event_name: 'PostToolUse',
        observed_at: at(20),
      }),
      event({
        event_id: 'e4',
        sequence: 4,
        native_event_name: 'Notification',
        observed_at: at(15),
      }),
      event({
        event_id: 'e5',
        sequence: 5,
        native_event_name: 'MysteryEvent',
        observed_at: at(25),
      }),
      event({
        event_id: 'e6',
        sequence: 6,
        native_event_name: 'AxivowCoverageGap',
        observed_at: at(26),
      }),
    ],
    policy_decisions: [],
    trace_profiles: [claudeProfile],
  };
}

/** fixture B：Codex 会话，Interrupt 关闭 turn，PermissionRequest 为点事件。 */
function codexTrace(): SessionTrace {
  return {
    session: { id: 'session-2', agent_product: 'codex' },
    spans: [
      span({
        span_id: 'cs',
        name: 'session',
        kind: 'session',
        started_at: at(0),
        ended_at: at(60),
      }),
      span({
        span_id: 'ct',
        parent_span_id: 'cs',
        name: 'turn',
        kind: 'turn',
        status: 'interrupted',
        started_at: at(1),
        ended_at: at(30),
      }),
    ],
    events: [
      event({
        event_id: 'ce1',
        sequence: 1,
        agent_product: 'codex',
        native_event_name: 'SessionStart',
        observed_at: at(0),
      }),
      event({
        event_id: 'ce2',
        sequence: 2,
        agent_product: 'codex',
        native_event_name: 'UserPromptSubmit',
        observed_at: at(1),
      }),
      event({
        event_id: 'ce3',
        sequence: 3,
        agent_product: 'codex',
        native_event_name: 'PermissionRequest',
        observed_at: at(15),
      }),
      event({
        event_id: 'ce4',
        sequence: 4,
        agent_product: 'codex',
        native_event_name: 'Interrupt',
        observed_at: at(30),
      }),
      event({
        event_id: 'ce5',
        sequence: 5,
        agent_product: 'codex',
        native_event_name: 'SessionEnd',
        observed_at: at(31),
      }),
    ],
    policy_decisions: [],
    // Claude profile 不匹配当前会话产品，必须被过滤。
    trace_profiles: [claudeProfile, codexProfile],
  };
}

/** fixture C：两个同名工具，各自带 policy 决定。 */
function policyTrace(): SessionTrace {
  return {
    session: { id: 'session-3', agent_product: 'claude-code' },
    spans: [
      span({
        span_id: 'ps',
        name: 'session',
        kind: 'session',
        started_at: at(0),
        ended_at: at(60),
      }),
      span({
        span_id: 'pt',
        parent_span_id: 'ps',
        name: 'turn',
        kind: 'turn',
        started_at: at(1),
        ended_at: at(40),
      }),
      span({
        span_id: 'tool-a',
        parent_span_id: 'pt',
        name: 'tool:Bash',
        kind: 'tool',
        started_at: at(5),
        ended_at: at(10),
        attributes: { tool_name: 'Bash', pairing: 'native_id' },
      }),
      span({
        span_id: 'tool-b',
        parent_span_id: 'pt',
        name: 'tool:Bash',
        kind: 'tool',
        started_at: at(15),
        ended_at: at(20),
        attributes: { tool_name: 'Bash', pairing: 'native_id' },
      }),
      span({
        span_id: 'policy-a',
        parent_span_id: 'tool-a',
        name: 'policy:denied',
        kind: 'policy',
        started_at: at(5),
        attributes: { action: 'denied' },
      }),
      span({
        span_id: 'policy-b',
        parent_span_id: 'tool-b',
        name: 'policy:denied',
        kind: 'policy',
        started_at: at(15),
        attributes: { action: 'denied' },
      }),
    ],
    events: [
      event({
        event_id: 'pd-a',
        sequence: 1,
        native_event_name: 'AxivowPolicyDecision',
        observed_at: at(5),
      }),
      event({
        event_id: 'pd-b',
        sequence: 2,
        native_event_name: 'AxivowPolicyDecision',
        observed_at: at(15),
      }),
    ],
    policy_decisions: [
      {
        event_id: 'pd-a',
        policy_id: 'policy-1',
        action: 'denied',
        observed_at: at(5),
      },
      {
        event_id: 'pd-b',
        policy_id: 'policy-1',
        action: 'denied',
        observed_at: at(15),
      },
    ],
  };
}

/** fixture D：两个同名成功工具，无 policy 决定。 */
function duplicateToolTrace(): SessionTrace {
  return {
    session: { id: 'session-4', agent_product: 'claude-code' },
    spans: [
      span({
        span_id: 'ds',
        name: 'session',
        kind: 'session',
        started_at: at(0),
        ended_at: at(60),
      }),
      span({
        span_id: 'dt',
        parent_span_id: 'ds',
        name: 'turn',
        kind: 'turn',
        started_at: at(1),
        ended_at: at(40),
      }),
      span({
        span_id: 'tool-a',
        parent_span_id: 'dt',
        name: 'tool:Bash',
        kind: 'tool',
        started_at: at(5),
        ended_at: at(10),
        attributes: { tool_name: 'Bash' },
      }),
      span({
        span_id: 'tool-b',
        parent_span_id: 'dt',
        name: 'tool:Bash',
        kind: 'tool',
        started_at: at(15),
        ended_at: at(25),
        attributes: { tool_name: 'Bash' },
      }),
    ],
    events: [],
    policy_decisions: [],
  };
}

describe('buildGraph — fixture A: Claude Code session', () => {
  const result = buildGraph(claudeTrace());

  it('creates session, turn and tool nodes from spans', () => {
    expect(findNode(result.nodes, 's1')?.type).toBe('session');
    expect(findNode(result.nodes, 's1')?.data.label).toBe('Session');
    expect(findNode(result.nodes, 't1')?.type).toBe('turn');
    expect(findNode(result.nodes, 't1')?.data.label).toBe('Turn');
    expect(findNode(result.nodes, 't1')?.data.promptState).toBe('not_observed');
    expect(findNode(result.nodes, 'tool1')?.type).toBe('tool');
    expect(findNode(result.nodes, 'tool1')?.data.label).toBe('tool:Bash');
  });

  it('carries span attributes, status and duration', () => {
    const tool = findNode(result.nodes, 'tool1');
    expect(tool?.data.status).toBe('ok');
    expect(tool?.data.durationMs).toBe(10_000);
    expect(tool?.data.attributes).toEqual({
      tool_name: 'Bash',
      tool_input: { command: 'ls' },
      pairing: 'native_id',
    });
    expect(tool?.data.pairingConfidence).toBe('exact');
  });

  it('builds hierarchy edges from parent_span_id', () => {
    expect(findEdge(result.edges, 's1', 't1', 'hierarchy')).toBeDefined();
    expect(findEdge(result.edges, 't1', 'tool1', 'hierarchy')).toBeDefined();
  });

  it('drops a parentId when the focus view excludes that parent', () => {
    const focused = buildGraph(claudeTrace(), { focus: 't1' });
    const turn = findNode(focused.nodes, 't1');
    const tool = findNode(focused.nodes, 'tool1');

    // Session root is not part of a single-turn focus; keeping the dangling
    // parentId would make React Flow warn and can hide the turn.
    expect(turn?.parentId).toBeUndefined();
    expect(tool?.parentId).toBe('t1');
  });

  it('attaches the point event to the innermost containing span', () => {
    const pointNode = findNode(result.nodes, 'evt:e4');
    expect(pointNode?.type).toBe('event');
    expect(pointNode?.data.nativeEventName).toBe('Notification');
    expect(pointNode?.data.profileId).toBe('claude-classic');
    expect(pointNode?.parentId).toBe('tool1');
    const edge = findEdge(result.edges, 'tool1', 'evt:e4', 'derived');
    expect(edge).toBeDefined();
    // 不应挂到 turn 或 session 上。
    expect(findEdge(result.edges, 't1', 'evt:e4')).toBeUndefined();
    expect(findEdge(result.edges, 's1', 'evt:e4')).toBeUndefined();
  });

  it('separates unknown events and drops Axivow internal events', () => {
    expect(result.unknownEvents.map((unknown) => unknown.event_id)).toEqual([
      'e5',
    ]);
    expect(result.unknownGroups).toEqual([
      { reason: 'unmapped', name: 'MysteryEvent', count: 1 },
    ]);
    expect(findNode(result.nodes, 'evt:e5')).toBeUndefined();
    expect(findNode(result.nodes, 'evt:e6')).toBeUndefined();
    expect(result.nodes.some((node) => node.id.includes('e6'))).toBe(false);
  });

  it('reports stats', () => {
    expect(result.stats).toEqual({
      spans: 3,
      events: 6,
      points: 1,
      unknown: 1,
      collapsed: 0,
    });
  });

  it('collapses repeated point events under the same parent', () => {
    const trace = claudeTrace();
    trace.events = [
      ...trace.events.slice(0, 3),
      event({
        event_id: 'n1',
        sequence: 4,
        native_event_name: 'Notification',
        observed_at: at(11),
      }),
      event({
        event_id: 'n2',
        sequence: 5,
        native_event_name: 'Notification',
        observed_at: at(12),
      }),
    ];

    const collapsed = buildGraph(trace);
    const node = findNode(collapsed.nodes, 'evtgrp:tool1:Notification');
    expect(node?.data.label).toBe('Notification ×2');
    expect(node?.data.members).toEqual(['n1', 'n2']);
    expect(node?.data.isAggregate).toBe(true);
    expect(
      collapsed.nodes.filter(
        (candidate) => candidate.data.nativeEventName === 'Notification',
      ),
    ).toHaveLength(1);
    expect(collapsed.stats.points).toBe(2);
  });
});

describe('buildGraph — Turn prompt summary', () => {
  it('uses the prompt from the turn event as the Turn label', () => {
    const trace = claudeTrace();
    trace.events = trace.events.map((entry) =>
      entry.event_id === 'e1'
        ? {
            ...entry,
            normalized_fields: {
              prompt: '  请检查 /tmp 下的文件\n并给出结论  ',
            },
          }
        : entry,
    );

    const turn = findNode(buildGraph(trace).nodes, 't1');
    expect(turn?.data.label).toBe('请检查 /tmp 下的文件 并给出结论');
    expect(turn?.data.promptExcerpt).toBe('请检查 /tmp 下的文件 并给出结论');
    expect(turn?.data.promptState).toBe('observed');
  });

  it('truncates long prompts to about 40 characters', () => {
    const trace = claudeTrace();
    trace.events = trace.events.map((entry) =>
      entry.event_id === 'e1'
        ? { ...entry, normalized_fields: { prompt: '长'.repeat(50) } }
        : entry,
    );

    const turn = findNode(buildGraph(trace).nodes, 't1');
    expect(turn?.data.label).toBe(`${'长'.repeat(40)}…`);
    expect(Array.from(turn?.data.label ?? '')).toHaveLength(41);
  });

  it('keeps Turn and marks not_loaded when the start event is outside the window', () => {
    const trace = claudeTrace();
    trace.events = trace.events.filter((entry) => entry.event_id !== 'e1');

    const turn = findNode(buildGraph(trace).nodes, 't1');
    expect(turn?.data.label).toBe('Turn');
    expect(turn?.data.promptState).toBe('not_loaded');
  });

  it('keeps Turn and marks permission_denied when prompt is stripped by permission', () => {
    const trace = claudeTrace();
    trace.events = trace.events.map((entry) =>
      entry.event_id === 'e1'
        ? { ...entry, normalized_fields: { prompt: '不该下发的正文' } }
        : entry,
    );
    trace.spans = trace.spans.map((entry) =>
      entry.span_id === 't1'
        ? {
            ...entry,
            attributes: { event_id: 'e1', prompt_state: 'permission_denied' },
          }
        : entry,
    );

    const turn = findNode(buildGraph(trace).nodes, 't1');
    expect(turn?.data.label).toBe('Turn');
    expect(turn?.data.promptState).toBe('permission_denied');
    expect(turn?.data.promptExcerpt).toBeUndefined();
  });

  it('marks permission_denied when field coverage shows prompt was observed but stripped', () => {
    const trace = claudeTrace();
    trace.events = trace.events.map((entry) =>
      entry.event_id === 'e1'
        ? {
            ...entry,
            field_coverage: [{ field_path: 'prompt', state: 'observed' }],
          }
        : entry,
    );

    const turn = findNode(buildGraph(trace).nodes, 't1');
    expect(turn?.data.label).toBe('Turn');
    expect(turn?.data.promptState).toBe('permission_denied');
  });

  it('uses the optional prompt_excerpt for cross-window turns', () => {
    const trace = claudeTrace();
    trace.spans = trace.spans.map((entry) =>
      entry.span_id === 't1'
        ? {
            ...entry,
            attributes: { event_id: 'missing', prompt_excerpt: '旧窗口摘要' },
          }
        : entry,
    );

    const turn = findNode(buildGraph(trace).nodes, 't1');
    expect(turn?.data.label).toBe('旧窗口摘要');
    expect(turn?.data.promptState).toBe('observed');
  });
});

describe('buildGraph — fixture B: Codex session', () => {
  const result = buildGraph(codexTrace());

  it('keeps the interrupted turn status', () => {
    const turn = findNode(result.nodes, 'ct');
    expect(turn?.type).toBe('turn');
    expect(turn?.data.status).toBe('interrupted');
  });

  it('renders the PermissionRequest point event on the turn', () => {
    const pointNode = findNode(result.nodes, 'evt:ce3');
    expect(pointNode?.data.nativeEventName).toBe('PermissionRequest');
    expect(pointNode?.data.profileId).toBe('codex-v1');
    expect(findEdge(result.edges, 'ct', 'evt:ce3', 'derived')).toBeDefined();
  });

  it('uses only the Codex profile and produces no Claude-specific nodes', () => {
    expect(result.unknownEvents).toEqual([]);
    expect(
      result.nodes.some((node) => node.data.nativeEventName === 'Notification'),
    ).toBe(false);
    expect(
      result.nodes.some((node) => node.data.profileId === 'claude-classic'),
    ).toBe(false);
    expect(result.nodes.some((node) => node.type === 'tool')).toBe(false);
    expect(findNode(result.nodes, 'evt:ce4')).toBeUndefined();
  });
});

describe('buildGraph — fixture C: policy decisions prevent aggregation', () => {
  it('keeps two tools and two policy nodes when aggregate=false', () => {
    const result = buildGraph(policyTrace(), { aggregate: false });
    const toolNodes = result.nodes.filter((node) => node.type === 'tool');
    const policyNodes = result.nodes.filter((node) => node.type === 'policy');
    expect(toolNodes).toHaveLength(2);
    expect(policyNodes).toHaveLength(2);
    expect(policyNodes.map((node) => node.data.label)).toEqual([
      'policy:denied',
      'policy:denied',
    ]);
    expect(
      findEdge(result.edges, 'tool-a', 'policy-a', 'hierarchy'),
    ).toBeDefined();
    expect(
      findEdge(result.edges, 'tool-b', 'policy-b', 'hierarchy'),
    ).toBeDefined();
    expect(result.stats.points).toBe(0);
    expect(result.unknownEvents).toEqual([]);
  });

  it('still does not aggregate with aggregate=true because policy edges target tools', () => {
    const result = buildGraph(policyTrace(), { aggregate: true });
    expect(result.nodes.filter((node) => node.type === 'tool')).toHaveLength(2);
    expect(result.nodes.filter((node) => node.type === 'policy')).toHaveLength(
      2,
    );
    expect(result.nodes.some((node) => node.id.startsWith('agg:'))).toBe(false);
    expect(result.stats.collapsed).toBe(0);
  });
});

describe('buildGraph — fixture D: duplicate successful tools aggregate', () => {
  it('keeps both tools when aggregate is disabled', () => {
    const result = buildGraph(duplicateToolTrace(), { aggregate: false });
    expect(result.nodes.filter((node) => node.type === 'tool')).toHaveLength(2);
    expect(result.nodes.some((node) => node.data.isAggregate)).toBe(false);
  });

  it('collapses duplicates into one aggregate node when aggregate=true', () => {
    const result = buildGraph(duplicateToolTrace(), { aggregate: true });
    const aggregate = findNode(result.nodes, 'agg:dt:tool:Bash');
    expect(aggregate).toBeDefined();
    expect(aggregate?.type).toBe('tool');
    expect(aggregate?.data.isAggregate).toBe(true);
    expect(aggregate?.data.label).toBe('tool:Bash');
    expect(aggregate?.data.members).toEqual(['tool-a', 'tool-b']);
    expect(aggregate?.parentId).toBe('dt');
    // status = ok 的所有成员参与聚合。
    expect(aggregate?.data.status).toBe('ok');
    expect(findNode(result.nodes, 'tool-a')).toBeUndefined();
    expect(findNode(result.nodes, 'tool-b')).toBeUndefined();
    const aggregateEdge = findEdge(
      result.edges,
      'dt',
      'agg:dt:tool:Bash',
      'aggregate',
    );
    expect(aggregateEdge).toBeDefined();
    expect(
      result.edges.filter((edge) => edge.target === 'agg:dt:tool:Bash'),
    ).toHaveLength(1);
    expect(result.stats.collapsed).toBe(2);
  });
});

describe('buildGraph — purity and stability', () => {
  it('returns identical output for identical input', () => {
    const trace = claudeTrace();
    expect(buildGraph(trace)).toEqual(buildGraph(trace));
  });

  it('does not mutate the input trace', () => {
    const trace = claudeTrace();
    const snapshot = JSON.parse(JSON.stringify(trace));
    buildGraph(trace, { aggregate: true });
    expect(trace).toEqual(snapshot);
  });

  it('orders parents before children when spans share a start time', () => {
    // span_id 字典序会把 policy 排在 tool 前面；React Flow 要求父节点先出现。
    const trace: SessionTrace = {
      session: { id: 'session-1', agent_product: 'claude-code' },
      spans: [
        span({
          span_id: 's:policy:1',
          parent_span_id: 's:tool:1',
          kind: 'policy',
          started_at: at(0),
        }),
        span({
          span_id: 's:tool:1',
          kind: 'tool',
          started_at: at(0),
        }),
      ],
      events: [],
      policy_decisions: [],
      trace_profiles: [claudeProfile],
    };

    const built = buildGraph(trace);
    const parentIndex = built.nodes.findIndex((node) => node.id === 's:tool:1');
    const childIndex = built.nodes.findIndex(
      (node) => node.id === 's:policy:1',
    );

    expect(parentIndex).toBeGreaterThanOrEqual(0);
    expect(childIndex).toBeGreaterThan(parentIndex);
  });
});

describe('layoutGraph', () => {
  it('assigns finite numeric positions to every node without mutating input', () => {
    const result = buildGraph(claudeTrace());
    const laidOut = layoutGraph(result.nodes, result.edges);

    expect(laidOut).toHaveLength(result.nodes.length);
    for (const node of laidOut) {
      expect(Number.isFinite(node.position.x)).toBe(true);
      expect(Number.isFinite(node.position.y)).toBe(true);
    }
    // 原节点仍保持未布局状态。
    for (const node of result.nodes) {
      expect(node.position).toEqual({ x: 0, y: 0 });
    }
    expect(laidOut).not.toBe(result.nodes);
  });

  it('produces stable layout output for the same graph', () => {
    const result = buildGraph(claudeTrace());
    expect(layoutGraph(result.nodes, result.edges)).toEqual(
      layoutGraph(result.nodes, result.edges),
    );
  });

  it('places parents above children and keeps sibling order', () => {
    const graph = buildGraph(claudeTrace());
    const laidOut = layoutGraph(graph.nodes, graph.edges);
    // 布局对子节点输出父节点相对坐标，比较层级时换算为绝对位置。
    const rects = absoluteRects(laidOut);
    const session = rects.get('s1');
    const turn = rects.get('t1');
    const tool = rects.get('tool1');
    expect(session?.y).toBeLessThan(turn?.y ?? 0);
    expect(turn?.y).toBeLessThan(tool?.y ?? 0);
  });
});

describe('large sessions', () => {
  it('keeps the complete chain and offers an explicit focused view', () => {
    const spans: TraceSpan[] = [
      {
        span_id: 's',
        trace_id: 'sess-large',
        session_id: 'sess-large',
        name: 'session',
        kind: 'session',
        status: 'ok',
        started_at: at(0),
      },
      {
        span_id: 't',
        trace_id: 'sess-large',
        session_id: 'sess-large',
        parent_span_id: 's',
        name: 'turn',
        kind: 'turn',
        status: 'ok',
        started_at: at(1),
      },
    ];
    for (let i = 0; i < 1000; i += 1) {
      spans.push({
        span_id: `tool-${i}`,
        trace_id: 'sess-large',
        session_id: 'sess-large',
        parent_span_id: 't',
        name: 'tool:Bash',
        kind: 'tool',
        status: 'ok',
        started_at: at(10 + i),
        ended_at: at(15 + i),
        attributes: { event_id: `e-${i}`, source: 'observed-pair' },
      });
    }
    const trace: SessionTrace = {
      session: { id: 'sess-large', agent_product: 'claude-code' },
      spans,
      events: [],
      policy_decisions: [],
    };

    // The default graph is complete; aggregation and turn focus are opt-in.
    const graph = buildGraph(trace);
    expect(graph.nodes).toHaveLength(1002);
    expect(graph.stats.spans).toBe(1002);
    expect(findNode(graph.nodes, 't')?.data.attributes.child_count).toBe(1000);

    const focused = buildGraph(trace, { focus: 't', aggregate: true });
    expect(focused.nodes).toHaveLength(2);
    expect(findNode(focused.nodes, 't')).toBeDefined();
    const aggregateNode = focused.nodes.find((node) => node.data.isAggregate);
    expect(aggregateNode?.data.members).toHaveLength(1000);
  });
});
