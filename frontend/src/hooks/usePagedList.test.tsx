import { describe, expect, it, vi } from 'vitest';
import { renderHook } from 'vitest-browser-react';
import type { PagedPage } from './usePagedList';
import { usePagedList } from './usePagedList';

type Row = { id: string };

function fetcherFrom(pages: Record<string, PagedPage<Row>>) {
  return vi.fn(async (cursor: string | null) => {
    const page = pages[cursor ?? 'first'];
    if (!page) throw new Error(`unexpected cursor ${cursor}`);
    return page;
  });
}

describe('usePagedList', () => {
  it('pages forward with cursors and back without refetching', async () => {
    const fetcher = fetcherFrom({
      first: { items: [{ id: 'a' }], next_cursor: 'c1', total: 3 },
      c1: { items: [{ id: 'b' }], next_cursor: 'c2', total: 3 },
    });
    const { result, act } = await renderHook(
      ({ key }: { key?: string } = {}) =>
        usePagedList<Row>({ key: key ?? 'skill', fetcher }),
      { initialProps: { key: 'skill' } },
    );

    await vi.waitFor(() => expect(result.current.items).toHaveLength(1));
    expect(result.current.total).toBe(3);
    expect(result.current.hasNext).toBe(true);
    expect(result.current.hasPrev).toBe(false);
    expect(fetcher).toHaveBeenCalledWith(null);

    await act(() => result.current.next());
    await vi.waitFor(() => expect(result.current.items[0]?.id).toBe('b'));
    expect(result.current.page).toBe(2);
    expect(result.current.hasPrev).toBe(true);

    await act(() => result.current.prev());
    expect(result.current.items[0]?.id).toBe('a');
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it('resets to the first page when the key changes', async () => {
    const fetcher = fetcherFrom({
      first: { items: [{ id: 'a' }], next_cursor: 'c1', total: 1 },
      c1: { items: [{ id: 'b' }], next_cursor: null, total: 1 },
    });
    const { result, rerender, act } = await renderHook(
      ({ key }: { key?: string } = {}) =>
        usePagedList<Row>({ key: key ?? 'skill', fetcher }),
      { initialProps: { key: 'skill' } },
    );

    await vi.waitFor(() => expect(result.current.items).toHaveLength(1));
    await act(() => result.current.next());
    await vi.waitFor(() => expect(result.current.items[0]?.id).toBe('b'));

    await rerender({ key: 'codex:skill' });
    await vi.waitFor(() => expect(result.current.items[0]?.id).toBe('a'));
    expect(result.current.page).toBe(1);
    expect(fetcher).toHaveBeenLastCalledWith(null);
  });

  it('surfaces errors and can reload', async () => {
    const fetcher = vi.fn<(cursor: string | null) => Promise<PagedPage<Row>>>();
    fetcher
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValueOnce({
        items: [{ id: 'a' }],
        next_cursor: null,
        total: 1,
      });
    const { result, act } = await renderHook(() =>
      usePagedList<Row>({ key: 'skill', fetcher }),
    );

    await vi.waitFor(() => expect(result.current.error).toBe('boom'));
    await act(() => result.current.reload());
    await vi.waitFor(() => expect(result.current.items[0]?.id).toBe('a'));
    expect(result.current.error).toBe('');
    expect(result.current.lastSuccessAt).not.toBeNull();
  });

  it('keeps the loaded page when a reload fails', async () => {
    const fetcher = vi.fn<(cursor: string | null) => Promise<PagedPage<Row>>>();
    fetcher
      .mockResolvedValueOnce({
        items: [{ id: 'a' }],
        next_cursor: null,
        total: 1,
      })
      .mockRejectedValueOnce(new Error('boom'));
    const { result, act } = await renderHook(() =>
      usePagedList<Row>({ key: 'skill', fetcher }),
    );

    await vi.waitFor(() => expect(result.current.items[0]?.id).toBe('a'));
    const loadedAt = result.current.lastSuccessAt;
    expect(loadedAt).not.toBeNull();

    await act(() => result.current.reload());
    await vi.waitFor(() => expect(result.current.error).toBe('boom'));
    expect(result.current.items[0]?.id).toBe('a');
    expect(result.current.lastSuccessAt).toBe(loadedAt);
  });

  it('drops the previous page when the filter key changes', async () => {
    const fetcher = vi.fn<(cursor: string | null) => Promise<PagedPage<Row>>>();
    fetcher
      .mockResolvedValueOnce({
        items: [{ id: 'a' }],
        next_cursor: null,
        total: 1,
      })
      .mockRejectedValueOnce(new Error('missing'));
    const { result, rerender } = await renderHook(
      ({ key }: { key?: string } = {}) =>
        usePagedList<Row>({ key: key ?? 'skill', fetcher }),
      { initialProps: { key: 'skill' } },
    );

    await vi.waitFor(() => expect(result.current.items[0]?.id).toBe('a'));
    await rerender({ key: 'other' });
    await vi.waitFor(() => expect(result.current.error).toBe('missing'));
    expect(result.current.items).toEqual([]);
    expect(result.current.lastSuccessAt).toBeNull();
  });
});
