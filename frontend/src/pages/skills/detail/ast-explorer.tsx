import '@xyflow/react/dist/style.css';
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
  useReactFlow,
} from '@xyflow/react';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Collapse,
  Drawer,
  Skeleton,
  Tag,
  Tooltip,
  Tree,
  type TreeDataNode,
  Typography,
  theme,
} from 'antd';
import { type RefObject, useEffect, useMemo, useRef, useState } from 'react';
import {
  getSkillAst,
  isHttpNotFound,
  type SkillAst,
} from '@/services/axivow/assessments';
import styles from './style.module.less';

/** 后端上限之外的防御性裁剪：超出后只展示前 N 个节点/边。 */
export const MAX_AST_NODES = 120;
export const MAX_AST_EDGES = 240;
/** 围绕 focus 节点展开的层数；后端仍会做自己的上限裁剪。 */
export const AST_DEPTH = 2;

const NODE_WIDTH = 208;
const NODE_HEIGHT = 58;
const NARROW_WIDTH = 520;

export const astLanguageLabels: Record<string, string> = {
  python: 'Python',
  javascript: 'JavaScript',
  typescript: 'TypeScript',
  tsx: 'TSX',
};

export const astNodeKindLabels: Record<string, string> = {
  get function() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astNode.function',
      defaultMessage: '函数',
    });
  },
  get call() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astNode.call',
      defaultMessage: '调用',
    });
  },
  get assignment() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astNode.assignment',
      defaultMessage: '赋值',
    });
  },
  get import() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astNode.import',
      defaultMessage: '导入',
    });
  },
  get argument() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astNode.argument',
      defaultMessage: '参数',
    });
  },
  get expression() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astNode.expression',
      defaultMessage: '表达式',
    });
  },
};

export const astEdgeKindLabels: Record<string, string> = {
  get child() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astEdge.child',
      defaultMessage: '包含',
    });
  },
  get call() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astEdge.call',
      defaultMessage: '调用',
    });
  },
  get import() {
    return getIntl().formatMessage({
      id: 'pages.skills.detail.astEdge.import',
      defaultMessage: '导入',
    });
  },
};

const NODE_TONES: Record<string, string> = {
  function: '#7a5af8',
  call: '#0891b2',
  assignment: '#98a2b3',
  import: '#6172f3',
  argument: '#2e90fa',
  expression: '#667085',
};

const EDGE_TONES: Record<string, string> = {
  child: '#b6bdc7',
  call: '#0891b2',
  import: '#6172f3',
};

export function astNodeKindLabel(kind: string) {
  return (
    astNodeKindLabels[kind] ??
    kind ??
    getIntl().formatMessage({
      id: 'pages.skills.detail.unknown',
      defaultMessage: '未知',
    })
  );
}

export function astEdgeKindLabel(kind: string) {
  return (
    astEdgeKindLabels[kind] ??
    (kind ||
      getIntl().formatMessage({
        id: 'pages.skills.detail.astEdge.fallback',
        defaultMessage: '关系',
      }))
  );
}

export function astLanguageLabel(language?: string) {
  if (!language)
    return getIntl().formatMessage({
      id: 'pages.skills.detail.unknownLanguage',
      defaultMessage: '未知语言',
    });
  return astLanguageLabels[language.toLowerCase()] ?? language;
}

/** 后端 AST 目前覆盖 python/javascript/typescript/tsx 四种语法。 */
export function isSupportedAstLanguage(language?: string) {
  if (typeof language !== 'string' || language === '') return false;
  return language.toLowerCase() in astLanguageLabels;
}

/** 结构图未给出语言时，按扩展名推断 AST 是否可用（与后端检测规则一致）。 */
export function inferAstLanguage(file?: string) {
  const name = (file ?? '').split('/').pop() ?? '';
  const index = name.lastIndexOf('.');
  if (index < 0) return '';
  const extension = name.slice(index + 1).toLowerCase();
  return (
    {
      py: 'python',
      js: 'javascript',
      mjs: 'javascript',
      cjs: 'javascript',
      ts: 'typescript',
      tsx: 'tsx',
    }[extension] ?? ''
  );
}

