import { App as AntApp } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { FindingTrace } from '@/services/axivow/assessments';
import FindingTraceCanvas, {
  layoutTraceNodes,
  MAX_TRACE_NODES,
  normalizeTrace,
  sameTracePath,
  traceNodeTone,
} from './finding-trace';

// Umi 把 .less 当 CSS Modules 编译；vitest 未启用该规则，这里只为测试返回类名。
vi.mock('./style.module.less', () => ({
  default: new Proxy({}, { get: (_target, key) => String(key) }),
}));

function trace(overrides: Partial<FindingTrace> = {}): FindingTrace {
  return {
    finding_id: 'finding-1',
    content_hash: 'hash-1',
    truncated: false,
    nodes: [
      {
        id: 'n1',
        kind: 'source',
        file: 'scripts/run.py',
        line: 3,
        column: 5,
        label: 'os.environ["USER_INPUT"]',
        language: 'python',
      },
      {
        id: 'n2',
        kind: 'assignment',
        file: 'scripts/run.py',
        line: 4,
        label: 'cmd = os.environ["USER_INPUT"]',
        language: 'python',
      },
      {
        id: 'n3',
        kind: 'sink',
        file: 'scripts/run.py',
        line: 6,
        label: 'os.system(cmd)',
        language: 'python',
        severity: 'high',
      },
      {
        id: 'n4',
        kind: 'sink',
        file: 'scripts/util.py',
        line: 12,
        label: 'subprocess.run(cmd, shell=True)',
        language: 'python',
        severity: 'critical',
      },
    ],
    edges: [
      { source: 'n1', target: 'n2', kind: 'assign' },
      { source: 'n2', target: 'n3', kind: 'call' },
      { source: 'n2', target: 'n4', kind: 'call' },
    ],
    ...overrides,
  };
}

async function renderCanvas(onFocusLine = vi.fn()) {
  await render(
    <AntApp>
      <FindingTraceCanvas
        trace={trace()}
        target={{ file: 'scripts/run.py', line: 6 }}
        onFocusLine={onFocusLine}
      />
    </AntApp>,
  );
  return onFocusLine;
}

describe('normalizeTrace', () => {
  it('drops duplicate nodes, dangling edges and caps the canvas input', () => {
    const raw = trace({
      nodes: [
        ...trace().nodes,
        { ...trace().nodes[0], label: 'duplicate' },
      ],
      edges: [
        ...trace().edges,
        { source: 'n1', target: 'missing', kind: 'flow' },
        { source: 'n2', target: 'n3', kind: 'call' },
      ],
    });
    const normalized = normalizeTrace(raw);
    expect(normalized.nodes.map((node) => node.id)).toEqual([
      'n1',
      'n2',
      'n3',
      'n4',
    ]);
    expect(normalized.edges).toHaveLength(3);
    expect(normalized.trimmed).toBe(3);
    expect(normalized.truncated).toBe(true);
  });

  it('caps oversized backends responses defensively', () => {
    const nodes = Array.from({ length: MAX_TRACE_NODES + 5 }, (_, index) => ({
      id: `n${index}`,
      kind: 'call',
      file: 'a.py',
      line: index + 1,
      label: `call ${index}`,
    }));
    const normalized = normalizeTrace(trace({ nodes, edges: [] }));
    expect(normalized.nodes).toHaveLength(MAX_TRACE_NODES);
    expect(normalized.truncated).toBe(true);
  });

  it('tolerates an empty or missing payload', () => {
    expect(normalizeTrace(undefined).nodes).toEqual([]);
    expect(normalizeTrace(undefined).truncated).toBe(false);
    expect(normalizeTrace(trace({ nodes: [], edges: [] })).truncated).toBe(
      false,
    );
  });

  it('drops malformed nodes and edges from an unexpected payload', () => {
    const malformed = {
      finding_id: 'finding-1',
      content_hash: '',
      truncated: false,
      nodes: [
        null,
        { id: '', kind: 'source' },
        { id: 'ok', kind: 1, line: 'x' },
      ],
      edges: [null, { source: 'ok' }],
    } as unknown as FindingTrace;
    const normalized = normalizeTrace(malformed);
    expect(normalized.nodes.map((node) => node.id)).toEqual(['ok']);
    expect(normalized.nodes[0]).toMatchObject({
      kind: 'unknown',
      line: 0,
      file: '',
    });
    expect(normalized.edges).toEqual([]);
  });
});

