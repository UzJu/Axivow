import '@xyflow/react/dist/style.css';
import { getIntl, getLocale, useIntl } from '@umijs/max';
import {
  Background,
  Controls,
  type Edge,
  type EdgeProps,
  type EdgeTypes,
  type Node,
  ReactFlow,
  useEdgesState,
  useNodesState,
  useReactFlow,
  useStore,
} from '@xyflow/react';
import { Alert, Empty, Select, Space, Switch, Typography, theme } from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useThemeMode } from '@/theme';
import type {
  GraphNode,
  GraphNodeData,
  SessionTrace,
  TraceNodeKind,
  UnknownEventGroup,
} from '../types';
import { buildGraph, turnOptions } from './buildGraph';
import { layoutGraph, type NodeSize } from './layout';
import { traceNodeTypes } from './nodes';
import { absoluteRects, type Point, routeEdges } from './routing';
import '../style.less';

type FlowNode = Node<GraphNodeData, TraceNodeKind>;

type RoutedEdge = Edge<{ points: Point[] }>;

/** 画布内边距与适配阈值：低于阈值时不再全图缩放，保留起始节点的可读比例。 */
const VIEWPORT_PADDING = 40;
const FIT_MIN_ZOOM = 0.7;
const TARGET_ZOOM = 0.85;

/** 执行图专用连线：按预计算折线绘制，走线只在布局预留的间隙中转向。 */
function TraceEdge({ data, style }: EdgeProps<RoutedEdge>) {
  const points = data?.points;
  if (!points || points.length < 2) return null;
  const path = points
    .map((point, index) => `${index === 0 ? 'M' : 'L'} ${point.x},${point.y}`)
    .join(' ');
  return (
    <path
      d={path}
      fill="none"
      className="react-flow__edge-path"
      style={style}
    />
  );
}

type Props = {
  trace: SessionTrace;
  onSelect: (node: GraphNode | null) => void;
  /** 对话页“跳到执行图”请求聚焦的 span id。 */
  focusRequest?: string;
};

const ALL_NODES = 'all';

const EDGE_TYPES = {
  hierarchy: TraceEdge,
  derived: TraceEdge,
  aggregate: TraceEdge,
} satisfies EdgeTypes;

const UNKNOWN_REASON_MESSAGES: Record<
  UnknownEventGroup['reason'],
  { id: string; defaultMessage: string }
> = {
  other_family: {
    id: 'component.sessionTrace.canvas.unknown.otherFamily',
    defaultMessage: '非主事件族（同一会话存在多个接入族，主图只渲染主族链路）',
  },
  unmapped: {
    id: 'component.sessionTrace.canvas.unknown.unmapped',
    defaultMessage: '当前适配器未声明该事件',
  },
  unplaced: {
    id: 'component.sessionTrace.canvas.unknown.unplaced',
    defaultMessage: '事件时间不在任何执行区间内',
  },
};

const UNKNOWN_REASON_ORDER: UnknownEventGroup['reason'][] = [
  'other_family',
  'unmapped',
  'unplaced',
];

/** 把未纳入主图的事件按原因和原生事件名展开成可核对的说明。 */
function describeUnknownGroups(groups: UnknownEventGroup[]) {
  const intl = getIntl();
  const separator = intl.formatMessage({
    id: 'component.sessionTrace.canvas.listSeparator',
    defaultMessage: '、',
  });
  return UNKNOWN_REASON_ORDER.flatMap((reason) => {
    const items = groups.filter((group) => group.reason === reason);
    if (items.length === 0) {
      return [];
    }
    const total = items.reduce((sum, group) => sum + group.count, 0);
    const names = items
      .slice(0, 4)
      .map((group) => `${group.name} ×${group.count}`)
      .join(separator);
    const more =
      items.length > 4
        ? intl.formatMessage(
            {
              id: 'component.sessionTrace.canvas.unknown.moreKinds',
              defaultMessage: ' 等 {count} 种事件',
            },
            { count: items.length },
          )
        : '';
    return [
      {
        key: reason,
        text: intl.formatMessage(
          {
            id: 'component.sessionTrace.canvas.unknown.line',
            defaultMessage: '{reason}：{total} 条 · {names}{more}',
          },
          {
            reason: intl.formatMessage(UNKNOWN_REASON_MESSAGES[reason]),
            total,
            names,
            more,
          },
        ),
      },
    ];
  });
}

