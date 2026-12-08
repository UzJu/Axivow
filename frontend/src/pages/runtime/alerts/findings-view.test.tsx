import { App as AntApp } from 'antd';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { RuntimeDetectionFinding } from '@/services/axivow/detection';
import RuntimeDetectionFindingsView from './findings-view';

const metadata = {
  families: [{ value: 'credential_access', label: '凭据访问' }],
  verdicts: [{ value: 'malicious', label: '恶意' }],
  statuses: [{ value: 'open', label: '待复核' }],
  coverage_states: [{ value: 'partial', label: '部分缺失' }],
};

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

vi.mock('@umijs/max', () => {
  const formatMessage = (
    descriptor: { id: string; defaultMessage?: string },
    values?: Record<string, string | number>,
  ) => {
    let text = descriptor.defaultMessage ?? descriptor.id;
    if (values) {
      for (const [key, value] of Object.entries(values)) {
        text = text.replaceAll(`{${key}}`, String(value));
      }
    }
    return text;
  };
  const intl = { formatMessage };
  return {
    useModel: () => ({
      initialState: { currentUser: { permissions: state.permissions } },
    }),
    useSearchParams: () => [searchState.params, searchState.set],
    Link: ({ to, children }: { to: string; children: ReactNode }) => (
      <a href={to}>{children}</a>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
    getLocale: () => 'zh-CN',
  };
});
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

async function renderView() {
  await render(
    <AntApp>
      <RuntimeDetectionFindingsView />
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
    metadata,
  });
  api.triageDetectionFinding.mockImplementation(
    async (detectionId: string, status: string) =>
      finding({
        detection_id: detectionId,
        status: status as RuntimeDetectionFinding['status'],
      }),
  );
});

describe('RuntimeDetectionFindingsView', () => {
  it('renders global findings with family, severity, coverage and session', async () => {
    await renderView();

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
    await renderView();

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

  it('opens the finding detail drawer with coverage and evidence', async () => {
    await renderView();

    await page.getByText('读取凭据并外传').click();

    await expect.element(page.getByText('研判摘要')).toBeVisible();
    await expect.element(page.getByText('缺失字段（1）')).toBeVisible();
    await expect.element(page.getByText('cat ~/.ssh/id_rsa')).toBeVisible();
  });

  it('keeps the view read-only without runtime:triage', async () => {
    await renderView();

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
    await renderView();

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
    await renderView();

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
    await renderView();

    await expect
      .element(page.getByText('没有符合筛选条件的检测结论。'))
      .toBeVisible();
  });
});
