import { Card, Space, Table, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { listTraces } from '@/services/axivow/gateway';

export default function GatewayObservabilityPage() {
  const [items, setItems] = useState<any[]>([]);
  useEffect(() => {
    listTraces()
      .then((r) => setItems(r.items ?? []))
      .catch(() => setItems([]));
  }, []);
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Title level={3} style={{ margin: 0 }}>
        可观测
      </Typography.Title>
      <Typography.Text type="secondary">
        按请求追踪模型调用：调用链、输入输出、Token、延迟与检测评分。
      </Typography.Text>
      <Card>
        <Table
          rowKey="id"
          dataSource={items}
          locale={{ emptyText: '暂无 trace：Gateway 未接入或未开启 trace 存储' }}
          columns={[
            { title: 'Trace ID', dataIndex: 'id' },
            { title: '会话', dataIndex: 'session_id' },
            { title: '应用', dataIndex: 'app_id' },
            { title: '模型', dataIndex: 'model' },
            { title: '状态', dataIndex: 'status' },
            { title: '延迟(ms)', dataIndex: 'latency_ms' },
          ]}
        />
      </Card>
    </Space>
  );
}
