import type { GraphEdge, GraphNode } from '../types';

const NODE_WIDTH = 200;
const NODE_HEIGHT = 52;
const SIBLING_GAP = 12;
const ROOT_GAP = 28;
const RANK_GAP = 70;

type Block = {
  height: number;
  positions: Map<string, { x: number; y: number }>;
};

function parseTime(value?: string): number {
  if (!value) return Number.POSITIVE_INFINITY;
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : Number.POSITIVE_INFINITY;
}

/**
 * Ordered tree layout.
 *
 * A generic ranker can reorder siblings to reduce edge length, which makes a
 * turn column look random. Here every node keeps its input order (spans are
 * already chronological): children are stacked beside their parent in start
 * time order, so the graph reads top-to-bottom and edges never cross between
 * unrelated branches.
 */
export function layoutGraph(
  nodes: GraphNode[],
  _edges: GraphEdge[],
): GraphNode[] {
  if (nodes.length === 0) return [];

  const byId = new Map(nodes.map((node) => [node.id, node]));
  const order = new Map(nodes.map((node, index) => [node.id, index]));
  const children = new Map<string, GraphNode[]>();
  const roots: GraphNode[] = [];
  for (const node of nodes) {
    const parent = node.parentId ? byId.get(node.parentId) : undefined;
    if (!parent) {
      roots.push(node);
      continue;
    }
    const list = children.get(parent.id);
    if (list) list.push(node);
    else children.set(parent.id, [node]);
  }
  for (const list of children.values()) {
    list.sort(
      (left, right) =>
        parseTime(left.data.startedAt) - parseTime(right.data.startedAt) ||
        (order.get(left.id) ?? 0) - (order.get(right.id) ?? 0),
    );
  }
  // The session envelope is the entry point; orphaned roots follow by time.
  roots.sort((left, right) => {
    if (left.type === 'session') return -1;
    if (right.type === 'session') return 1;
    return parseTime(left.data.startedAt) - parseTime(right.data.startedAt);
  });

  const build = (node: GraphNode, depth: number, seen: Set<string>): Block => {
    if (seen.has(node.id)) {
      return {
        height: NODE_HEIGHT,
        positions: new Map([
          [node.id, { x: depth * (NODE_WIDTH + RANK_GAP), y: 0 }],
        ]),
      };
    }
    seen.add(node.id);

    const childBlocks: Array<{ block: Block; y: number }> = [];
    let cursor = 0;
    for (const child of children.get(node.id) ?? []) {
      const block = build(child, depth + 1, seen);
      childBlocks.push({ block, y: cursor });
      cursor += block.height + SIBLING_GAP;
    }
    const childrenHeight = childBlocks.length > 0 ? cursor - SIBLING_GAP : 0;
    const height = Math.max(NODE_HEIGHT, childrenHeight);
    const topOffset = (height - childrenHeight) / 2;

    const positions = new Map<string, { x: number; y: number }>();
    for (const { block, y } of childBlocks) {
      for (const [id, position] of block.positions) {
        positions.set(id, {
          x: position.x,
          y: position.y + y + topOffset,
        });
      }
    }
    positions.set(node.id, {
      x: depth * (NODE_WIDTH + RANK_GAP),
      y: (height - NODE_HEIGHT) / 2,
    });
    seen.delete(node.id);
    return { height, positions };
  };

  const positions = new Map<string, { x: number; y: number }>();
  let y = 0;
  for (const root of roots) {
    const block = build(root, 0, new Set());
    for (const [id, position] of block.positions) {
      positions.set(id, { x: position.x, y: position.y + y });
    }
    y += block.height + ROOT_GAP;
  }

  return nodes.map((node) => ({
    ...node,
    position: positions.get(node.id) ?? { x: 0, y: 0 },
  }));
}
