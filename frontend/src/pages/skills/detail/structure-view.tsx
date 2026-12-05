import '@xyflow/react/dist/style.css';
import { ReloadOutlined } from '@ant-design/icons';
import dagre from '@dagrejs/dagre';
import {
  Background,
  Controls,
  type Edge,
  Handle,
  MarkerType,
  type Node,
  type NodeProps,
  type NodeTypes,
  Position,
  ReactFlow,
  type ReactFlowInstance,
  useReactFlow,
} from '@xyflow/react';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Collapse,
  Skeleton,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import { type RefObject, useEffect, useMemo, useRef, useState } from 'react';
import {
  getSkillStructure,
  isHttpNotFound,
  type SkillStructure,
} from '@/services/axivow/assessments';
import AstExplorer, {
  astLanguageLabel,
  inferAstLanguage,
  isSupportedAstLanguage,
} from './ast-explorer';
import { severityLabels } from './presentation';
import styles from './style.module.less';

/** 后端上限之外的防御性裁剪：超出后只展示前 N 个节点/边。 */
export const MAX_STRUCTURE_NODES = 400;
export const MAX_STRUCTURE_EDGES = 800;

const NODE_WIDTH = 196;
const NODE_HEIGHT = 62;
const NARROW_WIDTH = 680;

export const structureNodeKindLabels: Record<string, string> = {
  skill: 'Skill',
  get script() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.structureNode.script',
      defaultMessage: '脚本',
    });
  },
  get file() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.structureNode.file',
      defaultMessage: '文件',
    });
  },
  get finding() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.structureNode.finding',
      defaultMessage: '风险',
    });
  },
};

export const structureEdgeKindLabels: Record<string, string> = {
  get reference() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.structureEdge.reference',
      defaultMessage: '引用',
    });
  },
  get finding() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.structureEdge.finding',
      defaultMessage: '风险关联',
    });
  },
};

const NODE_TONES: Record<string, string> = {
  skill: '#3158d9',
  script: '#7a5af8',
  file: '#6172f3',
  finding: '#f04438',
};

const SEVERITY_TONES: Record<string, string> = {
  critical: '#b42318',
  high: '#f04438',
  medium: '#f79009',
  low: '#2e90fa',
  info: '#98a2b3',
};

const EDGE_TONES: Record<string, string> = {
  reference: '#b6bdc7',
  finding: '#f04438',
};

export function structureNodeKindLabel(kind: string) {
  return (
    structureNodeKindLabels[kind] ??
    kind ??
    getIntl().formatMessage({
      id: 'pages.skills.detail.unknown',
      defaultMessage: '未知',
    })
  );
}

export function structureEdgeKindLabel(kind: string) {
  return (
    structureEdgeKindLabels[kind] ??
    (kind ||
      getIntl().formatMessage({
        id: 'pages.skills.detail.structureEdge.fallback',
        defaultMessage: '关系',
      }))
  );
}

/** 按节点类型着色；finding 按严重度取红/橙，未知类型使用中性灰。 */
export function structureNodeTone(node: { kind: string; severity?: string }) {
  if (node.kind === 'finding') {
    return SEVERITY_TONES[node.severity ?? ''] ?? NODE_TONES.finding;
  }
  return NODE_TONES[node.kind] ?? '#98a2b3';
}

export type StructureNode = {
  id: string;
  /** skill | script | file | finding |
   * 后端扩展的类型保留原文，前端按未知值降级展示。 */
  kind: string;
  label: string;
  file: string;
  line?: number;
  language: string;
  severity: string;
  findingId?: string;
};

export type StructureEdge = {
  source: string;
  target: string;
  kind: string;
};

export type NormalizedStructure = {
  nodes: StructureNode[];
  edges: StructureEdge[];
  contentHash: string;
  truncated: boolean;
  /** 被忽略的重复/无效/超限节点与边数量。 */
  trimmed: number;
};

function positiveInteger(value: unknown) {
  return typeof value === 'number' && Number.isFinite(value) && value > 0
    ? Math.trunc(value)
    : undefined;
}

/**
 * 归一化结构图响应：丢弃无效节点与悬空边、去重并按上限裁剪。
 * 后端已按上限处理，前端仍做防御，避免异常数据拖垮画布。
 */
