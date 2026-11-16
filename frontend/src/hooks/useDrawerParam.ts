import { useSearchParams } from '@umijs/max';
import { useCallback } from 'react';

/**
 * Keeps a drawer id in the URL query so a deep link, refresh or back button
 * restores the same drawer. Writes use replace so closing a drawer does not
 * fill the history stack.
 */
export function useDrawerParam(
  param: string,
): [string | undefined, (value?: string) => void] {
  const [searchParams, setSearchParams] = useSearchParams();
  const value = searchParams.get(param) ?? undefined;
  const setValue = useCallback(
    (next?: string) => {
      const params = new URLSearchParams(searchParams);
      if (next) {
        params.set(param, next);
      } else {
        params.delete(param);
      }
      setSearchParams(params, { replace: true });
    },
    [param, searchParams, setSearchParams],
  );
  return [value, setValue];
}
