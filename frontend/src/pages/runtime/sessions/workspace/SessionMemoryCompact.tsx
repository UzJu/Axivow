import { DatabaseOutlined } from '@ant-design/icons';
import { getIntl, getLocale, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Drawer,
  Empty,
  Flex,
  Skeleton,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import SessionMemoryCard, {
  coverageRatioLabel,
  memoryKeyKindLabel,
  memorySeverityMeta,
  memoryStatusLabel,
  summarySourceLabel,
} from '@/pages/runtime/session-detail/memory';
import {
  getSessionMemory,
  type SessionMemory,
} from '@/services/axivow/session-memory';

type Props = {
  sessionId: string;
  canRead: boolean;
  canRebuild?: boolean;
};

function compactTime(value?: string) {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString(getLocale(), {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function loadError(cause: unknown) {
  return cause instanceof Error
    ? cause.message
    : getIntl().formatMessage({
        id: 'pages.runtime.sessions.memoryCompact.loadFailed',
        defaultMessage: '会话记忆加载失败',
      });
}

/**
 * 侧栏里的会话记忆摘要。只展示状态、覆盖和少量关键事件；完整记忆表
 * 放进抽屉，避免在 400px 面板里堆叠原始表格与说明。
 */
export default function SessionMemoryCompact({
  sessionId,
  canRead,
  canRebuild = false,
}: Props) {
  const intl = useIntl();
  const [data, setData] = useState<SessionMemory | null>(null);
  const [loading, setLoading] = useState(canRead);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState(false);

  const load = useCallback(async () => {
    if (!canRead) return;
    setLoading(true);
    setError(null);
    try {
      setData(await getSessionMemory(sessionId));
    } catch (cause) {
      setData(null);
      setError(loadError(cause));
    } finally {
      setLoading(false);
    }
  }, [canRead, sessionId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (!canRead) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.memoryCompact.permissionTitle',
          defaultMessage: '没有查看研判结论的权限',
        })}
        description={intl.formatMessage({
          id: 'pages.runtime.sessions.memoryCompact.permissionDescription',
          defaultMessage: '需要 runtime:judgment_read 才能查看会话记忆。',
        })}
      />
    );
  }

  if (loading && !data) {
    return <Skeleton active paragraph={{ rows: 3 }} title={false} />;
  }

  if (error && !data) {
    return (
      <Alert
        action={
          <Button size="small" onClick={() => void load()}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.retry',
              defaultMessage: '重试',
            })}
          </Button>
        }
        type="error"
        showIcon
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.memoryCompact.loadFailed',
          defaultMessage: '会话记忆加载失败',
        })}
        description={error}
      />
    );
  }

  if (!data) {
    return (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={intl.formatMessage({
          id: 'pages.runtime.sessions.memoryCompact.empty',
          defaultMessage: '尚无会话记忆',
        })}
      />
    );
  }

  const coverage = data.coverage;
  const summaryAvailable = coverage.summary_available === true;
  const keys = data.keys.slice(0, 5);

  return (
    <Flex vertical gap={10} className="session-memory-compact">
      <div className="session-memory-compact__head">
        <Space size={8} wrap>
          <DatabaseOutlined />
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.title',
              defaultMessage: '会话记忆',
            })}
          </Typography.Text>
          <Tag color={data.status === 'ready' ? 'green' : 'orange'}>
            {memoryStatusLabel(data.status)}
          </Tag>
        </Space>
        <Button size="small" type="link" onClick={() => setOpen(true)}>
          {intl.formatMessage({
            id: 'pages.runtime.sessions.memoryCompact.viewFull',
            defaultMessage: '查看完整记忆',
          })}
        </Button>
      </div>

      <div className="session-memory-compact__stats">
        <div className="session-memory-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.eventCoverage',
              defaultMessage: '事件覆盖',
            })}
          </span>
          <strong>{coverageRatioLabel(coverage)}</strong>
        </div>
        <div className="session-memory-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.summary',
              defaultMessage: '摘要',
            })}
          </span>
          <strong>
            {summaryAvailable
              ? intl.formatMessage({
                  id: 'pages.runtime.sessions.memoryCompact.available',
                  defaultMessage: '可用',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.sessions.memoryCompact.unavailable',
                  defaultMessage: '不可用',
                })}
          </strong>
        </div>
        <div className="session-memory-compact__stat">
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.keyEvents',
              defaultMessage: '关键事件',
            })}
          </span>
          <strong>{data.keys.length}</strong>
        </div>
      </div>

      {!summaryAvailable ? (
        <div className="session-memory-compact__note">
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessions.memoryCompact.summaryUnavailableNote',
              defaultMessage:
                '摘要不可用 · 来源 {source}。这表示没有可用摘要，不代表没有风险。',
            },
            { source: summarySourceLabel(coverage.summary_source) },
          )}
        </div>
      ) : null}
      {coverage.events_purged ? (
        <div className="session-memory-compact__note is-error">
          {intl.formatMessage({
            id: 'pages.runtime.sessions.memoryCompact.eventsPurged',
            defaultMessage: '来源事件已按保留策略清理，关键事件无法回查原文。',
          })}
        </div>
      ) : null}

      <Space size={4} wrap>
        {coverage.missing_fields.length ? (
          <Tag color="orange">
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.memoryCompact.missingFields',
                defaultMessage: '缺失 {count} 字段',
              },
              { count: coverage.missing_fields.length },
            )}
          </Tag>
        ) : null}
        {coverage.truncated_sections.length ? (
          <Tag color="gold">
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.memoryCompact.truncatedSections',
                defaultMessage: '截断 {count} 段',
              },
              { count: coverage.truncated_sections.length },
            )}
          </Tag>
        ) : null}
        {!coverage.missing_fields.length &&
        !coverage.truncated_sections.length ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.noExtraMarks',
              defaultMessage: '覆盖无额外标记',
            })}
          </Tag>
        ) : null}
      </Space>

      <div>
        <Typography.Text
          type="secondary"
          className="session-memory-compact__label"
        >
          {intl.formatMessage({
            id: 'pages.runtime.sessions.memoryCompact.keyEvents',
            defaultMessage: '关键事件',
          })}
        </Typography.Text>
        {keys.length ? (
          <div className="session-memory-compact__keys">
            {keys.map((key) => {
              const severity = memorySeverityMeta(key.severity);
              return (
                <div
                  className="session-memory-compact__key"
                  key={`${key.event_id}-${key.observed_at ?? ''}`}
                >
                  {severity ? (
                    <Tag color={severity.color}>{severity.label}</Tag>
                  ) : (
                    <Tag>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.memoryCompact.ungraded',
                        defaultMessage: '未分级',
                      })}
                    </Tag>
                  )}
                  <span>{memoryKeyKindLabel(key.kind)}</span>
                  <span className="session-memory-compact__time">
                    {compactTime(key.observed_at)}
                  </span>
                </div>
              );
            })}
          </div>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.sessions.memoryCompact.noKeyEvents',
              defaultMessage: '没有匹配到固定关键事件；空列表不代表没有风险。',
            })}
          </Typography.Text>
        )}
      </div>

      <Drawer
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.memoryCompact.title',
          defaultMessage: '会话记忆',
        })}
        open={open}
        onClose={() => setOpen(false)}
        size={720}
        destroyOnHidden
      >
        <SessionMemoryCard
          sessionId={sessionId}
          canRead={canRead}
          canRebuild={canRebuild}
        />
      </Drawer>
    </Flex>
  );
}