function FitOnLayout({
  viewKey,
  bounds,
  anchor,
  ready,
}: {
  viewKey: string;
  bounds: { x: number; y: number; width: number; height: number } | null;
  anchor: { x: number; y: number };
  ready: boolean;
}) {
  const flow = useReactFlow();
  const width = useStore((state) => state.width);
  const height = useStore((state) => state.height);
  const applied = useRef<string | null>(null);
  useEffect(() => {
    if (!ready || !bounds || width <= 0 || height <= 0) return;
    // 只在新视图（会话/层级/聚合/点事件切换）首次测量完成后适配一次；
    // 数据刷新沿用当前视口，避免反复跳回初始位置。
    if (applied.current === viewKey) return;
    const timer = window.setTimeout(() => {
      const fitZoom = Math.min(
        1,
        (width - VIEWPORT_PADDING * 2) / Math.max(bounds.width, 1),
        (height - VIEWPORT_PADDING * 2) / Math.max(bounds.height, 1),
      );
      if (fitZoom >= FIT_MIN_ZOOM) {
        void flow.setViewport({
          zoom: fitZoom,
          x: (width - bounds.width * fitZoom) / 2 - bounds.x * fitZoom,
          y: (height - bounds.height * fitZoom) / 2 - bounds.y * fitZoom,
        });
      } else {
        void flow.setViewport({
          zoom: TARGET_ZOOM,
          x: VIEWPORT_PADDING - anchor.x * TARGET_ZOOM,
          y: VIEWPORT_PADDING - anchor.y * TARGET_ZOOM,
        });
      }
      applied.current = viewKey;
    }, 60);
    return () => window.clearTimeout(timer);
  }, [anchor.x, anchor.y, bounds, flow, height, ready, viewKey, width]);
  return null;
}

