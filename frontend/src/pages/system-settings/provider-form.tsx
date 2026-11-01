import { Button, Form, Input, Modal, Select } from 'antd';
import { useEffect } from 'react';
import type { Provider } from './service';

export type ProviderValues = Pick<
  Provider,
  'name' | 'protocol' | 'base_url' | 'allowed_private_cidrs'
> & { api_key?: string };
export default function ProviderForm({
  open,
  provider,
  saving,
  error,
  onCancel,
  onSave,
}: {
  open: boolean;
  provider?: Provider;
  saving: boolean;
  error: string;
  onCancel: () => void;
  onSave: (values: ProviderValues) => Promise<void>;
}) {
  const [form] = Form.useForm<ProviderValues>();
  useEffect(() => {
    if (open) {
      form.resetFields();
      form.setFieldsValue({
        protocol: provider?.protocol ?? 'openai_compatible',
        name: provider?.name ?? '',
        base_url: provider?.base_url ?? '',
        allowed_private_cidrs: provider?.allowed_private_cidrs ?? [],
      });
    }
  }, [open, provider, form]);
  return (
    <Modal
      title={provider ? '编辑供应商连接' : '添加供应商连接'}
      open={open}
      onCancel={onCancel}
      footer={null}
      destroyOnHidden
    >
      <Form form={form} layout="vertical" onFinish={onSave} disabled={saving}>
        <Form.Item
          name="name"
          label="连接名称"
          rules={[
            {
              required: true,
              whitespace: true,
              message: '请填写便于识别的名称',
            },
            { max: 100 },
          ]}
        >
          <Input placeholder="例如：企业模型服务" />
        </Form.Item>
        <Form.Item
          name="protocol"
          label="接口协议"
          rules={[{ required: true }]}
        >
          <Select
            options={[
              { value: 'openai_compatible', label: 'OpenAI 兼容接口' },
              { value: 'anthropic', label: 'Anthropic Messages' },
            ]}
          />
        </Form.Item>
        <Form.Item
          name="base_url"
          label="API 地址"
          extra="填写包含版本前缀的服务地址，例如 https://models.example.com/v1"
          rules={[
            { required: true, message: '请填写 API 地址' },
            {
              validator: async (_, value: string) => {
                if (!value) return;
                try {
                  const url = new URL(value);
                  if (
                    url.protocol !== 'https:' ||
                    url.username ||
                    url.password ||
                    url.search ||
                    url.hash
                  )
                    throw new Error();
                } catch {
                  throw new Error('请输入无凭据、无查询参数的 HTTPS 地址');
                }
              },
            },
          ]}
        >
          <Input
            placeholder="https://models.example.com/v1"
            autoComplete="off"
          />
        </Form.Item>
        <Form.Item
          name="api_key"
          label="API Key"
          extra={
            provider?.credential_configured
              ? '已保存凭据。留空保留原凭据，输入新值将替换。'
              : '凭据仅提交至本系统后端，保存后不会回显。'
          }
          rules={[
            {
              required: !provider?.credential_configured,
              message: '请输入 API Key',
            },
          ]}
        >
          <Input.Password
            autoComplete="new-password"
            placeholder={
              provider?.credential_configured
                ? '已配置，留空不修改'
                : '输入供应商 API Key'
            }
          />
        </Form.Item>
        <details>
          <summary style={{ cursor: 'pointer', marginBottom: 16 }}>
            高级连接设置
          </summary>
          <Form.Item
            name="allowed_private_cidrs"
            label="私有部署地址范围"
            extra="仅访问内网模型服务时填写精确 CIDR，例如 10.0.0.8/32。默认不允许连接私网地址。"
          >
            <Select
              mode="tags"
              tokenSeparators={[',']}
              placeholder="可选，填写批准访问的地址范围"
            />
          </Form.Item>
        </details>
        {error && (
          <div
            role="alert"
            style={{ marginBottom: 16, color: 'var(--ant-color-error)' }}
          >
            {error}
          </div>
        )}
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <Button onClick={onCancel} disabled={saving}>
            取消
          </Button>
          <Button type="primary" htmlType="submit" loading={saving}>
            保存连接
          </Button>
        </div>
      </Form>
    </Modal>
  );
}
