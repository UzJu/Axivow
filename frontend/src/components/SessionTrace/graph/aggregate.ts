import type {
  GraphEdge,
  GraphNode,
  GraphNodeData,
  PairingConfidence,
} from '../types';

export type AggregateToolSpansResult = {
  nodes: GraphNode[];
  edges: GraphEdge[];
  /** 被折叠进聚合节点的 tool 节点数量。 */
  collapsed: number;
};

const ROOT_PARENT = 'root';

function parseTime(value?: string): number | undefined {
  if (!value) {
    return undefined;
  }
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : undefined;
}

function earliestTime(values: Array<string | undefined>): string | undefined {
  let best: string | undefined;
  let bestTime = Number.POSITIVE_INFINITY;
  for (const value of values) {
    const time = parseTime(value);
    if (time !== undefined && time < bestTime) {
      best = value;
      bestTime = time;
    }
  }
  return best;
}

function latestTime(values: Array<string | undefined>): string | undefined {
  let best: string | undefined;
  let bestTime = Number.NEGATIVE_INFINITY;
  for (const value of values) {
    const time = parseTime(value);
    if (time !== undefined && time > bestTime) {
      best = value;
      bestTime = time;
    }
  }
  return best;
}

function aggregatePairing(members: GraphNode[]): PairingConfidence {
  if (members.every((member) => member.data.pairingConfidence === 'exact')) {
    return 'exact';
  }
  if (members.some((member) => member.data.pairingConfidence === 'inferred')) {
    return 'inferred';
  }
  return 'none';
}

function aggregateStatus(members: GraphNode[]): string {
  const statuses = members.map((member) => member.data.status);
  if (statuses.includes('error')) return 'error';
  if (statuses.includes('interrupted')) return 'interrupted';
  if (statuses.includes('incomplete') || statuses.includes('running')) {
    return 'incomplete';
  }
  return 'ok';
}

function buildAggregateNode(aggId: string, members: GraphNode[]): GraphNode {
  const first = members[0];
  let totalDuration: number | undefined;
  for (const member of members) {
    const duration = member.data.durationMs;
    if (typeof duration === 'number' && Number.isFinite(duration)) {
      totalDuration = (totalDuration ?? 0) + duration;
    }
  }

  const data: GraphNodeData = {
    kind: 'tool',
    label: first.data.label,
    status: aggregateStatus(members),
    product: first.data.product,
    pairingConfidence: aggregatePairing(members),
    startedAt: earliestTime(members.map((member) => member.data.startedAt)),
    endedAt: latestTime(members.map((member) => member.data.endedAt)),
    durationMs: totalDuration,
    attributes: {},
    members: members.map((member) => member.id),
    isAggregate: true,
  };

  return {
    id: aggId,
    type: 'tool',
    position: { x: 0, y: 0 },
    data,
    parentId: first.parentId,
  };
}

function groupKey(node: GraphNode): string {
  return `${node.parentId ?? ''}\u0000${node.data.label}`;
}

/**
 * 折叠重复的 tool 节点。
 *
 * 仅聚合同时满足以下条件的节点：
 * - type 为 tool，且不是已聚合节点；
 * - 同一 parentId、同一 label；
 * - 没有任何 policy 节点的边指向该 tool；
 * - 同组至少 2 个成员。
 *
 * 聚合节点状态按成员取最严重值（error > interrupted > incomplete > ok），
 * 失败调用不会因为折叠而消失。
 *
 * 生成的聚合节点 id 为 `agg:<parentId>:<label>`，成员 id 保存在
 * data.members。成员节点被移除，指向成员的入边改为 parent → agg
 * （type 为 aggregate）；成员自身的出边（例如点事件归属）改挂到聚合节点，
 * 以保留事件与执行节点的关系。入参不会被修改。
 */
export function aggregateToolSpans(
  nodes: GraphNode[],
  edges: GraphEdge[],
): AggregateToolSpansResult {
  const policyNodeIds = new Set(
    nodes.filter((node) => node.type === 'policy').map((node) => node.id),
  );
  // policy span 的 hierarchy 边方向是 触发节点 → policy，因此两端都要检查。
  const policyConnected = new Set<string>();
  for (const edge of edges) {
    if (policyNodeIds.has(edge.source)) {
      policyConnected.add(edge.target);
    }
    if (policyNodeIds.has(edge.target)) {
      policyConnected.add(edge.source);
    }
  }

  const groups = new Map<string, GraphNode[]>();
  for (const node of nodes) {
    if (
      node.type !== 'tool' ||
      node.data.isAggregate ||
      policyConnected.has(node.id)
    ) {
      continue;
    }
    const key = groupKey(node);
    const group = groups.get(key);
    if (group) {
      group.push(node);
    } else {
      groups.set(key, [node]);
    }
  }

  const aggNodes = new Map<string, GraphNode>();
  const memberToAgg = new Map<string, string>();
  for (const group of groups.values()) {
    if (group.length < 2) {
      continue;
    }
    const aggId = `agg:${group[0].parentId ?? ROOT_PARENT}:${group[0].data.label}`;
    aggNodes.set(aggId, buildAggregateNode(aggId, group));
    for (const member of group) {
      memberToAgg.set(member.id, aggId);
    }
  }

  if (aggNodes.size === 0) {
    return { nodes, edges, collapsed: 0 };
  }

  const resultNodes: GraphNode[] = [];
  const emittedAggregates = new Set<string>();
  for (const node of nodes) {
    const aggId = memberToAgg.get(node.id);
    if (!aggId) {
      resultNodes.push(node);
      continue;
    }
    if (!emittedAggregates.has(aggId)) {
      const aggregate = aggNodes.get(aggId);
      if (aggregate) {
        resultNodes.push(aggregate);
        emittedAggregates.add(aggId);
      }
    }
  }

  const resultEdges: GraphEdge[] = [];
  const emittedEdgeIds = new Set<string>();
  const pushEdge = (edge: GraphEdge) => {
    if (emittedEdgeIds.has(edge.id)) {
      return;
    }
    emittedEdgeIds.add(edge.id);
    resultEdges.push(edge);
  };

  for (const edge of edges) {
    if (memberToAgg.has(edge.target)) {
      // 指向成员的入边由 parent → agg 的聚合边替代。
      continue;
    }
    const sourceAgg = memberToAgg.get(edge.source);
    if (sourceAgg) {
      pushEdge({
        ...edge,
        id: `d:${sourceAgg}->${edge.target}`,
        source: sourceAgg,
      });
      continue;
    }
    pushEdge(edge);
  }

  for (const [aggId, aggregate] of aggNodes) {
    const parentId = aggregate.parentId;
    if (!parentId) {
      continue;
    }
    pushEdge({
      id: `a:${parentId}->${aggId}`,
      source: parentId,
      target: aggId,
      type: 'aggregate',
    });
  }

  let collapsed = 0;
  for (const members of groups.values()) {
    if (members.length >= 2) {
      collapsed += members.length;
    }
  }

  return { nodes: resultNodes, edges: resultEdges, collapsed };
}
