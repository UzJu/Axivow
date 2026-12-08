import { getIntl } from '@umijs/max';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useSessionRefresh } from '@/pages/runtime/sessions/use-session-refresh';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import {
  type Capability,
  getSessionConversation,
  getSessionTrace,
  listRuntimeEndpoints,
  openSessionStream,
  type RuntimeEndpoint,
} from '@/services/axivow/runtime';

const ENDPOINT_REFRESH_KEY = 'runtime-endpoints';

/**
 * 会话工作区与旧详情页共用的数据读取。会话 trace、对话、端点元信息使用
 * 各自的刷新调度器：手动刷新或 SSE 只重读会话，不重复拉取端点能力。
 */
export function useSessionTraceData(sessionId: string) {
  const {
    data: loaded,
    error,
    loading,
    refresh,
    refreshWith,
  } = useSessionRefresh(sessionId, async (id) => {
    const [sessionTrace, conversationResult] = await Promise.all([
      getSessionTrace(id),
      // 对话与 trace 并行加载；对话失败不阻断执行图等已有排查入口。
      getSessionConversation(id)
        .then((page) => ({ page, error: null as string | null }))
        .catch((err: unknown) => ({
          page: null,
          error:
            err instanceof Error
              ? err.message
              : getIntl().formatMessage({
                  id: 'component.sessionTrace.view.loadConversationFailed',
                  defaultMessage: '加载对话失败',
                }),
        })),
    ]);
    return {
      trace: sessionTrace,
      conversation: conversationResult.page,
      conversationError: conversationResult.error,
    };
  });
  const { data: endpointPage } = useSessionRefresh(ENDPOINT_REFRESH_KEY, () =>
    listRuntimeEndpoints(),
  );
  const trace = loaded?.trace;
  const conversation = loaded?.conversation;
  const conversationError = loaded?.conversationError;
  const [alertTotal, setAlertTotal] = useState(0);
  // cursor_expired 后重新订阅：服务端游标锚点被清理时，旧连接不能继续增量。
  const [streamEpoch, setStreamEpoch] = useState(0);

  const endpoints: RuntimeEndpoint[] = useMemo(
    () => endpointPage?.items ?? [],
    [endpointPage],
  );

  // 会话到告警的反向入口：只有原生 session_id 才与告警作用域可确认关联。
  useEffect(() => {
    const nativeSessionId = trace?.session.native_session_id;
    if (!nativeSessionId) {
      setAlertTotal(0);
      return;
    }
    let cancelled = false;
    listRuntimeAlerts({ session_id: nativeSessionId, limit: 1, offset: 0 })
      .then((page) => {
        if (!cancelled) setAlertTotal(page?.total ?? 0);
      })
      .catch(() => {
        if (!cancelled) setAlertTotal(0);
      });
    return () => {
      cancelled = true;
    };
  }, [trace?.session.native_session_id]);

  const status = trace?.session.status;
  const subscribe = status === 'active' || status === 'resumed';

  useEffect(() => {
    if (!subscribe) return;
    // SSE 只负责提前触发；真正的读取仍然走串行调度器，避免并发 trace 请求。
    const close = openSessionStream(
      sessionId,
      () => refreshWith('sse'),
      () => {
        // end 之后仍完整重查一次：结束时的迟到事件不会出现在流里。
        refresh();
      },
      () => {
        refresh();
        setStreamEpoch((value) => value + 1);
      },
    );
    return () => close();
  }, [sessionId, subscribe, streamEpoch, refresh, refreshWith]);

  const endpoint = useMemo(
    () =>
      trace
        ? endpoints.find((item) => item.id === trace.session.endpoint_id)
        : undefined,
    [endpoints, trace],
  );

  const capabilities = useMemo(
    () =>
      endpoint?.capabilities?.filter(
        (cap) => cap.agent_product === trace?.session.agent_product,
      ),
    [endpoint, trace],
  );

  const refreshAll = useCallback(() => {
    refresh();
  }, [refresh]);

  return {
    trace,
    conversation,
    conversationError,
    endpoint,
    capabilities: capabilities as Capability[] | undefined,
    alertTotal,
    loading,
    error,
    refresh: refreshAll,
  };
}
