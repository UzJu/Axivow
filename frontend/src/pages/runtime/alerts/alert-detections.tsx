import { Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type {
  RuntimeAlert,
  RuntimeAlertDetectionEvent,
} from '@/services/axivow/alerts';
import { listAlertDetections } from '@/services/axivow/alerts';
import { formatAlertTime, severityMeta } from './model';

const columns = [
  {
    title: '时间',
    dataIndex: 'created_at',
    width: 140,
    render: (value: string) => formatAlertTime(value),
  },
  {
    title: '检测名称',
    dataIndex: 'detection_name',
    width: 190,
    render: (value: string | undefined) => (
      <Typography.Paragraph ellipsis={{ tooltip: value }} style={{ margin: 0 }}>
        {value || '—'}
      </Typography.Paragraph>
    ),
  },
  {
    title: '类别',
    dataIndex: 'category_label',
    width: 90,
    render: (value: string | undefined) => value || '—',
  },
  {
    title: '严重度',
    dataIndex: 'severity',
    width: 80,
    render: (value: string | undefined) => {
      if (!value) return '—';
      const meta = severityMeta(value);
      return <Tag color={meta.color}>{meta.label}</Tag>;
    },
  },
  {
    title: '影子',
    dataIndex: 'shadow',
    width: 70,
    render: (value: boolean) =>
      value ? (
        <Tag color="gold">影子</Tag>
      ) : (
        <Typography.Text type="secondary">否</Typography.Text>
      ),
  },
  {
    title: '理由',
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

/** 后端检测历史接口固定最多返回最近 100 条；超出时明确提示上限。 */
const MAX_ITEMS = 100;

export default function AlertDetections({ alert }: { alert: RuntimeAlert }) {
  const [items, setItems] = useState<RuntimeAlertDetectionEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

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
          setError(value instanceof Error ? value.message : '读取检测历史失败');
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alert.alert_id]);

  if (error) {
    return <Typography.Text type="danger">{error}</Typography.Text>;
  }
  return (
    <div className="alert-detail-stack">
      {items.length >= MAX_ITEMS ? (
        <Typography.Text type="secondary">
          后端最多返回最近 {MAX_ITEMS} 条检测记录，当前列表仅包含这 {MAX_ITEMS}{' '}
          条；更早记录不会返回。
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
          showTotal: (total) => `共 ${total} 条`,
        }}
        tableLayout="fixed"
        scroll={{ x: 840 }}
        locale={{ emptyText: '暂无检测历史' }}
      />
    </div>
  );
}
