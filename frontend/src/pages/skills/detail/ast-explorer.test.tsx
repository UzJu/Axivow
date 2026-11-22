import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SkillAst } from '@/services/axivow/assessments';
import AstExplorer, {
  astErrorKind,
  buildAstTreeFromGraph,
  inferAstLanguage,
  isSupportedAstLanguage,
  normalizeAst,
} from './ast-explorer';

// Umi 把 .less 当 CSS Modules 编译；vitest 未启用该规则，这里只为测试返回类名。
vi.mock('./style.module.less', () => ({
  default: new Proxy({}, { get: (_target, key) => String(key) }),
}));

const api = vi.hoisted(() => ({
  getSkillAst: vi.fn(),
  isHttpNotFound: (error: unknown) =>
    (error as { response?: { status?: number } })?.response?.status === 404,
}));
vi.mock('@/services/axivow/assessments', () => api);

function ast(overrides: Partial<SkillAst> = {}): SkillAst {
  return {
    content_hash: 'hash-1',
    file: 'scripts/run.py',
    language: 'python',
    truncated: false,
    focus_node_id: 'n3',
    nodes: [
      { id: 'n1', kind: 'function', label: 'def run(cmd)', line: 1, column: 1 },
      {
        id: 'n2',
        kind: 'assignment',
        label: 'cmd = os.environ["USER_INPUT"]',
        line: 3,
        column: 5,
      },
      { id: 'n3', kind: 'call', label: 'os.system(cmd)', line: 4, column: 5 },
    ],
    edges: [
      { source: 'n1', target: 'n2', kind: 'child' },
      { source: 'n1', target: 'n3', kind: 'child' },
      { source: 'n2', target: 'n3', kind: 'call' },
    ],
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('normalizeAst', () => {
  it('drops duplicate nodes, dangling edges and caps the canvas input', () => {
    const raw = ast({
      nodes: [...ast().nodes, { ...ast().nodes[0], label: 'duplicate' }],
      edges: [
        ...ast().edges,
        { source: 'n1', target: 'missing', kind: 'child' },
        { source: 'n1', target: 'n2', kind: 'child' },
      ],
    });
    const normalized = normalizeAst(raw);
    expect(normalized.nodes.map((node) => node.id)).toEqual(['n1', 'n2', 'n3']);
    expect(normalized.edges).toHaveLength(3);
    expect(normalized.trimmed).toBe(3);
    expect(normalized.truncated).toBe(true);
    expect(normalized.focusNodeId).toBe('n3');
    expect(normalized.language).toBe('python');
  });

  it('tolerates an empty or malformed payload', () => {
    const empty = normalizeAst(undefined);
    expect(empty.nodes).toEqual([]);
    expect(empty.edges).toEqual([]);
    expect(empty.truncated).toBe(false);
    expect(empty.focusNodeId).toBeUndefined();
    expect(normalizeAst(ast({ nodes: [], edges: [] })).nodes).toEqual([]);
  });

  it('drops nodes without a usable id and dangling edges', () => {
    const malformed = {
      content_hash: '',
      file: '',
      language: '',
      truncated: false,
      nodes: [null, { id: '', kind: 'call' }, { id: 'ok', kind: 1, line: 'x' }],
      edges: [null, { source: 'ok' }],
    } as unknown as SkillAst;
    const normalized = normalizeAst(malformed);
    expect(normalized.nodes.map((node) => node.id)).toEqual(['ok']);
    expect(normalized.nodes[0]).toMatchObject({
      kind: 'unknown',
      line: undefined,
      column: undefined,
    });
    expect(normalized.edges).toEqual([]);
    expect(normalized.focusNodeId).toBeUndefined();
  });
});

describe('buildAstTreeFromGraph', () => {
  it('nests nodes along child edges and ignores call edges', () => {
    const normalized = normalizeAst(ast());
    const tree = buildAstTreeFromGraph(normalized.nodes, normalized.edges);
    expect(tree.map((item) => item.key)).toEqual(['n1']);
    expect(tree[0].children.map((item) => item.key)).toEqual(['n2', 'n3']);
  });

  it('survives cycles in malformed payloads', () => {
    const normalized = normalizeAst(
      ast({
        nodes: [
          { id: 'a', kind: 'call', label: 'a', line: 1 },
          { id: 'b', kind: 'call', label: 'b', line: 2 },
        ],
        edges: [
          { source: 'a', target: 'b', kind: 'child' },
          { source: 'b', target: 'a', kind: 'child' },
        ],
      }),
    );
    const tree = buildAstTreeFromGraph(normalized.nodes, normalized.edges);
    expect(tree).toHaveLength(1);
    expect(tree[0].children).toHaveLength(1);
    expect(tree[0].children[0].children).toEqual([]);
  });
});

describe('isSupportedAstLanguage', () => {
  it('only accepts the languages covered by the backend AST analyzer', () => {
    expect(isSupportedAstLanguage('python')).toBe(true);
    expect(isSupportedAstLanguage('TypeScript')).toBe(true);
    expect(isSupportedAstLanguage('tsx')).toBe(true);
    expect(isSupportedAstLanguage('shell')).toBe(false);
    expect(isSupportedAstLanguage('')).toBe(false);
    expect(isSupportedAstLanguage(undefined)).toBe(false);
  });
});

describe('inferAstLanguage', () => {
  it('infers the analyzer language from the file extension', () => {
    expect(inferAstLanguage('scripts/run.py')).toBe('python');
    expect(inferAstLanguage('./index.mjs')).toBe('javascript');
    expect(inferAstLanguage('src/app.tsx')).toBe('tsx');
    expect(inferAstLanguage('scripts/deploy.sh')).toBe('');
    expect(inferAstLanguage('Makefile')).toBe('');
    expect(inferAstLanguage(undefined)).toBe('');
  });
});

describe('astErrorKind', () => {
  it('distinguishes unsupported language, not found and generic errors', () => {
    expect(
      astErrorKind({
        response: { status: 404 },
      }),
    ).toBe('notfound');
    expect(
      astErrorKind({
        response: {
          status: 422,
          data: { code: 'unsupported_language', message: '文件语言不支持' },
        },
      }),
    ).toBe('unsupported');
    expect(astErrorKind(new Error('boom'))).toBe('error');
  });
});

describe('AstExplorer', () => {
  it('renders the bounded AST subgraph around the focus node', async () => {
    api.getSkillAst.mockResolvedValue(ast());
    await render(
      <AntApp>
        <AstExplorer
          open
          assessmentId="run-1"
          file="scripts/run.py"
          language="python"
          focusLine={6}
          onClose={vi.fn()}
        />
      </AntApp>,
    );

    await expect
      .element(page.getByText('AST 浏览 · scripts/run.py'))
      .toBeVisible();
    await expect
      .element(page.getByLabelText('AST 节点类型图例').getByText('调用'))
      .toBeVisible();
    await expect
      .element(page.getByText(/已选中 调用 · 第 4 行 · 第 5 列/))
      .toBeVisible();
    expect(api.getSkillAst).toHaveBeenCalledWith('run-1', 'scripts/run.py', {
      focus_line: 6,
      depth: 2,
    });
  });

  it('shows an unsupported hint without requesting the AST', async () => {
    await render(
      <AntApp>
        <AstExplorer
          open
          assessmentId="run-1"
          file="scripts/deploy.sh"
          language="shell"
          onClose={vi.fn()}
        />
      </AntApp>,
    );
    await expect.element(page.getByText('暂不支持 AST 浏览')).toBeVisible();
    expect(api.getSkillAst).not.toHaveBeenCalled();
  });

  it('treats an unsupported response language as a hint', async () => {
    api.getSkillAst.mockResolvedValue(
      ast({ language: 'shell', nodes: [], edges: [] }),
    );
    await render(
      <AntApp>
        <AstExplorer
          open
          assessmentId="run-1"
          file="scripts/deploy.sh"
          onClose={vi.fn()}
        />
      </AntApp>,
    );
    await expect.element(page.getByText('暂不支持 AST 浏览')).toBeVisible();
  });

  it('shows a not-found hint when the endpoint returns 404', async () => {
    api.getSkillAst.mockRejectedValue({ response: { status: 404 } });
    await render(
      <AntApp>
        <AstExplorer
          open
          assessmentId="run-1"
          file="scripts/run.py"
          language="python"
          onClose={vi.fn()}
        />
      </AntApp>,
    );
    await expect
      .element(page.getByText(/未找到该文件的 AST 数据/))
      .toBeVisible();
  });
});
