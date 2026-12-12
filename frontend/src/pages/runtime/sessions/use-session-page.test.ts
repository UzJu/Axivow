import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement, type ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderHook } from 'vitest-browser-react';
import type { SessionPageParams } from '@/services/axivow/runtime';
import type { SessionPage, SessionQuery } from './types';
import { useSessionPage } from './use-session-page';

const api = vi.hoisted(() => ({
  listSessionPage: vi.fn<
    (params: SessionPageParams, signal?: AbortSignal) => Promise<SessionPage>
  >(),
}));

vi.mock('@/services/axivow/runtime', () => ({
  listSessionPage: api.listSessionPage,
}));

const SNAPSHOT = '2026-12-04T10:00:00.000Z';

function sessionPage(overrides: Partial<SessionPage> = {}): SessionPage {
  return {
    items: [],
    page: 1,
    page_size: 20,
    max_page: 200,
    truncated: false,
    count_precision: 'approx',
    as_of: SNAPSHOT,
    has_newer: false,
    query_id: 'q-1',
    server_time: '2026-12-04T10:00:01.000Z',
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

type Props = { page: number; endpointId?: string };

function baseQuery(props: Props): SessionQuery {
  return {
    page: props.page,
    pageSize: 20,
    range: '24h',
    order: 'recent',
    endpointId: props.endpointId,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  api.listSessionPage.mockImplementation(
    async (params: SessionPageParams) =>
      sessionPage({
        page: params.page,
        as_of: params.as_of ?? SNAPSHOT,
        range: params.from
          ? { from: params.from, to: params.as_of ?? SNAPSHOT }
          : undefined,
      }),
  );
});

describe('useSessionPage', () => {
  it('starts a snapshot without as_of, pages with it, and refreshes from page 1', async () => {
    const client = createClient();
    const { result, rerender, act } = await renderHook(
      (props: Props = { page: 1 }) => useSessionPage(baseQuery(props)),
      { initialProps: { page: 1 } as Props, wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.data?.page).toBe(1));
    expect(result.current.loading).toBe(false);

    const first = api.listSessionPage.mock.calls[0][0];
    expect(first).toMatchObject({
      page: 1,
      page_size: 20,
      order: 'recent',
      as_of: undefined,
    });
    expect(typeof first.from).toBe('string');
    // 首屏不发送 to：由后端把 to 默认成快照 as_of。
    expect(first.to).toBeUndefined();
    expect(api.listSessionPage.mock.calls[0][1]).toBeInstanceOf(AbortSignal);

    await rerender({ page: 2 });
    await vi.waitFor(() => expect(api.listSessionPage).toHaveBeenCalledTimes(2));
    const second = api.listSessionPage.mock.calls[1][0];
    expect(second.page).toBe(2);
    expect(second.as_of).toBe(SNAPSHOT);
    // 后续页复用首屏 from，而不是按 as_of 重算窗口。
    expect(second.from).toBe(first.from);
    expect(second.to).toBeUndefined();

    await act(() => result.current.refresh());
    await vi.waitFor(() => expect(api.listSessionPage).toHaveBeenCalledTimes(3));
    const third = api.listSessionPage.mock.calls[2][0];
    expect(third.page).toBe(1);
    expect(third.as_of).toBeUndefined();
    expect(third.to).toBeUndefined();
  });

  it('reuses the same snapshot when returning from page 2 to page 1', async () => {
    const client = createClient();
    const { result, rerender } = await renderHook(
      (props: Props = { page: 1 }) => useSessionPage(baseQuery(props)),
      { initialProps: { page: 1 } as Props, wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.data?.page).toBe(1));
    expect(api.listSessionPage.mock.calls[0][0].as_of).toBeUndefined();

    await rerender({ page: 2 });
    await vi.waitFor(() => expect(result.current.data?.page).toBe(2));
    expect(api.listSessionPage.mock.calls[1][0].as_of).toBe(SNAPSHOT);
    expect(api.listSessionPage.mock.calls[1][0].from).toBe(
      api.listSessionPage.mock.calls[0][0].from,
    );

    await rerender({ page: 1 });
    await vi.waitFor(() => expect(result.current.data?.page).toBe(1));
    // 快照内返回第 1 页不应重新开启快照或发起新请求。
    expect(api.listSessionPage).toHaveBeenCalledTimes(2);
  });

  it('refresh opens a new snapshot and later pages use the new as_of', async () => {
    const refreshedAsOf = '2026-12-04T11:00:00.000Z';
    api.listSessionPage
      .mockImplementationOnce(async () =>
        sessionPage({ page: 1, as_of: SNAPSHOT }),
      )
      .mockImplementationOnce(async () =>
        sessionPage({ page: 1, as_of: refreshedAsOf }),
      )
      .mockImplementation(async (params) =>
        sessionPage({
          page: params.page,
          as_of: params.as_of ?? refreshedAsOf,
        }),
      );

    const client = createClient();
    const { result, rerender, act } = await renderHook(
      (props: Props = { page: 1 }) => useSessionPage(baseQuery(props)),
      { initialProps: { page: 1 } as Props, wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.data?.as_of).toBe(SNAPSHOT));

    const firstFrom = api.listSessionPage.mock.calls[0][0].from;
    expect(typeof firstFrom).toBe('string');
    expect(api.listSessionPage.mock.calls[0][0].to).toBeUndefined();

    // 等待时钟前进，确保 refresh 重新计算的 from 与首屏不同。
    await new Promise((resolve) => setTimeout(resolve, 5));
    await act(() => result.current.refresh());
    await vi.waitFor(() =>
      expect(result.current.data?.as_of).toBe(refreshedAsOf),
    );
    const refreshedFrom = api.listSessionPage.mock.calls[1][0].from;
    expect(typeof refreshedFrom).toBe('string');
    expect(new Date(refreshedFrom as string).getTime()).toBeGreaterThan(
      new Date(firstFrom as string).getTime(),
    );
    expect(api.listSessionPage.mock.calls[1][0].page).toBe(1);
    expect(api.listSessionPage.mock.calls[1][0].as_of).toBeUndefined();
    expect(api.listSessionPage.mock.calls[1][0].to).toBeUndefined();

    await rerender({ page: 2 });
    await vi.waitFor(() => expect(result.current.data?.page).toBe(2));
    expect(api.listSessionPage.mock.calls[2][0].as_of).toBe(refreshedAsOf);
    // 新快照的后续页复用 refresh 后的 from。
    expect(api.listSessionPage.mock.calls[2][0].from).toBe(refreshedFrom);
    expect(api.listSessionPage.mock.calls[2][0].to).toBeUndefined();
  });

  it('starts a new snapshot when returning to a previously used filter', async () => {
    const firstAsOf = '2026-12-04T10:00:00.000Z';
    const secondAsOf = '2026-12-04T10:05:00.000Z';
    const thirdAsOf = '2026-12-04T10:10:00.000Z';
    api.listSessionPage
      .mockImplementationOnce(async () =>
        sessionPage({ page: 1, as_of: firstAsOf }),
      )
      .mockImplementationOnce(async () =>
        sessionPage({ page: 1, as_of: secondAsOf }),
      )
      .mockImplementationOnce(async () =>
        sessionPage({ page: 1, as_of: thirdAsOf }),
      )
      .mockImplementation(async (params) =>
        sessionPage({ page: params.page, as_of: params.as_of ?? thirdAsOf }),
      );

    const client = createClient();
    const { result, rerender } = await renderHook(
      (props: Props = { page: 1 }) => useSessionPage(baseQuery(props)),
      { initialProps: { page: 1 } as Props, wrapper: wrapper(client) },
    );

    await vi.waitFor(() =>
      expect(result.current.data?.as_of).toBe(firstAsOf),
    );

    await rerender({ page: 1, endpointId: 'ep-1' });
    await vi.waitFor(() =>
      expect(result.current.data?.as_of).toBe(secondAsOf),
    );

    await rerender({ page: 1, endpointId: undefined });
    await vi.waitFor(() =>
      expect(result.current.data?.as_of).toBe(thirdAsOf),
    );
    expect(api.listSessionPage).toHaveBeenCalledTimes(3);
    expect(api.listSessionPage.mock.calls[2][0].as_of).toBeUndefined();
  });

  it('starts a new snapshot when a filter changes', async () => {
    const client = createClient();
    const { result, rerender } = await renderHook(
      (props: Props = { page: 1 }) => useSessionPage(baseQuery(props)),
      { initialProps: { page: 1 } as Props, wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.data?.page).toBe(1));

    await rerender({ page: 1, endpointId: 'ep-1' });
    await vi.waitFor(() => expect(api.listSessionPage).toHaveBeenCalledTimes(2));

    const second = api.listSessionPage.mock.calls[1][0];
    expect(second.as_of).toBeUndefined();
    expect(second.endpoint_id).toBe('ep-1');
    expect(second.page).toBe(1);
  });

  it('keeps the previous page while the next page is loading', async () => {
    let resolveNext: ((value: SessionPage) => void) | undefined;
    api.listSessionPage
      .mockResolvedValueOnce(sessionPage({ page: 1 }))
      .mockImplementationOnce(
        () =>
          new Promise<SessionPage>((resolve) => {
            resolveNext = resolve;
          }),
      );

    const client = createClient();
    const { result, rerender, act } = await renderHook(
      (props: Props = { page: 1 }) => useSessionPage(baseQuery(props)),
      { initialProps: { page: 1 } as Props, wrapper: wrapper(client) },
    );

    await vi.waitFor(() => expect(result.current.data?.page).toBe(1));

    await rerender({ page: 2 });
    await vi.waitFor(() => expect(result.current.fetching).toBe(true));
    expect(result.current.loading).toBe(false);
    expect(result.current.data?.page).toBe(1);
    // 上一页数据此时是占位数据；调用方据此区分服务端夹页与请求进行中。
    expect(result.current.isPlaceholder).toBe(true);

    await act(() => {
      resolveNext?.(sessionPage({ page: 2 }));
    });
    await vi.waitFor(() => expect(result.current.data?.page).toBe(2));
    expect(result.current.isPlaceholder).toBe(false);
  });

  it('turns page_out_of_range into readable Chinese', async () => {
    api.listSessionPage.mockRejectedValue({
      response: {
        status: 400,
        data: { code: 'page_out_of_range', message: 'page out of range' },
      },
    });

    const client = createClient();
    const { result } = await renderHook(() => useSessionPage(baseQuery({ page: 9 })), {
      wrapper: wrapper(client),
    });

    await vi.waitFor(() =>
      expect(result.current.error).toContain('页码超出范围'),
    );
  });

  it('turns query_too_broad into readable Chinese', async () => {
    api.listSessionPage.mockRejectedValue({
      response: { status: 400, data: { code: 'query_too_broad' } },
    });

    const client = createClient();
    const { result } = await renderHook(
      () => useSessionPage(baseQuery({ page: 1 })),
      { wrapper: wrapper(client) },
    );

    await vi.waitFor(() =>
      expect(result.current.error).toContain('查询范围过大'),
    );
  });
});
