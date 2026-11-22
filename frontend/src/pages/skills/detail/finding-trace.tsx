import '@xyflow/react/dist/style.css';
import dagre from '@dagrejs/dagre';
import {
  Background,
  Controls,
  Handle,
  MarkerType,
  type Node,
  type NodeProps,
  type NodeTypes,
  Position,
  ReactFlow,
  type Edge,
  useReactFlow,
} from '@xyflow/react';
import { Alert, Collapse, Tooltip } from 'antd';
import { type RefObject, useEffect, useMemo, useRef, useState } from 'react';
import type {
  FindingTrace,
  FindingTraceEdge,
  FindingTraceNode,
} from '@/services/axivow/assessments';
import { severityLabels } from './presentation';
import styles from './style.module.less';

/** 后端上限之外的防御性裁剪：超出后只展示前 N 个节点/边。 */
export const MAX_TRACE_NODES = 120;
export const MAX_TRACE_EDGES = 240;

const NODE_WIDTH = 188;
const NODE_HEIGHT = 64;
const NARROW_WIDTH = 560;

export const traceNodeKindLabels: Record<string, string> = {
  source: '来源',
  assignment: '赋值',
  call: '调用',
  function: '函数',
  import: '导入',
  sink: '危险汇聚点',
  // 证据链路由后端按 finding 字段合成，不是 AST 数据流。
  evidence: '证据',
  reasoning: '判定依据',
  conclusion: '结论',
};

export const traceEdgeKindLabels: Record<string, string> = {
  assign: '赋值',
  call: '调用',
  return: '返回',
  import: '导入',
  flow: '流向',
  supports: '支撑',
  concludes: '得出',
};

const NODE_TONES: Record<string, string> = {
  source: '#2e90fa',
  assignment: '#98a2b3',
  call: '#0891b2',
  function: '#7a5af8',
  import: '#6172f3',
  evidence: '#2e90fa',
  reasoning: '#7a5af8',
};

const SINK_TONES: Record<string, string> = {
  critical: '#b42318',
  high: '#f04438',
  medium: '#f79009',
  low: '#f79009',
  info: '#98a2b3',
};

export function traceNodeKindLabel(kind: string) {
  return traceNodeKindLabels[kind] ?? kind ?? '未知';
}

export function traceEdgeLabel(kind: string) {
  return traceEdgeKindLabels[kind] ?? (kind || '流向');
}

/** 按节点类型着色：sink 与 conclusion 按 severity 取红/橙。 */
export function traceNodeTone(node: Pick<FindingTraceNode, 'kind' | 'severity'>) {
  if (node.kind === 'sink' || node.kind === 'conclusion') {
    return SINK_TONES[node.severity ?? ''] ?? SINK_TONES.high;
  }
  return NODE_TONES[node.kind] ?? NODE_TONES.assignment;
}

/**
 * 同一文件判定：兼容 `./`、反斜杠与目录前缀差异，与证据预览的 locateFile
 * 行为一致（后缀匹配），避免服务端路径写法不同导致联动失效。
 */