export function normalizeStructure(
  data?: SkillStructure | null,
): NormalizedStructure {
  const rawNodes = Array.isArray(data?.nodes) ? data.nodes : [];
  const seen = new Set<string>();
  const nodes: StructureNode[] = [];
  for (const raw of rawNodes) {
    if (nodes.length >= MAX_STRUCTURE_NODES) break;
    if (!raw || typeof raw.id !== 'string' || raw.id === '') continue;
    if (seen.has(raw.id)) continue;
    seen.add(raw.id);
    const kind =
      typeof raw.kind === 'string' && raw.kind ? raw.kind : 'unknown';
    const rawLabel = typeof raw.label === 'string' ? raw.label.trim() : '';
    nodes.push({
      id: raw.id,
      kind,
      label: rawLabel || `${structureNodeKindLabel(kind)} ${raw.id}`,
      file: typeof raw.file === 'string' ? raw.file : '',
      line: positiveInteger(raw.line),
      language: typeof raw.language === 'string' ? raw.language : '',
      severity: typeof raw.severity === 'string' ? raw.severity : '',
      findingId:
        typeof raw.finding_id === 'string' && raw.finding_id
          ? raw.finding_id
          : undefined,
    });
  }
  const trimmedNodes = rawNodes.length - nodes.length;

  const rawEdges = Array.isArray(data?.edges) ? data.edges : [];
  const edgeSeen = new Set<string>();
  const edges: StructureEdge[] = [];
  let trimmedEdges = 0;
  for (const raw of rawEdges) {
    if (edges.length >= MAX_STRUCTURE_EDGES) {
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
    const kind =
      typeof raw.kind === 'string' && raw.kind ? raw.kind : 'reference';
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
    contentHash:
      typeof data?.content_hash === 'string' ? data.content_hash : '',
    truncated: Boolean(data?.truncated) || trimmed > 0,
    trimmed,
  };
}

/** dagre 分层布局；布局失败时退化为单行排列，保证仍可渲染。 */
export function layoutStructureNodes(
  nodes: StructureNode[],
  edges: StructureEdge[],
): Map<string, { x: number; y: number }> {
  const positions = new Map<string, { x: number; y: number }>();
  if (nodes.length === 0) return positions;
  try {
    const graph = new dagre.graphlib.Graph();
    graph.setGraph({
      rankdir: 'LR',
      nodesep: 24,
      ranksep: 64,
      marginx: 16,
      marginy: 16,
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

type StructureStatus = 'loading' | 'ready' | 'empty' | 'notfound' | 'error';

export type StructureFlowNodeData = {
  kind: string;
  label: string;
  file: string;
  line?: number;
  language: string;
  severity: string;
  tone: string;
  hint: string;
};

type StructureFlowNode = Node<StructureFlowNodeData, 'structureNode'>;

/** 语言字段缺失时按文件扩展名兜底，避免可分析的文件被误判为不支持。 */
function nodeAstLanguage(node: StructureNode) {
  return node.language || inferAstLanguage(node.file);
}

function nodeHint(node: StructureNode) {
  const intl = getIntl();
  if (node.kind === 'finding')
    return intl.formatMessage({
      id: 'pages.skills.detail.nodeHint.openFinding',
      defaultMessage: '点击打开风险详情',
    });
  if (node.kind === 'script' || node.kind === 'file') {
    const language = nodeAstLanguage(node);
    if (isSupportedAstLanguage(language))
      return intl.formatMessage({
        id: 'pages.skills.detail.nodeHint.browseAst',
        defaultMessage: '点击浏览 AST',
      });
    return language
      ? intl.formatMessage(
          {
            id: 'pages.skills.detail.nodeHint.astUnsupported',
            defaultMessage: '{language} 暂不支持 AST',
          },
          { language: astLanguageLabel(language) },
        )
      : intl.formatMessage({
          id: 'pages.skills.detail.nodeHint.noLanguage',
          defaultMessage: '没有可用的语言信息',
        });
  }
  return '';
}

function StructureNodeCard({ data, selected }: NodeProps<StructureFlowNode>) {
  const intl = useIntl();
  const severity = data.severity
    ? (severityLabels[data.severity] ?? data.severity)
    : '';
  const tooltip = (
    <div className={styles.traceTooltip}>
      <div className={styles.traceTooltipLabel}>{data.label}</div>
      <div>
        {structureNodeKindLabel(data.kind)}
        {severity ? ` · ${severity}` : ''}
        {data.language ? ` · ${astLanguageLabel(data.language)}` : ''}
      </div>
      <div className={styles.traceTooltipPath}>
        {data.file ||
          intl.formatMessage({
            id: 'pages.skills.detail.unknownFile',
            defaultMessage: '未知文件',
          })}
        {data.line ? `:${data.line}` : ''}
      </div>
      {data.hint && <div>{data.hint}</div>}
    </div>
  );
  return (
    <Tooltip title={tooltip} mouseEnterDelay={0.2}>
      <div
        className={`${styles.traceFlowNode}${
          selected ? ` ${styles.traceFlowNodeSelected}` : ''
        }`}
        style={{ borderLeftColor: data.tone }}
      >
        <Handle type="target" position={Position.Left} isConnectable={false} />
        <div className={styles.traceFlowNodeHead}>
          <span
            className={styles.traceFlowNodeKind}
            style={{ color: data.tone }}
          >
            {structureNodeKindLabel(data.kind)}
          </span>
          {severity && (
            <span
              className={styles.traceFlowNodeSeverity}
              style={{ color: data.tone, borderColor: data.tone }}
            >
              {severity}
            </span>
          )}
          {data.kind === 'skill' && (
            <span className={styles.traceFlowNodeCurrent}>
              {intl.formatMessage({
                id: 'pages.skills.detail.root',
                defaultMessage: '根',
              })}
            </span>
          )}
        </div>
        <div className={styles.traceFlowNodeLabel}>{data.label}</div>
        <div className={styles.traceFlowNodeMeta}>
          {data.file
            ? `${data.file}${data.line ? `:${data.line}` : ''}`
            : data.hint || '—'}
        </div>
        <Handle type="source" position={Position.Right} isConnectable={false} />
      </div>
    </Tooltip>
  );
}

const structureNodeTypes = {
  structureNode: StructureNodeCard,
} satisfies NodeTypes;

function FitOnStructureChange({
  signature,
  nodeCount,
}: {
  signature: string;
  nodeCount: number;
}) {
  const flow = useReactFlow();
  useEffect(() => {
    const timer = window.setTimeout(() => {
      const root = flow
        .getNodes()
        .find((node) => (node.data as { kind?: string })?.kind === 'skill');
      // 大图保持可读缩放并聚焦根节点，避免整图缩到看不清；小图直接适配画布。
      if (nodeCount > 12 && root) {
        void flow.setCenter(
          root.position.x + NODE_WIDTH / 2,
          root.position.y + NODE_HEIGHT / 2,
          { zoom: 0.7, duration: 200 },
        );
        return;
      }
      void flow.fitView({ padding: 0.08, minZoom: 0.7 });
    }, 80);
    return () => window.clearTimeout(timer);
  }, [flow, signature, nodeCount]);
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

export type StructureViewProps = {
  assessmentId: string;
  /** 当前任务内容哈希，用于提示结构数据版本不一致。 */
  contentHash?: string;
  /** finding 节点点击：由详情页切换到风险页签并打开对应风险抽屉。 */
  onOpenFinding: (node: StructureNode) => void;
};

/**
 * Skill 结构图：Skill → 脚本/文件 → 风险的引用/关联图。
 * 结构数据独立加载，失败、404 或空数据只影响本页签。
 */
export default function StructureView({
  assessmentId,
  contentHash,
  onOpenFinding,
}: StructureViewProps) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const rootRef = useRef<HTMLDivElement>(null);
  const narrow = useNarrowWidth(rootRef);
  const [structure, setStructure] = useState<NormalizedStructure>();
  const [status, setStatus] = useState<StructureStatus>('loading');
  const [error, setError] = useState('');
  const [reload, setReload] = useState(0);
  const [flow, setFlow] = useState<ReactFlowInstance<StructureFlowNode>>();
  const [selectedId, setSelectedId] = useState<string>();
  const [notice, setNotice] = useState('');
  const [listOpen, setListOpen] = useState(false);
  const [astTarget, setAstTarget] = useState<{
    file: string;
    language: string;
    line?: number;
  }>();

  useEffect(() => {
    if (!assessmentId) return;
    let active = true;
    setStructure(undefined);
    setError('');
    setStatus('loading');
    setSelectedId(undefined);
    setNotice('');
    getSkillStructure(assessmentId)
      .then((raw) => {
        if (!active) return;
        const normalized = normalizeStructure(raw);
        setStructure(normalized);
        setStatus(normalized.nodes.length > 0 ? 'ready' : 'empty');
      })
      .catch((reason: unknown) => {
        if (!active) return;
        setStructure(undefined);
        if (isHttpNotFound(reason)) {
          setStatus('notfound');
          return;
        }
        setError(
          reason instanceof Error
            ? reason.message
            : getIntl().formatMessage({
                id: 'pages.skills.detail.structureLoadFailed',
                defaultMessage: '结构图加载失败',
              }),
        );
        setStatus('error');
      });
    return () => {
      active = false;
    };
  }, [assessmentId, reload]);

  useEffect(() => {
    if (narrow) setListOpen(true);
  }, [narrow]);

  const nodes = structure?.nodes ?? [];
  const edges = structure?.edges ?? [];
  const nodeById = useMemo(
    () => new Map(nodes.map((node) => [node.id, node])),
    [nodes],
  );
  const positions = useMemo(
    () => layoutStructureNodes(nodes, edges),
    [nodes, edges],
  );

  const flowNodes = useMemo<StructureFlowNode[]>(
    () =>
      nodes.map((node) => ({
        id: node.id,
        type: 'structureNode',
        position: positions.get(node.id) ?? { x: 0, y: 0 },
        data: {
          kind: node.kind,
          label: node.label,
          file: node.file,
          line: node.line,
          language: nodeAstLanguage(node),
          severity: node.severity,
          tone: structureNodeTone(node),
          hint: nodeHint(node),
        },
        selected: node.id === selectedId,
        draggable: false,
      })),
    [nodes, positions, selectedId],
  );

  const flowEdges = useMemo<Edge[]>(
    () =>
      edges.map((edge, index) => {
        const tone = EDGE_TONES[edge.kind] ?? '#b6bdc7';
        return {
          id: `structure-edge-${index}-${edge.source}-${edge.target}`,
          source: edge.source,
          target: edge.target,
          type: 'smoothstep',
          label: structureEdgeKindLabel(edge.kind),
          labelShowBg: true,
          labelBgPadding: [4, 2] as [number, number],
          labelBgBorderRadius: 4,
          labelStyle: { fontSize: 10, fill: token.colorTextSecondary },
          labelBgStyle: {
            fill: 'var(--ant-color-bg-container, #fff)',
            fillOpacity: 0.92,
          },
          markerEnd: {
            type: MarkerType.ArrowClosed,
            width: 14,
            height: 14,
            color: tone,
          },
          style: {
            stroke: tone,
            strokeWidth: 1.2,
            strokeDasharray: edge.kind === 'finding' ? '5 3' : undefined,
          },
        } satisfies Edge;
      }),
    [edges, token],
  );

  const handleSelect = (id?: string) => {
    const node = id ? nodeById.get(id) : undefined;
    if (!node) return;
    setSelectedId(node.id);
    if (node.kind === 'finding') {
      setNotice(
        intl.formatMessage({
          id: 'pages.skills.detail.findingOpened',
          defaultMessage: '已打开风险详情',
        }),
      );
      onOpenFinding(node);
      return;
    }
    if (node.kind === 'script' || node.kind === 'file') {
      const nodeLanguage = nodeAstLanguage(node);
      if (isSupportedAstLanguage(nodeLanguage)) {
        setNotice(
          intl.formatMessage(
            {
              id: 'pages.skills.detail.browsingAst',
              defaultMessage: '正在浏览 {file} 的 AST',
            },
            { file: node.file || node.label },
          ),
        );
        setAstTarget({
          file: node.file || node.label,
          language: nodeLanguage,
          line: node.line,
        });
        return;
      }
      setNotice(
        nodeLanguage
          ? intl.formatMessage(
              {
                id: 'pages.skills.detail.astUnsupportedForFile',
                defaultMessage:
                  '{file} 为 {language}，暂不支持 AST 浏览',
              },
              {
                file: node.file || node.label,
                language: astLanguageLabel(nodeLanguage),
              },
            )
          : intl.formatMessage(
              {
                id: 'pages.skills.detail.astNoLanguageForFile',
                defaultMessage:
                  '{file} 没有可用的语言信息，无法浏览 AST',
              },
              { file: node.file || node.label },
            ),
      );
      return;
    }
    setNotice(
      intl.formatMessage(
        {
          id: 'pages.skills.detail.nodeSelected',
          defaultMessage: '已选中 {kind}节点 {label}',
        },
        { kind: structureNodeKindLabel(node.kind), label: node.label },
      ),
    );
  };

  const hashMismatch = Boolean(
    structure?.contentHash &&
      contentHash &&
      structure.contentHash !== contentHash,
  );
  const nodeLabel = (id: string) => nodeById.get(id)?.label ?? id;

  return (
    <div className={styles.structView} ref={rootRef}>
      <div className={styles.structToolbar}>
        <div className={styles.structToolbarMeta}>
          <span>
            {intl.formatMessage({
              id: 'pages.skills.detail.structureTitle',
              defaultMessage: '结构图',
            })}
          </span>
          {structure && (
            <span>
              {intl.formatMessage(
                {
                  id: 'pages.skills.detail.nodeEdgeCount',
                  defaultMessage: '{nodes} 个节点 · {edges} 条边',
                },
                { nodes: nodes.length, edges: edges.length },
              )}
            </span>
          )}
          {structure?.truncated && (
            <Tag color="default">
              {intl.formatMessage({
                id: 'pages.skills.detail.truncated',
                defaultMessage: '已截断',
              })}
            </Tag>
          )}
        </div>
        <div className={styles.structToolbarActions}>
          <Button
            size="small"
            disabled={!flow}
            onClick={() =>
              void flow?.fitView({ padding: 0.08, minZoom: 0.1, duration: 300 })
            }
          >
            {intl.formatMessage({
              id: 'pages.skills.detail.fitView',
              defaultMessage: '全览',
            })}
          </Button>
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={status === 'loading'}
            onClick={() => setReload((value) => value + 1)}
          >
            {intl.formatMessage({
              id: 'pages.skills.detail.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
        </div>
      </div>

      {hashMismatch && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.skills.detail.structureHashMismatchTitle',
            defaultMessage: '结构数据与当前任务内容版本不一致',
          })}
          description={intl.formatMessage({
            id: 'pages.skills.detail.structureHashMismatchDescription',
            defaultMessage:
              '结构图基于其他内容版本生成，可能与当前风险发现不对应；请重新检测后再查看。',
          })}
        />
      )}

      {status === 'loading' ? (
        <Skeleton active paragraph={{ rows: 5 }} />
      ) : status === 'error' ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.skills.detail.structureLoadFailed',
            defaultMessage: '结构图加载失败',
          })}
          description={error}
          action={
            <Button
              size="small"
              onClick={() => setReload((value) => value + 1)}
            >
              {intl.formatMessage({
                id: 'pages.skills.detail.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : status === 'notfound' ? (
        <Typography.Paragraph type="secondary">
          {intl.formatMessage({
            id: 'pages.skills.detail.structureNotFound',
            defaultMessage:
              '暂无可展示的结构数据。该任务尚未生成引用结构，不影响报告与风险发现。',
          })}
        </Typography.Paragraph>
      ) : status === 'empty' ? (
        <Typography.Paragraph type="secondary">
          {intl.formatMessage({
            id: 'pages.skills.detail.structureEmpty',
            defaultMessage:
              '暂无可展示的结构数据。服务端返回的结构图为空，不影响报告与风险发现。',
          })}
        </Typography.Paragraph>
      ) : status === 'ready' && structure ? (
        <>
          <ul
            className={styles.traceLegend}
            aria-label={intl.formatMessage({
              id: 'pages.skills.detail.structureNodeLegendAria',
              defaultMessage: '结构图节点类型图例',
            })}
          >
            {Object.entries(structureNodeKindLabels).map(([kind, label]) => (
              <li key={kind} className={styles.traceLegendItem}>
                <span
                  className={styles.traceLegendDot}
                  style={{
                    background: structureNodeTone({
                      kind,
                      severity: kind === 'finding' ? 'high' : undefined,
                    }),
                  }}
                />
                {label}
              </li>
            ))}
          </ul>
          <ul
            className={styles.structLegendLines}
            aria-label={intl.formatMessage({
              id: 'pages.skills.detail.structureEdgeLegendAria',
              defaultMessage: '结构图边类型图例',
            })}
          >
            {Object.entries(structureEdgeKindLabels).map(([kind, label]) => (
              <li key={kind} className={styles.traceLegendItem}>
                <span
                  className={`${styles.structLegendLine}${
                    kind === 'finding' ? ` ${styles.structLegendLineRisk}` : ''
                  }`}
                />
                {label}
              </li>
            ))}
          </ul>

          {structure.truncated && (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'pages.skills.detail.structureTruncatedTitle',
                defaultMessage: '结构图已截断，仅展示部分节点与边',
              })}
              description={
                structure.trimmed > 0
                  ? intl.formatMessage(
                      {
                        id: 'pages.skills.detail.structureTrimmed',
                        defaultMessage:
                          '已忽略 {count} 个重复、无效或超出展示上限的节点/边。',
                      },
                      { count: structure.trimmed },
                    )
                  : intl.formatMessage({
                      id: 'pages.skills.detail.structureTruncatedByServer',
                      defaultMessage: '服务端标记结构图不完整。',
                    })
              }
            />
          )}

          {narrow ? (
            <p className={styles.sectionHint}>
              {intl.formatMessage({
                id: 'pages.skills.detail.narrowStructure',
                defaultMessage: '当前宽度较窄，已降级为节点与边列表。',
              })}
            </p>
          ) : (
            <div className={styles.structFlow}>
              <ReactFlow
                key={`${nodes.length}:${edges.length}`}
                nodes={flowNodes}
                edges={flowEdges}
                nodeTypes={structureNodeTypes}
                nodesDraggable={false}
                nodesConnectable={false}
                onNodeClick={(_, node) => handleSelect(node.id)}
                onPaneClick={() => setSelectedId(undefined)}
                onInit={(instance) => setFlow(instance)}
                fitView
                fitViewOptions={{ padding: 0.08, minZoom: 0.7 }}
                minZoom={0.1}
                maxZoom={1.6}
                proOptions={{ hideAttribution: true }}
              >
                <Background gap={18} size={1} />
                <Controls showInteractive={false} />
                <FitOnStructureChange
                  signature={`${nodes.length}:${edges.length}`}
                  nodeCount={nodes.length}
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
                label: intl.formatMessage(
                  {
                    id: 'pages.skills.detail.structureListLabel',
                    defaultMessage:
                      '节点与边列表（{nodes} 个节点 · {edges} 条边）',
                  },
                  { nodes: nodes.length, edges: edges.length },
                ),
                children: (
                  <div className={styles.traceList}>
                    <h4>
                      {intl.formatMessage({
                        id: 'pages.skills.detail.nodes',
                        defaultMessage: '节点',
                      })}
                    </h4>
                    <ul>
                      {nodes.map((node) => (
                        <li key={node.id}>
                          <button
                            type="button"
                            className={`${styles.traceListRow}${
                              node.id === selectedId
                                ? ` ${styles.traceListRowSelected}`
                                : ''
                            }`}
                            onClick={() => handleSelect(node.id)}
                            aria-label={`${structureNodeKindLabel(node.kind)} ${node.label}${
                              node.file
                                ? `，${node.file}${node.line ? `:${node.line}` : ''}`
                                : ''
                            }`}
                          >
                            <span
                              className={styles.traceLegendDot}
                              style={{ background: structureNodeTone(node) }}
                            />
                            <span className={styles.traceListKind}>
                              {structureNodeKindLabel(node.kind)}
                            </span>
                            <span className={styles.traceListLabel}>
                              {node.label}
                            </span>
                            <span className={styles.traceListPath}>
                              {node.file
                                ? `${node.file}${node.line ? `:${node.line}` : ''}`
                                : node.severity
                                  ? (severityLabels[node.severity] ??
                                    node.severity)
                                  : '—'}
                            </span>
                          </button>
                        </li>
                      ))}
                    </ul>
                    <h4>
                      {intl.formatMessage({
                        id: 'pages.skills.detail.edges',
                        defaultMessage: '边',
                      })}
                    </h4>
                    {edges.length ? (
                      <ul>
                        {edges.map((edge) => (
                          <li
                            key={`${edge.source}-${edge.target}-${edge.kind}`}
                            className={styles.traceListEdge}
                          >
                            <span className={styles.traceListLabel}>
                              {nodeLabel(edge.source)}
                            </span>
                            <span className={styles.traceListKind}>
                              {structureEdgeKindLabel(edge.kind)}
                            </span>
                            <span className={styles.traceListLabel}>
                              {nodeLabel(edge.target)}
                            </span>
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <p className={styles.sectionHint}>
                        {intl.formatMessage({
                          id: 'pages.skills.detail.noReferences',
                          defaultMessage: '没有可展示的引用或风险关联。',
                        })}
                      </p>
                    )}
                  </div>
                ),
              },
            ]}
          />

          <p className={styles.structHint}>
            {intl.formatMessage({
              id: 'pages.skills.detail.structureHint',
              defaultMessage:
                '点击风险节点跳转到风险发现；点击脚本/文件节点浏览支持的 AST；图例中的颜色与边样式对应节点类型和关联方式。',
            })}
          </p>
        </>
      ) : null}

      <AstExplorer
        open={Boolean(astTarget)}
        assessmentId={assessmentId}
        file={astTarget?.file ?? ''}
        language={astTarget?.language}
        focusLine={astTarget?.line}
        contentHash={contentHash}
        onClose={() => setAstTarget(undefined)}
      />
    </div>
  );
}
