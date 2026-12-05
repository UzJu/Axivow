import { Link, useIntl } from '@umijs/max';
import { Alert, Button, Flex, Space, Spin, Tag, Typography } from 'antd';
import { useSessionTraceData } from './SessionTraceView';
import SessionTraceWorkspace from './SessionTraceWorkspace';

type Props = {
  sessionId: string;
  showTerminalLink?: boolean;
};

export default function SessionObservability({
  sessionId,
  showTerminalLink = false,
}: Props) {
  const intl = useIntl();
  // 详情页与列表/终端页共用同一个数据读取：串行请求、隐藏页暂停、失败保留
  // 上一份成功画面、切换 Session 丢弃旧响应。端点元信息用独立键，不随每条
  // SSE 通知重复拉取。
  const {
    trace,
    conversation,
    conversationError,
    endpoint,
    capabilities,
    alertTotal,
    loading,
    error,
    refresh,
  } = useSessionTraceData(sessionId);

  if (loading && !trace) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error && !trace) {
    return <Alert type="error" showIcon title={error} />;
  }
  if (!trace) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'component.sessionTrace.observability.missing',
          defaultMessage: '会话不存在或无权访问',
        })}
      />
    );
  }

  return (
    <Flex vertical gap="middle">
      <Space size={12} wrap>
        {showTerminalLink ? (
          <Link
            to={`/runtime/sessions/terminals/${trace.session.endpoint_id}?session=${trace.session.id}`}
          >
            <Button size="small">
              {intl.formatMessage({
                id: 'component.sessionTrace.observability.backToTerminal',
                defaultMessage: '返回终端会话',
              })}
            </Button>
          </Link>
        ) : null}
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'component.sessionTrace.observability.session',
            defaultMessage: '会话',
          })}
        </Typography.Text>
        <Typography.Text code>{trace.session.id}</Typography.Text>
        {trace.session.native_session_id && alertTotal > 0 ? (
          <Link
            to={`/runtime/alerts?session_id=${encodeURIComponent(
              trace.session.native_session_id,
            )}`}
          >
            <Tag color="red">
              {intl.formatMessage(
                {
                  id: 'component.sessionTrace.observability.relatedAlerts',
                  defaultMessage: '相关告警 {count}',
                },
                { count: alertTotal },
              )}
            </Tag>
          </Link>
        ) : null}
        <Button size="small" onClick={refresh} loading={loading}>
          {intl.formatMessage({
            id: 'component.sessionTrace.observability.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      </Space>
      {error ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'component.sessionTrace.observability.refreshFailed',
            defaultMessage: '刷新失败，以下为上一次成功读取的结果',
          })}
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