export default function TraceCanvas({ trace, onSelect, focusRequest }: Props) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const { mode } = useThemeMode();
  // The complete chain is shown by default. Aggregation and point hiding are
  // opt-in controls; they never decide the default view for the operator.
  const [aggregate, setAggregate] = useState(false);
  const [showPoints, setShowPoints] = useState(true);
  const [focus, setFocus] = useState(ALL_NODES);
  const turns = useMemo(() => turnOptions(trace), [trace]);

  useEffect(() => {
    setFocus(ALL_NODES);
  }, [trace.session?.id]);

  useEffect(() => {
    if (focusRequest) {
      setFocus(focusRequest);
    }
  }, [focusRequest]);

  const built = useMemo(
    () =>
      buildGraph(trace, {
        aggregate,
        focus: focus === ALL_NODES ? undefined : focus,
        points: showPoints,
      }),
    [trace, aggregate, focus, showPoints],
  );
  // 节点尺寸在 React Flow 测量后回填；布局始终使用实际宽高，首帧以估算值兜底。
  const [sizes, setSizes] = useState<Record<string, NodeSize>>({});
  const sizesRef = useRef<Record<string, NodeSize>>({});
  const sizeOf = useCallback((nodeId: string) => sizes[nodeId], [sizes]);

  const layouted = useMemo(
    () => layoutGraph(built.nodes, built.edges, { sizeOf }),
    [built.nodes, built.edges, sizeOf],
  );
  const flowNodes = useMemo(
    () => layouted as unknown as FlowNode[],
    [layouted],
  );
  const flowEdges = useMemo(() => {
    const routes = routeEdges(layouted, built.edges, sizeOf);
    return built.edges.map((edge) => ({
      ...edge,
      data: { points: routes.get(edge.id) ?? [] },
      style: { stroke: token.colorBorder },
    })) as unknown as Edge[];
  }, [built.edges, layouted, sizeOf, token.colorBorder]);

  const [nodes, setNodes, onNodesChange] = useNodesState<FlowNode>(flowNodes);
  const [edges, setEdges, onEdgesChange] = useEdgesState<Edge>(flowEdges);

  useEffect(() => {
    const next: Record<string, NodeSize> = {};
    let changed = false;
    for (const node of nodes) {
      const width = node.measured?.width;
      const height = node.measured?.height;
      if (!width || !height) continue;
      next[node.id] = { width, height };
      const previous = sizesRef.current[node.id];
      if (
        !previous ||
        Math.abs(previous.width - width) > 0.5 ||
        Math.abs(previous.height - height) > 0.5
      ) {
        changed = true;
      }
    }
    if (
      !changed &&
      Object.keys(next).length === Object.keys(sizesRef.current).length
    ) {
      return;
    }
    sizesRef.current = next;
    setSizes(next);
  }, [nodes]);

  useEffect(() => {
    // 合并位置而不是替换节点：保留 React Flow 的测量结果与选中状态。
    setNodes((current) => {
      const byId = new Map(current.map((node) => [node.id, node]));
      return layouted.map((node) => {
        const previous = byId.get(node.id);
        return {
          ...previous,
          ...(node as unknown as FlowNode),
          measured: previous?.measured,
          selected: previous?.selected,
        } as FlowNode;
      });
    });
    setEdges(flowEdges);
  }, [flowEdges, layouted, setEdges, setNodes]);

  const allMeasured =
    built.nodes.length > 0 && built.nodes.every((node) => sizes[node.id]);
  const bounds = useMemo(() => {
    if (layouted.length === 0) return null;
    const rects = absoluteRects(layouted, sizeOf);
    let minX = Number.POSITIVE_INFINITY;
    let minY = Number.POSITIVE_INFINITY;
    let maxX = Number.NEGATIVE_INFINITY;
    let maxY = Number.NEGATIVE_INFINITY;
    for (const rect of rects.values()) {
      minX = Math.min(minX, rect.x);
      minY = Math.min(minY, rect.y);
      maxX = Math.max(maxX, rect.x + rect.width);
      maxY = Math.max(maxY, rect.y + rect.height);
    }
    if (!Number.isFinite(minX) || !Number.isFinite(minY)) return null;
    return { x: minX, y: minY, width: maxX - minX, height: maxY - minY };
  }, [layouted, sizeOf]);

  const nodeById = useMemo(
    () => new Map(built.nodes.map((node) => [node.id, node])),
    [built.nodes],
  );
  const viewSpanCount = built.nodes.filter(
    (node) => node.type !== 'event',
  ).length;
  const anchor = useMemo(() => {
    const rects = absoluteRects(layouted, sizeOf);
    const entry =
      layouted.find((node) => node.type === 'session') ??
      layouted.find((node) => !node.parentId);
    const rect = entry ? rects.get(entry.id) : undefined;
    return rect ? { x: rect.x, y: rect.y } : { x: 0, y: 0 };
  }, [layouted, sizeOf]);
  const viewKey = `${trace.session?.id ?? ''}:${focus}:${aggregate}:${showPoints}`;
  const turnIds = new Set(turns.map((turn) => turn.id));
  const focusRequestOption =
    focusRequest && !turnIds.has(focusRequest)
      ? [
          {
            value: focusRequest,
            label: intl.formatMessage({
              id: 'component.sessionTrace.canvas.focusFromConversation',
              defaultMessage: '对话定位节点',
            }),
          },
        ]
      : [];

  return (
    <div className="trace-canvas">
      <div className="trace-canvas__toolbar">
        <Space size="middle" wrap>
          <Select
            size="small"
            aria-label={intl.formatMessage({
              id: 'component.sessionTrace.canvas.focus',
              defaultMessage: '执行图层级',
            })}
            value={focus}
            onChange={setFocus}
            style={{ minWidth: 240 }}
            options={[
              {
                value: ALL_NODES,
                label: intl.formatMessage(
                  {
                    id: 'component.sessionTrace.canvas.fullChainOption',
                    defaultMessage:
                      '完整链路 · {spans} 个区间 · {points} 个点事件',
                  },
                  {
                    spans: built.stats.spans,
                    points: built.stats.points,
                  },
                ),
              },
              ...turns.map((turn) => ({
                value: turn.id,
                label: intl.formatMessage(
                  {
                    id: 'component.sessionTrace.canvas.turnOption',
                    defaultMessage: '{label} · {time} · {spans} 个区间',
                  },
                  {
                    label: turn.label,
                    time: new Date(turn.startedAt).toLocaleTimeString(
                      getLocale(),
                    ),
                    spans: turn.spanCount,
                  },
                ),
              })),
              ...focusRequestOption,
            ]}
          />
          <Space size={6}>
            <Switch checked={aggregate} onChange={setAggregate} size="small" />
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.sessionTrace.canvas.aggregateTools',
                defaultMessage: '聚合同名工具调用',
              })}
            </Typography.Text>
          </Space>
          <Space size={6}>
            <Switch
              checked={showPoints}
              onChange={setShowPoints}
              size="small"
            />
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.sessionTrace.canvas.showPointEvents',
                defaultMessage: '显示原始点事件',
              })}
            </Typography.Text>
          </Space>
          <Typography.Text type="secondary">
            {focus === ALL_NODES
              ? intl.formatMessage(
                  {
                    id: 'component.sessionTrace.canvas.summaryFull',
                    defaultMessage:
                      '完整链路 {spans} 个区间 · {points} 个点事件',
                  },
                  {
                    spans: built.stats.spans,
                    points: built.stats.points,
                  },
                )
              : intl.formatMessage(
                  {
                    id: 'component.sessionTrace.canvas.summaryTurn',
                    defaultMessage:
                      '当前 Turn {spans} 个区间 · {points} 个点事件',
                  },
                  {
                    spans: viewSpanCount,
                    points: built.stats.points,
                  },
                )}
            {built.stats.collapsed
              ? intl.formatMessage(
                  {
                    id: 'component.sessionTrace.canvas.collapsedTools',
                    defaultMessage: ' · 已聚合 {count} 个工具节点',
                  },
                  { count: built.stats.collapsed },
                )
              : ''}
          </Typography.Text>
        </Space>
      </div>
      {built.stats.spans > 0 && built.stats.points === 0 ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.sessionTrace.canvas.pointsUsedBySpans',
            defaultMessage:
              '当前会话的事件都用于构成执行区间（如 Pre/Post 工具配对），没有单独的点事件； 点事件为 0 不代表没有发生事件。',
          })}
        </Typography.Text>
      ) : null}
      {focus === ALL_NODES && built.nodes.length > 40 ? (
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'component.sessionTrace.canvas.largeGraphNote',
              defaultMessage:
                '完整链路共 {count} 个节点，按父子层级和时间排序；可滚动或缩放查看，选择上方 Turn 仅用于聚焦。',
            },
            { count: built.nodes.length },
          )}
        </Typography.Text>
      ) : null}
      {built.unknownEvents.length ? (
        <Alert
          type="warning"
          showIcon
          className="trace-canvas__alert"
          title={intl.formatMessage(
            {
              id: 'component.sessionTrace.canvas.unknownTitle',
              defaultMessage: '主图未纳入 {count} 条事件',
            },
            { count: built.unknownEvents.length },
          )}
          description={
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              {describeUnknownGroups(built.unknownGroups).map((line) => (
                <Typography.Text key={line.key} type="secondary">
                  {line.text}
                </Typography.Text>
              ))}
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'component.sessionTrace.canvas.unknownFooter',
                  defaultMessage:
                    '原始记录可在「事件」页查看；未纳入主图不代表事件没有发生。',
                })}
              </Typography.Text>
            </div>
          }
        />
      ) : null}
      {built.nodes.length === 0 ? (
        <div
          style={{
            padding: '72px 24px',
            border: '1px dashed var(--ant-color-border)',
            borderRadius: 12,
            background: 'var(--ant-color-bg-container)',
          }}
        >
          <Empty
            description={
              <>
                <strong>
                  {intl.formatMessage({
                    id: 'component.sessionTrace.canvas.emptyTitle',
                    defaultMessage: '暂无可展示的执行链路',
                  })}
                </strong>
                <p>
                  {intl.formatMessage({
                    id: 'component.sessionTrace.canvas.emptyDescription',
                    defaultMessage:
                      '当前会话尚无可构建节点的事件，可切换「事件」或「覆盖」检查采集情况。',
                  })}
                </p>
              </>
            }
          />
        </div>
      ) : (
        <div
          className="trace-canvas__flow"
          style={{ height: 'clamp(480px, 64vh, 760px)' }}
        >
          <ReactFlow
            key={`${focus}:${aggregate}:${showPoints}`}
            nodes={nodes}
            edges={edges}
            nodeTypes={traceNodeTypes}
            edgeTypes={EDGE_TYPES}
            colorMode={mode}
            onNodesChange={onNodesChange}
            onEdgesChange={onEdgesChange}
            onNodeClick={(_, node) => onSelect(nodeById.get(node.id) ?? null)}
            onPaneClick={() => onSelect(null)}
            minZoom={0.03}
            maxZoom={1.8}
            panOnScroll
            zoomOnScroll={false}
            proOptions={{ hideAttribution: true }}
          >
            <Background
              gap={18}
              size={1}
              color={token.colorTextQuaternary}
              bgColor={token.colorFillQuaternary}
            />
            <Controls showInteractive={false} />
            <FitOnLayout
              viewKey={viewKey}
              bounds={bounds}
              anchor={anchor}
              ready={allMeasured}
            />
          </ReactFlow>
        </div>
      )}
    </div>
  );
}
