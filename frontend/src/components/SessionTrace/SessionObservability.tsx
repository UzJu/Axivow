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
  type SessionTrace,
} from '@/services/axivow/runtime';
import SessionTraceWorkspace from './SessionTraceWorkspace';

type Props = {
  sessionId: string;
  showTerminalLink?: boolean;
};

export default function SessionObservability({
  sessionId,
  showTerminalLink = false,
}: Props) {
  const [trace, setTrace] = useState<SessionTrace | null>(null);
  const [conversation, setConversation] = useState<ConversationPage | null>(
    null,
  );
  const [conversationError, setConversationError] = useState<string | null>(
    null,
  );
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [alertTotal, setAlertTotal] = useState(0);

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const [sessionTrace, endpointPage, conversationResult] =
          await Promise.all([
            getSessionTrace(sessionId),
            listRuntimeEndpoints(),
            // 对话与 trace 并行加载；对话失败不阻断执行图等已有排查入口。
            getSessionConversation(sessionId)
              .then((page) => ({
                page,
                error: null as string | null,
              }))
              .catch((err: unknown) => ({
                page: null,
                error: err instanceof Error ? err.message : '加载对话失败',
              })),
          ]);
        setTrace(sessionTrace);
        setEndpoints(endpointPage.items ?? []);
        // 刷新失败时保留上一次的对话内容，只提示错误。
        if (conversationResult.page) {
          setConversation(conversationResult.page);
        }
        setConversationError(conversationResult.error);
        setError(null);
      } catch (err: unknown) {
        setError(err instanceof Error ? err.message : '加载会话失败');
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [sessionId],
  );

  useEffect(() => {
    void load();
  }, [load]);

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

  // Active sessions stream change notifications; each notification triggers a
  // debounced metadata refetch so spans are re-derived server-side.
  useEffect(() => {
    if (trace?.session.status !== 'active') return;
    let timer: number | undefined;
    const close = openSessionStream(sessionId, () => {
      if (timer) return;
      timer = window.setTimeout(() => {
        timer = undefined;
        void load(true);
      }, 800);
    });
    return () => {
      close();
      if (timer) window.clearTimeout(timer);
    };
  }, [sessionId, trace?.session.status, load]);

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

  if (loading) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error) {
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
      </Space>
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
