import { Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { RuntimeAlert, RuntimeAlertDetectionEvent } from '@/services/axivow/alerts';
import { listAlertDetections } from '@/services/axivow/alerts';
import { formatAlertTime } from './model';

const columns = [
  {
    title: '时间',
    dataIndex: 'created_at',
    width: 170,
    render: (value: string) => formatAlertTime(value),
  },
  {
    title: '检测名称',
    dataIndex: 'detection_name',
    render: (value: string | undefined) => value || '—',
  },
  {
    title: '类别',
    dataIndex: 'category_label',
    width: 110,
    render: (value: string | undefined) => value || '—',
  },
  {
    title: '严重度',
    dataIndex: 'severity',
    width: 90,
    render: (value: string | undefined) => <Tag>{value || '—'}</Tag>,
  },
  {
    title: '影子',
    dataIndex: 'shadow',
    width: 70,
    render: (value: boolean) => (value ? <Tag color="gold">影子</Tag> : '—'),
  },
  {
    title: '理由',
    dataIndex: 'reason',
    render: (value: string | undefined) => (
      <Typography.Text ellipsis={{ tooltip: value }} style={{ maxWidth: 420 }}>
        {value || '—'}
      </Typography.Text>
    ),
  },
];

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
    <Table
      size="small"
      rowKey="detection_id"
      loading={loading}
      dataSource={items}
      columns={columns}
      pagination={false}
      scroll={{ x: 900 }}
      locale={{ emptyText: '暂无检测历史' }}
    />
  );
}
