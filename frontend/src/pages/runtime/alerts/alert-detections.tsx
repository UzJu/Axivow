import { useIntl } from '@umijs/max';
import { Flex, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type {
  RuntimeAlert,
  RuntimeAlertDetectionEvent,
} from '@/services/axivow/alerts';
import { listAlertDetections } from '@/services/axivow/alerts';
import { formatAlertTime, severityMeta } from './model';

/** 后端检测历史接口固定最多返回最近 100 条；超出时明确提示上限。 */
const MAX_ITEMS = 100;

export default function AlertDetections({ alert }: { alert: RuntimeAlert }) {
  const intl = useIntl();
  const [items, setItems] = useState<RuntimeAlertDetectionEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const columns = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.detections.time',
        defaultMessage: '时间',
      }),
      dataIndex: 'created_at',
      width: 140,
      render: (value: string) => formatAlertTime(value),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.detections.name',
        defaultMessage: '检测名称',
      }),
      dataIndex: 'detection_name',
      width: 190,
      render: (value: string | undefined) => (
        <Typography.Paragraph
          ellipsis={{ tooltip: value }}
          style={{ margin: 0 }}
        >
          {value || '—'}
        </Typography.Paragraph>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.detections.category',
        defaultMessage: '类别',
      }),
      dataIndex: 'category_label',
      width: 90,
      render: (value: string | undefined) => value || '—',
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.detections.severity',
        defaultMessage: '严重度',
      }),
      dataIndex: 'severity',
      width: 80,
      render: (value: string | undefined) => {
        if (!value) return '—';
        const meta = severityMeta(value);
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.detections.shadow',
        defaultMessage: '影子',
      }),
      dataIndex: 'shadow',
      width: 70,
      render: (value: boolean) =>
        value ? (
          <Tag color="gold">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.detections.shadow',
              defaultMessage: '影子',
            })}
          </Tag>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.detections.no',
              defaultMessage: '否',
            })}
          </Typography.Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.detections.reason',
        defaultMessage: '理由',
      }),
      dataIndex: 'reason',
      render: (value: string | undefined) => (
        <Typography.Paragraph
          ellipsis={{ tooltip: value, rows: 2 }}
          style={{ margin: 0 }}
        >
          {value || '—'}
        </Typography.Paragraph>
      ),
    },
  ];

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    listAlertDetections(alert.alert_id)
      .then((page) => {
        if (!cancelled) setItems(page.items ?? []);
      })
      .catch((value: unknown) => {
        if (!cancelled) {
          setError(
            value instanceof Error
              ? value.message
              : intl.formatMessage({
                  id: 'pages.runtime.alerts.detections.loadFailed',
                  defaultMessage: '读取检测历史失败',
                }),
          );
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alert.alert_id, intl]);

  if (error) {
    return <Typography.Text type="danger">{error}</Typography.Text>;
  }
  return (
    <Flex vertical gap={24}>
      {items.length >= MAX_ITEMS ? (
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.runtime.alerts.detections.limit',
              defaultMessage:
                '后端最多返回最近 {limit} 条检测记录，当前列表仅包含这 {limit} 条；更早记录不会返回。',
            },
            { limit: MAX_ITEMS },
          )}
        </Typography.Text>
      ) : null}
      <Table
        size="small"
        rowKey="detection_id"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={{
          pageSize: 20,
          showSizeChanger: false,
          showTotal: (total) =>
            intl.formatMessage(
              {
                id: 'pages.runtime.alerts.detections.total',
                defaultMessage: '共 {total} 条',
              },
              { total },
            ),
        }}
        tableLayout="fixed"
        scroll={{ x: 840 }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.runtime.alerts.detections.empty',
            defaultMessage: '暂无检测历史',
          }),
        }}
      />
    </Flex>
  );
}
