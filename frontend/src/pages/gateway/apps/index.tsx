import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { createKey, listKeys, type GatewayKey } from '@/services/axivow/gateway';

type CreateForm = { app_id: string; models?: string; ttl_days?: number };

export default function GatewayAppsPage() {
  const { message } = App.useApp();
  const [items, setItems] = useState<GatewayKey[]>([]);
  const [error, setError] = useState('');
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [secret, setSecret] = useState('');
  const [form] = Form.useForm<CreateForm>();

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

  const submit = async () => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      const models = (values.models ?? '')
        .split(',')
        .map((m) => m.trim())
        .filter(Boolean);
      const res = await createKey({
        app_id: values.app_id.trim(),
        models: models.length > 0 ? models : undefined,
        ttl_seconds: values.ttl_days ? values.ttl_days * 86400 : undefined,
      });
      setSecret(res.secret);
      setOpen(false);
      form.resetFields();
      await load();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '创建失败');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space>
        <Typography.Title level={3} style={{ margin: 0 }}>
          应用与接入
        </Typography.Title>
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          刷新
        </Button>
        <Button type="primary" icon={<PlusOutlined />} onClick={() => setOpen(true)}>
          创建 Key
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
              render: (v?: boolean) => (v ? <Tag>已禁用</Tag> : <Tag color="green">启用</Tag>),
            },
            { title: '过期时间', dataIndex: 'expires_at', render: (v?: string) => v || '永不' },
          ]}
        />
      </Card>

      <Modal
        title="创建虚拟 Key"
        open={open}
        onCancel={() => setOpen(false)}
        onOk={() => void submit()}
        confirmLoading={saving}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" requiredMark={false}>
          <Form.Item
            name="app_id"
            label="应用标识"
            rules={[{ required: true, message: '请填写应用标识' }]}
          >
            <Input placeholder="例如 support-bot" autoComplete="off" />
          </Form.Item>
          <Form.Item name="models" label="允许模型（逗号分隔，留空表示全部）">
            <Input placeholder="gpt-5, claude-sonnet-5" autoComplete="off" />
          </Form.Item>
          <Form.Item name="ttl_days" label="有效期（天，留空表示不过期）">
            <InputNumber min={1} max={3650} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="Key 已创建"
        open={secret !== ''}
        onCancel={() => setSecret('')}
        onOk={() => setSecret('')}
        okText="我已保存"
        cancelButtonProps={{ style: { display: 'none' } }}
      >
        <Alert
          type="warning"
          showIcon
          title="密钥只显示这一次，关闭后无法再次查看。"
          style={{ marginBottom: 12 }}
        />
        <Typography.Paragraph copyable={{ text: secret }} style={{ wordBreak: 'break-all' }}>
          {secret}
        </Typography.Paragraph>
      </Modal>
    </Space>
  );
}
