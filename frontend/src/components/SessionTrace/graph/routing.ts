import type { GraphEdge, GraphNode } from '../types';
import {
  DEFAULT_NODE_HEIGHT,
  DEFAULT_NODE_WIDTH,
  isTimelineKind,
  type NodeSize,
} from './layout';

export type Point = { x: number; y: number };

export type NodeRect = {
  x: number;
  y: number;
  width: number;
  height: number;
};

/** 子节点上方预留的横线通道高度。 */
const LANE_OFFSET = 16;
/** 时间轴连线在左侧通道的留白。 */
const GUTTER_OFFSET = 20;
/** 离开父节点后先下探的固定距离。 */
const STEM = 12;

export function absoluteRects(
  nodes: GraphNode[],
  sizeOf?: (nodeId: string) => NodeSize | undefined,
): Map<string, NodeRect> {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const cache = new Map<string, NodeRect>();
  const resolve = (id: string): NodeRect => {
    const cached = cache.get(id);
    if (cached) return cached;
    const node = byId.get(id);
    if (!node) {
      const fallback = {
        x: 0,
        y: 0,
        width: DEFAULT_NODE_WIDTH,
        height: DEFAULT_NODE_HEIGHT,
      };
      cache.set(id, fallback);
      return fallback;
    }
    const size = sizeOf?.(id) ?? {
      width: DEFAULT_NODE_WIDTH,
      height: DEFAULT_NODE_HEIGHT,
    };
    const parent =
      node.parentId && byId.has(node.parentId)
        ? resolve(node.parentId)
        : { x: 0, y: 0 };
    const rect = {
      x: parent.x + node.position.x,
      y: parent.y + node.position.y,
      width: size.width,
      height: size.height,
    };
    cache.set(id, rect);
    return rect;
  };
  return new Map(nodes.map((node) => [node.id, resolve(node.id)]));
}

/**
 * 计算执行图连线的折线路径。
 *
 * 语义不变：从父节点底边中点出发，进入子节点顶边中点。走线只利用布局预留
 * 的间隙：普通分支在子节点上方的横线通道转向；时间轴子节点沿左侧通道下行，
 * 再横向进入各自顶边。因此连线不会穿过无关节点。
 */
export function routeEdges(
  nodes: GraphNode[],
  edges: GraphEdge[],
  sizeOf?: (nodeId: string) => NodeSize | undefined,
): Map<string, Point[]> {
  const rects = absoluteRects(nodes, sizeOf);
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const children = new Map<string, GraphNode[]>();
  for (const node of nodes) {
    if (!node.parentId || !byId.has(node.parentId)) continue;
    const list = children.get(node.parentId);
    if (list) list.push(node);
    else children.set(node.parentId, [node]);
  }

  const subtreeLeft = (id: string): number => {
    const rect = rects.get(id);
    let left = rect ? rect.x : Number.POSITIVE_INFINITY;
    for (const child of children.get(id) ?? []) {
      left = Math.min(left, subtreeLeft(child.id));
    }
    return left;
  };

  const gutters = new Map<string, number>();
  for (const [parentId, list] of children) {
    if (list.length > 1 && list.every((child) => isTimelineKind(child))) {
      let left = Number.POSITIVE_INFINITY;
      for (const child of list) left = Math.min(left, subtreeLeft(child.id));
      if (Number.isFinite(left)) gutters.set(parentId, left - GUTTER_OFFSET);
    }
  }

  const routes = new Map<string, Point[]>();

  // 同源连线在父节点底边分散起点，避免所有分支挤在同一个点上。
  const starts = new Map<string, number>();
  const outgoing = new Map<string, GraphEdge[]>();
  for (const edge of edges) {
    if (!rects.has(edge.source) || !rects.has(edge.target)) continue;
    const list = outgoing.get(edge.source);
    if (list) list.push(edge);
    else outgoing.set(edge.source, [edge]);
  }
  for (const [sourceId, list] of outgoing) {
    const source = rects.get(sourceId);
    if (!source) continue;
    const ordered = [...list].sort((left, right) => {
      const leftTarget = rects.get(left.target);
      const rightTarget = rects.get(right.target);
      return (
        (leftTarget ? leftTarget.x : 0) - (rightTarget ? rightTarget.x : 0) ||
        left.id.localeCompare(right.id)
      );
    });
    ordered.forEach((edge, index) => {
      starts.set(
        edge.id,
        source.x + (source.width * (index + 1)) / (ordered.length + 1),
      );
    });
  }

  for (const edge of edges) {
    const source = rects.get(edge.source);
    const target = rects.get(edge.target);
    if (!source || !target) continue;
    const start: Point = {
      x: starts.get(edge.id) ?? source.x + source.width / 2,
      y: source.y + source.height,
    };
    const end: Point = { x: target.x + target.width / 2, y: target.y };
    const gutter = gutters.get(edge.source);
    const points: Point[] = [start];

    if (
      gutter !== undefined &&
      byId.get(edge.target)?.parentId === edge.source
    ) {
      const laneTop = start.y + STEM;
      const laneBottom = end.y - STEM;
      if (laneBottom > laneTop) {
        points.push({ x: start.x, y: laneTop });
        points.push({ x: gutter, y: laneTop });
        points.push({ x: gutter, y: laneBottom });
        points.push({ x: end.x, y: laneBottom });
      }
    } else {
      const laneY = Math.max(start.y + STEM / 2, end.y - LANE_OFFSET);
      if (laneY < end.y) {
        points.push({ x: start.x, y: laneY });
        points.push({ x: end.x, y: laneY });
      }
    }
    points.push(end);
    routes.set(edge.id, simplify(points));
  }
  return routes;
}

/** 去掉共线的重复点，避免零长度线段让路径发毛。 */
function simplify(points: Point[]): Point[] {
  const result: Point[] = [];
  for (const point of points) {
    const last = result[result.length - 1];
    if (
      last &&
      Math.abs(last.x - point.x) < 0.5 &&
      Math.abs(last.y - point.y) < 0.5
    ) {
      continue;
    }
    result.push(point);
  }
  return result;
}
