import { useCallback, useEffect, useRef, useState } from 'react';

export type PagedPage<T> = {
  items: T[];
  next_cursor: string | null;
  total?: number;
};

export type PagedListState<T> = {
  items: T[];
  total: number | undefined;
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
  reload: () => void;
};

/** Error copy that keeps a failed refresh distinct from an empty result. */
export function pagedFailureNote(error: string, lastSuccessAt: number | null) {
  if (lastSuccessAt == null) return `${error}。尚未成功加载。`;
  const time = new Date(lastSuccessAt).toLocaleString();
  return `${error}。刷新失败，仍显示 ${time} 的结果。`;
}

/**
 * Cursor pagination with backward navigation. Pages already visited are kept,
 * so "上一页" never refetches. Changing `key` (search text, filters) or calling
 * `reload` resets to the first page.
 */
export function usePagedList<T>(options: {
  key: string;
  fetcher: (cursor: string | null) => Promise<PagedPage<T>>;
  enabled?: boolean;
}): PagedListState<T> {
  const { key, fetcher, enabled = true } = options;
  const fetcherRef = useRef(fetcher);
  fetcherRef.current = fetcher;

  const [pages, setPages] = useState<PagedPage<T>[]>([]);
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
      if (request !== requestRef.current) return;
      setPages((previous) => {
        const next = previous.slice(0, target);
        next[target] = {
          items: result.items ?? [],
          next_cursor: result.next_cursor ?? null,
          total: result.total,
        };
        return next;
      });
      setIndex(target);
      setLastSuccessAt(Date.now());
    } catch (caught) {
      if (request !== requestRef.current) return;
      setError(caught instanceof Error ? caught.message : '加载失败');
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

  const reload = useCallback(() => setRevision((value) => value + 1), []);

  return {
    items: current?.items ?? [],
    total: current?.total,
    page: index + 1,
    loading,
    error,
    hasNext: Boolean(current?.next_cursor),
    hasPrev: index > 0,
    lastSuccessAt,
    next,
    prev,
    reload,
  };
}