export function astNodeTone(kind: string) {
  return NODE_TONES[kind] ?? '#98a2b3';
}

export type AstNode = {
  id: string;
  kind: string;
  label: string;
  line?: number;
  column?: number;
};

export type AstEdge = {
  source: string;
  target: string;
  kind: string;
};

export type NormalizedAst = {
  nodes: AstNode[];
  edges: AstEdge[];
  language: string;
  contentHash: string;
  focusNodeId?: string;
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
 * 归一化后端响应：丢弃无效节点与悬空边、去重并按上限裁剪。
 * 后端已按上限处理，前端仍做防御，避免异常数据拖垮画布。
 */
export function normalizeAst(ast?: SkillAst | null): NormalizedAst {
  const rawNodes = Array.isArray(ast?.nodes) ? ast.nodes : [];
  const seen = new Set<string>();
  const nodes: AstNode[] = [];
  for (const raw of rawNodes) {
    if (nodes.length >= MAX_AST_NODES) break;
    if (!raw || typeof raw.id !== 'string' || raw.id === '') continue;
    if (seen.has(raw.id)) continue;
    seen.add(raw.id);
    const kind =
      typeof raw.kind === 'string' && raw.kind ? raw.kind : 'unknown';
    const line = positiveInteger(raw.line);
    const rawLabel = typeof raw.label === 'string' ? raw.label.trim() : '';
    nodes.push({
      id: raw.id,
      kind,
      label:
        rawLabel ||
        (line
          ? getIntl().formatMessage(
              {
                id: 'pages.skills.detail.astNodeWithLine',
                defaultMessage: '{kind} · 第 {line} 行',
              },
              { kind: astNodeKindLabel(kind), line },
            )
          : astNodeKindLabel(kind)),
      line,
      column: positiveInteger(raw.column),
    });
  }
  const trimmedNodes = rawNodes.length - nodes.length;

  const rawEdges = Array.isArray(ast?.edges) ? ast.edges : [];
  const edgeSeen = new Set<string>();
  const edges: AstEdge[] = [];
  let trimmedEdges = 0;
  for (const raw of rawEdges) {
    if (edges.length >= MAX_AST_EDGES) {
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
    const kind = typeof raw.kind === 'string' && raw.kind ? raw.kind : 'child';
    const key = `${raw.source}|${raw.target}|${kind}`;
    if (edgeSeen.has(key)) {
      trimmedEdges += 1;
      continue;
    }
    edgeSeen.add(key);
    edges.push({ source: raw.source, target: raw.target, kind });
  }

  const focusNodeId =
    typeof ast?.focus_node_id === 'string' && seen.has(ast.focus_node_id)
      ? ast.focus_node_id
      : undefined;
  const trimmed = trimmedNodes + trimmedEdges;
  return {
    nodes,
    edges,
    language:
      typeof ast?.language === 'string' && ast.language ? ast.language : '',
    contentHash: typeof ast?.content_hash === 'string' ? ast.content_hash : '',
    focusNodeId,
    truncated: Boolean(ast?.truncated) || trimmed > 0,
    trimmed,
  };
}

/**
 * 由 child 边推导父子关系；只保留第一父节点并拒绝形成环。
 * call/import 是引用关系，不构成树层级。
 */
export function astParentMap(
  nodes: AstNode[],
  edges: AstEdge[],
): Map<string, string> {
  const ids = new Set(nodes.map((node) => node.id));
  const parents = new Map<string, string>();
  for (const edge of edges) {
    if (edge.kind !== 'child') continue;
    if (!ids.has(edge.source) || !ids.has(edge.target)) continue;
    if (edge.source === edge.target) continue;
    if (parents.has(edge.target)) continue;
    let cursor: string | undefined = edge.source;
    let cyclic = false;
    while (cursor) {
      if (cursor === edge.target) {
        cyclic = true;
        break;
      }
      cursor = parents.get(cursor);
    }
    if (cyclic) continue;
    parents.set(edge.target, edge.source);
  }
  return parents;
}

/** 返回从根到该节点的祖先 key（不含节点自身），用于自动展开。 */
export function astAncestorKeys(
  nodes: AstNode[],
  edges: AstEdge[],
  id?: string,
): string[] {
  if (!id) return [];
  const parents = astParentMap(nodes, edges);
  const keys: string[] = [];
  let cursor = parents.get(id);
  while (cursor) {
    keys.push(cursor);
    cursor = parents.get(cursor);
  }
  return keys.reverse();
}

export type AstTreeItem = {
  key: string;
  kind: string;
  label: string;
  line?: number;
  column?: number;
  children: AstTreeItem[];
};

function sortedChildren(nodes: AstNode[]) {
  return [...nodes].sort(
    (left, right) =>
      (left.line ?? Number.MAX_SAFE_INTEGER) -
        (right.line ?? Number.MAX_SAFE_INTEGER) ||
      left.id.localeCompare(right.id),
  );
}

export function buildTreeWithParents(
  nodes: AstNode[],
  parents: Map<string, string>,
): AstTreeItem[] {
  const children = new Map<string, AstNode[]>();
  const roots: AstNode[] = [];
  for (const node of nodes) {
    const parent = parents.get(node.id);
    if (parent && nodes.some((candidate) => candidate.id === parent)) {
      const list = children.get(parent);
      if (list) list.push(node);
      else children.set(parent, [node]);
    } else {
      roots.push(node);
    }
  }
  const build = (node: AstNode, path: Set<string>): AstTreeItem => {
    const seen = new Set(path);
    seen.add(node.id);
    const items = sortedChildren(children.get(node.id) ?? []).filter(
      (child) => !seen.has(child.id),
    );
    return {
      key: node.id,
      kind: node.kind,
      label: node.label,
      line: node.line,
      column: node.column,
      children: items.map((child) => build(child, seen)),
    };
  };
  return sortedChildren(roots).map((node) => build(node, new Set()));
}

/** 由归一化后的节点/边构建树；没有 child 边时退化为平铺节点列表。 */
export function buildAstTreeFromGraph(
  nodes: AstNode[],
  edges: AstEdge[],
): AstTreeItem[] {
  return buildTreeWithParents(nodes, astParentMap(nodes, edges));
}

/** dagre 分层布局；布局失败时退化为单行排列，保证仍可渲染。 */
export function layoutAstNodes(
  nodes: AstNode[],
  edges: AstEdge[],
): Map<string, { x: number; y: number }> {
  const positions = new Map<string, { x: number; y: number }>();
  if (nodes.length === 0) return positions;
  try {
    const graph = new dagre.graphlib.Graph();
    graph.setGraph({
      rankdir: 'TB',
      nodesep: 20,
      ranksep: 46,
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

export type AstErrorKind = 'unsupported' | 'notfound' | 'error';

function errorPayload(error: unknown) {
  const response = (
    error as { response?: { status?: number; data?: unknown } } | undefined
  )?.response;
  const data = response?.data;
  const record =
    data && typeof data === 'object' ? (data as Record<string, unknown>) : {};
  return {
    status: response?.status,
    code: typeof record.code === 'string' ? record.code : '',
    message: typeof record.message === 'string' ? record.message : '',
  };
}

/** 区分语言不支持、文件不存在与普通失败，分别给出不同的降级提示。 */
export function astErrorKind(error: unknown): AstErrorKind {
  if (isHttpNotFound(error)) return 'notfound';
  const { code, message } = errorPayload(error);
  if (
    /unsupported/i.test(code) ||
    message.includes('不支持') ||
    /unsupported/i.test(message)
  ) {
    return 'unsupported';
  }
  return 'error';
}

function astErrorMessage(error: unknown) {
  const { message } = errorPayload(error);
  if (message) return message;
  if (error instanceof Error && error.message) return error.message;
  return getIntl().formatMessage({
    id: 'pages.skills.detail.astLoadFailed',
    defaultMessage: 'AST 数据加载失败',
  });
}

type AstStatus =
  | 'idle'
  | 'loading'
  | 'ready'
  | 'empty'
  | 'unsupported'
  | 'notfound'
  | 'error';

export type AstFlowNodeData = {
  kind: string;
  label: string;
  line?: number;
  column?: number;
  tone: string;
  isFocus: boolean;
};

type AstFlowNode = Node<AstFlowNodeData, 'astNode'>;

function locationLabel(line?: number, column?: number) {
  if (!line && !column)
    return getIntl().formatMessage({
      id: 'pages.skills.detail.locationUnknown',
      defaultMessage: '位置未知',
    });
  const intl = getIntl();
  const linePart = line
    ? intl.formatMessage(
        { id: 'pages.skills.detail.lineN', defaultMessage: '第 {line} 行' },
        { line },
      )
    : '';
  const columnPart = column
    ? intl.formatMessage(
        {
          id: 'pages.skills.detail.columnN',
          defaultMessage: '第 {column} 列',
        },
        { column },
      )
    : '';
  return `${linePart}${line && column ? ' · ' : ''}${columnPart}`;
}

function AstNodeCard({ data, selected }: NodeProps<AstFlowNode>) {
  const intl = useIntl();
  const tooltip = (
    <div className={styles.traceTooltip}>
      <div className={styles.traceTooltipLabel}>{data.label}</div>
      <div>
        {astNodeKindLabel(data.kind)}
        {data.isFocus
          ? intl.formatMessage({
              id: 'pages.skills.detail.aroundFocusNode',
              defaultMessage: ' · 围绕该节点展开',
            })
          : ''}
      </div>
      <div className={styles.traceTooltipPath}>
        {locationLabel(data.line, data.column)}
      </div>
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
        <Handle type="target" position={Position.Top} isConnectable={false} />
        <div className={styles.traceFlowNodeHead}>
          <span
            className={styles.traceFlowNodeKind}
            style={{ color: data.tone }}
          >
            {astNodeKindLabel(data.kind)}
          </span>
          {data.isFocus && (
            <span className={styles.traceFlowNodeCurrent}>
              {intl.formatMessage({
                id: 'pages.skills.detail.focus',
                defaultMessage: '焦点',
              })}
            </span>
          )}
        </div>
        <div className={styles.traceFlowNodeLabel}>{data.label}</div>
        <div className={styles.traceFlowNodeMeta}>
          {data.line ? `L${data.line}` : '—'}
          {data.column ? `:${data.column}` : ''}
        </div>
        <Handle
          type="source"
          position={Position.Bottom}
          isConnectable={false}
        />
      </div>
    </Tooltip>
  );
}

const astNodeTypes = {
  astNode: AstNodeCard,
} satisfies NodeTypes;

function FitOnAstChange({ signature }: { signature: string }) {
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

function toTreeData(items: AstTreeItem[]): TreeDataNode[] {
  return items.map((item) => ({
    key: item.key,
    title: (
      <span className={styles.astTreeNode}>
        <span className={styles.astTreeKind}>
          {astNodeKindLabel(item.kind)}
        </span>
        <Tooltip title={item.label} mouseEnterDelay={0.4}>
          <span className={styles.astTreeLabel}>{item.label}</span>
        </Tooltip>
        {(item.line || item.column) && (
          <span className={styles.astTreeLoc}>
            {item.line ? `L${item.line}` : ''}
            {item.column ? `:${item.column}` : ''}
          </span>
        )}
      </span>
    ),
    children: item.children.length ? toTreeData(item.children) : undefined,
  }));
}

export type AstExplorerProps = {
  open: boolean;
  assessmentId: string;
  file: string;
  /** 结构图节点给出的语言；为空时以接口返回的 language 为准。 */
  language?: string;
  focusLine?: number;
  /** 任务内容哈希，用于提示 AST 数据版本不一致。 */
  contentHash?: string;
  onClose: () => void;
};

/**
 * 单文件 AST 有界子图浏览器：右侧抽屉内 React Flow + 可折叠 Tree。
 * 不请求文件源码；节点点击只高亮当前节点并显示行列位置。
 */
export default function AstExplorer({
  open,
  assessmentId,
  file,
  language,
  focusLine,
  contentHash,
  onClose,
}: AstExplorerProps) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const rootRef = useRef<HTMLDivElement>(null);
  const narrow = useNarrowWidth(rootRef);
  const [ast, setAst] = useState<NormalizedAst>();
  const [status, setStatus] = useState<AstStatus>('idle');
  const [error, setError] = useState('');
  const [reload, setReload] = useState(0);
  const [selectedId, setSelectedId] = useState<string>();
  const [expandedKeys, setExpandedKeys] = useState<string[]>([]);
  const [treeOpen, setTreeOpen] = useState(false);

  const declaredLanguage = (language ?? '').toLowerCase();
  const unsupportedByDeclared =
    declaredLanguage !== '' && !isSupportedAstLanguage(declaredLanguage);

  useEffect(() => {
    if (!open || !assessmentId || !file) return;
    if (unsupportedByDeclared) {
      setAst(undefined);
      setError(
        getIntl().formatMessage(
          {
            id: 'pages.skills.detail.astUnsupportedLanguage',
            defaultMessage: '{language} 暂不支持 AST 浏览',
          },
          { language: astLanguageLabel(declaredLanguage) },
        ),
      );
      setStatus('unsupported');
      return;
    }
    let active = true;
    setAst(undefined);
    setError('');
    setStatus('loading');
    setSelectedId(undefined);
    setExpandedKeys([]);
    getSkillAst(assessmentId, file, {
      focus_line: focusLine,
      depth: AST_DEPTH,
    })
      .then((raw) => {
        if (!active) return;
        const normalized = normalizeAst(raw);
        setAst(normalized);
        if (!isSupportedAstLanguage(normalized.language)) {
          setError(
            normalized.language
              ? getIntl().formatMessage(
                  {
                    id: 'pages.skills.detail.astUnsupportedLanguage',
                    defaultMessage: '{language} 暂不支持 AST 浏览',
                  },
                  { language: astLanguageLabel(normalized.language) },
                )
              : getIntl().formatMessage({
                  id: 'pages.skills.detail.astUnknownLanguage',
                  defaultMessage: '无法识别该文件语言，暂不支持 AST 浏览',
                }),
          );
          setStatus('unsupported');
          return;
        }
        if (normalized.nodes.length === 0) {
          setStatus('empty');
          return;
        }
        setStatus('ready');
        if (normalized.focusNodeId) {
          setSelectedId(normalized.focusNodeId);
          setExpandedKeys(
            astAncestorKeys(
              normalized.nodes,
              normalized.edges,
              normalized.focusNodeId,
            ),
          );
        }
      })
      .catch((reason: unknown) => {
        if (!active) return;
        setAst(undefined);
        const kind = astErrorKind(reason);
        if (kind === 'notfound') {
          setStatus('notfound');
          return;
        }
        if (kind === 'unsupported') {
          setError(astErrorMessage(reason));
          setStatus('unsupported');
          return;
        }
        setError(astErrorMessage(reason));
        setStatus('error');
      });
    return () => {
      active = false;
    };
  }, [
    open,
    assessmentId,
    file,
    focusLine,
    reload,
    unsupportedByDeclared,
    declaredLanguage,
  ]);

  useEffect(() => {
    if (narrow) setTreeOpen(true);
  }, [narrow]);

  const nodeById = useMemo(
    () => new Map((ast?.nodes ?? []).map((node) => [node.id, node])),
    [ast],
  );
  const positions = useMemo(
    () => layoutAstNodes(ast?.nodes ?? [], ast?.edges ?? []),
    [ast],
  );
  const treeItems = useMemo(
    () => (ast ? buildAstTreeFromGraph(ast.nodes, ast.edges) : []),
    [ast],
  );
  const treeData = useMemo(() => toTreeData(treeItems), [treeItems]);

  const flowNodes = useMemo<AstFlowNode[]>(() => {
    if (!ast) return [];
    return ast.nodes.map((node) => ({
      id: node.id,
      type: 'astNode',
      position: positions.get(node.id) ?? { x: 0, y: 0 },
      data: {
        kind: node.kind,
        label: node.label,
        line: node.line,
        column: node.column,
        tone: astNodeTone(node.kind),
        isFocus: node.id === ast.focusNodeId,
      },
      selected: node.id === selectedId,
      draggable: false,
    }));
  }, [ast, positions, selectedId]);

  const flowEdges = useMemo<Edge[]>(() => {
    if (!ast) return [];
    return ast.edges.map((edge, index) => {
      const tone = EDGE_TONES[edge.kind] ?? '#b6bdc7';
      return {
        id: `ast-edge-${index}-${edge.source}-${edge.target}`,
        source: edge.source,
        target: edge.target,
        type: 'smoothstep',
        label: edge.kind === 'child' ? undefined : astEdgeKindLabel(edge.kind),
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
          strokeDasharray: edge.kind === 'child' ? undefined : '4 3',
        },
      } satisfies Edge;
    });
  }, [ast, token]);

  const handleSelect = (id?: string) => {
    if (!id || !nodeById.has(id)) return;
    setSelectedId(id);
    if (ast) {
      setExpandedKeys((keys) =>
        Array.from(
          new Set([...keys, ...astAncestorKeys(ast.nodes, ast.edges, id)]),
        ),
      );
    }
  };

  const selected = selectedId ? nodeById.get(selectedId) : undefined;
  const hashMismatch = Boolean(
    ast?.contentHash && contentHash && ast.contentHash !== contentHash,
  );

  return (
    <Drawer
      open={open}
      onClose={onClose}
      size={760}
      destroyOnHidden
      title={
        <span className={styles.astDrawerTitle} title={file}>
          {intl.formatMessage(
            {
              id: 'pages.skills.detail.astDrawerTitle',
              defaultMessage: 'AST 浏览 · {file}',
            },
            {
              file:
                file ||
                intl.formatMessage({
                  id: 'pages.skills.detail.unknownFile',
                  defaultMessage: '未知文件',
                }),
            },
          )}
        </span>
      }
    >
      <div className={styles.astBody} ref={rootRef}>
        <div className={styles.astMeta}>
          <Tag>{astLanguageLabel(ast?.language || language)}</Tag>
          {focusLine ? (
            <span>
              {intl.formatMessage(
                {
                  id: 'pages.skills.detail.locateLine',
                  defaultMessage: '定位第 {line} 行',
                },
                { line: focusLine },
              )}
            </span>
          ) : null}
          {ast?.truncated && (
            <Tag color="default">
              {intl.formatMessage({
                id: 'pages.skills.detail.truncated',
                defaultMessage: '已截断',
              })}
            </Tag>
          )}
          {hashMismatch && (
            <Tag color="warning">
              {intl.formatMessage({
                id: 'pages.skills.detail.hashMismatch',
                defaultMessage: '内容版本不一致',
              })}
            </Tag>
          )}
          <Button
            size="small"
            onClick={() => setReload((value) => value + 1)}
            disabled={status === 'loading' || unsupportedByDeclared}
          >
            {intl.formatMessage({
              id: 'pages.skills.detail.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
        </div>

        {status === 'loading' ? (
          <Skeleton active paragraph={{ rows: 6 }} />
        ) : status === 'unsupported' ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'pages.skills.detail.astUnsupportedTitle',
              defaultMessage: '暂不支持 AST 浏览',
            })}
            description={
              error ||
              intl.formatMessage({
                id: 'pages.skills.detail.astSupportedLanguages',
                defaultMessage:
                  '当前仅支持 Python、JavaScript、TypeScript 与 TSX 的语法结构。',
              })
            }
          />
        ) : status === 'notfound' ? (
          <Typography.Paragraph type="secondary">
            {intl.formatMessage({
              id: 'pages.skills.detail.astNotFound',
              defaultMessage:
                '未找到该文件的 AST 数据。文件可能不在归档内、已被截断，或本次检测未执行 AST 分析。',
            })}
          </Typography.Paragraph>
        ) : status === 'empty' ? (
          <Typography.Paragraph type="secondary">
            {intl.formatMessage({
              id: 'pages.skills.detail.astEmpty',
              defaultMessage:
                '暂无可展示的 AST 节点。该文件没有可用的语法结构数据（可能为空文件，或只有注释/空白）。',
            })}
          </Typography.Paragraph>
        ) : status === 'error' ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'pages.skills.detail.astLoadFailed',
              defaultMessage: 'AST 数据加载失败',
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
        ) : status === 'ready' && ast ? (
          <>
            <ul
              className={styles.traceLegend}
              aria-label={intl.formatMessage({
                id: 'pages.skills.detail.astLegendAria',
                defaultMessage: 'AST 节点类型图例',
              })}
            >
              {Object.entries(astNodeKindLabels).map(([kind, label]) => (
                <li key={kind} className={styles.traceLegendItem}>
                  <span
                    className={styles.traceLegendDot}
                    style={{ background: astNodeTone(kind) }}
                  />
                  {label}
                </li>
              ))}
            </ul>
            {ast.truncated && (
              <Alert
                type="warning"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.skills.detail.astTruncatedTitle',
                  defaultMessage:
                    'AST 子图已截断，仅展示围绕定位节点的部分结构',
                })}
                description={
                  ast.trimmed > 0
                    ? intl.formatMessage(
                        {
                          id: 'pages.skills.detail.astTrimmed',
                          defaultMessage:
                            '已忽略 {count} 个重复、无效或超出展示上限的节点/边。',
                        },
                        { count: ast.trimmed },
                      )
                    : intl.formatMessage({
                        id: 'pages.skills.detail.astTruncatedByServer',
                        defaultMessage: '服务端标记该子图不完整。',
                      })
                }
              />
            )}
            {narrow ? (
              <p className={styles.sectionHint}>
                {intl.formatMessage({
                  id: 'pages.skills.detail.narrowAst',
                  defaultMessage: '当前宽度较窄，已降级为结构树展示。',
                })}
              </p>
            ) : (
              <div className={styles.structFlow}>
                <ReactFlow
                  key={`${ast.nodes.length}:${ast.edges.length}:${ast.focusNodeId ?? ''}`}
                  nodes={flowNodes}
                  edges={flowEdges}
                  nodeTypes={astNodeTypes}
                  nodesDraggable={false}
                  nodesConnectable={false}
                  onNodeClick={(_, node) => handleSelect(node.id)}
                  onPaneClick={() => setSelectedId(undefined)}
                  fitView
                  fitViewOptions={{ padding: 0.1 }}
                  minZoom={0.15}
                  maxZoom={1.6}
                  proOptions={{ hideAttribution: true }}
                >
                  <Background gap={18} size={1} />
                  <Controls showInteractive={false} />
                  <FitOnAstChange
                    signature={`${file}:${ast.nodes.length}:${ast.edges.length}`}
                  />
                </ReactFlow>
              </div>
            )}
            {selected && (
              <p className={styles.traceNotice} role="status">
                {intl.formatMessage(
                  {
                    id: 'pages.skills.detail.selectedNode',
                    defaultMessage: '已选中 {kind} · {location}',
                  },
                  {
                    kind: astNodeKindLabel(selected.kind),
                    location: locationLabel(selected.line, selected.column),
                  },
                )}
              </p>
            )}
            <Collapse
              size="small"
              ghost
              activeKey={treeOpen ? ['tree'] : []}
              onChange={(keys) =>
                setTreeOpen((Array.isArray(keys) ? keys : [keys]).length > 0)
              }
              items={[
                {
                  key: 'tree',
                  label: intl.formatMessage(
                    {
                      id: 'pages.skills.detail.astTreeLabel',
                      defaultMessage: '结构树（{count} 个节点）',
                    },
                    { count: ast.nodes.length },
                  ),
                  children: (
                    <div className={styles.astTree}>
                      <Tree
                        treeData={treeData}
                        expandedKeys={expandedKeys}
                        selectedKeys={selectedId ? [selectedId] : []}
                        onExpand={(keys) => setExpandedKeys(keys.map(String))}
                        onSelect={(keys) => handleSelect(keys[0] as string)}
                        blockNode
                      />
                      {treeData.length === 0 && (
                        <p className={styles.sectionHint}>
                          {intl.formatMessage({
                            id: 'pages.skills.detail.noNodes',
                            defaultMessage: '没有可展示的节点。',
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
                id: 'pages.skills.detail.astHint',
                defaultMessage:
                  '仅展示围绕定位节点的有界 AST 子图，不加载文件源码；点击节点只高亮并显示行列位置。',
              })}
            </p>
          </>
        ) : null}
      </div>
    </Drawer>
  );
}
