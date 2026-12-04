import { history, useParams, useSearchParams } from '@umijs/max';
import { useEffect } from 'react';

/**
 * 旧终端详情链接的兼容入口：`/runtime/sessions/terminals/:endpointId`
 * 重定向到 `?endpoint=` 筛选的会话浏览器，并保留 session 等已有参数。
 */
export default function LegacyTerminalRedirect() {
  const { endpointId } = useParams<{ endpointId?: string }>();
  const [searchParams] = useSearchParams();

  useEffect(() => {
    const next = new URLSearchParams(searchParams);
    next.delete('view');
    next.delete('page');
    if (endpointId) {
      next.set('endpoint', endpointId);
    } else {
      next.delete('endpoint');
    }
    const query = next.toString();
    history.replace(`/runtime/sessions${query ? `?${query}` : ''}`);
  }, [endpointId, searchParams]);

  return null;
}
