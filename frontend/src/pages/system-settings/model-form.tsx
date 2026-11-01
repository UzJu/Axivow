import { Button, Form, Input, InputNumber, Modal, Select } from 'antd';
import { useEffect } from 'react';
import type { ModelProfile, Provider } from './service';

export type ModelValues = Omit<ModelProfile, 'id'>;
export default function ModelForm({
  open,
  profile,
  providers,
  saving,
  error,
  onCancel,
  onSave,
}: {
  open: boolean;
  profile?: ModelProfile;
  providers: Provider[];
  saving: boolean;
  error: string;
  onCancel: () => void;
  onSave: (values: ModelValues) => Promise<void>;
}) {
  const [form] = Form.useForm<ModelValues>();
  useEffect(() => {
    if (open) {
      form.resetFields();
      form.setFieldsValue(
        profile ?? {
          name: '',
          provider: providers[0]?.id,
          model: '',
          timeout_seconds: 30,
          max_output_tokens: 2048,
          max_concurrency: 2,
          daily_token_budget: 0,
        },
      );
    }
  }, [open, profile, providers, form]);
  return (
    <Modal
      open={open}
      title={profile ? '编辑模型' : '添加模型'}
      footer={null}
      onCancel={onCancel}
      destroyOnHidden
    >
      <Form form={form} layout="vertical" onFinish={onSave} disabled={saving}>
        <Form.Item
          name="name"
          label="显示名称"
          rules={[
            { required: true, whitespace: true, message: '请填写模型显示名称' },
            { max: 100 },
          ]}
        >
          <Input placeholder="例如：通用推理模型" />
        </Form.Item>
        <Form.Item
          name="provider"
          label="供应商连接"
          rules={[{ required: true, message: '请选择供应商连接' }]}
        >
          <Select
            options={providers.map((provider) => ({
              value: provider.id,
              label: provider.name || provider.id,
            }))}
          />
        </Form.Item>
        <Form.Item
          name="model"
          label="供应商模型 ID"
          extra="请填写该服务实际支持的模型 ID。显示名称不会改变发送给供应商的模型 ID。"
          rules={[
            {
              required: true,
              whitespace: true,
              message: '请填写供应商模型 ID',
            },
            { max: 256 },
          ]}
        >
          <Input placeholder="填写服务提供的模型 ID" />
        </Form.Item>
        <details>
          <summary style={{ cursor: 'pointer', marginBottom: 16 }}>
            高级设置
          </summary>
          <Form.Item
            name="timeout_seconds"
            label="请求超时（秒）"
            rules={[{ required: true }]}
          >
            <InputNumber
              min={1}
              max={120}
              precision={0}
              style={{ width: '100%' }}
            />
          </Form.Item>
          <Form.Item
            name="max_output_tokens"
            label="最大输出 tokens"
            rules={[{ required: true }]}
          >
            <InputNumber
              min={1}
              max={16384}
              precision={0}
              style={{ width: '100%' }}
            />
          </Form.Item>
          <Form.Item
            name="max_concurrency"
            label="最大并发请求"
            rules={[{ required: true }]}
          >
            <InputNumber
              min={1}
              max={32}
              precision={0}
              style={{ width: '100%' }}
            />
          </Form.Item>
          <Form.Item
            name="daily_token_budget"
            label="每日 token 额度"
            extra="0 表示不设置每日额度；启用后按 UTC 日统计。"
          >
            <InputNumber min={0} precision={0} style={{ width: '100%' }} />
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
            保存模型
          </Button>
        </div>
      </Form>
    </Modal>
  );
}
