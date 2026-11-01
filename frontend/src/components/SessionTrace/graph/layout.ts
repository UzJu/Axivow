import type { GraphEdge, GraphNode } from '../types';

const NODE_WIDTH = 208;
const NODE_HEIGHT = 72;
const GAP_X = 40;
const GAP_Y = 34;
const LAYER_GAP = 60;
const MAX_COLUMNS = 6;

function depthOf(
  node: GraphNode,
  byId: Map<string, GraphNode>,
  cache: Map<string, number>,
  visiting: Set<string>,
): number {
  const cached = cache.get(node.id);
  if (cached !== undefined) {
    return cached;
  }
  const parentId = node.parentId;
  const parent = parentId ? byId.get(parentId) : undefined;
  if (!parent || visiting.has(parent.id)) {
    cache.set(node.id, 0);
    return 0;
  }
  visiting.add(node.id);
  const depth = depthOf(parent, byId, cache, visiting) + 1;
  visiting.delete(node.id);
  cache.set(node.id, depth);
  return depth;
}

/**
 * Layered grid layout.
 *
 * A dagre LR tree stacks every sibling in one column, so a session with dozens
 * of turns/tools collapses into a tall, unreadable strip. This keeps hierarchy
 * depth as rows and wraps each layer into columns, keeping the graph close to
 * the canvas aspect ratio. Edges still show parent/child relationships.
 */
export function layoutGraph(
  nodes: GraphNode[],
  _edges: GraphEdge[],
): GraphNode[] {
  if (nodes.length === 0) {
    return [];
  }
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const depthCache = new Map<string, number>();
  const layers = new Map<number, GraphNode[]>();
  for (const node of nodes) {
    const depth = depthOf(node, byId, depthCache, new Set());
    const layer = layers.get(depth);
    if (layer) {
      layer.push(node);
    } else {
      layers.set(depth, [node]);
    }
  }

  const positions = new Map<string, { x: number; y: number }>();
  const depths = [...layers.keys()].sort((left, right) => left - right);
  let cursorY = 0;

  for (const depth of depths) {
    const layer = layers.get(depth) ?? [];
    const count = layer.length;
    const columns =
      count <= 1 ? 1 : Math.min(MAX_COLUMNS, Math.ceil(Math.sqrt(count * 1.5)));
    const rows = Math.ceil(count / columns);
    const fullWidth = columns * NODE_WIDTH + (columns - 1) * GAP_X;

    for (let index = 0; index < count; index += 1) {
      const row = Math.floor(index / columns);
      const column = index % columns;
      const rowCount = Math.min(columns, count - row * columns);
      const rowWidth = rowCount * NODE_WIDTH + (rowCount - 1) * GAP_X;
      positions.set(layer[index].id, {
        x: (fullWidth - rowWidth) / 2 + column * (NODE_WIDTH + GAP_X),
        y: cursorY + row * (NODE_HEIGHT + GAP_Y),
      });
    }
    cursorY += rows * (NODE_HEIGHT + GAP_Y) + LAYER_GAP;
  }

  return nodes.map((node) => ({
    ...node,
    position: positions.get(node.id) ?? { x: 0, y: 0 },
  }));
}
