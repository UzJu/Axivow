import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SessionPage } from '../types';
import SessionWorkbench from './SessionWorkbench';

const state = vi.hoisted(() => ({
  params: new URLSearchParams(),
  paramsValue: {} as Record<string, string | undefined>,
  setSearchParams: vi.fn(),
  useSessionPage: vi.fn(),
  useSessionSummary: vi.fn(),
  useSessionRefresh: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@umijs/max')>();
  return {
    ...actual,
    useSearchParams: () => [state.params, state.setSearchParams],
    useParams: () => state.paramsValue,
    history: { ...actual.history, push: vi.fn(), replace: vi.fn() },
  };
});

vi.mock('../use-session-page', () => ({
  useSessionPage: state.useSessionPage,
}));
vi.mock('../use-session-summary', () => ({
  useSessionSummary: state.useSessionSummary,
}));
vi.mock('../use-session-refresh', () => ({
  useSessionRefresh: state.useSessionRefresh,
}));
vi.mock('@/services/axivow/runtime', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/runtime')>();
  return {
    ...actual,
    listRuntimeEndpoints: vi
      .fn()
      .mockResolvedValue({ items: [], next_cursor: null }),
  };
});

function pageData(pageNumber: number): SessionPage {
  return {
    items: [],
    page: pageNumber,
    page_size: 20,
    approx_total: 500,
    page_count: 25,
    max_page: 50,
    truncated: false,
    count_precision: 'approx',
    as_of: '2026-12-11T08:00:00.000Z',
    has_newer: false,
    query_id: 'q-1',
    server_time: '2026-12-11T08:00:01.000Z',
  };
}

const pageCache = new Map<number, SessionPage>();

function cachedPageData(pageNumber: number): SessionPage {
  let data = pageCache.get(pageNumber);
  if (!data) {
    data = pageData(pageNumber);
    pageCache.set(pageNumber, data);
  }
  return data;
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  pageCache.clear();
  state.params = new URLSearchParams();
  state.paramsValue = {};
  state.useSessionPage.mockImplementation(
    (query: { page: number }) => ({
      // 翻页请求期间 React Query 用 keepPreviousData 保留上一页数据。
      // data 引用必须稳定，否则 workbench 的 effect 会反复触发。
      data: cachedPageData(1),
      isPlaceholder: query.page !== 1,
      loading: false,
      fetching: query.page !== 1,
      error: null,
      refresh: vi.fn(),
    }),
  );
  state.useSessionSummary.mockReturnValue({
    data: {
      approx_total: 500,
      approx_active: 10,
      approx_ended: 490,
      approx_risky: 3,
      approx_coverage_gaps: 7,
      online_endpoints: 1,
      total_endpoints: 1,
      as_of: '2026-12-11T08:00:00.000Z',
      count_precision: 'approx',
    },
    loading: false,
    error: null,
    refresh: vi.fn(),
  });
  state.useSessionRefresh.mockReturnValue({
    data: { items: [] },
    loading: false,
    error: null,
    refresh: vi.fn(),
  });
});

describe('SessionWorkbench pagination', () => {
  it('keeps the requested page while the previous page is still placeholder data', async () => {
    await render(
      <AntApp>
        <SessionWorkbench />
      </AntApp>,
    );

    await page.getByRole('listitem', { name: '2' }).click();
    await new Promise((resolve) => setTimeout(resolve, 100));

    const queries = state.useSessionPage.mock.calls.map(
      (call) => (call[0] as { page: number }).page,
    );
    expect(queries).toContain(2);
    // 占位数据带的是第 1 页，不能据此把页码改回旧页。
    expect(state.useSessionPage.mock.calls.at(-1)?.[0]).toMatchObject({
      page: 2,
    });
  });
});
