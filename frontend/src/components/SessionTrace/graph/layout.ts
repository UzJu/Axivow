import type { GraphEdge, GraphNode } from '../types';

/** 首次渲染尚未测量时使用的估算尺寸；测量完成后由调用方传入真实宽高。 */
export const DEFAULT_NODE_WIDTH = 200;
export const DEFAULT_NODE_HEIGHT = 64;

/** 同层分支之间的横向间距。 */
const SIBLING_GAP = 24;
/** 父节点与普通分支子节点的纵向间距。 */
const BRANCH_GAP = 36;
/** 父节点与时间轴子节点（Session/Turn）的纵向间距。 */
const SPINE_GAP = 48;
/** 独立根节点之间的纵向间距。 */
const ROOT_GAP = 56;

export type NodeSize = { width: number; height: number };

export type LayoutOptions = {
  /** 节点实测尺寸；未返回时使用估算值。 */
  sizeOf?: (nodeId: string) => NodeSize | undefined;
};

type Position = { x: number; y: number };

type Block = {
  width: number;
  height: number;
  /** 块内绝对坐标；输出前再换算为父节点相对坐标。 */
  positions: Map<string, Position>;
};

/** 时间轴节点：同一父节点下按时间从上往下串联，而不是横向展开。 */
export function isTimelineKind(node: Pick<GraphNode, 'type'>): boolean {
  return node.type === 'session' || node.type === 'turn';
}

function parseTime(value?: string): number {
  if (!value) return Number.POSITIVE_INFINITY;
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : Number.POSITIVE_INFINITY;
}

/**
 * 有序树布局。
 *
 * 结构的确定性优先于连线长度：兄弟节点保持输入顺序（span 已按时间排序），
 * 时间轴子节点纵向串联，其余子节点横向排成一行。每个节点按实测宽高占位，
 * 子块不会越过父块范围，因此上一轮及其全部分支占用的区域不会被下一轮覆盖。
 *
 * 输出的 position 对带 parentId 的节点是相对父节点的坐标，与 React Flow
 * 的子节点定位语义一致；根节点保持绝对坐标。
 */
export function layoutGraph(
  nodes: GraphNode[],
  _edges: GraphEdge[],
  options: LayoutOptions = {},
): GraphNode[] {
  if (nodes.length === 0) return [];

  const sizeOf = (node: GraphNode): NodeSize =>
    options.sizeOf?.(node.id) ?? {
      width: DEFAULT_NODE_WIDTH,
      height: DEFAULT_NODE_HEIGHT,
    };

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
    const size = sizeOf(node);
    if (seen.has(node.id)) {
      return {
        width: size.width,
        height: size.height,
        positions: new Map([[node.id, { x: 0, y: 0 }]]),
      };
    }
    seen.add(node.id);

    const childNodes = children.get(node.id) ?? [];
    const childBlocks = childNodes.map((child) => build(child, seen));
    const positions = new Map<string, Position>();

    if (childBlocks.length === 0) {
      positions.set(node.id, { x: 0, y: 0 });
      seen.delete(node.id);
      return { width: size.width, height: size.height, positions };
    }

    const spine =
      childBlocks.length > 1 &&
      childNodes.every((child) => isTimelineKind(child));

    if (spine) {
      // 时间轴：子块自上而下串联，父节点居中压在整列之上。
      let cursor = size.height + SPINE_GAP;
      let width = size.width;
      for (const block of childBlocks) {
        for (const [id, position] of block.positions) {
          positions.set(id, { x: position.x, y: position.y + cursor });
        }
        width = Math.max(width, block.width);
        cursor += block.height + SPINE_GAP;
      }
      const height = cursor - SPINE_GAP;
      positions.set(node.id, { x: (width - size.width) / 2, y: 0 });
      seen.delete(node.id);
      return { width, height, positions };
    }

    // 分支：子块横向排成一行，父节点居中压在整行之上。
    const rowWidth =
      childBlocks.reduce((sum, block) => sum + block.width, 0) +
      (childBlocks.length - 1) * SIBLING_GAP;
    const width = Math.max(size.width, rowWidth);
    const cursor = size.height + BRANCH_GAP;
    let x = (width - rowWidth) / 2;
    let rowHeight = 0;
    for (const block of childBlocks) {
      for (const [id, position] of block.positions) {
        positions.set(id, { x: position.x + x, y: position.y + cursor });
      }
      x += block.width + SIBLING_GAP;
      rowHeight = Math.max(rowHeight, block.height);
    }
    positions.set(node.id, { x: (width - size.width) / 2, y: 0 });
    seen.delete(node.id);
    return { width, height: cursor + rowHeight, positions };
  };

  const blocks = roots.map((root) => build(root, new Set()));
  // 不同轮次的块宽不同；统一中轴才能让时间轴自上而下一列读下去。
  const maxWidth = blocks.reduce(
    (widest, block) => Math.max(widest, block.width),
    0,
  );
  const absolute = new Map<string, Position>();
  let y = 0;
  for (const block of blocks) {
    const x = (maxWidth - block.width) / 2;
    for (const [id, position] of block.positions) {
      absolute.set(id, { x: position.x + x, y: position.y + y });
    }
    y += block.height + ROOT_GAP;
  }

  return nodes.map((node) => {
    const position = absolute.get(node.id) ?? { x: 0, y: 0 };
    const parent = node.parentId ? absolute.get(node.parentId) : undefined;
    return {
      ...node,
      position: parent
        ? { x: position.x - parent.x, y: position.y - parent.y }
        : position,
    };
  });
}