describe('layoutTraceNodes', () => {
  it('assigns a position to every node', () => {
    const normalized = normalizeTrace(trace());
    const positions = layoutTraceNodes(normalized.nodes, normalized.edges);
    expect(positions.size).toBe(normalized.nodes.length);
    for (const node of normalized.nodes) {
      expect(Number.isFinite(positions.get(node.id)?.x)).toBe(true);
      expect(Number.isFinite(positions.get(node.id)?.y)).toBe(true);
    }
  });
});

describe('sameTracePath', () => {
  it('matches identical, prefixed and normalized paths', () => {
    expect(sameTracePath('scripts/run.py', 'scripts/run.py')).toBe(true);
    expect(sameTracePath('./scripts/run.py', 'scripts/run.py')).toBe(true);
    expect(sameTracePath('pkg/scripts/run.py', 'scripts/run.py')).toBe(true);
    expect(sameTracePath('scripts\\run.py', 'scripts/run.py')).toBe(true);
    expect(sameTracePath('scripts/util.py', 'scripts/run.py')).toBe(false);
    expect(sameTracePath('', 'scripts/run.py')).toBe(false);
  });
});

describe('traceNodeTone', () => {
  it('colors sources blue and sinks by severity', () => {
    expect(traceNodeTone({ kind: 'source' })).toBe('#2e90fa');
    expect(traceNodeTone({ kind: 'sink', severity: 'critical' })).toBe(
      '#b42318',
    );
    expect(traceNodeTone({ kind: 'sink', severity: 'medium' })).toBe('#f79009');
    expect(traceNodeTone({ kind: 'sink', severity: 'high' })).toBe('#f04438');
    expect(traceNodeTone({ kind: 'unknown-kind' })).toBe('#98a2b3');
  });
});

describe('FindingTraceCanvas', () => {
  it('renders the legend and a truncated hint', async () => {
    await render(
      <AntApp>
        <FindingTraceCanvas
          trace={trace({ truncated: true })}
          target={{ file: 'scripts/run.py', line: 6 }}
        />
      </AntApp>,
    );
    await expect
      .element(page.getByLabelText('链路节点类型图例').getByText('来源'))
      .toBeVisible();
    await expect
      .element(
        page.getByLabelText('链路节点类型图例').getByText('危险汇聚点'),
      )
      .toBeVisible();
    await expect
      .element(page.getByText('链路已截断，仅展示部分路径'))
      .toBeVisible();
  });

  it('focuses the evidence line when a same-file node is selected', async () => {
    const onFocusLine = await renderCanvas();

    (page.getByText('节点与边列表（4 个节点 · 3 条边）').element() as HTMLElement).click();
    (
      page
        .getByRole('button', { name: /危险汇聚点 os\.system\(cmd\)/ })
        .element() as HTMLElement
    ).click();

    expect(onFocusLine).toHaveBeenCalledWith(6);
    await expect.element(page.getByText('已定位到第 6 行')).toBeVisible();
  });

  it('reports the location of cross-file nodes without switching files', async () => {
    const onFocusLine = await renderCanvas();

    (page.getByText('节点与边列表（4 个节点 · 3 条边）').element() as HTMLElement).click();
    (
      page
        .getByRole('button', { name: /subprocess\.run\(cmd, shell=True\)/ })
        .element() as HTMLElement
    ).click();

    expect(onFocusLine).not.toHaveBeenCalled();
    await expect
      .element(page.getByText(/节点位于 scripts\/util\.py:12/))
      .toBeVisible();
  });
});
