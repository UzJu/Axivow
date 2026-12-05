import '@xyflow/react/dist/style.css';
import {
  Background,
  Controls,
  type Edge,
  type EdgeTypes,
  type Node,
  ReactFlow,
  SmoothStepEdge,
  useEdgesState,
  useNodesState,
  useReactFlow,
} from '@xyflow/react';
import { Alert, Empty, Select, Space, Switch, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type {
  GraphNode,
  GraphNodeData,
  SessionTrace,
  TraceNodeKind,
  UnknownEventGroup,
} from '../types';
import { buildGraph, turnOptions } from './buildGraph';
import { layoutGraph } from './layout';
import { traceNodeTypes } from './nodes';
import '../style.less';

type FlowNode = Node<GraphNodeData, TraceNodeKind>;

type Props = {
  trace: SessionTrace;
  onSelect: (node: GraphNode | null) => void;
  /** 对话页“跳到执行图”请求聚焦的 span id。 */
  focusRequest?: string;
};

const ALL_NODES = 'all';

const EDGE_TYPES = {
  hierarchy: SmoothStepEdge,
  derived: SmoothStepEdge,
  aggregate: SmoothStepEdge,
} satisfies EdgeTypes;

const UNKNOWN_REASON_TEXT: Record<UnknownEventGroup['reason'], string> = {
  other_family: '非主事件族（同一会话存在多个接入族，主图只渲染主族链路）',
  unmapped: '当前适配器未声明该事件',
  unplaced: '事件时间不在任何执行区间内',
};

const UNKNOWN_REASON_ORDER: UnknownEventGroup['reason'][] = [
  'other_family',
  'unmapped',
  'unplaced',
];

/** 把未纳入主图的事件按原因和原生事件名展开成可核对的说明。 */
function describeUnknownGroups(groups: UnknownEventGroup[]) {
  return UNKNOWN_REASON_ORDER.flatMap((reason) => {
    const items = groups.filter((group) => group.reason === reason);
    if (items.length === 0) {
      return [];
    }
    const total = items.reduce((sum, group) => sum + group.count, 0);
    const names = items
      .slice(0, 4)
      .map((group) => `${group.name} ×${group.count}`)
      .join('、');
    const more = items.length > 4 ? ` 等 ${items.length} 种事件` : '';
    return [
      {
        key: reason,
        text: `${UNKNOWN_REASON_TEXT[reason]}：${total} 条 · ${names}${more}`,
      },
    ];
  });
}

function FitOnGraphChange({
  signature,
  fit,
  anchor,
}: {
  signature: string;
  fit: boolean;
  anchor: { x: number; y: number };
}) {
  const flow = useReactFlow();
  useEffect(() => {
    const timer = window.setTimeout(() => {
      if (fit) {
        void flow.fitView({ padding: 0.05 });
      } else {
        const zoom = 0.9;
        void flow.setViewport({
          x: 40 - anchor.x * zoom,
          y: 40 - anchor.y * zoom,
          zoom,
        });
      }
    }, 60);
    return () => window.clearTimeout(timer);
  }, [anchor.x, anchor.y, fit, flow, signature]);
  return null;
}

export default function TraceCanvas({ trace, onSelect, focusRequest }: Props) {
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
  const layouted = useMemo(
    () => layoutGraph(built.nodes, built.edges),
    [built.nodes, built.edges],
  );
  const flowNodes = useMemo(
    () => layouted as unknown as FlowNode[],
    [layouted],
  );
  const flowEdges = useMemo(
    () => built.edges as unknown as Edge[],
    [built.edges],
  );

  const [nodes, setNodes, onNodesChange] = useNodesState<FlowNode>(flowNodes);
  const [edges, setEdges, onEdgesChange] = useEdgesState<Edge>(flowEdges);

  useEffect(() => {
    setNodes(flowNodes);
    setEdges(flowEdges);
  }, [flowNodes, flowEdges, setNodes, setEdges]);

  const nodeById = useMemo(
    () => new Map(built.nodes.map((node) => [node.id, node])),
    [built.nodes],
  );
  const viewSpanCount = built.nodes.filter(
    (node) => node.type !== 'event',
  ).length;
  const anchor = layouted.find((node) => node.type === 'session')?.position ??
    layouted[0]?.position ?? { x: 0, y: 0 };
  const turnIds = new Set(turns.map((turn) => turn.id));
  const focusRequestOption =
    focusRequest && !turnIds.has(focusRequest)
      ? [{ value: focusRequest, label: '对话定位节点' }]
      : [];

  return (
    <div className="trace-canvas">
      <div className="trace-canvas__toolbar">
        <Space size="middle" wrap>
          <Select
            size="small"
            aria-label="执行图层级"
            value={focus}
            onChange={setFocus}
            style={{ minWidth: 240 }}
            options={[
              {
                value: ALL_NODES,
                label: `完整链路 · ${built.stats.spans} 个区间 · ${built.stats.points} 个点事件`,
              },
              ...turns.map((turn) => ({
                value: turn.id,
                label: `${turn.label} · ${new Date(
                  turn.startedAt,
                ).toLocaleTimeString()} · ${turn.spanCount} 个区间`,
              })),
              ...focusRequestOption,
            ]}
          />
          <Space size={6}>
            <Switch checked={aggregate} onChange={setAggregate} size="small" />
            <Typography.Text type="secondary">聚合同名工具调用</Typography.Text>
          </Space>
          <Space size={6}>
            <Switch
              checked={showPoints}
              onChange={setShowPoints}
              size="small"
            />
            <Typography.Text type="secondary">显示原始点事件</Typography.Text>
          </Space>
          <Typography.Text type="secondary">
            {focus === ALL_NODES
              ? `完整链路 ${built.stats.spans} 个区间 · ${built.stats.points} 个点事件`
              : `当前 Turn ${viewSpanCount} 个区间 · ${built.stats.points} 个点事件`}
            {built.stats.collapsed
              ? ` · 已聚合 ${built.stats.collapsed} 个工具节点`
              : ''}
          </Typography.Text>
        </Space>
      </div>
      {built.stats.spans > 0 && built.stats.points === 0 ? (
        <Typography.Text type="secondary">
          当前会话的事件都用于构成执行区间（如 Pre/Post
          工具配对），没有单独的点事件； 点事件为 0 不代表没有发生事件。
        </Typography.Text>
      ) : null}
      {focus === ALL_NODES && built.nodes.length > 40 ? (
        <Typography.Text type="secondary">
          完整链路共 {built.nodes.length}{' '}
          个节点，按父子层级和时间排序；可滚动或缩放查看，选择上方 Turn
          仅用于聚焦。
        </Typography.Text>
      ) : null}
      {built.unknownEvents.length ? (
        <Alert
          type="warning"
          showIcon
          className="trace-canvas__alert"
          title={`主图未纳入 ${built.unknownEvents.length} 条事件`}
          description={
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              {describeUnknownGroups(built.unknownGroups).map((line) => (
                <Typography.Text key={line.key} type="secondary">
                  {line.text}
                </Typography.Text>
              ))}
              <Typography.Text type="secondary">
                原始记录可在「事件」页查看；未纳入主图不代表事件没有发生。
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
                <strong>暂无可展示的执行链路</strong>
                <p>
                  当前会话尚无可构建节点的事件，可切换「事件」或「覆盖」检查采集情况。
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
            onNodesChange={onNodesChange}
            onEdgesChange={onEdgesChange}
            onNodeClick={(_, node) => onSelect(nodeById.get(node.id) ?? null)}
            onPaneClick={() => onSelect(null)}
            fitView={focus !== ALL_NODES}
            fitViewOptions={{ padding: 0.04 }}
            minZoom={0.03}
            maxZoom={1.8}
            panOnScroll
            zoomOnScroll={false}
            proOptions={{ hideAttribution: true }}
          >
            <Background gap={18} size={1} />
            <Controls showInteractive={false} />
            <FitOnGraphChange
              signature={`${focus}:${aggregate}:${showPoints}:${nodes.length}`}
              fit={focus !== ALL_NODES}
              anchor={anchor}
            />
          </ReactFlow>
        </div>
      )}
    </div>
  );
}
