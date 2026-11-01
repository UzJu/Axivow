import '@xyflow/react/dist/style.css';
import {
  Background,
  Controls,
  type Edge,
  MiniMap,
  type Node,
  ReactFlow,
  useEdgesState,
  useNodesState,
} from '@xyflow/react';
import { Alert, Space, Switch, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type {
  GraphNode,
  GraphNodeData,
  SessionTrace,
  TraceNodeKind,
} from '../types';
import { buildGraph } from './buildGraph';
import { layoutGraph } from './layout';
import { traceNodeTypes } from './nodes';
import '../style.less';

type FlowNode = Node<GraphNodeData, TraceNodeKind>;

type Props = {
  trace: SessionTrace;
  onSelect: (node: GraphNode | null) => void;
};

export default function TraceCanvas({ trace, onSelect }: Props) {
  const [aggregate, setAggregate] = useState(false);

  const built = useMemo(
    () => buildGraph(trace, { aggregate }),
    [trace, aggregate],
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

  return (
    <div className="trace-canvas">
      <div className="trace-canvas__toolbar">
        <Space size="middle" wrap>
          <Space size={6}>
            <Switch checked={aggregate} onChange={setAggregate} size="small" />
            <Typography.Text type="secondary">聚合重复工具调用</Typography.Text>
          </Space>
          <Typography.Text type="secondary">
            {built.stats.spans} 个区间节点 · {built.stats.points} 个点事件
            {built.stats.collapsed
              ? ` · 已折叠 ${built.stats.collapsed} 个`
              : ''}
          </Typography.Text>
        </Space>
      </div>
      {built.unknownEvents.length ? (
        <Alert
          type="warning"
          showIcon
          className="trace-canvas__alert"
          title={`${built.unknownEvents.length} 条事件不在当前产品的 Trace Profile 中，未进入主图`}
          description="可在「事件」页查看原始记录；这不代表事件未发生。"
        />
      ) : null}
      <div className="trace-canvas__flow">
        <ReactFlow
          nodes={nodes}
          edges={edges}
          nodeTypes={traceNodeTypes}
          onNodesChange={onNodesChange}
          onEdgesChange={onEdgesChange}
          onNodeClick={(_, node) => onSelect(nodeById.get(node.id) ?? null)}
          onPaneClick={() => onSelect(null)}
          fitView
          minZoom={0.15}
          maxZoom={1.8}
          proOptions={{ hideAttribution: true }}
        >
          <Background gap={18} size={1} />
          <Controls showInteractive={false} />
          <MiniMap pannable zoomable />
        </ReactFlow>
      </div>
    </div>
  );
}
