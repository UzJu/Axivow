import { Card, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { request } from '@umijs/max';

type Route = { hosts: string[]; paths: string[]; protocol: string; provider: string; streaming_profile?: string };

export default function GatewayRoutesPage() {
  const [items, setItems] = useState<Route[]>([]);
  useEffect(() => {
    request('/api/v1/gateway/routes')
      .then((r) => setItems(r.items ?? []))
      .catch(() => setItems([]));
  }, []);
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Title level={3} style={{ margin: 0 }}>模型与路由</Typography.Title>
      <Card>
        <Table<Route>
          rowKey={(r) => `${r.hosts?.[0]}-${r.paths?.[0]}`}
          dataSource={items}
          locale={{ emptyText: '尚未发布路由 Bundle' }}
          columns={[
            { title: 'Host', dataIndex: 'hosts', render: (v: string[]) => v?.join(', ') },
            { title: 'Path', dataIndex: 'paths', render: (v: string[]) => v?.join(', ') },
            { title: '协议', dataIndex: 'protocol' },
            { title: 'Provider', dataIndex: 'provider' },
            { title: '流式策略', dataIndex: 'streaming_profile', render: (v?: string) => <Tag>{v || 'experience'}</Tag> },
          ]}
        />
      </Card>
    </Space>
  );
}
