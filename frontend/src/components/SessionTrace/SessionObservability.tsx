import { Link } from '@umijs/max';
import { Alert, Button, Flex, Space, Spin, Tag, Typography } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import {
  getSessionConversation,
  getSessionTrace,
  listRuntimeEndpoints,
  openSessionStream,
  type ConversationPage,
  type RuntimeEndpoint,
} from '@/services/axivow/runtime';
import { useSessionRefresh } from '@/pages/runtime/sessions/use-session-refresh';
import SessionTraceWorkspace from './SessionTraceWorkspace';

type Props = {
  sessionId: string;
  showTerminalLink?: boolean;
};

const ENDPOINT_REFRESH_KEY = 'runtime-endpoints';

export default function SessionObservability({
  sessionId,
  showTerminalLink = false,
}: Props) {
  // 详情页与列表/终端页共用同一个刷新调度器：串行请求、隐藏页暂停、失败保留
  // 上一份成功画面、切换 Session 丢弃旧响应。端点元信息用独立键，不随每条
  // SSE 通知重复拉取。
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
          error: err instanceof Error ? err.message : '加载对话失败',
        })),
    ]);
    return {
      trace: sessionTrace,
      conversation: conversationResult.page,
      conversationError: conversationResult.error,
    };
  });
  const { data: endpointPage } = useSessionRefresh(
    ENDPOINT_REFRESH_KEY,
    () => listRuntimeEndpoints(),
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

  if (loading && !trace) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error && !trace) {
    return <Alert type="error" showIcon title={error} />;
  }
  if (!trace) {
    return <Alert type="warning" showIcon title="会话不存在或无权访问" />;
  }

  return (
    <Flex vertical gap="middle">
      <Space size={12} wrap>
        {showTerminalLink ? (
          <Link
            to={`/runtime/sessions/terminals/${trace.session.endpoint_id}?session=${trace.session.id}`}
          >
            <Button size="small">返回终端会话</Button>
          </Link>
        ) : null}
        <Typography.Text strong>会话</Typography.Text>
        <Typography.Text code>{trace.session.id}</Typography.Text>
        {trace.session.native_session_id && alertTotal > 0 ? (
          <Link
            to={`/runtime/alerts?session_id=${encodeURIComponent(
              trace.session.native_session_id,
            )}`}
          >
            <Tag color="red">相关告警 {alertTotal}</Tag>
          </Link>
        ) : null}
        <Button size="small" onClick={refreshAll} loading={loading}>
          刷新
        </Button>
      </Space>
      {error ? (
        <Alert
          type="warning"
          showIcon
          title="刷新失败，以下为上一次成功读取的结果"
          description={error}
        />
      ) : null}
      <SessionTraceWorkspace
        trace={trace}
        endpoint={endpoint}
        capabilities={capabilities}
        conversation={conversation}
        conversationError={conversationError}
      />
    </Flex>
  );
}
