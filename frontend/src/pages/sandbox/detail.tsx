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
import type { ReactNode } from 'react';
import { useCallback, useEffect, useState } from 'react';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import type { PagedListState } from '@/hooks/usePagedList';
import { usePagedList } from '@/hooks/usePagedList';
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

const PAGE_SIZE = 20;

const runtimeLabel: Record<string, string> = {
  runc: 'Docker 容器（共享宿主内核）',
  kata: 'Kata 微虚拟机（独立 Guest 内核）',
};

const eventColumns: ColumnsType<SandboxEvent> = [
  {
    title: '时间',
    dataIndex: 'created_at',
    render: (v: string) => new Date(v).toLocaleString(),
  },
  { title: '事件', dataIndex: 'event' },
  { title: '发起方', dataIndex: 'actor', render: (v: string) => v || 'system' },
  { title: '原因', dataIndex: 'reason', render: (v: string) => v || '—' },
];

const networkColumns: ColumnsType<SandboxNetworkEvent> = [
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
];

function PagedTable<T extends object>({
  list,
  columns,
}: {
  list: PagedListState<T>;
  columns: ColumnsType<T>;
}) {
  return (
    <>
      <Table
        rowKey="id"
        columns={columns}
        dataSource={list.items}
        pagination={false}
      />
      <PagedFooter list={list} pageSize={PAGE_SIZE} style={{ marginTop: 12 }} />
    </>
  );
}

export default function SandboxDetailPage() {
  const { message, modal } = App.useApp();
  const { id = '' } = useParams<{ id: string }>();
  const [sandbox, setSandbox] = useState<Sandbox>();
  const [files, setFiles] = useState<SandboxFile[]>([]);
  const [fileTotal, setFileTotal] = useState(0);
  const [filePath, setFilePath] = useState('/workspace');
  const [fileDir, setFileDir] = useState('/workspace');
  const [filePage, setFilePage] = useState(1);
  const [fileContent, setFileContent] = useState<{
    path: string;
    content: string;
  }>();
  const [execOpen, setExecOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [form] = Form.useForm();
  const executions = usePagedList<SandboxExecution>({
    key: id,
    fetcher: (cursor) => listExecutions(id, { cursor, limit: PAGE_SIZE }),
  });
  const events = usePagedList<SandboxEvent>({
    key: id,
    fetcher: (cursor) => listEvents(id, { cursor, limit: PAGE_SIZE }),
  });
  const network = usePagedList<SandboxNetworkEvent>({
    key: id,
    fetcher: (cursor) => listNetworkEvents(id, { cursor, limit: PAGE_SIZE }),
  });
  const load = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    setLoadError('');
    try {
      setSandbox(await getSandbox(id));
    } catch (error) {
      setLoadError(buildErrorMessage(error));
    } finally {
      setLoading(false);
    }
  }, [id]);
  const fileOffset = (filePage - 1) * PAGE_SIZE;
  const loadFiles = useCallback(async () => {
    if (!id) return;
    setLoadError('');
    try {
      const page = await listFiles(id, {
        path: fileDir,
        offset: fileOffset,
        limit: PAGE_SIZE,
      });
      setFiles(page.items ?? []);
      setFileTotal(page.total ?? 0);
    } catch (error) {
      setLoadError(buildErrorMessage(error));
    }
  }, [fileDir, fileOffset, id]);

  useEffect(() => void load(), [load]);
  useEffect(() => void loadFiles(), [loadFiles]);

  const refreshAll = () => {
    void load();
    executions.reload();
    events.reload();
    network.reload();
    void loadFiles();
  };

  const err = loadError || executions.error || events.error || network.error;
  const summary: Array<[string, ReactNode]> = [
    ['状态', sandbox?.state ?? '—'],
    ['运行时', runtimeLabel[sandbox?.runtime ?? ''] ?? '—'],
    [
      '内核',
      sandbox?.runtime === 'kata' ? sandbox?.guest_kernel || '—' : '宿主内核',
    ],
    ['Worker', sandbox?.worker_id || '—'],
    ['工作区', `${sandbox?.workspace_mb ?? 0} MiB`],
    ['网络策略', sandbox?.network_policy_id || '默认拒绝'],
    ['创建时间', sandbox ? new Date(sandbox.created_at).toLocaleString() : '—'],
    [
      '到期时间',
      sandbox?.expires_at ? new Date(sandbox.expires_at).toLocaleString() : '—',
    ],
    ['失败原因', sandbox?.failure_reason || '—'],
  ];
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
              onClick={refreshAll}
              loading={loading}
            >
              刷新
            </Button>
            <Button
              onClick={async () => {
                try {
                  await stopSandbox(id);
                  message.success('已停止，工作区文件保留');
                  refreshAll();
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
                  refreshAll();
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
                      refreshAll();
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
      {err ? <Alert type="error" showIcon title={err} /> : null}
      <Card>
        <Descriptions
          column={3}
          items={summary.map(([label, children]) => ({
            key: label,
            label,
            children,
          }))}
        />
      </Card>
      <Card>
        <Tabs
          items={[
            {
              key: 'executions',
              label: '执行记录',
              children: (
                <PagedTable list={executions} columns={executionColumns} />
              ),
            },
            {
              key: 'events',
              label: '生命周期',
              children: <PagedTable list={events} columns={eventColumns} />,
            },
            {
              key: 'network',
              label: '网络访问',
              children: <PagedTable list={network} columns={networkColumns} />,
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
                    <Button
                      onClick={() => {
                        setFileDir(filePath);
                        setFilePage(1);
                      }}
                    >
                      打开
                    </Button>
                  </Space>
                  <Table
                    rowKey="path"
                    columns={fileColumns}
                    dataSource={files}
                    pagination={{
                      current: filePage,
                      pageSize: PAGE_SIZE,
                      total: fileTotal,
                      showSizeChanger: false,
                      size: 'small',
                      onChange: (page) => setFilePage(page),
                    }}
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
              executions.reload();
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
                void loadFiles();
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
