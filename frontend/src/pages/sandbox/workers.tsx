import { CloudServerOutlined, ReloadOutlined } from '@ant-design/icons';
import { Link, useAccess } from '@umijs/max';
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
  online: 'green',
  offline: 'red',
  unknown: 'default',
};

const stateLabel: Record<string, string> = {
  ready: '就绪',
  online: '在线',
  degraded: '降级',
  unavailable: '不可用',
  offline: '离线',
  unknown: '未知',
};

export default function SandboxWorkersPage() {
  const access = useAccess();
  const [items, setItems] = useState<SandboxWorker[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const hasSkillRunner = items.some((worker) => worker.kind === 'skill_runner');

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
          {(record.kind === 'skill_runner' || record.address) && (
            <span
              style={{ color: 'var(--ant-color-text-secondary)', fontSize: 12 }}
            >
              {record.kind === 'skill_runner' ? '本机' : record.address}
            </span>
          )}
        </Space>
      ),
    },
    {
      title: '状态',
      dataIndex: 'state',
      render: (state: string) => (
        <Tag color={stateColor[state] ?? 'default'}>
          {stateLabel[state] ?? state}
        </Tag>
      ),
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
        if (names.length === 0) return '—';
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
            <Tag key={capability}>
              {capability === 'skill_assessment' ? 'Skill 评估' : capability}
            </Tag>
          ))}
        </Space>
      ),
    },
    {
      title: '运行中 / 并发上限',
      key: 'capacity',
      render: (_, record) =>
        record.max_sandboxes > 0
          ? `${record.active_sandboxes} / ${record.max_sandboxes}`
          : '—',
    },
    {
      title: '最近心跳',
      dataIndex: 'last_heartbeat_at',
      render: (value: string) =>
        value && !value.startsWith('0001-')
          ? new Date(value).toLocaleString()
          : '—',
    },
  ];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <PageHeading
        icon={<CloudServerOutlined />}
        title="Sandbox Worker"
        subtitle={
          hasSkillRunner
            ? '本机 Runner 为 Skill 评估启动临时容器。执行日志在对应的 Skill 任务详情。'
            : '查看执行节点的状态、运行时和并发容量。'
        }
        actions={
          <Space>
            {hasSkillRunner && access.canFindings && (
              <Link to="/detection/skills">Skill 检测</Link>
            )}
            <Button
              icon={<ReloadOutlined />}
              onClick={() => void load()}
              loading={loading}
            >
              刷新
            </Button>
          </Space>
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
