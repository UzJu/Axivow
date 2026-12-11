import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { Link, useAccess } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { buildErrorMessage } from '@/requestErrorConfig';
import type {
  SandboxEgressPolicy,
  SandboxEgressRule,
} from '@/services/axivow/sandboxes';
import {
  createEgressPolicy,
  deleteEgressPolicy,
  getRuntimeOptions,
  listEgressPolicies,
  updateEgressPolicy,
} from '@/services/axivow/sandboxes';

type PolicyForm = { name: string; rules: SandboxEgressRule[] };

const defaultRule: SandboxEgressRule = {
  host: '',
  port: 443,
  protocol: 'tcp',
  action: 'allow',
};

export default function SandboxEgressPage() {
  const { message } = App.useApp();
  const access = useAccess();
  const [items, setItems] = useState<SandboxEgressPolicy[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [standalone, setStandalone] = useState<boolean>();
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<SandboxEgressPolicy | null>(null);
  const [form] = Form.useForm<PolicyForm>();

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      setItems((await listEgressPolicies()) ?? []);
    } catch (error) {
      setLoadError(buildErrorMessage(error));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    async function loadMode() {
      const result = await getRuntimeOptions().catch(() => null);
      const skillOnly = Boolean(
        result?.skill_runner_configured && !result.manager_configured,
      );
      setStandalone(skillOnly);
      if (!skillOnly) void load();
    }
    void loadMode();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    form.setFieldsValue({ name: '', rules: [{ ...defaultRule }] });
    setOpen(true);
  };

  const openEdit = (policy: SandboxEgressPolicy) => {
    setEditing(policy);
    form.setFieldsValue({
      name: policy.name,
      rules: policy.rules.map((rule) => ({
        host: rule.host,
        port: rule.port || 0,
        protocol: rule.protocol || 'tcp',
        action: rule.action || 'allow',
      })),
    });
    setOpen(true);
  };

  const submit = async () => {
    const values = await form.validateFields();
    const payload = {
      name: values.name.trim(),
      rules: values.rules.map((rule) => ({
        host: rule.host.trim(),
        port: rule.port ?? 0,
        protocol: rule.protocol ?? 'tcp',
        action: rule.action ?? 'allow',
      })),
    };
    try {
      if (editing) {
        await updateEgressPolicy(editing.id, payload);
        message.success('出站策略已更新');
      } else {
        await createEgressPolicy(payload);
        message.success('出站策略已创建');
      }
      setOpen(false);
      await load();
    } catch (error) {
      message.error(buildErrorMessage(error));
    }
  };

  const columns: ColumnsType<SandboxEgressPolicy> = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (name: string, record) => (
        <Space vertical size={0}>
          <a onClick={() => openEdit(record)}>{name}</a>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {record.id.slice(0, 8)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '允许目标',
      dataIndex: 'rules',
      render: (rules: SandboxEgressRule[]) => (
        <Space size={[4, 4]} wrap>
          {rules.map((rule) => (
            <Tag
              key={`${rule.host}|${rule.port ?? 0}|${rule.protocol ?? 'tcp'}|${rule.action ?? 'allow'}`}
            >
              {(rule.action ?? 'allow') === 'deny' ? '拒绝 ' : ''}
              {rule.host}
              {(rule.port ?? 0) > 0 ? `:${rule.port}` : ':*'}
            </Tag>
          ))}
        </Space>
      ),
    },
    {
      title: '更新时间',
      dataIndex: 'updated_at',
      render: (value: string) => new Date(value).toLocaleString(),
    },
    {
      title: '操作',
      key: 'actions',
      width: 140,
      render: (_, record) => (
        <Space>
          <a onClick={() => openEdit(record)}>编辑</a>
          <Popconfirm
            title="删除该策略？"
            description="已绑定该策略的沙箱将无法通过 Egress Gateway 出站。"
            onConfirm={async () => {
              try {
                await deleteEgressPolicy(record.id);
                message.success('已删除');
                await load();
              } catch (error) {
                message.error(buildErrorMessage(error));
              }
            }}
          >
            <a>删除</a>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <PageHeading
        icon={<PlusOutlined />}
        title="沙箱出站策略"
        subtitle={
          standalone
            ? '单机 Skill 沙箱固定禁止出站，不经过 Egress Gateway。'
            : '默认拒绝出站。只有匹配域名与端口的请求才允许经 Egress Gateway 转发；私网、回环和云元数据地址始终拒绝。'
        }
        actions={
          standalone === false && (
            <Space>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => void load()}
                loading={loading}
              >
                刷新
              </Button>
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={openCreate}
              >
                新建策略
              </Button>
            </Space>
          )
        }
      />
      {standalone && (
        <Card>
          <Typography.Paragraph style={{ marginBottom: 8 }}>
            单机 Skill 沙箱固定禁止出站：每次评估都在 --network=none
            的临时容器中执行。当前部署未包含 Sandbox Manager 与 Egress
            Gateway，因此这里不提供出站策略，也无需额外安装。
          </Typography.Paragraph>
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
      {standalone === false && loadError ? (
        <Alert type="error" showIcon title={loadError} />
      ) : null}
      {standalone !== true && (
        <Card>
          <Table
            rowKey="id"
            columns={columns}
            dataSource={items}
            loading={loading || standalone === undefined}
            pagination={{ pageSize: 20 }}
          />
        </Card>
      )}
      <Modal
        title={editing ? '编辑出站策略' : '新建出站策略'}
        open={open}
        onCancel={() => setOpen(false)}
        onOk={() => void submit()}
        destroyOnHidden
        width={720}
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="name"
            label="名称"
            rules={[
              { required: true, max: 100, message: '请输入 1–100 字符的名称' },
            ]}
          >
            <Input placeholder="例如：python-package-install" />
          </Form.Item>
          <Form.List
            name="rules"
            rules={[
              {
                validator: async (_, rules: SandboxEgressRule[]) => {
                  if (!rules || rules.length === 0) {
                    throw new Error('至少配置一条规则');
                  }
                },
              },
            ]}
          >
            {(fields, { add, remove }, { errors }) => (
              <Space vertical size={8} style={{ width: '100%' }}>
                {fields.map((field) => (
                  <Space key={field.key} align="baseline" wrap>
                    <Form.Item
                      name={[field.name, 'host']}
                      rules={[{ required: true, message: '填写域名或 IPv4' }]}
                    >
                      <Input
                        placeholder="pypi.org 或 *.example.com"
                        style={{ width: 260 }}
                      />
                    </Form.Item>
                    <Form.Item name={[field.name, 'port']} initialValue={443}>
                      <InputNumber
                        min={0}
                        max={65535}
                        placeholder="端口，0 为任意"
                        style={{ width: 140 }}
                      />
                    </Form.Item>
                    <Form.Item
                      name={[field.name, 'protocol']}
                      initialValue="tcp"
                    >
                      <Select
                        style={{ width: 100 }}
                        options={[
                          { value: 'tcp', label: 'TCP' },
                          { value: 'udp', label: 'UDP' },
                          { value: 'any', label: '任意' },
                        ]}
                      />
                    </Form.Item>
                    <Form.Item
                      name={[field.name, 'action']}
                      initialValue="allow"
                    >
                      <Select
                        style={{ width: 100 }}
                        options={[
                          { value: 'allow', label: '允许' },
                          { value: 'deny', label: '拒绝' },
                        ]}
                      />
                    </Form.Item>
                    <Button
                      danger
                      type="link"
                      onClick={() => remove(field.name)}
                    >
                      移除
                    </Button>
                  </Space>
                ))}
                <Button type="dashed" onClick={() => add({ ...defaultRule })}>
                  添加规则
                </Button>
                <Form.ErrorList errors={errors} />
              </Space>
            )}
          </Form.List>
        </Form>
      </Modal>
    </div>
  );
}