export function sameTracePath(left?: string | null, right?: string | null) {
  if (!left || !right) return false;
  const normalize = (value: string) =>
    value.replace(/\\/g, '/').replace(/^\.\//, '').replace(/\/+/g, '/');
  const a = normalize(left);
  const b = normalize(right);
  if (a === b) return true;
  return a.endsWith(`/${b}`) || b.endsWith(`/${a}`);
}

export type NormalizedFindingTrace = {
  nodes: FindingTraceNode[];
  edges: FindingTraceEdge[];
  /** 被忽略的重复/无效/超限节点与边数量。 */
  trimmed: number;
  truncated: boolean;
};

function toNode(raw: FindingTraceNode): FindingTraceNode {
  const kind = typeof raw?.kind === 'string' && raw.kind ? raw.kind : 'unknown';
  const label =
    typeof raw?.label === 'string' && raw.label.trim()
      ? raw.label
      : `${traceNodeKindLabel(kind)} ${raw?.id ?? ''}`.trim();
  return {
    id: raw.id,
    kind,
    file: typeof raw?.file === 'string' ? raw.file : '',
    line:
      typeof raw?.line === 'number' && Number.isFinite(raw.line)
        ? Math.max(0, Math.trunc(raw.line))
        : 0,
    column:
      typeof raw?.column === 'number' && Number.isFinite(raw.column)
        ? Math.max(0, Math.trunc(raw.column))
        : undefined,
    label,
    language: typeof raw?.language === 'string' ? raw.language : undefined,
    severity: typeof raw?.severity === 'string' ? raw.severity : undefined,
  };
}

/**
 * 归一化后端响应：丢弃无效节点与悬空边、去重并按上限裁剪。
 * 后端已按上限处理，前端仍做防御，避免异常数据拖垮画布。
 */
export function normalizeTrace(
  trace?: FindingTrace | null,
): NormalizedFindingTrace {
  const rawNodes = Array.isArray(trace?.nodes) ? trace.nodes : [];
  const seen = new Set<string>();
  const nodes: FindingTraceNode[] = [];
  for (const raw of rawNodes) {
    if (nodes.length >= MAX_TRACE_NODES) break;
    if (!raw || typeof raw.id !== 'string' || raw.id === '') continue;
    if (seen.has(raw.id)) continue;
    seen.add(raw.id);
    nodes.push(toNode(raw));
  }
  const trimmedNodes = rawNodes.length - nodes.length;

  const rawEdges = Array.isArray(trace?.edges) ? trace.edges : [];
  const edgeSeen = new Set<string>();
  const edges: FindingTraceEdge[] = [];
  let trimmedEdges = 0;
  for (const raw of rawEdges) {
    if (edges.length >= MAX_TRACE_EDGES) {
      trimmedEdges += 1;
      continue;
    }
    if (
      !raw ||
      typeof raw.source !== 'string' ||
      typeof raw.target !== 'string' ||
      !seen.has(raw.source) ||
      !seen.has(raw.target)
    ) {
      trimmedEdges += 1;
      continue;
    }
    const kind = typeof raw.kind === 'string' && raw.kind ? raw.kind : 'flow';
    const key = `${raw.source}|${raw.target}|${kind}`;
    if (edgeSeen.has(key)) {
      trimmedEdges += 1;
      continue;
    }
    edgeSeen.add(key);
    edges.push({ source: raw.source, target: raw.target, kind });
  }

  const trimmed = trimmedNodes + trimmedEdges;
  return {
    nodes,
    edges,
    trimmed,
    truncated: Boolean(trace?.truncated) || trimmed > 0,
  };
}

/** dagre 分层布局；布局失败时退化为单行排列，保证仍可渲染。 */
export function layoutTraceNodes(
  nodes: FindingTraceNode[],
  edges: FindingTraceEdge[],
): Map<string, { x: number; y: number }> {
  const positions = new Map<string, { x: number; y: number }>();
  if (nodes.length === 0) return positions;
  try {
    const graph = new dagre.graphlib.Graph();
    graph.setGraph({
      rankdir: 'LR',
      nodesep: 18,
      ranksep: 52,
      marginx: 12,
      marginy: 12,
    });
    graph.setDefaultEdgeLabel(() => ({}));
    const ids = new Set(nodes.map((node) => node.id));
    for (const node of nodes) {
      graph.setNode(node.id, { width: NODE_WIDTH, height: NODE_HEIGHT });
    }
    for (const edge of edges) {
      if (ids.has(edge.source) && ids.has(edge.target)) {
        graph.setEdge(edge.source, edge.target);
      }
    }
    dagre.layout(graph);
    for (const node of nodes) {
      const point = graph.node(node.id);
      positions.set(node.id, {
        x: (point?.x ?? 0) - NODE_WIDTH / 2,
        y: (point?.y ?? 0) - NODE_HEIGHT / 2,
      });
    }
  } catch {
    positions.clear();
    nodes.forEach((node, index) => {
      positions.set(node.id, { x: index * (NODE_WIDTH + 24), y: 0 });
    });
  }
  return positions;
}

export type FindingTraceNodeData = {
  kind: string;
  label: string;
  file: string;
  line: number;
  language: string;
  severity: string;
  tone: string;
  isTarget: boolean;
};

type FindingTraceFlowNode = Node<FindingTraceNodeData, 'findingTrace'>;

function TraceNodeCard({
  data,
  selected,
}: NodeProps<FindingTraceFlowNode>) {
  const kindLabel = traceNodeKindLabel(data.kind);
  const severity = data.severity
    ? (severityLabels[data.severity] ?? data.severity)
    : '';
  const tooltip = (
    <div className={styles.traceTooltip}>
      <div className={styles.traceTooltipLabel}>{data.label}</div>
      <div>
        {kindLabel}
        {severity ? ` · ${severity}` : ''}
        {data.language ? ` · ${data.language}` : ''}
      </div>
      <div className={styles.traceTooltipPath}>
        {data.file || '未知文件'}
        {data.line ? `:${data.line}` : ''}
      </div>
    </div>
  );
  return (
    <Tooltip title={tooltip} mouseEnterDelay={0.2}>
      <div
        className={`${styles.traceFlowNode}${
          selected ? ` ${styles.traceFlowNodeSelected}` : ''
        }${data.isTarget ? ` ${styles.traceFlowNodeTarget}` : ''}`}
        style={{ borderLeftColor: data.tone }}
      >
        <Handle type="target" position={Position.Left} isConnectable={false} />
        <div className={styles.traceFlowNodeHead}>
          <span className={styles.traceFlowNodeKind} style={{ color: data.tone }}>
            {kindLabel}
          </span>
          {severity && (
            <span
              className={styles.traceFlowNodeSeverity}
              style={{ color: data.tone, borderColor: data.tone }}
            >
              {severity}
            </span>
          )}
          {data.isTarget && (
            <span className={styles.traceFlowNodeCurrent}>本文件</span>
          )}
        </div>
        <div className={styles.traceFlowNodeLabel}>{data.label}</div>
        <div className={styles.traceFlowNodeMeta}>
          {data.file || '—'}
          {data.line ? `:${data.line}` : ''}
        </div>
        <Handle
          type="source"
          position={Position.Right}
          isConnectable={false}
        />
      </div>
    </Tooltip>
  );
}

const findingTraceNodeTypes = {
  findingTrace: TraceNodeCard,
} satisfies NodeTypes;

function FitOnTraceChange({ signature }: { signature: string }) {
  const flow = useReactFlow();
  useEffect(() => {
    const timer = window.setTimeout(() => {
      void flow.fitView({ padding: 0.1 });
    }, 80);
    return () => window.clearTimeout(timer);
  }, [flow, signature]);
  return null;
}

function useNarrowWidth(ref: RefObject<HTMLDivElement | null>) {
  const [narrow, setNarrow] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const update = () => {
      setNarrow(element.clientWidth > 0 && element.clientWidth < NARROW_WIDTH);
    };
    update();
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', update);
      return () => window.removeEventListener('resize', update);
    }
    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref]);
  return narrow;
}

