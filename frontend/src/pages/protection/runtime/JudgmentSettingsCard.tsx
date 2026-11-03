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
  ALL_JUDGMENT_EVENTS,
  defaultJudgmentSettings,
  getJudgmentSettings,
  type RuntimeJudgmentSettings,
  saveJudgmentSettings,
} from '@/services/axivow/judgment-settings';

function formatUpdatedAt(value?: string) {
  if (!value) return '未上报';
  const time = dayjs(value);
  // Go 的零值时间会被序列化为 0001-01-01；它表示“尚未保存”，不是真实时间。
  if (!time.isValid() || time.year() <= 1) return '未上报';
  return time.format('YYYY-MM-DD HH:mm:ss');
}

export default function JudgmentSettingsCard({
  canEdit,
  asyncAvailable,
}: {
  canEdit: boolean;
  /** 服务端 Worker 是否可用；不可用时异步开关只展示不可编辑。 */
  asyncAvailable?: boolean;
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
      const saved = await saveJudgmentSettings({
        ...value,
        // 控制点不交给用户逐项选择：所有已支持 Hook 默认纳入，Agent 再按
        // 产品能力和同步点决定是否实际调用。
        events: [...ALL_JUDGMENT_EVENTS],
      });
      setUpdatedAt(saved?.updated_at ?? updatedAt);
      message.success('AI 研判配置已保存；同步设置随策略下发，异步设置立即生效');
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
          AI 研判设置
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
        同步兜底只在规则没有给出决策时调用模型；异步研判在规则命中并产生告警后由
        Worker 分析，仅提供建议，不改变规则阻断。控制点自动覆盖所有已支持的
        Hook，不需要逐项选择。
      </Typography.Paragraph>
      {asyncAvailable === false ? (
        <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 12 }}>
          服务端未启用异步研判 Worker，异步开关当前不可用。
        </Typography.Text>
      ) : null}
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
            label="启用同步兜底研判"
            valuePropName="checked"
            tooltip="规则未给出决策时，在动作执行前调用模型；可阻断"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="async_enabled"
            label="启用异步告警研判"
            valuePropName="checked"
            tooltip="规则命中并产生告警后由 Worker 分析；只提供建议，不阻断"
          >
            <Switch disabled={asyncAvailable === false} />
          </Form.Item>
          <Form.Item
            name="shadow"
            label="影子模式"
            valuePropName="checked"
            tooltip="记录判定但不拦截"
          >
            <Switch />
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
