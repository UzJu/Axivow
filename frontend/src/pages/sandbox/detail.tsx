import {
  PlayCircleOutlined,
  ReloadOutlined,
  StopOutlined,
} from '@ant-design/icons';
import { useParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { buildErrorMessage } from '@/requestErrorConfig';
import type {
  Sandbox,
  SandboxEvent,
  SandboxExecution,
  SandboxFile,
  SandboxNetworkEvent,
} from '@/services/axivow/sandboxes';
import {
  deleteSandbox,
  execInSandbox,
  getSandbox,
  listEvents,
  listExecutions,
  listFiles,
  listNetworkEvents,
  readFile,
  startSandbox,
  stopSandbox,
  writeFile,
} from '@/services/axivow/sandboxes';

const runtimeLabel: Record<string, string> = {
  runc: 'Docker 容器（共享宿主内核）',
  kata: 'Kata 微虚拟机（独立 Guest 内核）',
};

export default function SandboxDetailPage() {
  const { message, modal } = App.useApp();
  const { id = '' } = useParams<{ id: string }>();
  const [sandbox, setSandbox] = useState<Sandbox>();
  const [executions, setExecutions] = useState<SandboxExecution[]>([]);
  const [events, setEvents] = useState<SandboxEvent[]>([]);
  const [network, setNetwork] = useState<SandboxNetworkEvent[]>([]);
  const [files, setFiles] = useState<SandboxFile[]>([]);
  const [filePath, setFilePath] = useState('/workspace');
  const [fileContent, setFileContent] = useState<{
    path: string;
    content: string;
  }>();
  const [execOpen, setExecOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [form] = Form.useForm();

  const load = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    setLoadError('');
    try {
      const [detail, execs, lifecycle, nets, entries] = await Promise.all([
        getSandbox(id),
        listExecutions(id),
        listEvents(id),
        listNetworkEvents(id),
        listFiles(id, filePath),
      ]);
      setSandbox(detail);
      setExecutions(execs ?? []);
      setEvents(lifecycle ?? []);
      setNetwork(nets ?? []);
      setFiles(entries ?? []);
    } catch (error) {
      setLoadError(buildErrorMessage(error));
    } finally {
      setLoading(false);
    }
  }, [filePath, id]);

  useEffect(() => {
    void load();
  }, [load]);

  const executionColumns: ColumnsType<SandboxExecution> = [
    {
      title: '开始时间',
      dataIndex: 'started_at',
      render: (v: string) => new Date(v).toLocaleString(),
    },
    { title: '命令', dataIndex: 'argv_summary', ellipsis: true },
    { title: '退出码', dataIndex: 'exit_code', width: 80 },
    {
      title: '输出',
      render: (_, record) => (
        <Typography.Text ellipsis style={{ maxWidth: 360 }}>
          {record.stdout_summary || record.stderr_summary || '—'}
        </Typography.Text>
      ),
    },
  ];

  const fileColumns: ColumnsType<SandboxFile> = [
    { title: '名称', dataIndex: 'name' },
    { title: '类型', dataIndex: 'type', width: 90 },
    { title: '大小', dataIndex: 'size', width: 100 },
    {
      title: '修改时间',
      dataIndex: 'mod_time',
      render: (v: string) => new Date(v).toLocaleString(),
    },
    {
      title: '操作',
      render: (_, record) =>
        record.type === 'file' ? (
          <Button
            size="small"
            onClick={async () => {
              const content = await readFile(id, record.path);
              setFileContent({
                path: content.path,
                content: decodeURIComponent(escape(atob(content.content))),
              });
            }}
          >
            查看
          </Button>
        ) : null,
    },
  ];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <PageHeading
        icon={<PlayCircleOutlined />}
        title={`Sandbox ${id.slice(0, 8)}`}
        subtitle={
          sandbox
            ? `${sandbox.type} · ${runtimeLabel[sandbox.runtime] ?? sandbox.runtime}`
            : '加载中'
        }
        meta={sandbox ? <Tag>{sandbox.state}</Tag> : null}
        actions={
          <Space>
            <Button
              icon={<ReloadOutlined />}
              onClick={() => void load()}
              loading={loading}
            >
              刷新
            </Button>
            <Button
              onClick={async () => {
                try {
                  await stopSandbox(id);
                  message.success('已停止，工作区文件保留');
                  void load();
                } catch (error) {
                  message.error(buildErrorMessage(error));
                }
              }}
            >
              <StopOutlined /> 停止
            </Button>
            <Button
              type="primary"
              onClick={async () => {
                try {
                  setSandbox(await startSandbox(id));
                  message.success('已启动');
                  void load();
                } catch (error) {
                  message.error(buildErrorMessage(error));
                }
              }}
            >
              启动
            </Button>
            <Button
              danger
              onClick={() => setExecOpen(true)}
              disabled={sandbox?.state !== 'running'}
            >
              执行命令
            </Button>
            <Button
              danger
              onClick={() =>
                modal.confirm({
                  title: '删除沙箱',
                  content: '删除后工作区文件不可恢复。',
                  onOk: async () => {
                    try {
                      await deleteSandbox(id, 'console_delete');
                      message.success('已删除');
                      void load();
                    } catch (error) {
                      message.error(buildErrorMessage(error));
                    }
                  },
                })
              }
            >
              删除
            </Button>
          </Space>
        }
      />
      {loadError ? <Alert type="error" showIcon title={loadError} /> : null}
      <Card>
        <Descriptions
          column={3}
          items={[
            { key: 'state', label: '状态', children: sandbox?.state ?? '—' },
            {
              key: 'runtime',
              label: '运行时',
              children: runtimeLabel[sandbox?.runtime ?? ''] ?? '—',
            },
            {
              key: 'kernel',
              label: '内核',
              children:
                sandbox?.runtime === 'kata'
                  ? sandbox?.guest_kernel || '—'
                  : '宿主内核',
            },
            {
              key: 'worker',
              label: 'Worker',
              children: sandbox?.worker_id || '—',
            },
            {
              key: 'workspace',
              label: '工作区',
              children: `${sandbox?.workspace_mb ?? 0} MiB`,
            },
            {
              key: 'network',
              label: '网络策略',
              children: sandbox?.network_policy_id || '默认拒绝',
            },
            {
              key: 'created',
              label: '创建时间',
              children: sandbox
                ? new Date(sandbox.created_at).toLocaleString()
                : '—',
            },
            {
              key: 'expires',
              label: '到期时间',
              children: sandbox?.expires_at
                ? new Date(sandbox.expires_at).toLocaleString()
                : '—',
            },
            {
              key: 'failure',
              label: '失败原因',
              children: sandbox?.failure_reason || '—',
            },
          ]}
        />
      </Card>
      <Card>
        <Tabs
          items={[
            {
              key: 'executions',
              label: '执行记录',
              children: (
                <Table
                  rowKey="id"
                  columns={executionColumns}
                  dataSource={executions}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'events',
              label: '生命周期',
              children: (
                <Table
                  rowKey={(record) => `${record.event}-${record.created_at}`}
                  columns={[
                    {
                      title: '时间',
                      dataIndex: 'created_at',
                      render: (v: string) => new Date(v).toLocaleString(),
                    },
                    { title: '事件', dataIndex: 'event' },
                    {
                      title: '发起方',
                      dataIndex: 'actor',
                      render: (v: string) => v || 'system',
                    },
                    {
                      title: '原因',
                      dataIndex: 'reason',
                      render: (v: string) => v || '—',
                    },
                  ]}
                  dataSource={events}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'network',
              label: '网络访问',
              children: (
                <Table
                  rowKey="id"
                  columns={[
                    {
                      title: '时间',
                      dataIndex: 'observed_at',
                      render: (v: string) => new Date(v).toLocaleString(),
                    },
                    { title: '方向', dataIndex: 'direction' },
                    { title: '目标', render: (_, r) => `${r.host}:${r.port}` },
                    { title: '协议', dataIndex: 'protocol' },
                    {
                      title: '决策',
                      dataIndex: 'decision',
                      render: (v: string) => (
                        <Tag color={v === 'allow' ? 'green' : 'red'}>
                          {v === 'allow' ? '允许' : '拒绝'}
                        </Tag>
                      ),
                    },
                  ]}
                  dataSource={network}
                  pagination={{ pageSize: 10 }}
                />
              ),
            },
            {
              key: 'files',
              label: '工作区文件',
              children: (
                <Space vertical style={{ width: '100%' }}>
                  <Space>
                    <Input
                      value={filePath}
                      onChange={(e) => setFilePath(e.target.value)}
                      style={{ width: 360 }}
                    />
                    <Button onClick={() => void load()}>打开</Button>
                  </Space>
                  <Table
                    rowKey="path"
                    columns={fileColumns}
                    dataSource={files}
                    pagination={{ pageSize: 20 }}
                  />
                </Space>
              ),
            },
          ]}
        />
      </Card>
      <Modal
        title="在工作区执行命令"
        open={execOpen}
        onCancel={() => setExecOpen(false)}
        footer={null}
        destroyOnHidden
      >
        <Form
          form={form}
          layout="vertical"
          initialValues={{
            command: 'sh -lc "echo hello"',
            cwd: '/workspace',
            timeout_seconds: 60,
          }}
          onFinish={async (values) => {
            try {
              const argv = splitCommand(values.command);
              const result = await execInSandbox(id, {
                argv,
                cwd: values.cwd,
                timeout_seconds: values.timeout_seconds,
              });
              modal.info({
                title: `退出码 ${result.exit_code}`,
                width: 720,
                content: (
                  <pre style={{ whiteSpace: 'pre-wrap' }}>
                    {result.stdout}
                    {result.stderr}
                  </pre>
                ),
              });
              void load();
            } catch (error) {
              message.error(buildErrorMessage(error));
            }
          }}
        >
          <Form.Item name="command" label="命令" rules={[{ required: true }]}>
            <Input.TextArea rows={4} />
          </Form.Item>
          <Form.Item name="cwd" label="工作目录">
            <Input />
          </Form.Item>
          <Form.Item name="timeout_seconds" label="超时（秒）">
            <InputNumber min={1} max={3600} style={{ width: '100%' }} />
          </Form.Item>
          <Button type="primary" htmlType="submit" block>
            执行
          </Button>
        </Form>
      </Modal>
      <Modal
        title={fileContent?.path}
        open={Boolean(fileContent)}
        onCancel={() => setFileContent(undefined)}
        footer={null}
        width={720}
      >
        {fileContent ? (
          <Space vertical style={{ width: '100%' }}>
            <Input.TextArea
              rows={14}
              value={fileContent.content}
              onChange={(e) =>
                setFileContent({
                  path: fileContent.path,
                  content: e.target.value,
                })
              }
            />
            <Button
              type="primary"
              onClick={async () => {
                await writeFile(id, fileContent.path, fileContent.content);
                message.success('已保存');
                setFileContent(undefined);
                void load();
              }}
            >
              保存
            </Button>
          </Space>
        ) : null}
      </Modal>
    </div>
  );
}

function splitCommand(command: string): string[] {
  const parts: string[] = [];
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g;
  for (let match = re.exec(command); match; match = re.exec(command)) {
    parts.push(match[1] ?? match[2] ?? match[3]);
  }
  return parts;
}
