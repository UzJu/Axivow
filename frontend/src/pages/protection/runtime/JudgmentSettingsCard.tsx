import { SafetyCertificateOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Form,
  InputNumber,
  Select,
  Space,
  Switch,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import { useCallback, useEffect, useState } from 'react';
import {
  defaultJudgmentSettings,
  getJudgmentSettings,
  type RuntimeJudgmentSettings,
  saveJudgmentSettings,
} from '@/services/axivow/judgment-settings';

/**
 * 后端允许的同步控制点事件，按产品分组；事件名使用各产品 hook 的原生名称，
 * 不能自行合并或改名。
 */
const eventOptions = [
  {
    label: 'Claude Code',
    options: [
      { label: 'UserPromptSubmit · 用户输入提交', value: 'UserPromptSubmit' },
      { label: 'PreToolUse · 工具调用前', value: 'PreToolUse' },
      { label: 'PermissionRequest · 权限请求', value: 'PermissionRequest' },
      { label: 'ConfigChange · 配置变更', value: 'ConfigChange' },
      { label: 'PostToolBatch · 工具批次结束', value: 'PostToolBatch' },
    ],
  },
  {
    label: 'Cursor',
    options: [
      { label: 'preToolUse · 工具调用前', value: 'preToolUse' },
      {
        label: 'beforeSubmitPrompt · 提交提示词前',
        value: 'beforeSubmitPrompt',
      },
      {
        label: 'beforeShellExecution · Shell 执行前',
        value: 'beforeShellExecution',
      },
      {
        label: 'beforeMCPExecution · MCP 执行前',
        value: 'beforeMCPExecution',
      },
      { label: 'beforeReadFile · 读取文件前', value: 'beforeReadFile' },
      {
        label: 'beforeTabFileRead · Tab 读取文件前',
        value: 'beforeTabFileRead',
      },
      { label: 'subagentStart · 子 Agent 启动', value: 'subagentStart' },
    ],
  },
  {
    label: 'Kilo Code',
    options: [
      {
        label: 'tool.execute.before · 工具执行前',
        value: 'tool.execute.before',
      },
    ],
  },
  {
    label: 'Hermes',
    options: [{ label: 'pre_tool_call · 工具调用前', value: 'pre_tool_call' }],
  },
  {
    label: 'Cline',
    options: [{ label: 'TaskStart · 任务开始', value: 'TaskStart' }],
  },
  {
    label: 'OpenClaw',
    options: [
      { label: 'before_tool_call · 工具调用前', value: 'before_tool_call' },
      { label: 'before_agent_run · Agent 运行前', value: 'before_agent_run' },
    ],
  },
];

function formatUpdatedAt(value?: string) {
  if (!value) return '未上报';
  const time = dayjs(value);
  // Go 的零值时间会被序列化为 0001-01-01；它表示“尚未保存”，不是真实时间。
  if (!time.isValid() || time.year() <= 1) return '未上报';
  return time.format('YYYY-MM-DD HH:mm:ss');
}

export default function JudgmentSettingsCard({
  canEdit,
}: {
  canEdit: boolean;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<RuntimeJudgmentSettings>();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [updatedAt, setUpdatedAt] = useState<string | undefined>();

  const load = useCallback(() => {
    setLoading(true);
    setLoadError('');
    getJudgmentSettings()
      .then((value) => {
        form.setFieldsValue(value);
        setUpdatedAt(value.updated_at);
      })
      .catch((err: unknown) => {
        // 读取失败时保留表单现状并禁用保存：绝不能用默认值覆盖真实配置。
        setLoadError(
          err instanceof Error && err.message
            ? err.message
            : '读取 AI 研判同步配置失败',
        );
      })
      .finally(() => setLoading(false));
  }, [form]);

  useEffect(() => {
    load();
  }, [load]);

  const save = async () => {
    if (loadError) return;
    const value = await form.validateFields();
    setSaving(true);
    try {
      const saved = await saveJudgmentSettings(value);
      setUpdatedAt(saved?.updated_at ?? updatedAt);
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
          <Button
            type="primary"
            size="small"
            loading={saving}
            disabled={Boolean(loadError) || loading}
            onClick={() => void save()}
          >
            保存
          </Button>
        ) : null
      }
    >
      {loadError ? (
        <Alert
          type="error"
          showIcon
          title="读取 AI 研判同步配置失败"
          description={`${loadError}。当前未加载真实配置，保存已禁用；请重试。`}
          action={
            <Button size="small" onClick={load}>
              重试
            </Button>
          }
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Typography.Paragraph type="secondary" style={{ marginBottom: 8 }}>
        规则命中之外，在动作执行前调用模型结合会话上下文判断风险。默认关闭；
        关闭时不运行任何同步模型调用。本卡片只控制同步兜底；告警的异步 AI
        研判由服务端 Worker 配置控制。
      </Typography.Paragraph>
      <Typography.Text type="secondary" className="runtime-protection__hint">
        最近保存：{formatUpdatedAt(updatedAt)}
      </Typography.Text>
      <Form
        form={form}
        layout="vertical"
        disabled={!canEdit || Boolean(loadError)}
        initialValues={defaultJudgmentSettings}
        style={{ marginTop: 12 }}
      >
        <Space wrap size="large" align="start">
          <Form.Item
            name="enabled"
            label="启用同步研判"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="shadow"
            label="影子模式"
            valuePropName="checked"
            tooltip="记录判定但不拦截"
          >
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
          <Form.Item
            name="risk_block_threshold"
            label="会话风险阻断阈值"
            tooltip="0 表示不按会话风险阻断下一步"
          >
            <InputNumber min={0} max={100} />
          </Form.Item>
          <Form.Item
            name="canary_percent"
            label="Canary %"
            tooltip="0/100 表示全部"
          >
            <InputNumber min={0} max={100} />
          </Form.Item>
        </Space>
      </Form>
    </Card>
  );
}
