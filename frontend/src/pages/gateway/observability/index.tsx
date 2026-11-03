import { ReloadOutlined } from '@ant-design/icons';
import { Button, Card, Descriptions, Drawer, Space, Table, Tag, Typography } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { listTraces, type GatewayTrace } from '@/services/axivow/gateway';

function statusTag(status?: string) {
  if (status === 'blocked') return <Tag color="red">已阻断</Tag>;
  if (status && /^5/.test(status)) return <Tag color="orange">{status}</Tag>;
  return <Tag color="green">{status || '—'}</Tag>;
}

export default function GatewayObservabilityPage() {
  const [items, setItems] = useState<GatewayTrace[]>([]);
  const [selected, setSelected] = useState<GatewayTrace | null>(null);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await listTraces({ limit: 50 });
      setItems(res.items ?? []);
    } catch {
      setItems([]);
    } finally {
      setLoading(false);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space>
        <Typography.Title level={3} style={{ margin: 0 }}>
          可观测
        </Typography.Title>
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          刷新
        </Button>
      </Space>
      <Typography.Text type="secondary">
        按请求追踪模型调用：调用链、模型、Token、TTFT 与检测评分。默认展示最近 24 小时。
      </Typography.Text>
      <Card>
        <Table<GatewayTrace>
          rowKey="id"
          loading={loading}
          dataSource={items}
          onRow={(record) => ({ onClick: () => setSelected(record), style: { cursor: 'pointer' } })}
          locale={{ emptyText: '暂无 trace：Gateway 未接入或未开启 trace 存储' }}
          columns={[
            { title: 'Trace ID', dataIndex: 'id', ellipsis: true },
            { title: '应用', dataIndex: 'app_id', render: (v?: string) => v || '—' },
            { title: '模型', dataIndex: 'model', render: (v?: string) => v || '—' },
            { title: '状态', dataIndex: 'status', render: statusTag },
            {
              title: 'TTFT (ms)',
              dataIndex: 'ttft_ms',
              render: (v?: number) => v || '—',
            },
            { title: '延迟 (ms)', dataIndex: 'latency_ms', render: (v?: number) => v ?? '—' },
            {
              title: 'Token 入/出',
              key: 'tokens',
              render: (_, r) =>
                r.input_tokens || r.output_tokens
                  ? `${r.input_tokens ?? 0} / ${r.output_tokens ?? 0}`
                  : '—',
            },
            { title: '时间', dataIndex: 'started_at', render: (v: string) => v },
          ]}
        />
      </Card>

      <Drawer
        title={selected ? `Trace ${selected.id}` : 'Trace'}
        open={selected !== null}
        onClose={() => setSelected(null)}
        size="large"
      >
        {selected ? (
          <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
            <Descriptions
              column={2}
              size="small"
              bordered
              items={[
                { key: 'app', label: '应用', children: selected.app_id || '—' },
                { key: 'model', label: '模型', children: selected.model || '—' },
                { key: 'status', label: '状态', children: statusTag(selected.status) },
                { key: 'session', label: '会话', children: selected.session_id || '—' },
                {
                  key: 'latency',
                  label: '总延迟',
                  children: selected.latency_ms != null ? `${selected.latency_ms} ms` : '—',
                },
                {
                  key: 'ttft',
                  label: 'TTFT',
                  children: selected.ttft_ms ? `${selected.ttft_ms} ms` : '—',
                },
                {
                  key: 'in',
                  label: '输入 Token',
                  children: selected.input_tokens ?? '—',
                },
                {
                  key: 'out',
                  label: '输出 Token',
                  children: selected.output_tokens ?? '—',
                },
              ]}
            />
            <Card size="small" title="调用链">
              <Table
                rowKey={(s) => `${s.name}-${s.start_ms}`}
                size="small"
                pagination={false}
                dataSource={selected.spans ?? []}
                locale={{ emptyText: '该请求没有记录 span' }}
                columns={[
                  { title: '阶段', dataIndex: 'name' },
                  {
                    title: '起点 (ms)',
                    dataIndex: 'start_ms',
                    render: (v: number) => v,
                  },
                  { title: '耗时 (ms)', dataIndex: 'duration_ms' },
                  { title: '状态', dataIndex: 'status' },
                ]}
              />
            </Card>
          </Space>
        ) : null}
      </Drawer>
    </Space>
  );
}
