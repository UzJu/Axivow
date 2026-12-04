import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement, type ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderHook } from 'vitest-browser-react';
import type { NewSessionCountParams } from '@/services/axivow/runtime';
import type { NewSessionCount } from './types';
import { useNewSessions } from './use-new-sessions';

const api = vi.hoisted(() => ({
  getNewSessionCount: vi.fn<
    (params: NewSessionCountParams, signal?: AbortSignal) => Promise<NewSessionCount>
  >(),
  listSessionPage: vi.fn(),
}));

vi.mock('@/services/axivow/runtime', () => ({
  getNewSessionCount: api.getNewSessionCount,
  listSessionPage: api.listSessionPage,
}));

const AS_OF = '2026-12-04T10:00:00.000Z';

function newCount(overrides: Partial<NewSessionCount> = {}): NewSessionCount {
  return {
    count: 3,
    since: AS_OF,
    latest_as_of: '2026-12-04T10:01:00.000Z',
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
  api.getNewSessionCount.mockResolvedValue(newCount());
});

describe('useNewSessions', () => {
  it('does not query before a snapshot exists', async () => {
    const client = createClient();
    const { result } = await renderHook(
      () => useNewSessions({ asOf: undefined }),
      { wrapper: wrapper(client) },
    );

    expect(api.getNewSessionCount).not.toHaveBeenCalled();
    expect(result.current.count).toBe(0);
  });

  it('counts sessions since the current as_of', async () => {
    const client = createClient();
    const { result } = await renderHook(
      () => useNewSessions({ asOf: AS_OF, endpointId: 'ep-1' }),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.count).toBe(3));

    const params = api.getNewSessionCount.mock.calls[0][0];
    expect(params).toMatchObject({ since: AS_OF, endpoint_id: 'ep-1' });
    expect(api.getNewSessionCount.mock.calls[0][1]).toBeInstanceOf(AbortSignal);
  });

  it('refreshes the count without touching the list', async () => {
    const client = createClient();
    const { result, act } = await renderHook(
      () => useNewSessions({ asOf: AS_OF }),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.count).toBe(3));

    api.getNewSessionCount.mockResolvedValueOnce(newCount({ count: 5 }));
    await act(() => result.current.refresh());

    await vi.waitFor(() => expect(result.current.count).toBe(5));
    expect(api.getNewSessionCount).toHaveBeenCalledTimes(2);
  });

  it('surfaces a readable error while keeping the last count', async () => {
    const client = createClient();
    const { result, act } = await renderHook(
      () => useNewSessions({ asOf: AS_OF }),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.count).toBe(3));

    api.getNewSessionCount.mockRejectedValueOnce({
      response: { status: 400, data: { code: 'query_too_broad' } },
    });
    await act(() => result.current.refresh());

    await vi.waitFor(() =>
      expect(result.current.error).toContain('查询范围过大'),
    );
    expect(result.current.count).toBe(3);
  });
});
