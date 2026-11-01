import type { GraphEdge, GraphNode } from '../types';

const NODE_WIDTH = 200;
const NODE_HEIGHT = 52;
const SIBLING_GAP = 12;
const ROOT_GAP = 28;
const MAX_COLUMNS = 4;

type Block = {
  width: number;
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

  const build = (node: GraphNode, seen: Set<string>): Block => {
    if (seen.has(node.id)) {
      return {
        width: NODE_WIDTH,
        height: NODE_HEIGHT,
        positions: new Map([[node.id, { x: 0, y: 0 }]]),
      };
    }
    seen.add(node.id);

    const childBlocks = (children.get(node.id) ?? []).map((child) =>
      build(child, seen),
    );
    const columns =
      childBlocks.length <= 1
        ? 1
        : Math.min(MAX_COLUMNS, Math.ceil(Math.sqrt(childBlocks.length * 1.2)));

    const rows: Block[][] = [];
    for (let index = 0; index < childBlocks.length; index += columns) {
      rows.push(childBlocks.slice(index, index + columns));
    }
    const rowWidths = rows.map(
      (row) =>
        row.reduce((sum, block) => sum + block.width, 0) +
        (row.length - 1) * SIBLING_GAP,
    );
    const contentWidth = Math.max(NODE_WIDTH, ...rowWidths, 0);

    const positions = new Map<string, { x: number; y: number }>();
    let cursor = NODE_HEIGHT + SIBLING_GAP;
    for (const row of rows) {
      const rowWidth =
        row.reduce((sum, block) => sum + block.width, 0) +
        (row.length - 1) * SIBLING_GAP;
      let x = (contentWidth - rowWidth) / 2;
      let rowHeight = 0;
      for (const block of row) {
        for (const [id, position] of block.positions) {
          positions.set(id, { x: position.x + x, y: position.y + cursor });
        }
        x += block.width + SIBLING_GAP;
        rowHeight = Math.max(rowHeight, block.height);
      }
      cursor += rowHeight + SIBLING_GAP;
    }

    const height = childBlocks.length > 0 ? cursor - SIBLING_GAP : NODE_HEIGHT;
    const firstRowWidth = rowWidths[0] ?? contentWidth;
    const parentX =
      childBlocks.length > 0
        ? (contentWidth - firstRowWidth) / 2 +
          (childBlocks[0].width - NODE_WIDTH) / 2
        : 0;
    positions.set(node.id, {
      x: parentX,
      y: 0,
    });
    seen.delete(node.id);
    return { width: contentWidth, height, positions };
  };

  const positions = new Map<string, { x: number; y: number }>();
  let y = 0;
  for (const root of roots) {
    const block = build(root, new Set());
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
