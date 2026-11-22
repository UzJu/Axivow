import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SkillStructure } from '@/services/axivow/assessments';
import StructureView, {
  layoutStructureNodes,
  normalizeStructure,
  structureNodeTone,
} from './structure-view';

// Umi 把 .less 当 CSS Modules 编译；vitest 未启用该规则，这里只为测试返回类名。
vi.mock('./style.module.less', () => ({
  default: new Proxy({}, { get: (_target, key) => String(key) }),
}));

const api = vi.hoisted(() => ({
  getSkillStructure: vi.fn(),
  getSkillAst: vi.fn(),
  isHttpNotFound: (error: unknown) =>
    (error as { response?: { status?: number } })?.response?.status === 404,
}));
vi.mock('@/services/axivow/assessments', () => api);

function structure(overrides: Partial<SkillStructure> = {}): SkillStructure {
  return {
    content_hash: 'hash-1',
    truncated: false,
    nodes: [
      {
        id: 'skill-1',
        kind: 'skill',
        label: 'skill:review',
        language: 'markdown',
      },
      {
        id: 'script-1',
        kind: 'script',
        label: 'scripts/run.py',
        file: 'scripts/run.py',
        language: 'python',
      },
      {
        id: 'file-1',
        kind: 'file',
        label: 'docs/notes.md',
        file: 'docs/notes.md',
        language: 'markdown',
      },
      {
        id: 'finding-1',
        kind: 'finding',
        label: '执行命令',
        file: 'scripts/run.py',
        line: 6,
        severity: 'high',
        finding_id: 'finding-1',
      },
    ],
    edges: [
      { source: 'skill-1', target: 'script-1', kind: 'reference' },
      { source: 'skill-1', target: 'file-1', kind: 'reference' },
      { source: 'script-1', target: 'finding-1', kind: 'finding' },
    ],
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('normalizeStructure', () => {
  it('drops duplicate nodes, dangling edges and caps the canvas input', () => {
    const raw = structure({
      nodes: [
        ...structure().nodes,
        { ...structure().nodes[0], label: 'duplicate' },
      ],
      edges: [
        ...structure().edges,
        { source: 'skill-1', target: 'missing', kind: 'reference' },
        { source: 'skill-1', target: 'script-1', kind: 'reference' },
      ],
    });
    const normalized = normalizeStructure(raw);
    expect(normalized.nodes.map((node) => node.id)).toEqual([
      'skill-1',
      'script-1',
      'file-1',
      'finding-1',
    ]);
    expect(normalized.edges).toHaveLength(3);
    expect(normalized.trimmed).toBe(3);
    expect(normalized.truncated).toBe(true);
    expect(normalized.contentHash).toBe('hash-1');
  });

  it('tolerates an empty or missing payload', () => {
    expect(normalizeStructure(undefined).nodes).toEqual([]);
    expect(normalizeStructure(undefined).truncated).toBe(false);
    expect(
      normalizeStructure(structure({ nodes: [], edges: [] })).nodes,
    ).toEqual([]);
  });

  it('drops malformed nodes and edges from an unexpected payload', () => {
    const malformed = {
      content_hash: '',
      truncated: false,
      nodes: [
        null,
        { id: '', kind: 'skill' },
        { id: 'ok', kind: 1, line: 'x' },
      ],
      edges: [null, { source: 'ok' }],
    } as unknown as SkillStructure;
    const normalized = normalizeStructure(malformed);
    expect(normalized.nodes.map((node) => node.id)).toEqual(['ok']);
    expect(normalized.nodes[0]).toMatchObject({
      kind: 'unknown',
      file: '',
      language: '',
    });
    expect(normalized.nodes[0].line).toBeUndefined();
    expect(normalized.edges).toEqual([]);
  });
});

describe('layoutStructureNodes', () => {
  it('assigns a position to every node', () => {
    const normalized = normalizeStructure(structure());
    const positions = layoutStructureNodes(normalized.nodes, normalized.edges);
    expect(positions.size).toBe(normalized.nodes.length);
    for (const node of normalized.nodes) {
      expect(Number.isFinite(positions.get(node.id)?.x)).toBe(true);
      expect(Number.isFinite(positions.get(node.id)?.y)).toBe(true);
    }
  });
});

describe('structureNodeTone', () => {
  it('colors findings by severity and other kinds by type', () => {
    expect(structureNodeTone({ kind: 'skill' })).toBe('#3158d9');
    expect(structureNodeTone({ kind: 'script' })).toBe('#7a5af8');
    expect(structureNodeTone({ kind: 'finding', severity: 'critical' })).toBe(
      '#b42318',
    );
    expect(structureNodeTone({ kind: 'finding', severity: 'medium' })).toBe(
      '#f79009',
    );
    expect(structureNodeTone({ kind: 'unknown-kind' })).toBe('#98a2b3');
  });
});

describe('StructureView', () => {
  it('renders the legend and opens a finding from the list', async () => {
    api.getSkillStructure.mockResolvedValue(structure());
    const onOpenFinding = vi.fn();
    await render(
      <AntApp>
        <StructureView
          assessmentId="run-1"
          contentHash="hash-1"
          onOpenFinding={onOpenFinding}
        />
      </AntApp>,
    );

    await expect
      .element(page.getByLabelText('结构图节点类型图例').getByText('风险'))
      .toBeVisible();
    await expect
      .element(page.getByLabelText('结构图边类型图例').getByText('风险关联'))
      .toBeVisible();

    (
      page
        .getByText('节点与边列表（4 个节点 · 3 条边）')
        .element() as HTMLElement
    ).click();
    (
      page.getByRole('button', { name: /执行命令/ }).element() as HTMLElement
    ).click();

    expect(onOpenFinding).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'finding',
        findingId: 'finding-1',
        line: 6,
      }),
    );
  });

  it('opens the AST explorer for a script without a language field', async () => {
    api.getSkillStructure.mockResolvedValue(
      structure({
        nodes: [
          {
            id: 'script-1',
            kind: 'script',
            label: 'scripts/run.py',
            file: 'scripts/run.py',
          },
        ],
        edges: [],
      }),
    );
    api.getSkillAst.mockResolvedValue({
      content_hash: 'hash-1',
      file: 'scripts/run.py',
      language: 'python',
      truncated: false,
      focus_node_id: 'n1',
      nodes: [{ id: 'n1', kind: 'function', label: 'def run()', line: 1 }],
      edges: [],
    });
    await render(
      <AntApp>
        <StructureView assessmentId="run-1" onOpenFinding={vi.fn()} />
      </AntApp>,
    );

    (
      page
        .getByText('节点与边列表（1 个节点 · 0 条边）')
        .element() as HTMLElement
    ).click();
    (
      page
        .getByRole('button', { name: /scripts\/run\.py/ })
        .element() as HTMLElement
    ).click();

    await expect
      .element(page.getByText('AST 浏览 · scripts/run.py'))
      .toBeVisible();
    expect(api.getSkillAst).toHaveBeenCalledWith('run-1', 'scripts/run.py', {
      focus_line: undefined,
      depth: 2,
    });
  });

  it('shows a retryable warning when the structure request fails', async () => {
    api.getSkillStructure.mockRejectedValue(new Error('boom'));
    await render(
      <AntApp>
        <StructureView assessmentId="run-1" onOpenFinding={vi.fn()} />
      </AntApp>,
    );
    await expect.element(page.getByText('结构图加载失败')).toBeVisible();
  });

  it('degrades to an empty hint on 404', async () => {
    api.getSkillStructure.mockRejectedValue({
      response: { status: 404 },
    });
    await render(
      <AntApp>
        <StructureView assessmentId="run-1" onOpenFinding={vi.fn()} />
      </AntApp>,
    );
    await expect.element(page.getByText(/暂无可展示的结构数据/)).toBeVisible();
  });

  it('warns when the structure belongs to another content version', async () => {
    api.getSkillStructure.mockResolvedValue(structure());
    await render(
      <AntApp>
        <StructureView
          assessmentId="run-1"
          contentHash="another-hash"
          onOpenFinding={vi.fn()}
        />
      </AntApp>,
    );
    await expect
      .element(page.getByText('结构数据与当前任务内容版本不一致'))
      .toBeVisible();
  });
});
