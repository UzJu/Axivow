import { CloudServerOutlined, ReloadOutlined } from '@ant-design/icons';
import { Alert, Button, Card, Space, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { buildErrorMessage } from '@/requestErrorConfig';
import type { SandboxWorker } from '@/services/axivow/sandboxes';
import { listWorkers } from '@/services/axivow/sandboxes';

const stateColor: Record<string, string> = {
  ready: 'green',
  degraded: 'orange',
  unavailable: 'red',
  unknown: 'default',
};

export default function SandboxWorkersPage() {
  const [items, setItems] = useState<SandboxWorker[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      setItems((await listWorkers()) ?? []);
    } catch (error) {
      setLoadError(buildErrorMessage(error));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const columns: ColumnsType<SandboxWorker> = [
    {
      title: 'Worker',
      dataIndex: 'id',
      render: (id: string, record) => (
        <Space vertical size={0}>
          <span>{record.node_name || id}</span>
          <span style={{ color: 'var(--ant-color-text-secondary)', fontSize: 12 }}>
            {record.address}
          </span>
        </Space>
      ),
    },
    {
      title: '状态',
      dataIndex: 'state',
      render: (state: string) => <Tag color={stateColor[state] ?? 'default'}>{state}</Tag>,
    },
    {
      title: '运行时',
      dataIndex: 'runtimes',
      render: (_, record) => {
        const runtimes = record.runtimes ?? {};
        const names = Object.keys(runtimes);
        if (names.length === 0 && record.runtime?.name) {
          names.push(record.runtime.name);
        }
        return (
          <Space size={[4, 4]} wrap>
            {names.map((name) => (
              <Tag key={name} color={name === 'kata' ? 'blue' : 'default'}>
                {name === 'kata' ? 'Kata 微虚拟机' : 'Docker 容器'}
              </Tag>
            ))}
          </Space>
        );
      },
    },
    {
      title: '能力',
      dataIndex: 'capabilities',
      render: (capabilities: string[] = []) => (
        <Space size={[4, 4]} wrap>
          {capabilities.map((capability) => (
            <Tag key={capability}>{capability}</Tag>
          ))}
        </Space>
      ),
    },
    {
      title: '容量',
      key: 'capacity',
      render: (_, record) => `${record.active_sandboxes} / ${record.max_sandboxes}`,
    },
    {
      title: '最近心跳',
      dataIndex: 'last_heartbeat_at',
      render: (value: string) => (value ? new Date(value).toLocaleString() : '—'),
    },
  ];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <PageHeading
        icon={<CloudServerOutlined />}
        title="Sandbox Worker"
        subtitle="Worker 由各节点自行注册并心跳，Manager 不维护静态节点清单。"
        actions={
          <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
            刷新
          </Button>
        }
      />
      {loadError ? <Alert type="error" showIcon title={loadError} /> : null}
      <Card>
        <Table
          rowKey="id"
          columns={columns}
          dataSource={items}
          loading={loading}
          pagination={{ pageSize: 20 }}
        />
      </Card>
    </div>
  );
}
