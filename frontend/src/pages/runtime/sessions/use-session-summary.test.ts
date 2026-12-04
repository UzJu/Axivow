import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement, type ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderHook } from 'vitest-browser-react';
import type { SessionSummaryParams } from '@/services/axivow/runtime';
import type { SessionSummary } from './types';
import { useSessionSummary } from './use-session-summary';

const api = vi.hoisted(() => ({
  getSessionSummary: vi.fn<
    (params: SessionSummaryParams, signal?: AbortSignal) => Promise<SessionSummary>
  >(),
  listSessionPage: vi.fn(),
}));

vi.mock('@/services/axivow/runtime', () => ({
  getSessionSummary: api.getSessionSummary,
  listSessionPage: api.listSessionPage,
}));

const AS_OF = '2026-12-04T10:00:00.000Z';

function summary(overrides: Partial<SessionSummary> = {}): SessionSummary {
  return {
    approx_total: 10,
    approx_active: 2,
    approx_risky: 1,
    approx_coverage_gaps: 0,
    online_endpoints: 3,
    total_endpoints: 4,
    as_of: AS_OF,
    count_precision: 'approx',
    query_id: 'q-1',
    ...overrides,
  };
}

function createClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: Infinity, staleTime: Infinity },
    },
  });
}

function wrapper(client: QueryClient) {
  return ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client }, children);
}

beforeEach(() => {
  vi.clearAllMocks();
  api.getSessionSummary.mockResolvedValue(summary());
});

describe('useSessionSummary', () => {
  it('queries with the range window and same filters as the list', async () => {
    const client = createClient();
    const { result } = await renderHook(
      () =>
        useSessionSummary({
          range: '7d',
          endpointId: 'ep-1',
          status: 'active',
          search: ' build ',
        }),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() =>
      expect(result.current.data?.approx_total).toBe(10),
    );

    const params = api.getSessionSummary.mock.calls[0][0];
    expect(params).toMatchObject({
      endpoint_id: 'ep-1',
      status: 'active',
      q: 'build',
    });
    expect(params.risk).toBeUndefined();
    expect(typeof params.from).toBe('string');
    expect(typeof params.to).toBe('string');
    expect(
      new Date(params.to as string).getTime() -
        new Date(params.from as string).getTime(),
    ).toBe(7 * 24 * 3600_000);
    expect(api.getSessionSummary.mock.calls[0][1]).toBeInstanceOf(AbortSignal);
  });

  it('refetches on refresh and keeps the query independent', async () => {
    const client = createClient();
    const { result, act } = await renderHook(
      () => useSessionSummary({ range: '24h' }),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() =>
      expect(result.current.data?.approx_total).toBe(10),
    );

    api.getSessionSummary.mockResolvedValueOnce(summary({ approx_total: 11 }));
    await act(() => result.current.refresh());

    await vi.waitFor(() =>
      expect(result.current.data?.approx_total).toBe(11),
    );
    expect(api.getSessionSummary).toHaveBeenCalledTimes(2);
  });

  it('turns query_too_broad into readable Chinese', async () => {
    api.getSessionSummary.mockRejectedValue({
      response: { status: 400, data: { code: 'query_too_broad' } },
    });

    const client = createClient();
    const { result } = await renderHook(
      () => useSessionSummary({ range: '30d' }),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() =>
      expect(result.current.error).toContain('查询范围过大'),
    );
  });
});
