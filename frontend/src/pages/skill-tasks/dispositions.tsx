import { getIntl, useIntl } from '@umijs/max';
import { Alert, Button, Empty, Table, Tag } from 'antd';
import { useEffect, useState } from 'react';
import type { Disposition } from '@/services/axivow/assessments';
import { getTaskDispositions } from '@/services/axivow/assessments';
import {
  categoryName,
  findingStateLabels,
} from '../skills/detail/presentation';

const PAGE_SIZE = 10;

export default function Dispositions({
  taskId,
  refreshKey = 0,
}: {
  taskId: string;
  /** 父页面重新加载任务后递增，用于刷新当前页的处置记录。 */
  refreshKey?: number;
}) {
  const intl = useIntl();
  const [items, setItems] = useState<Disposition[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    setPage(1);
  }, [taskId]);

  // 处置记录接口返回 {items, total}，按 offset 受控翻页，不再一次拉取 200 条。
  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    getTaskDispositions(taskId, {
      limit: PAGE_SIZE,
      offset: (page - 1) * PAGE_SIZE,
    })
      .then((data) => {
        if (cancelled) return;
        setItems(data.items ?? []);
        setTotal(data.total ?? 0);
      })
      .catch(() => {
        if (cancelled) return;
        setError(
          getIntl().formatMessage({
            id: 'pages.skillTasks.dispositions.loadFailed',
            defaultMessage: '处置记录加载失败',
          }),
        );
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [taskId, page, retry, refreshKey]);

  return (
    <>
      {error ? (
        <Alert
          type="warning"
          showIcon
          title={error}
          action={
            <Button size="small" onClick={() => setRetry((value) => value + 1)}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Table<Disposition>
        rowKey="id"
        dataSource={items}
        loading={loading}
        pagination={{
          current: page,
          pageSize: PAGE_SIZE,
          total,
          showSizeChanger: false,
          hideOnSinglePage: true,
          onChange: setPage,
        }}
        scroll={{ x: 850 }}
        locale={{
          emptyText: (
            <Empty
              description={intl.formatMessage({
                id: 'pages.skillTasks.dispositions.empty',
                defaultMessage: '尚无处置记录',
              })}
            />
          ),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.skillTasks.dispositions.time',
              defaultMessage: '时间',
            }),
            width: 180,
            render: (_, item) =>
              new Date(item.created_at).toLocaleString(intl.locale),
          },
          {
            title: intl.formatMessage({
              id: 'pages.skillTasks.dispositions.actor',
              defaultMessage: '操作人',
            }),
            dataIndex: 'actor_name',
            width: 120,
          },
          {
            title: intl.formatMessage({
              id: 'pages.skillTasks.dispositions.risk',
              defaultMessage: '风险',
            }),
            render: (_, item) => categoryName(item.category),
          },
          {
            title: intl.formatMessage({
              id: 'pages.skillTasks.dispositions.result',
              defaultMessage: '处理结果',
            }),
            width: 130,
            render: (_, item) => (
              <Tag>
                {findingStateLabels[item.state] ||
                  intl.formatMessage({
                    id: 'pages.skillTasks.dispositions.updateNote',
                    defaultMessage: '更新说明',
                  })}
              </Tag>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.skillTasks.dispositions.assignee',
              defaultMessage: '负责人',
            }),
            dataIndex: 'assignee_name',
            width: 120,
            render: (value) => value || '—',
          },
          {
            title: intl.formatMessage({
              id: 'pages.skillTasks.dispositions.comment',
              defaultMessage: '处理说明',
            }),
            dataIndex: 'comment',
          },
        ]}
      />
    </>
  );
}
