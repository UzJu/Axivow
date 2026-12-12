import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import SessionBrowser from './SessionBrowser';
import TerminalView from './TerminalView';
import type { SessionPage, SessionPageItem, SessionSummary } from './types';

const terminalApi = vi.hoisted(() => ({
  getSessionTreePage: vi.fn(),
}));

const state = vi.hoisted(() => ({
  params: new URLSearchParams(),
  paramsValue: {} as Record<string, string | undefined>,
  setSearchParams: vi.fn(),
  push: vi.fn(),
  replace: vi.fn(),
  useSessionPage: vi.fn(),
  useSessionSummary: vi.fn(),
  useNewSessions: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@umijs/max')>();
  return {
    ...actual,
    useSearchParams: () => [state.params, state.setSearchParams],
    useParams: () => state.paramsValue,
    history: { ...actual.history, push: state.push, replace: state.replace },
  };
});

vi.mock('./use-session-page', () => ({
  useSessionPage: state.useSessionPage,
}));
vi.mock('./use-session-summary', () => ({
  useSessionSummary: state.useSessionSummary,
}));
vi.mock('./use-new-sessions', () => ({
  useNewSessions: state.useNewSessions,
}));
vi.mock('@/services/axivow/runtime', () => terminalApi);
vi.mock('./workspace/SessionWorkspace', () => ({
  default: ({
    sessionId,
    session,
  }: {
    sessionId: string;
    session?: SessionPageItem;
  }) => (
    <div data-testid="session-workspace">
      <span>{sessionId}</span>
      <span data-testid="session-risk">
        {session ? (session.risk_count ?? 'none') : 'none'}
      </span>
    </div>
  ),
}));

function sessionItem(
  overrides: Partial<SessionPageItem> = {},
): SessionPageItem {
  return {
    id: 'session-1',
    endpoint_id: 'endpoint-1',
    os_user_id: 'kye',
    agent_instance_id: 'instance-1',
    agent_product: 'claude-code',
    status: 'active',
    started_at: '2026-12-04T09:00:00.000Z',
    last_event_at: '2026-12-04T10:00:00.000Z',
    title: 'Refactor auth flow',
    hostname: 'dev-mac',
    fidelity: 'L2',
    trust: 'trusted',
    risk_count: 2,
    blocked_count: 1,
    coverage_gap_count: 1,
    ...overrides,
  };
}

function pageData(overrides: Partial<SessionPage> = {}): SessionPage {
  return {
    items: [sessionItem()],
    page: 1,
    page_size: 20,
    approx_total: 125_000,
    page_count: 6,
    max_page: 200,
    truncated: false,
    count_precision: 'approx',
    as_of: '2026-12-04T10:00:00.000Z',
    has_newer: true,
    query_id: 'q-1',
    server_time: '2026-12-04T10:05:00.000Z',
    ...overrides,
  };
}

function summaryData(overrides: Partial<SessionSummary> = {}): SessionSummary {
  return {
    approx_total: 125_000,
    approx_active: 3120,
    approx_risky: 860,
    approx_coverage_gaps: 4200,
    online_endpoints: 48,
    total_endpoints: 1204,
    as_of: '2026-12-04T10:00:00.000Z',
    count_precision: 'approx',
    ...overrides,
  };
}

const refresh = vi.fn();

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: Infinity },
    },
  });
}

async function renderPage() {
  await render(
    <AntApp>
      <SessionBrowser />
    </AntApp>,
  );
}

async function renderTerminalView() {
  await render(
    <AntApp>
      <QueryClientProvider client={createQueryClient()}>
        <TerminalView onSelectEndpoint={vi.fn()} />
      </QueryClientProvider>
    </AntApp>,
  );
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  state.params = new URLSearchParams();
  state.paramsValue = {};
  state.useSessionPage.mockReturnValue({
    data: pageData(),
    loading: false,
    fetching: false,
    error: null,
    refresh,
  });
  state.useSessionSummary.mockReturnValue({
    data: summaryData(),
    loading: false,
    error: null,
    refresh,
  });
  state.useNewSessions.mockReturnValue({
    count: 12,
    loading: false,
    error: null,
    refresh,
  });
  terminalApi.getSessionTreePage.mockResolvedValue({
    endpoints: [],
    total_endpoints: 0,
    total_sessions: 0,
    active_sessions: 0,
    generated_at: '2026-12-04T10:00:00.000Z',
  });
});

