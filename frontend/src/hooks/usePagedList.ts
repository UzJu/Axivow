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
  next: () => void;
  prev: () => void;
  reload: () => void;
};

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
  const [revision, setRevision] = useState(0);
  const requestRef = useRef(0);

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
    } catch (caught) {
      if (request !== requestRef.current) return;
      setError(caught instanceof Error ? caught.message : '加载失败');
    } finally {
      if (request === requestRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!enabled) {
      requestRef.current += 1;
      setPages([]);
      setIndex(0);
      setLoading(false);
      setError('');
      return;
    }
    setPages([]);
    setIndex(0);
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
    next,
    prev,
    reload,
  };
}
