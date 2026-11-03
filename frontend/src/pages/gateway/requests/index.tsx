import { Card, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { listAudit, type GatewayAudit } from '@/services/axivow/gateway';

export default function GatewayRequestsPage() {
  const [items, setItems] = useState<GatewayAudit[]>([]);
  useEffect(() => {
    listAudit()
      .then((r) => setItems(r.items ?? []))
      .catch(() => setItems([]));
  }, []);
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Title level={3} style={{ margin: 0 }}>
        请求记录
      </Typography.Title>
      <Typography.Text type="secondary">
        只记录实际经过 Gateway 的请求与安全决策。
      </Typography.Text>
      <Card>
        <Table<GatewayAudit>
          rowKey="event_id"
          dataSource={items}
          locale={{ emptyText: 'Gateway 尚未接入或暂无请求' }}
          columns={[
            { title: '时间', dataIndex: 'occurred_at' },
            { title: '应用', dataIndex: 'app_id' },
            { title: '模型', dataIndex: 'model' },
            {
              title: '决策',
              dataIndex: 'decision',
              render: (v?: string) => <Tag>{v || '—'}</Tag>,
            },
            { title: '状态码', dataIndex: 'http_status' },
            { title: '延迟(ms)', dataIndex: 'latency_ms' },
          ]}
        />
      </Card>
    </Space>
  );
}