describe('SessionBrowser', () => {
  it('renders summary, grouped sessions and new-session hint, then selects a row', async () => {
    await renderPage();

    await expect.element(page.getByText('Agent 会话')).toBeVisible();
    await expect.element(page.getByText(/会话总数/)).toBeVisible();
    await expect.element(page.getByText('3,120')).toBeVisible();
    await expect.element(page.getByText('48 / 1,204')).toBeVisible();
    await expect.element(page.getByText('12.5 万').first()).toBeVisible();
    await expect.element(page.getByText(/命中约/)).toBeVisible();
    await expect.element(page.getByText('有 12 个新会话')).toBeVisible();

    await expect.element(page.getByText('进行中').first()).toBeVisible();
    await expect.element(page.getByText('Refactor auth flow')).toBeVisible();
    await expect.element(page.getByText('Claude Code')).toBeVisible();
    await expect.element(page.getByText('L2')).toBeVisible();
    await expect.element(page.getByText('dev-mac')).toBeVisible();
    await expect.element(page.getByText('kye')).toBeVisible();
    await expect.element(page.getByText('风险 2')).toBeVisible();
    await expect.element(page.getByText('阻断 1')).toBeVisible();
    await expect.element(page.getByText('缺口 1')).toBeVisible();

    await page.getByRole('button', { name: /Refactor auth flow/ }).click();

    const lastCall = state.setSearchParams.mock.calls.at(-1);
    const next = lastCall?.[0] as URLSearchParams;
    expect(next.get('session')).toBe('session-1');
  });

  it('turns quick-filter chips into server-side URL filters', async () => {
    await renderPage();

    await page.getByText('有风险', { exact: true }).click();

    const lastCall = state.setSearchParams.mock.calls.at(-1);
    const next = lastCall?.[0] as URLSearchParams;
    expect(next.get('risk')).toBe('risk');
    expect(next.get('status')).toBeNull();
    expect(next.get('page')).toBeNull();
  });

  it('renders an explicit empty state instead of an empty list', async () => {
    state.useSessionPage.mockReturnValue({
      data: pageData({
        items: [],
        approx_total: 0,
        page_count: 0,
        truncated: false,
      }),
      loading: false,
      fetching: false,
      error: null,
      refresh,
    });

    await renderPage();

    await expect.element(page.getByText('当前筛选下没有会话')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '清除筛选' }))
      .toBeVisible();
  });

  it('renders query errors as an alert, not as an empty result', async () => {
    state.useSessionPage.mockReturnValue({
      data: undefined,
      loading: false,
      fetching: false,
      error: '查询范围过大，请缩短时间范围或增加终端/产品筛选。',
      refresh,
    });

    await renderPage();

    await expect
      .element(
        page.getByText('查询范围过大，请缩短时间范围或增加终端/产品筛选。'),
      )
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .toBeVisible();
    expect(page.getByText('当前筛选下没有会话')).not.toBeInTheDocument();
  });

  it('opens a deep-linked session id in the workspace', async () => {
    state.paramsValue = { id: 'deep-session' };

    await renderPage();

    await expect.element(page.getByText('deep-session')).toBeVisible();
  });

  it('keeps the selected session context after paging away from its row', async () => {
    state.params = new URLSearchParams('session=session-1');

    const view = await render(
      <AntApp>
        <SessionBrowser />
      </AntApp>,
    );

    await expect
      .element(page.getByTestId('session-risk'))
      .toHaveTextContent('2');

    state.useSessionPage.mockReturnValue({
      data: pageData({
        page: 2,
        items: [
          sessionItem({
            id: 'session-2',
            title: 'Other session',
            risk_count: 0,
          }),
        ],
      }),
      loading: false,
      fetching: false,
      error: null,
      refresh,
    });

    await view.rerender(
      <AntApp>
        <SessionBrowser />
      </AntApp>,
    );

    await expect
      .element(page.getByTestId('session-risk'))
      .toHaveTextContent('2');
  });

  it('pages terminals on the server instead of slicing one tree response', async () => {
    terminalApi.getSessionTreePage.mockImplementation(
      async (params: { endpoint_limit: number; endpoint_offset: number }) => ({
        endpoints: Array.from(
          { length: Math.max(0, 25 - params.endpoint_offset) },
          (_, index) => ({
            endpoint_id: `ep-${params.endpoint_offset + index}`,
            hostname: `host-${params.endpoint_offset + index}`,
            status: 'online',
            os: 'darwin',
            agent_version: '0.6.2',
            last_seen_at: '2026-12-04T10:00:00.000Z',
            users: [],
            session_count: 1,
            active_count: 0,
          }),
        ).slice(0, params.endpoint_limit),
        total_endpoints: 25,
        total_sessions: 25,
        active_sessions: 0,
        generated_at: '2026-12-04T10:00:00.000Z',
      }),
    );

    await renderTerminalView();

    await expect.element(page.getByText('host-0')).toBeVisible();
    expect(terminalApi.getSessionTreePage).toHaveBeenCalledWith({
      limit: 100,
      endpoint_limit: 20,
      endpoint_offset: 0,
    });

    await page.getByTitle('2').click();

    await expect.element(page.getByText('host-20')).toBeVisible();
    expect(terminalApi.getSessionTreePage).toHaveBeenCalledWith({
      limit: 100,
      endpoint_limit: 20,
      endpoint_offset: 20,
    });
  });

  it('surfaces terminal tree errors without rendering them as zero aggregates', async () => {
    terminalApi.getSessionTreePage.mockRejectedValue(new Error('tree down'));

    await renderTerminalView();

    await expect.element(page.getByText('终端数据加载失败')).toBeVisible();
    expect(page.getByText('0 进行中 / 0 总计')).not.toBeInTheDocument();
  });

  it('surfaces summary and new-session errors without rendering them as zero', async () => {
    state.useSessionSummary.mockReturnValue({
      data: undefined,
      loading: false,
      error: '没有查看这些会话的权限。',
      refresh,
    });
    state.useNewSessions.mockReturnValue({
      count: 0,
      loading: false,
      error: '新会话计数失败，请稍后重试。',
      refresh,
    });

    await renderPage();

    await expect
      .element(page.getByText(/摘要计数不可用：没有查看这些会话的权限。/))
      .toBeVisible();
    await expect
      .element(page.getByText(/新会话计数暂不可用：新会话计数失败/))
      .toBeVisible();
    expect(page.getByText('有 0 个新会话')).not.toBeInTheDocument();
  });

  it('syncs the URL to the page returned by the server when it clamps a page', async () => {
    state.params = new URLSearchParams('page=99');
    state.useSessionPage.mockReturnValue({
      data: pageData({
        page: 50,
        max_page: 50,
        page_count: 50,
        approx_total: 1000,
      }),
      loading: false,
      fetching: false,
      error: null,
      refresh,
    });

    await renderPage();

    await vi.waitFor(() => expect(state.setSearchParams).toHaveBeenCalled());
    const lastCall = state.setSearchParams.mock.calls.at(-1);
    const next = lastCall?.[0] as URLSearchParams;
    expect(next.get('page')).toBe('50');
  });
});
