import { Link } from '@umijs/max';
import { Alert, Button, Flex, Space, Spin, Typography } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  getSessionTrace,
  listRuntimeEndpoints,
  listRuntimeSessions,
  openSessionStream,
  type RuntimeEndpoint,
  type RuntimeSession,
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
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const [concurrent, setConcurrent] = useState<RuntimeSession[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const [sessionTrace, endpointPage] = await Promise.all([
          getSessionTrace(sessionId),
          listRuntimeEndpoints(),
        ]);
        setTrace(sessionTrace);
        setEndpoints(endpointPage.items ?? []);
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

  // Other active sessions on the same terminal/user are context only. There is
  // no native causal link across agent products.
  useEffect(() => {
    // biome-ignore lint/complexity/useOptionalChain: the explicit guard narrows trace for the body.
    if (!trace || trace.session.status !== 'active') {
      setConcurrent([]);
      return;
    }
    let cancelled = false;
    listRuntimeSessions({
      endpoint_id: trace.session.endpoint_id,
      os_user_id: trace.session.os_user_id,
      status: 'active',
      limit: 50,
    })
      .then((page) => {
        if (cancelled) return;
        setConcurrent(
          (page.items ?? []).filter((item) => item.id !== trace.session.id),
        );
      })
      .catch(() => {
        if (!cancelled) setConcurrent([]);
      });
    return () => {
      cancelled = true;
    };
  }, [
    trace?.session.id,
    trace?.session.status,
    trace?.session.endpoint_id,
    trace?.session.os_user_id,
  ]);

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
      </Space>
      {concurrent.length ? (
        <Alert
          type="info"
          showIcon
          title={`同一终端/用户下另有 ${concurrent.length} 个会话同时活跃（${[
            ...new Set(concurrent.map((item) => item.agent_product)),
          ].join(' / ')}）。跨产品不建立因果边，仅作时间重叠提示。`}
        />
      ) : null}
      <SessionTraceWorkspace
        trace={trace}
        endpoint={endpoint}
        capabilities={capabilities}
      />
    </Flex>
  );
}
