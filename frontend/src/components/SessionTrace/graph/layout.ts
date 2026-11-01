import dagre from '@dagrejs/dagre';
import type { GraphEdge, GraphNode } from '../types';

const NODE_WIDTH = 208;
const NODE_HEIGHT = 72;
const NODE_SEP = 28;
const RANK_SEP = 80;

/**
 * 用 dagre 计算 LR 布局，返回带 position 的新节点数组。
 * 不修改入参节点或边。
 */
export function layoutGraph(
  nodes: GraphNode[],
  edges: GraphEdge[],
): GraphNode[] {
  const graph = new dagre.graphlib.Graph();
  graph.setGraph({ rankdir: 'LR', nodesep: NODE_SEP, ranksep: RANK_SEP });
  graph.setDefaultEdgeLabel(() => ({}));

  const nodeIds = new Set(nodes.map((node) => node.id));
  for (const node of nodes) {
    graph.setNode(node.id, { width: NODE_WIDTH, height: NODE_HEIGHT });
  }
  for (const edge of edges) {
    if (!nodeIds.has(edge.source) || !nodeIds.has(edge.target)) {
      continue;
    }
    graph.setEdge(edge.source, edge.target);
  }

  dagre.layout(graph);

  return nodes.map((node) => {
    const laidOut = graph.node(node.id) as
      | { x?: number; y?: number }
      | undefined;
    const x =
      laidOut && typeof laidOut.x === 'number' && Number.isFinite(laidOut.x)
        ? laidOut.x
        : 0;
    const y =
      laidOut && typeof laidOut.y === 'number' && Number.isFinite(laidOut.y)
        ? laidOut.y
        : 0;
    return {
      ...node,
      position: { x: x - NODE_WIDTH / 2, y: y - NODE_HEIGHT / 2 },
    };
  });
}
