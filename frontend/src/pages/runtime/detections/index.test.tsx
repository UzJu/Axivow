import { App as AntApp } from 'antd';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { RuntimeDetectionFinding } from '@/services/axivow/detection';
import DetectionFindingsPage from './index';

const state = vi.hoisted(() => ({
  permissions: ['runtime:read', 'runtime:judgment_read'] as string[],
}));

const searchState = vi.hoisted(() => ({
  params: new URLSearchParams(),
  set: vi.fn(),
}));

const api = vi.hoisted(() => ({
  listDetectionFindings: vi.fn(),
  triageDetectionFinding: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  useModel: () => ({
    initialState: { currentUser: { permissions: state.permissions } },
  }),
  useSearchParams: () => [searchState.params, searchState.set],
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}));
vi.mock('@/services/axivow/detection', () => api);

function finding(
  overrides: Partial<RuntimeDetectionFinding> = {},
): RuntimeDetectionFinding {
  return {
    detection_id: 'det-1',
    session_id: 'runtime-session-1',
    family: 'credential_access',
    family_label: '凭据访问',
    verdict: 'malicious',
    status: 'open',
    severity: 'high',
    confidence: 0.92,
    risk_score: 88,
    detection_name: '读取凭据并外传',
    summary: '模型观察到读取凭证后尝试外传',
    rationale: '跨事件关联了文件读取与外联请求',
    evidence: [
      { event_id: 'evt-1', quote: 'cat ~/.ssh/id_rsa', integrity: 'observed' },
    ],
    coverage: { state: 'partial', missing: ['tool_result'] },
    version: 3,
    first_seen: '2026-11-01T00:00:00Z',
    last_seen: '2026-11-01T00:10:00Z',
    ...overrides,
  };
}

async function renderPage() {
  await render(
    <AntApp>
      <DetectionFindingsPage />
    </AntApp>,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  state.permissions = ['runtime:read', 'runtime:judgment_read'];
  searchState.params = new URLSearchParams();
  api.listDetectionFindings.mockResolvedValue({
    findings: [finding()],
    total: 1,
    limit: 20,
    offset: 0,
  });
  api.triageDetectionFinding.mockImplementation(
    async (detectionId: string, status: string) =>
      finding({
        detection_id: detectionId,
        status: status as RuntimeDetectionFinding['status'],
      }),
  );
});

describe('DetectionFindingsPage', () => {
  it('renders global findings with family, severity, coverage and session', async () => {
    await renderPage();

    await expect.element(page.getByText('读取凭据并外传')).toBeVisible();
    await expect
      .element(page.getByRole('columnheader', { name: '严重度' }))
      .toBeVisible();
    await expect
      .element(page.getByRole('columnheader', { name: '覆盖' }))
      .toBeVisible();
    await expect
      .element(page.getByRole('columnheader', { name: '会话' }))
      .toBeVisible();

    await expect.element(page.getByText('凭据访问').first()).toBeVisible();
    await expect.element(page.getByText('高危')).toBeVisible();
    await expect.element(page.getByText('部分缺失').first()).toBeVisible();
  });

  it('applies keyword search and persists q in the URL', async () => {
    await renderPage();

    await page.getByPlaceholder('搜索检测名称、摘要或理由').fill('凭据');
    await userEvent.keyboard('{Enter}');

    await expect
      .poll(() => api.listDetectionFindings.mock.calls.length)
      .toBeGreaterThan(1);
    expect(api.listDetectionFindings).toHaveBeenLastCalledWith(
      expect.objectContaining({ q: '凭据', offset: 0 }),
    );
    const params = searchState.set.mock.calls.at(-1)?.[0] as URLSearchParams;
    expect(params.get('q')).toBe('凭据');
  });

  it('keeps the page read-only without runtime:triage', async () => {
    await renderPage();

    await expect.element(page.getByText('读取凭据并外传')).toBeVisible();
    expect(page.getByRole('button', { name: '确认' }).elements()).toHaveLength(
      0,
    );
    expect(page.getByRole('button', { name: '误报' }).elements()).toHaveLength(
      0,
    );
  });

  it('allows confirm and false-positive triage with runtime:triage', async () => {
    state.permissions = [
      'runtime:read',
      'runtime:judgment_read',
      'runtime:triage',
    ];
    await renderPage();

    await page.getByRole('button', { name: '确认' }).click();

    await expect
      .poll(() => api.triageDetectionFinding.mock.calls.length)
      .toBe(1);
    expect(api.triageDetectionFinding).toHaveBeenCalledWith(
      'det-1',
      'confirmed',
    );
  });

  it('explains a missing runtime:judgment_read permission', async () => {
    state.permissions = ['runtime:read'];
    await renderPage();

    await expect
      .element(page.getByText('缺少 runtime:judgment_read 权限'))
      .toBeVisible();
    expect(api.listDetectionFindings).not.toHaveBeenCalled();
  });

  it('shows an explicit empty state', async () => {
    api.listDetectionFindings.mockResolvedValue({
      findings: [],
      total: 0,
      limit: 20,
      offset: 0,
    });
    await renderPage();

    await expect
      .element(page.getByText('没有符合筛选条件的检测结论。'))
      .toBeVisible();
  });
});
