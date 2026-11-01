import '@xyflow/react/dist/style.css';
import {
  Background,
  Controls,
  type Edge,
  type EdgeTypes,
  MiniMap,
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
} from '../types';
import { buildGraph, turnOptions } from './buildGraph';
import { layoutGraph } from './layout';
import { traceNodeTypes } from './nodes';
import '../style.less';

type FlowNode = Node<GraphNodeData, TraceNodeKind>;

type Props = {
  trace: SessionTrace;
  onSelect: (node: GraphNode | null) => void;
};

const OVERVIEW = 'overview';

const EDGE_TYPES = {
  hierarchy: SmoothStepEdge,
  derived: SmoothStepEdge,
  aggregate: SmoothStepEdge,
} satisfies EdgeTypes;

function FitOnGraphChange({ signature }: { signature: string }) {
  const flow = useReactFlow();
  useEffect(() => {
    const timer = window.setTimeout(() => {
      void flow.fitView({ padding: 0.05 });
    }, 60);
    return () => window.clearTimeout(timer);
  }, [flow, signature]);
  return null;
}

export default function TraceCanvas({ trace, onSelect }: Props) {
  // Large sessions (hundreds of tool calls) are unreadable when every call is
  // its own node; aggregate by default and let the operator expand on demand.
  const [aggregate, setAggregate] = useState(true);
  const [showPoints, setShowPoints] = useState(false);
  const [focus, setFocus] = useState(OVERVIEW);
  const turns = useMemo(() => turnOptions(trace), [trace]);

  useEffect(() => {
    setFocus(OVERVIEW);
  }, [trace.session?.id]);

  const built = useMemo(
    () =>
      buildGraph(trace, {
        aggregate,
        focus: focus === OVERVIEW ? undefined : focus,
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
                value: OVERVIEW,
                label: `会话概览 · ${turns.length} 个 Turn`,
              },
              ...turns.map((turn) => ({
                value: turn.id,
                label: `${turn.label} · ${new Date(
                  turn.startedAt,
                ).toLocaleTimeString()} · ${turn.spanCount} 个区间`,
              })),
            ]}
          />
          <Space size={6}>
            <Switch checked={aggregate} onChange={setAggregate} size="small" />
            <Typography.Text type="secondary">聚合重复工具调用</Typography.Text>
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
            当前视图 {viewSpanCount} 个区间 · {built.stats.points} 个点事件
            {focus === OVERVIEW ? ` · 全量 ${built.stats.spans} 个区间` : ''}
            {built.stats.collapsed
              ? ` · 已折叠 ${built.stats.collapsed} 个`
              : ''}
          </Typography.Text>
        </Space>
      </div>
      {focus === OVERVIEW &&
      turns.length > 0 &&
      (turns.length > 1 || built.stats.spans > 40) ? (
        <Typography.Text type="secondary">
          概览只展示 Session 与 Turn；选择上方 Turn
          查看其工具、子代理与策略区间。
        </Typography.Text>
      ) : null}
      {built.unknownEvents.length ? (
        <Alert
          type="warning"
          showIcon
          className="trace-canvas__alert"
          title={`${built.unknownEvents.length} 条事件属于其他事件族或无法归入执行区间，未进入主图`}
          description="可在「事件」页查看原始记录；这不代表事件未发生。"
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
          style={{ height: 'clamp(420px, 58vh, 680px)' }}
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
            fitView
            fitViewOptions={{ padding: 0.04 }}
            onInit={(instance) => {
              requestAnimationFrame(() => instance.fitView({ padding: 0.04 }));
            }}
            minZoom={0.15}
            maxZoom={1.8}
            proOptions={{ hideAttribution: true }}
          >
            <Background gap={18} size={1} />
            <Controls showInteractive={false} />
            <MiniMap pannable zoomable />
            <FitOnGraphChange
              signature={`${focus}:${aggregate}:${showPoints}:${nodes.length}`}
            />
          </ReactFlow>
        </div>
      )}
    </div>
  );
}
