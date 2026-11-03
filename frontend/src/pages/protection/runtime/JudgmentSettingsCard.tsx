import { SafetyCertificateOutlined } from '@ant-design/icons';
import { App, Button, Card, Form, InputNumber, Select, Space, Switch, Typography } from 'antd';
import { useEffect, useState } from 'react';
import {
  defaultJudgmentSettings,
  getJudgmentSettings,
  saveJudgmentSettings,
  type RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';

const eventOptions = [
  { label: '用户输入提交', value: 'UserPromptSubmit' },
  { label: '工具调用前', value: 'PreToolUse' },
  { label: '权限请求', value: 'PermissionRequest' },
  { label: 'Cursor preToolUse', value: 'preToolUse' },
  { label: 'Cursor beforeSubmitPrompt', value: 'beforeSubmitPrompt' },
  { label: 'Cursor beforeShellExecution', value: 'beforeShellExecution' },
  { label: 'Cursor beforeMCPExecution', value: 'beforeMCPExecution' },
  { label: 'Cursor beforeReadFile', value: 'beforeReadFile' },
  { label: 'Kilo tool.execute.before', value: 'tool.execute.before' },
  { label: 'Hermes pre_tool_call', value: 'pre_tool_call' },
  { label: 'Cline TaskStart', value: 'TaskStart' },
  { label: 'OpenClaw before_tool_call', value: 'before_tool_call' },
  { label: 'OpenClaw before_agent_run', value: 'before_agent_run' },
];

export default function JudgmentSettingsCard({ canEdit }: { canEdit: boolean }) {
  const { message } = App.useApp();
  const [form] = Form.useForm<RuntimeJudgmentSettings>();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    getJudgmentSettings()
      .then((value) => form.setFieldsValue(value))
      .catch(() => form.setFieldsValue(defaultJudgmentSettings))
      .finally(() => setLoading(false));
  }, [form]);

  const save = async () => {
    const value = await form.validateFields();
    setSaving(true);
    try {
      await saveJudgmentSettings({ ...defaultJudgmentSettings, ...value });
      message.success('AI 研判同步配置已保存，Agent 下次策略同步后生效');
    } catch {
      message.error('保存 AI 研判同步配置失败');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card
      size="small"
      loading={loading}
      className="runtime-judgment-settings"
      title={
        <Space>
          <SafetyCertificateOutlined aria-hidden="true" />
          AI 上下文研判同步
        </Space>
      }
      extra={
        canEdit ? (
          <Button type="primary" size="small" loading={saving} onClick={() => void save()}>
            保存
          </Button>
        ) : null
      }
    >
      <Typography.Paragraph type="secondary" style={{ marginBottom: 12 }}>
        规则命中之外，在动作执行前调用模型结合会话上下文判断风险。默认关闭；关闭时不运行任何同步模型调用。
      </Typography.Paragraph>
      <Form form={form} layout="vertical" disabled={!canEdit} initialValues={defaultJudgmentSettings}>
        <Space wrap size="large" align="start">
          <Form.Item name="enabled" label="启用同步研判" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="shadow" label="影子模式" valuePropName="checked" tooltip="记录判定但不拦截">
            <Switch />
          </Form.Item>
          <Form.Item name="events" label="控制点" style={{ minWidth: 220 }}>
            <Select mode="multiple" options={eventOptions} />
          </Form.Item>
          <Form.Item name="timeout_ms" label="超时 (ms)">
            <InputNumber min={100} max={180000} step={100} />
          </Form.Item>
          <Form.Item name="min_confidence" label="最低置信度">
            <InputNumber min={0} max={1} step={0.05} />
          </Form.Item>
          <Form.Item name="failure_mode" label="失败模式">
            <Select
              options={[
                { label: '观察（保持规则决策）', value: 'observe' },
                { label: '失败关闭（仅显式配置）', value: 'closed' },
              ]}
            />
          </Form.Item>
          <Form.Item name="risk_block_threshold" label="会话风险阻断阈值" tooltip="0 表示不按会话风险阻断下一步">
            <InputNumber min={0} max={100} />
          </Form.Item>
          <Form.Item name="canary_percent" label="Canary %" tooltip="0/100 表示全部">
            <InputNumber min={0} max={100} />
          </Form.Item>
        </Space>
      </Form>
    </Card>
  );
}
