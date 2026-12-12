import { useIntl } from '@umijs/max';
import { Alert, App, Button, Table, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useRef, useState } from 'react';
import { formatAlertTime } from '@/pages/runtime/alerts/model';
import {
  listSessionMemoryVersions,
  type SessionMemorySummary,
} from '@/services/axivow/session-memory';

function versionKey(version: SessionMemorySummary) {
  return version.version_id ?? String(version.version ?? '');
}

function versionErrorText(cause: unknown): string {
  const error = cause as
    | { message?: string; response?: { data?: { message?: string } } }
    | undefined;
  return (
    error?.response?.data?.message ?? error?.message ?? '读取摘要版本历史失败'
  );
}

/**
 * 摘要版本历史。后端按 before_version 游标向前返回，第一页覆盖最新版本；
 * 更早版本只在用户点击“加载更早版本”时请求，不把历史版本一次性截断。
 */
export default function SessionMemoryVersionHistory({
  sessionId,
  latestVersionId,
}: {
  sessionId: string;
  /** 当前摘要版本；重建等导致版本变化时重新读取第一页。 */
  latestVersionId?: string;
}) {
  const intl = useIntl();
  const { message } = App.useApp();
  const [versions, setVersions] = useState<SessionMemorySummary[]>([]);
  const [nextBefore, setNextBefore] = useState(0);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const requestSeq = useRef(0);

  useEffect(() => {
    const requestId = ++requestSeq.current;
    setVersions([]);
    setNextBefore(0);
    setError('');
    setLoading(true);
    setLoadingMore(false);
    listSessionMemoryVersions(sessionId)
      .then((result) => {
        if (requestId !== requestSeq.current) return;
        setVersions(result.items);
        setNextBefore(result.next_before);
      })
      .catch((cause) => {
        if (requestId !== requestSeq.current) return;
        setError(versionErrorText(cause));
      })
      .finally(() => {
        if (requestId === requestSeq.current) setLoading(false);
      });
    return () => {
      requestSeq.current += 1;
    };
  }, [latestVersionId, sessionId]);

  const loadEarlier = useCallback(async () => {
    if (!nextBefore || loadingMore) return;
    const requestId = requestSeq.current;
    setLoadingMore(true);
    try {
      const result = await listSessionMemoryVersions(sessionId, nextBefore);
      if (requestId !== requestSeq.current) return;
      setVersions((current) => {
        const seen = new Set(current.map(versionKey));
        return [
          ...current,
          ...result.items.filter((item) => !seen.has(versionKey(item))),
        ];
      });
      setNextBefore(result.next_before);
    } catch (cause) {
      if (requestId === requestSeq.current) {
        message.error(versionErrorText(cause));
      }
    } finally {
      if (requestId === requestSeq.current) setLoadingMore(false);
    }
  }, [loadingMore, message, nextBefore, sessionId]);

  const columns: ColumnsType<SessionMemorySummary> = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessionDetail.memory.column.version',
        defaultMessage: '版本',
      }),
      dataIndex: 'version',
      width: 80,
      render: (value?: number) =>
        value
          ? `v${value}`
          : intl.formatMessage({
              id: 'pages.runtime.sessionDetail.common.notReported',
              defaultMessage: '未上报',
            }),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessionDetail.memory.column.sequence',
        defaultMessage: '事件区间',
      }),
      key: 'sequence',
      width: 140,
      render: (_, row) =>
        row.from_sequence !== undefined && row.to_sequence !== undefined
          ? `${row.from_sequence}–${row.to_sequence}`
          : intl.formatMessage({
              id: 'pages.runtime.sessionDetail.common.notReported',
              defaultMessage: '未上报',
            }),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessionDetail.memory.column.model',
        defaultMessage: '模型',
      }),
      key: 'model',
      width: 170,
      render: (_, row) =>
        row.model_name ||
        row.model_profile ||
        intl.formatMessage({
          id: 'pages.runtime.sessionDetail.common.notReported',
          defaultMessage: '未上报',
        }),
    },
    {
      title: 'Claims',
      dataIndex: 'claims',
      width: 90,
      render: (value?: unknown[]) => value?.length ?? 0,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessionDetail.memory.column.createdAt',
        defaultMessage: '生成时间',
      }),
      dataIndex: 'created_at',
      width: 170,
      render: (value?: string) => formatAlertTime(value),
    },
  ];

  return (
    <div>
      <Typography.Title level={5} style={{ marginTop: 0 }}>
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessionDetail.memory.versionHistoryTitle',
            defaultMessage: '摘要版本历史（{count}）',
          },
          {
            count: nextBefore > 0 ? `${versions.length}+` : versions.length,
          },
        )}
      </Typography.Title>
      {error ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessionDetail.memory.versionsLoadFailed',
            defaultMessage: '读取摘要版本历史失败',
          })}
          description={error}
        />
      ) : versions.length || loading ? (
        <Table
          size="small"
          loading={loading}
          rowKey={versionKey}
          dataSource={versions}
          pagination={false}
          tableLayout="fixed"
          scroll={{ x: 720 }}
          columns={columns}
          expandable={{
            expandedRowRender: (row) => (
              <Typography.Paragraph
                style={{ margin: 0, whiteSpace: 'pre-wrap' }}
              >
                {row.summary ||
                  intl.formatMessage({
                    id: 'pages.runtime.sessionDetail.memory.noSummaryBody',
                    defaultMessage: '后端未返回摘要正文。',
                  })}
              </Typography.Paragraph>
            ),
          }}
        />
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.sessionDetail.memory.noVersions',
            defaultMessage: '尚无历史版本。',
          })}
        </Typography.Text>
      )}
      {nextBefore > 0 && !error ? (
        <Button
          size="small"
          style={{ marginTop: 8 }}
          loading={loadingMore}
          onClick={() => void loadEarlier()}
        >
          {intl.formatMessage({
            id: 'pages.runtime.sessionDetail.memory.loadEarlierVersions',
            defaultMessage: '加载更早版本',
          })}
        </Button>
      ) : null}
    </div>
  );
}
