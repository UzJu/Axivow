import {
  CloudServerOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { history, Link, useAccess } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Form,
  InputNumber,
  Modal,
  Select,
  Space,
  Table,
  Tag,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useState } from 'react';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { buildErrorMessage } from '@/requestErrorConfig';
import type {
  Sandbox,
  SandboxEgressPolicy,
  SandboxRuntime,
} from '@/services/axivow/sandboxes';
import {
  createSandbox,
  getRuntimeOptions,
  listEgressPolicies,
  listSandboxes,
} from '@/services/axivow/sandboxes';

const PAGE_SIZE = 20;

const stateLabel: Record<string, string> = {
  requested: '已请求',
  scheduled: '待调度',
  creating: '创建中',
  running: '运行中',
  completed: '已完成',
  failed: '失败',
  timed_out: '超时',
  cancelled: '已取消',
  destroying: '销毁中',
  destroyed: '已销毁',
  degraded: '降级',
  stopped: '已停止',
};

const runtimeLabel: Record<string, string> = {
  runc: 'Docker 容器',
  kata: 'Kata 微虚拟机',
};

export default function SandboxPage() {
  const { message } = App.useApp();
  const access = useAccess();
  const [createOpen, setCreateOpen] = useState(false);
  const [standalone, setStandalone] = useState<boolean>();
  const [runtimes, setRuntimes] = useState<SandboxRuntime[]>(['runc']);
  const [defaultRuntime, setDefaultRuntime] = useState<SandboxRuntime>('runc');
  const [policies, setPolicies] = useState<SandboxEgressPolicy[]>([]);
  const [form] = Form.useForm();

  const paged = usePagedList<Sandbox>({
    key: '',
    fetcher: (cursor) =>
      listSandboxes({ before: cursor ?? undefined, limit: PAGE_SIZE }),
    enabled: standalone === false,
  });

  useEffect(() => {
    async function loadMode() {
      const result = await getRuntimeOptions().catch(() => null);
      const skillOnly = Boolean(
        result?.skill_runner_configured && !result.manager_configured,
      );
      setStandalone(skillOnly);
      if (skillOnly) return;
      if (result) {
        setRuntimes(result.runtimes);
        setDefaultRuntime(result.default);
      }
      listEgressPolicies()
        .then((items) => setPolicies(items ?? []))
        .catch(() => setPolicies([]));
    }
    void loadMode();
  }, []);

  const columns: ColumnsType<Sandbox> = [
    {
      title: '沙箱',
      dataIndex: 'id',
      render: (id: string, record) => (
        <Space vertical size={0}>
          <a onClick={() => history.push(`/detection/sandbox/list/${id}`)}>
            {id.slice(0, 8)}
          </a>
          <span
            style={{ color: 'var(--ant-color-text-secondary)', fontSize: 12 }}
          >
            {record.type === 'task'
              ? '评估任务'
              : record.type === 'session'
                ? '临时会话'
                : '持久工作区'}
          </span>
        </Space>
      ),
    },
    {
      title: '状态',
      dataIndex: 'state',
      render: (state: string) => <Tag>{stateLabel[state] ?? state}</Tag>,
    },
    {
      title: '运行时',
      dataIndex: 'runtime',
      render: (runtime: string) => (
        <Tag color={runtime === 'kata' ? 'blue' : 'default'}>
          {runtimeLabel[runtime] ?? runtime}
        </Tag>
      ),
    },
    {
      title: 'Worker',
      dataIndex: 'worker_id',
      render: (value: string) => value || '—',
    },
    {
      title: '创建时间',
      dataIndex: 'created_at',
      render: (value: string) => new Date(value).toLocaleString(),
    },
  ];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <PageHeading
        icon={<CloudServerOutlined />}
        title="Sandbox"
        subtitle={
          standalone
            ? '单机 Skill 沙箱'
            : '通用隔离执行环境。默认使用普通 Docker 容器（runc），也可显式选择 Kata 微虚拟机。'
        }
        actions={
          standalone === false && (
            <Space>
              <Button
                icon={<ReloadOutlined />}
                onClick={paged.reload}
                loading={paged.loading}
              >
                刷新
              </Button>
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={() => setCreateOpen(true)}
              >
                新建工作区
              </Button>
            </Space>
          )
        }
      />
      {standalone && (
        <Card>
          <p>
            Skill 评估按任务启动临时容器。执行状态、日志和风险发现可在对应的
            Skill 任务详情查看。
          </p>
          <Space wrap>
            {access.canSandboxWorkers && (
              <Link to="/detection/sandbox/workers">查看 Worker 状态</Link>
            )}
            {access.canFindings && (
              <Link to="/detection/skills">打开 Skill 检测</Link>
            )}
          </Space>
        </Card>
      )}
      {standalone === false && paged.error ? (
        <Alert
          type="error"
          showIcon
          title="沙箱列表加载失败"
          description={`${pagedFailureNote(paged.error, paged.lastSuccessAt)}当前列表不完整，不代表没有更多沙箱。`}
          action={
            <Button size="small" onClick={paged.reload}>
              重试
            </Button>
          }
        />
      ) : null}
      {standalone !== true && (
        <Card>
          <Table
            rowKey="id"
            columns={columns}
            dataSource={paged.items}
            loading={paged.loading || standalone === undefined}
            pagination={false}
          />
          <PagedFooter
            list={paged}
            pageSize={PAGE_SIZE}
            style={{ marginTop: 12 }}
          />
        </Card>
      )}
      <Modal
        title="新建 Sandbox"
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={async () => {
          const values = await form.validateFields();
          try {
            const sandbox = await createSandbox(values);
            message.success('Sandbox 已创建');
            setCreateOpen(false);
            history.push(`/detection/sandbox/list/${sandbox.id}`);
          } catch (error) {
            message.error(buildErrorMessage(error));
          }
        }}
        destroyOnHidden
      >
        <Form
          form={form}
          layout="vertical"
          initialValues={{
            type: 'session',
            runtime: defaultRuntime,
            workspace_mb: 1024,
          }}
        >
          <Form.Item name="type" label="类型" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'session', label: '临时会话（空闲后停止）' },
                { value: 'persistent', label: '持久工作区（停止后保留文件）' },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="runtime"
            label="运行时"
            extra="runc 与其他容器共享宿主内核，隔离弱于 Kata；Kata 需要节点已安装 Kata 与 /dev/kvm。"
            rules={[{ required: true }]}
          >
            <Select
              options={runtimes.map((runtime) => ({
                value: runtime,
                label: runtimeLabel[runtime],
              }))}
            />
          </Form.Item>
          <Form.Item
            name="network_policy_id"
            label="出站策略"
            extra="不选择时默认禁止全部出站。策略由 Egress Gateway 执行，私网与云元数据地址始终拒绝。"
          >
            <Select
              allowClear
              placeholder="默认拒绝全部出站"
              options={policies.map((policy) => ({
                value: policy.id,
                label: policy.name,
              }))}
            />
          </Form.Item>
          <Form.Item
            name="workspace_mb"
            label="工作区大小（MiB）"
            rules={[{ required: true }]}
          >
            <InputNumber min={64} max={102400} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
