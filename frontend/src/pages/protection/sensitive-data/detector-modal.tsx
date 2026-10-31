import {
  Alert,
  App,
  Button,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import type { SensitiveDetector } from '@/services/ant-design-pro/api';
import { validateSensitivePattern } from '@/services/ant-design-pro/api';

type Props = {
  open: boolean;
  initial?: SensitiveDetector | null;
  existing: SensitiveDetector[];
  onCancel: () => void;
  onSubmit: (detector: SensitiveDetector) => void;
};

type FormValues = {
  category: string;
  name: string;
  description: string;
  pattern: string;
  validator: SensitiveDetector['validator'];
  sample?: string;
  counter_example?: string;
  enabled: boolean;
};

const emptyValues: FormValues = {
  category: '',
  name: '',
  description: '',
  pattern: '',
  validator: '',
  sample: '',
  counter_example: '',
  enabled: true,
};

type TestResult = { ok: boolean; text: string };

/**
 * 自定义/覆盖敏感数据识别规则。内置分类同样可编辑（保存为覆盖版本），
 * 正则与样例验证以服务端引擎为准，浏览器不自行判定“通过”。
 */
export default function DetectorModal({
  open,
  initial,
  existing,
  onCancel,
  onSubmit,
}: Props) {
  const { message } = App.useApp();
  const [form] = Form.useForm<FormValues>();
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<TestResult | null>(null);
  const editing = Boolean(initial);

  useEffect(() => {
    if (!open) return;
    setTestResult(null);
    form.setFieldsValue(initial ? { ...emptyValues, ...initial } : emptyValues);
  }, [open, initial, form]);

  const runTest = async () => {
    let values: FormValues;
    try {
      values = await form.validateFields(['pattern']);
    } catch {
      return;
    }
    if (!values.pattern) return;
    setTesting(true);
    try {
      const result = await validateSensitivePattern({
        pattern: values.pattern,
        sample: form.getFieldValue('sample') || '',
        counter_example: form.getFieldValue('counter_example') || '',
      });
      const parts: string[] = ['服务端已接受该正则'];
      const sample = form.getFieldValue('sample') as string | undefined;
      const counter = form.getFieldValue('counter_example') as
        | string
        | undefined;
      if (sample) {
        parts.push(result.sample_matches ? '样例命中' : '样例未命中');
      }
      if (counter) {
        parts.push(
          result.counter_matches ? '反例也命中（请调整）' : '反例未命中',
        );
      }
      const ok =
        (!sample || result.sample_matches) &&
        (!counter || !result.counter_matches);
      setTestResult({ ok, text: parts.join('；') });
    } catch (err) {
      setTestResult({
        ok: false,
        text: err instanceof Error ? err.message : '验证失败',
      });
    } finally {
      setTesting(false);
    }
  };

  const submit = async () => {
    const values = await form.validateFields();
    const duplicated = existing.some(
      (d) => d.category === values.category && d.category !== initial?.category,
    );
    if (duplicated) {
      message.error('该分类已存在，请改用其他分类名');
      return;
    }
    onSubmit({
      category: values.category.trim(),
      name: values.name.trim(),
      description: (values.description ?? '').trim(),
      pattern: values.pattern,
      validator: values.validator ?? '',
      enabled: values.enabled,
      builtin: initial?.builtin ?? false,
      sample: values.sample ?? '',
      counter_example: values.counter_example ?? '',
    });
  };

  return (
    <Modal
      open={open}
      title={
        editing ? `编辑识别规则 · ${initial?.category}` : '新增自定义识别类别'
      }
      width={720}
      destroyOnHidden
      onCancel={onCancel}
      footer={
        <Space>
          <Button onClick={runTest} loading={testing}>
            服务端验证
          </Button>
          <Button onClick={onCancel}>取消</Button>
          <Button type="primary" onClick={submit}>
            保存到草稿
          </Button>
        </Space>
      }
    >
      <Form form={form} layout="vertical" initialValues={emptyValues}>
        <Form.Item
          name="category"
          label="分类标识"
          rules={[
            { required: true, message: '请输入分类标识' },
            {
              pattern: /^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$/,
              message: '使用小写点分命名，例如 custom.employee_id',
            },
          ]}
          extra={
            editing
              ? '分类标识创建后不可修改；内置分类保存后成为覆盖版本。'
              : '同一分类只能存在一条规则。'
          }
        >
          <Input placeholder="custom.employee_id" disabled={editing} />
        </Form.Item>
        <Form.Item
          name="name"
          label="名称"
          rules={[{ required: true, message: '请输入名称' }]}
        >
          <Input placeholder="员工号" />
        </Form.Item>
        <Form.Item name="description" label="说明">
          <Input placeholder="命中后展示在敏感数据事件中的解释" />
        </Form.Item>
        <Form.Item
          name="pattern"
          label="正则"
          rules={[{ required: true, message: '请输入正则' }]}
          extra="使用 Go RE2 语法，在服务端校验；保存前请用样例与反例验证。"
        >
          <Input.TextArea
            autoSize={{ minRows: 2, maxRows: 4 }}
            style={{ fontFamily: 'monospace' }}
          />
        </Form.Item>
        <Form.Item name="validator" label="附加校验" initialValue="">
          <Select
            options={[
              { value: '', label: '无' },
              { value: 'luhn', label: 'Luhn 校验（银行卡号）' },
              { value: 'phone_digits', label: '电话位数（8-15 位数字）' },
            ]}
          />
        </Form.Item>
        <Space size="large" style={{ display: 'flex' }} align="start">
          <Form.Item name="sample" label="样例（应命中）" style={{ flex: 1 }}>
            <Input style={{ fontFamily: 'monospace' }} />
          </Form.Item>
          <Form.Item
            name="counter_example"
            label="反例（不应命中）"
            style={{ flex: 1 }}
          >
            <Input style={{ fontFamily: 'monospace' }} />
          </Form.Item>
        </Space>
        <Form.Item name="enabled" label="启用" valuePropName="checked">
          <Switch size="small" />
        </Form.Item>
      </Form>
      {testResult && (
        <Alert
          type={testResult.ok ? 'success' : 'warning'}
          showIcon
          title={testResult.text}
          description={
            <Typography.Text type="secondary">
              样例验证只证明当前样例，不代表真实场景全部通过。
            </Typography.Text>
          }
        />
      )}
    </Modal>
  );
}
