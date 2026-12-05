import { describe, expect, it } from 'vitest';
import type { SessionTrace, TraceSpan, TraceSpanKind } from '../types';
import { buildGraph } from './buildGraph';
import { layoutGraph, type NodeSize } from './layout';
import { absoluteRects, type NodeRect, routeEdges } from './routing';

const START = Date.parse('2026-12-05T15:39:00+08:00');

function at(seconds: number): string {
  return new Date(START + seconds * 1000).toISOString();
}

/** 与截图中 19 个执行区间的 OpenClaw 会话同构：多轮 Turn，每轮多个工具与策略节点。 */
function multiTurnTrace(): SessionTrace {
  const spans: TraceSpan[] = [];
  let clock = 0;
  for (let turnIndex = 0; turnIndex < 3; turnIndex += 1) {
    const turnId = `turn-${turnIndex}`;
    spans.push({
      span_id: turnId,
      trace_id: 'trace-layout',
      session_id: 'session-layout',
      name: 'turn',
      kind: 'turn',
      status: 'ok',
      started_at: at(clock),
      ended_at: at(clock + 12),
    });
    for (let toolIndex = 0; toolIndex < 4; toolIndex += 1) {
      const toolId = `${turnId}-tool-${toolIndex}`;
      spans.push({
        span_id: toolId,
        trace_id: 'trace-layout',
        session_id: 'session-layout',
        parent_span_id: turnId,
        name: toolIndex === 3 ? 'tool:exec' : 'tool:write',
        kind: 'tool',
        status: 'ok',
        started_at: at(clock + toolIndex),
        ended_at: at(clock + toolIndex + 0.03),
        attributes: { pairing: 'native_id' },
      });
      spans.push({
        span_id: `${toolId}-policy`,
        trace_id: 'trace-layout',
        session_id: 'session-layout',
        parent_span_id: toolId,
        name: 'policy:denied',
        kind: 'policy',
        status: 'ok',
        started_at: at(clock + toolIndex + 0.01),
        ended_at: at(clock + toolIndex + 0.01),
        attributes: { action: 'denied' },
      });
    }
    clock += 60 + turnIndex * 90;
  }
  return {
    session: { id: 'session-layout', agent_product: 'openclaw' },
    spans,
    events: [],
    policy_decisions: [],
  };
}

function sizedSizeOf(kindOf: Map<string, string>) {
  const byKind: Record<string, NodeSize> = {
    session: { width: 200, height: 72 },
    turn: { width: 200, height: 78 },
    tool: { width: 200, height: 66 },
    subagent: { width: 200, height: 66 },
    policy: { width: 200, height: 54 },
  };
  return (id: string): NodeSize | undefined => {
    const kind = kindOf.get(id);
    return kind ? byKind[kind] : undefined;
  };
}

function overlaps(left: NodeRect, right: NodeRect): boolean {
  return (
    Math.min(left.x + left.width, right.x + right.width) >
      Math.max(left.x, right.x) + 0.5 &&
    Math.min(left.y + left.height, right.y + right.height) >
      Math.max(left.y, right.y) + 0.5
  );
}

/** 轴对齐线段是否穿过矩形内部（贴边不算）。 */
function segmentCrosses(
  rect: NodeRect,
  from: { x: number; y: number },
  to: { x: number; y: number },
): boolean {
  const minX = Math.min(from.x, to.x);
  const maxX = Math.max(from.x, to.x);
  const minY = Math.min(from.y, to.y);
  const maxY = Math.max(from.y, to.y);
  return (
    maxX > rect.x + 0.5 &&
    minX < rect.x + rect.width - 0.5 &&
    maxY > rect.y + 0.5 &&
    minY < rect.y + rect.height - 0.5
  );
}

