import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
} from 'antd';
import { useEffect } from 'react';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/ant-design-pro/api';

type Props = {
  open: boolean;
  detectors: SensitiveDetector[];
  existing: SensitiveRule[];
  initial?: SensitiveRule | null;
  onCancel: () => void;
  onSubmit: (rule: SensitiveRule) => void;
};

type FormValues = {
  id: string;
  event: string;
  field?: string[];
  detector: string;
  action: SensitiveRule['action'];
  priority: number;
  replacement?: string;
};

// 与服务端校验保持一致的常用事件子集；后端仍会拒绝未知事件。
const eventOptions = [
  'UserPromptSubmit',
  'PreToolUse',
  'PostToolUse',
  'PostToolUseFailure',
  'PermissionRequest',
  'UserPromptExpansion',
  'SessionStart',
  'SessionEnd',
  'Stop',
  'SubagentStop',
  'Notification',
  'PreCompact',
].map((value) => ({ value, label: value }));

const fieldOptions = [
  'prompt',
  'tool_input',
  'tool_response',
  'content',
  'last_assistant_message',
  'reason',
  'task_description',
].map((value) => ({ value, label: value }));

/** 运行规则：命中哪个分类、在什么事件/字段上、采取 observe 还是同步阻断/改写。 */
export default function RuleModal({
  open,
  detectors,
  existing,
  initial,
  onCancel,
  onSubmit,
}: Props) {
  const [form] = Form.useForm<FormValues>();
  const action = Form.useWatch('action', form);
  const editing = Boolean(initial);

  useEffect(() => {
    if (!open) return;
    if (initial) {
      form.setFieldsValue({
        ...initial,
        field: initial.field ? [initial.field] : [],
      });
      return;
    }
    form.setFieldsValue({
      id: `rule-${existing.length + 1}`,
      event: 'UserPromptSubmit',
      field: ['prompt'],
      detector: detectors.find((d) => d.enabled)?.category ?? '',
      action: 'deny',
      priority: 100,
      replacement: '',
    });
  }, [open, initial, existing.length, detectors, form]);

  const submit = async () => {
    const values = await form.validateFields();
    const fieldValue = values.field;
    const field = (
      Array.isArray(fieldValue) ? (fieldValue[0] ?? '') : (fieldValue ?? '')
    ).trim();
    onSubmit({
      id: values.id.trim(),
      event: values.event,
      field,
      detector: values.detector,
      action: values.action,
      priority: values.priority,
      replacement:
        values.action === 'redact' ? (values.replacement ?? '').trim() : '',
    });
  };

  return (
    <Modal
      open={open}
      title={editing ? `编辑运行规则 · ${initial?.id}` : '新增运行规则'}
      width={640}
      destroyOnHidden
      onCancel={onCancel}
      footer={
        <Space>
          <Button onClick={onCancel}>取消</Button>
          <Button type="primary" onClick={submit}>
            保存到草稿
          </Button>
        </Space>
      }
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title="动作取决于控制点能力"
        description="deny 只在 UserPromptSubmit / PreToolUse 这两个已验证的同步控制点生效；改写（redact）仅 PreToolUse 的 tool_input 支持。其他事件只能观察，不会伪报为已阻断。"
      />
      <Form form={form} layout="vertical">
        <Form.Item
          name="id"
          label="规则 ID"
          rules={[
            { required: true, message: '请输入规则 ID' },
            {
              validator: async (_, value: string) => {
                if (
                  value &&
                  existing.some((r) => r.id === value && r.id !== initial?.id)
                ) {
                  throw new Error('规则 ID 已存在');
                }
              },
            },
          ]}
        >
          <Input placeholder="block-prompt-secrets" disabled={editing} />
        </Form.Item>
        <Space size="large" style={{ display: 'flex' }} align="start">
          <Form.Item
            name="event"
            label="事件"
            style={{ flex: 1 }}
            rules={[{ required: true }]}
          >
            <Select options={eventOptions} showSearch />
          </Form.Item>
          <Form.Item name="field" label="字段（可留空）" style={{ flex: 1 }}>
            <Select
              options={fieldOptions}
              allowClear
              showSearch
              mode="tags"
              maxCount={1}
            />
          </Form.Item>
        </Space>
        <Space size="large" style={{ display: 'flex' }} align="start">
          <Form.Item
            name="detector"
            label="检测分类"
            style={{ flex: 1 }}
            rules={[{ required: true }]}
          >
            <Select
              showSearch
              options={detectors
                .filter((d) => d.enabled)
                .map((d) => ({
                  value: d.category,
                  label: `${d.name}（${d.category}）`,
                }))}
            />
          </Form.Item>
          <Form.Item
            name="action"
            label="动作"
            style={{ flex: 1 }}
            rules={[{ required: true }]}
          >
            <Select
              options={[
                { value: 'deny', label: 'deny · 阻断' },
                {
                  value: 'redact',
                  label: 'redact · 改写（仅 PreToolUse.tool_input）',
                },
              ]}
            />
          </Form.Item>
          <Form.Item name="priority" label="优先级" style={{ width: 120 }}>
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
        </Space>
        {action === 'redact' && (
          <Form.Item
            name="replacement"
            label="替换占位符"
            rules={[{ required: true, message: '改写必须提供占位符' }]}
          >
            <Input placeholder="[已脱敏]" />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
