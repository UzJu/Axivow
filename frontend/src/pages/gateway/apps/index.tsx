import { ReloadOutlined } from '@ant-design/icons';
import { Button, Card, Space, Table, Tag, Typography } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { listKeys, type GatewayKey } from '@/services/axivow/gateway';

export default function GatewayAppsPage() {
  const [items, setItems] = useState<GatewayKey[]>([]);
  const [error, setError] = useState('');
  const load = useCallback(async () => {
    try {
      const res = await listKeys();
      setItems(res.items ?? []);
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载失败');
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space>
        <Typography.Title level={3} style={{ margin: 0 }}>
          应用与接入
        </Typography.Title>
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          刷新
        </Button>
      </Space>
      <Typography.Text type="secondary">
        通过 Gateway 接入 AI 应用，管理虚拟 Key 与接入地址。
      </Typography.Text>
      {error ? <Card>{error}</Card> : null}
      <Card>
        <Table<GatewayKey>
          rowKey="key_id"
          dataSource={items}
          locale={{ emptyText: '尚无虚拟 Key；创建后在此展示' }}
          columns={[
            { title: 'Key ID', dataIndex: 'key_id' },
            { title: '应用', dataIndex: 'app_id' },
            {
              title: '允许模型',
              dataIndex: 'allowed_models',
              render: (v?: string[]) => (v?.length ? v.join(', ') : '全部'),
            },
            {
              title: '状态',
              dataIndex: 'disabled',
              render: (v?: boolean) =>
                v ? <Tag>已禁用</Tag> : <Tag color="green">启用</Tag>,
            },
            { title: '过期时间', dataIndex: 'expires_at', render: (v?: string) => v || '永不' },
          ]}
        />
      </Card>
    </Space>
  );
}