describe('layoutGraph — 实测尺寸', () => {
  it('使用节点实际宽高排布，任意两个节点都不重叠', () => {
    const graph = buildGraph(multiTurnTrace());
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const sizeOf = sizedSizeOf(kindOf);
    const laidOut = layoutGraph(graph.nodes, graph.edges, { sizeOf });
    const rects = [...absoluteRects(laidOut, sizeOf).entries()];

    for (let i = 0; i < rects.length; i += 1) {
      for (let j = i + 1; j < rects.length; j += 1) {
        // NodeRect 不带 id，这里用组合矩形判断，避免同名节点误报。
        expect(
          overlaps(rects[i][1], rects[j][1]),
          `${rects[i][0]} 与 ${rects[j][0]} 重叠`,
        ).toBe(false);
      }
    }
  });

  it('下一轮位于上一轮及其全部分支之下，而不是横向铺开', () => {
    const graph = buildGraph(multiTurnTrace());
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const sizeOf = sizedSizeOf(kindOf);
    const laidOut = layoutGraph(graph.nodes, graph.edges, { sizeOf });
    const rects = absoluteRects(laidOut, sizeOf);
    const bottomOf = (id: string) => {
      const rect = rects.get(id) as NodeRect;
      return rect.y + rect.height;
    };
    const topOf = (id: string) => (rects.get(id) as NodeRect).y;

    for (let turnIndex = 1; turnIndex < 3; turnIndex += 1) {
      const previousTurn = rects.get(`turn-${turnIndex - 1}`) as NodeRect;
      const currentTurn = rects.get(`turn-${turnIndex}`) as NodeRect;
      expect(currentTurn.x).toBeCloseTo(previousTurn.x);
      // 下一轮必须避开上一轮所有分支：上一轮最后一个策略节点的底部之上。
      expect(topOf(`turn-${turnIndex}`)).toBeGreaterThan(
        bottomOf(`turn-${turnIndex - 1}-tool-3-policy`),
      );
    }
  });

  it('父子节点之间保留间距', () => {
    const graph = buildGraph(multiTurnTrace());
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const sizeOf = sizedSizeOf(kindOf);
    const laidOut = layoutGraph(graph.nodes, graph.edges, { sizeOf });
    const rects = absoluteRects(laidOut, sizeOf);

    for (const node of laidOut) {
      if (!node.parentId) continue;
      const parent = rects.get(node.parentId) as NodeRect;
      const child = rects.get(node.id) as NodeRect;
      expect(child.y - (parent.y + parent.height)).toBeGreaterThanOrEqual(20);
    }
  });

  it('同一份数据重复渲染时位置稳定', () => {
    const graph = buildGraph(multiTurnTrace());
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const sizeOf = sizedSizeOf(kindOf);
    expect(layoutGraph(graph.nodes, graph.edges, { sizeOf })).toEqual(
      layoutGraph(graph.nodes, graph.edges, { sizeOf }),
    );
  });

  it('两节点会话中 Session 与 Turn 留有间距', () => {
    const trace: SessionTrace = {
      session: { id: 's', agent_product: 'codex' },
      spans: [
        {
          span_id: 's',
          trace_id: 's',
          session_id: 's',
          name: 'session',
          kind: 'session',
          status: 'running',
          started_at: at(0),
          ended_at: at(3),
        },
        {
          span_id: 't',
          trace_id: 's',
          session_id: 's',
          parent_span_id: 's',
          name: 'turn',
          kind: 'turn',
          status: 'ok',
          started_at: at(0),
          ended_at: at(3),
        },
      ],
      events: [],
      policy_decisions: [],
    };
    const graph = buildGraph(trace);
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const laidOut = layoutGraph(graph.nodes, graph.edges, {
      sizeOf: sizedSizeOf(kindOf),
    });
    const rects = absoluteRects(laidOut, sizedSizeOf(kindOf));
    const session = rects.get('s') as NodeRect;
    const turn = rects.get('t') as NodeRect;
    expect(turn.y - (session.y + session.height)).toBeGreaterThanOrEqual(20);
    expect(turn.x).toBeCloseTo(session.x);
  });
});

describe('routeEdges — 连线路径', () => {
  it('连线只经过节点间隙，不穿过无关节点', () => {
    const graph = buildGraph(multiTurnTrace());
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const sizeOf = sizedSizeOf(kindOf);
    const laidOut = layoutGraph(graph.nodes, graph.edges, { sizeOf });
    const rects = absoluteRects(laidOut, sizeOf);
    const routes = routeEdges(laidOut, graph.edges, sizeOf);

    for (const edge of graph.edges) {
      const points = routes.get(edge.id) ?? [];
      expect(points.length).toBeGreaterThanOrEqual(2);
      for (let index = 1; index < points.length; index += 1) {
        for (const [id, rect] of rects) {
          if (id === edge.source || id === edge.target) continue;
          expect(
            segmentCrosses(rect, points[index - 1], points[index]),
            `${edge.id} 的第 ${index} 段穿过了 ${id}`,
          ).toBe(false);
        }
      }
    }
  });

  it('同源连线在父节点底边分散起点，不挤在同一个点', () => {
    const graph = buildGraph(multiTurnTrace());
    const kindOf = new Map(graph.nodes.map((node) => [node.id, node.type]));
    const sizeOf = sizedSizeOf(kindOf);
    const laidOut = layoutGraph(graph.nodes, graph.edges, { sizeOf });
    const routes = routeEdges(laidOut, graph.edges, sizeOf);
    const startsBySource = new Map<string, string[]>();
    for (const edge of graph.edges) {
      const points = routes.get(edge.id) ?? [];
      const start = points[0];
      const key = `${start.x.toFixed(1)}:${start.y.toFixed(1)}`;
      const list = startsBySource.get(edge.source);
      if (list) list.push(key);
      else startsBySource.set(edge.source, [key]);
    }
    for (const [sourceId, starts] of startsBySource) {
      if (starts.length < 2) continue;
      expect(new Set(starts).size, `${sourceId} 的连线起点重复`).toBe(
        starts.length,
      );
    }
  });
});