export type FindingTraceCanvasProps = {
  trace: FindingTrace;
  /** finding 所在文件与行，用于判定节点联动目标。 */
  target: { file: string; line?: number | null };
  /** 点击与 finding 同文件的节点时回调行号，由父级滚动/高亮证据行。 */
  onFocusLine?: (line: number) => void;
};

/**
 * finding 的 AST 数据流视图：React Flow + dagre 布局，节点按类型着色。
 * 画布只读；窄屏降级为节点/边列表，列表同时作为可访问性 fallback。
 */
export default function FindingTraceCanvas({
  trace,
  target,
  onFocusLine,
}: FindingTraceCanvasProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const narrow = useNarrowWidth(rootRef);
  const normalized = useMemo(() => normalizeTrace(trace), [trace]);
  const positions = useMemo(
    () => layoutTraceNodes(normalized.nodes, normalized.edges),
    [normalized.nodes, normalized.edges],
  );
  const nodeById = useMemo(
    () => new Map(normalized.nodes.map((node) => [node.id, node])),
    [normalized.nodes],
  );
  const [selectedId, setSelectedId] = useState<string>();
  const [notice, setNotice] = useState('');
  const [listOpen, setListOpen] = useState(false);

  useEffect(() => {
    if (narrow) setListOpen(true);
  }, [narrow]);

  useEffect(() => {
    setSelectedId(undefined);
    setNotice('');
  }, [trace.finding_id]);

  const targetFile = target.file;
  const flowNodes = useMemo<FindingTraceFlowNode[]>(
    () =>
      normalized.nodes.map((node) => ({
        id: node.id,
        type: 'findingTrace',
        position: positions.get(node.id) ?? { x: 0, y: 0 },
        data: {
          kind: node.kind,
          label: node.label,
          file: node.file,
          line: node.line,
          language: node.language ?? '',
          severity: node.severity ?? '',
          tone: traceNodeTone(node),
          isTarget: sameTracePath(node.file, targetFile),
        },
        selected: node.id === selectedId,
        draggable: false,
      })),
    [normalized.nodes, positions, selectedId, targetFile],
  );

  const flowEdges = useMemo<Edge[]>(
    () =>
      normalized.edges.map((edge, index) => ({
        id: `trace-edge-${index}-${edge.source}-${edge.target}`,
        source: edge.source,
        target: edge.target,
        type: 'smoothstep',
        label: traceEdgeLabel(edge.kind),
        labelShowBg: true,
        labelBgPadding: [4, 2] as [number, number],
        labelBgBorderRadius: 4,
        labelStyle: { fontSize: 10, fill: '#606874' },
        labelBgStyle: {
          fill: 'var(--ant-color-bg-container, #fff)',
          fillOpacity: 0.92,
        },
        markerEnd: {
          type: MarkerType.ArrowClosed,
          width: 14,
          height: 14,
          color: '#98a2b3',
        },
        style: { stroke: '#b6bdc7', strokeWidth: 1.2 },
      })),
    [normalized.edges],
  );

  const handleSelect = (id: string) => {
    const node = nodeById.get(id);
    if (!node) return;
    setSelectedId(id);
    if (sameTracePath(node.file, targetFile) && node.line > 0) {
      setNotice(`已定位到第 ${node.line} 行`);
      onFocusLine?.(node.line);
      return;
    }
    const location = node.file
      ? `${node.file}${node.line ? `:${node.line}` : ''}`
      : '未知文件';
    setNotice(
      `节点位于 ${location}，当前证据视图仅显示 ${targetFile || '当前文件'}，未切换文件`,
    );
  };

  const nodeLabel = (id: string) => nodeById.get(id)?.label ?? id;
  const truncatedText = trace.truncated
    ? '服务端标记该路径已被截断，图谱可能不完整。'
    : normalized.trimmed > 0
      ? `已忽略 ${normalized.trimmed} 个重复、无效或超出展示上限的节点/边。`
      : '';

  return (
    <div className={styles.traceCanvas} ref={rootRef}>
      <ul className={styles.traceLegend} aria-label="链路节点类型图例">
        {Array.from(new Set(normalized.nodes.map((node) => node.kind)))
          .filter((kind) => traceNodeKindLabels[kind])
          .map((kind) => (
            <li key={kind} className={styles.traceLegendItem}>
              <span
                className={styles.traceLegendDot}
                style={{
                  background:
                    kind === 'sink' || kind === 'conclusion'
                      ? SINK_TONES.high
                      : (NODE_TONES[kind] ?? '#98a2b3'),
                }}
              />
              {traceNodeKindLabels[kind]}
            </li>
          ))}
      </ul>

      {normalized.truncated && (
        <Alert
          type="warning"
          showIcon
          title="链路已截断，仅展示部分路径"
          description={truncatedText}
        />
      )}

      {narrow ? (
        <p className={styles.sectionHint}>
          当前宽度较窄，已降级为列表展示链路。
        </p>
      ) : (
        <div className={styles.traceFlow}>
          <ReactFlow
            key={`${normalized.nodes.length}:${normalized.edges.length}`}
            nodes={flowNodes}
            edges={flowEdges}
            nodeTypes={findingTraceNodeTypes}
            onNodeClick={(_, node) => handleSelect(node.id)}
            onPaneClick={() => setSelectedId(undefined)}
            fitView
            fitViewOptions={{ padding: 0.1 }}
            minZoom={0.2}
            maxZoom={1.6}
            nodesDraggable={false}
            nodesConnectable={false}
            proOptions={{ hideAttribution: true }}
          >
            <Background gap={18} size={1} />
            <Controls showInteractive={false} />
            <FitOnTraceChange
              signature={`${trace.finding_id}:${normalized.nodes.length}:${normalized.edges.length}`}
            />
          </ReactFlow>
        </div>
      )}

      {notice && (
        <p className={styles.traceNotice} role="status">
          {notice}
        </p>
      )}

      <Collapse
        size="small"
        ghost
        activeKey={listOpen ? ['list'] : []}
        onChange={(keys) =>
          setListOpen((Array.isArray(keys) ? keys : [keys]).length > 0)
        }
        items={[
          {
            key: 'list',
            label: `节点与边列表（${normalized.nodes.length} 个节点 · ${normalized.edges.length} 条边）`,
            children: (
              <div className={styles.traceList}>
                <h4>节点</h4>
                <ul>
                  {normalized.nodes.map((node) => (
                    <li key={node.id}>
                      <button
                        type="button"
                        className={`${styles.traceListRow}${
                          node.id === selectedId
                            ? ` ${styles.traceListRowSelected}`
                            : ''
                        }`}
                        onClick={() => handleSelect(node.id)}
                        aria-label={`${traceNodeKindLabel(node.kind)} ${node.label}，${node.file || '未知文件'}${node.line ? `:${node.line}` : ''}`}
                      >
                        <span
                          className={styles.traceLegendDot}
                          style={{ background: traceNodeTone(node) }}
                        />
                        <span className={styles.traceListKind}>
                          {traceNodeKindLabel(node.kind)}
                        </span>
                        <span className={styles.traceListLabel}>{node.label}</span>
                        <span className={styles.traceListPath}>
                          {node.file || '—'}
                          {node.line ? `:${node.line}` : ''}
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
                <h4>边</h4>
                {normalized.edges.length ? (
                  <ul>
                    {normalized.edges.map((edge) => (
                      <li
                        key={`${edge.source}-${edge.target}-${edge.kind}`}
                        className={styles.traceListEdge}
                      >
                        <span className={styles.traceListLabel}>
                          {nodeLabel(edge.source)}
                        </span>
                        <span className={styles.traceListKind}>
                          {traceEdgeLabel(edge.kind)}
                        </span>
                        <span className={styles.traceListLabel}>
                          {nodeLabel(edge.target)}
                        </span>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className={styles.sectionHint}>没有可展示的传播关系。</p>
                )}
              </div>
            ),
          },
        ]}
      />
    </div>
  );
}
