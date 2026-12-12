import { getIntl } from '@umijs/max';
import { useCallback, useEffect, useRef, useState } from 'react';

export type PagedPage<T, M = unknown> = {
  items: T[];
  next_cursor: string | null;
  total?: number;
  /** Response-level state that belongs to this page (for example enrichment
   * failures) and must not be confused with an empty result. */
  meta?: M;
};

export type PagedListState<T, M = unknown> = {
  items: T[];
  total: number | undefined;
  /** Response-level state of the page currently shown. */
  meta: M | undefined;
  /** 1-based index of the page currently shown. */
  page: number;
  loading: boolean;
  error: string;
  hasNext: boolean;
  hasPrev: boolean;
  /** Epoch ms of the last successful page load. Null before the first success, and after the filter changes. */
  lastSuccessAt: number | null;
  next: () => void;
  prev: () => void;
  /** Jump to a 1-based page. Later pages load in order because the API only returns a next cursor. */
  goTo: (page: number) => Promise<void>;
  reload: () => void;
};

/** Error copy that keeps a failed refresh distinct from an empty result. */
export function pagedFailureNote(error: string, lastSuccessAt: number | null) {
  const intl = getIntl();
  if (lastSuccessAt == null) {
    return intl.formatMessage(
      {
        id: 'hook.paged.notLoaded',
        defaultMessage: '{error}。尚未成功加载。',
      },
      { error },
    );
  }
  const time = new Date(lastSuccessAt).toLocaleString();
  return intl.formatMessage(
    {
      id: 'hook.paged.refreshFailed',
      defaultMessage: '{error}。刷新失败，仍显示 {time} 的结果。',
    },
    { error, time },
  );
}

/**
 * Cursor pagination with backward navigation. Pages already visited are kept,
 * so "上一页" never refetches. Changing `key` (search text, filters) or calling
 * `reload` resets to the first page.
 */
export function usePagedList<T, M = unknown>(options: {
  key: string;
  fetcher: (cursor: string | null) => Promise<PagedPage<T, M>>;
  enabled?: boolean;
}): PagedListState<T, M> {
  const { key, fetcher, enabled = true } = options;
  const fetcherRef = useRef(fetcher);
  fetcherRef.current = fetcher;

  const [pages, setPages] = useState<PagedPage<T, M>[]>([]);
  const [index, setIndex] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [lastSuccessAt, setLastSuccessAt] = useState<number | null>(null);
  const [revision, setRevision] = useState(0);
  const requestRef = useRef(0);
  const keyRef = useRef(key);
  const enabledRef = useRef(enabled);

  const load = useCallback(async (target: number, cursor: string | null) => {
    const request = ++requestRef.current;
    setLoading(true);
    setError('');
    try {
      const result = await fetcherRef.current(cursor);
      if (request !== requestRef.current) return null;
      const page: PagedPage<T, M> = {
        items: result.items ?? [],
        next_cursor: result.next_cursor ?? null,
        total: result.total,
        meta: result.meta,
      };
      setPages((previous) => {
        const next = previous.slice(0, target);
        next[target] = page;
        return next;
      });
      setIndex(target);
      setLastSuccessAt(Date.now());
      return page;
    } catch (caught) {
      if (request !== requestRef.current) return null;
      setError(
        caught instanceof Error
          ? caught.message
          : getIntl().formatMessage({
              id: 'hook.paged.loadFailed',
              defaultMessage: '加载失败',
            }),
      );
      return null;
    } finally {
      if (request === requestRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const filterChanged =
      keyRef.current !== key || enabledRef.current !== enabled;
    keyRef.current = key;
    enabledRef.current = enabled;

    if (!enabled) {
      requestRef.current += 1;
      setPages([]);
      setIndex(0);
      setLoading(false);
      setError('');
      setLastSuccessAt(null);
      return;
    }
    // 筛选变化时清空，避免把上一组条件的结果当成新结果。
    // 仅刷新失败时保留已加载页，等本次请求成功再替换。
    if (filterChanged) {
      setPages([]);
      setIndex(0);
      setLastSuccessAt(null);
    }
    void load(0, null);
  }, [enabled, key, revision, load]);

  const current = pages[index];

  const next = useCallback(() => {
    const page = pages[index];
    if (!page?.next_cursor || loading) return;
    if (pages[index + 1]) {
      setIndex(index + 1);
      return;
    }
    void load(index + 1, page.next_cursor);
  }, [pages, index, loading, load]);

  const prev = useCallback(() => {
    if (index === 0 || loading) return;
    setIndex(index - 1);
  }, [index, loading]);

  const goTo = useCallback(
    async (targetPage: number) => {
      const target = targetPage - 1;
      if (target < 0 || loading) return;
      if (pages[target]) {
        setIndex(target);
        return;
      }
      let last = pages.length - 1;
      let cursor = pages[last]?.next_cursor ?? null;
      while (cursor && last < target) {
        const loaded = await load(last + 1, cursor);
        if (!loaded) return;
        last += 1;
        cursor = loaded.next_cursor;
      }
    },
    [pages, loading, load],
  );

  const reload = useCallback(() => setRevision((value) => value + 1), []);

  return {
    items: current?.items ?? [],
    total: current?.total,
    meta: current?.meta,
    page: index + 1,
    loading,
    error,
    hasNext: Boolean(current?.next_cursor),
    hasPrev: index > 0,
    lastSuccessAt,
    next,
    prev,
    goTo,
    reload,
  };
}
