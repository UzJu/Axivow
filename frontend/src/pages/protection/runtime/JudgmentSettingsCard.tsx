import { SafetyCertificateOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Form,
  Space,
  Tabs,
  Tag,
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
import {
  ContextSection,
  MemorySection,
  RuntimeJudgmentSection,
  SemanticSection,
  SummarySection,
} from './JudgmentSettingsSections';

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
  const syncEnabled = Form.useWatch('enabled', form);
  const asyncEnabled = Form.useWatch('async_enabled', form);
  const shadow = Form.useWatch('shadow', form);
  const sessionMemory = Form.useWatch('session_memory', form);
  const dataPolicy = Form.useWatch('data_policy', form);
  const semanticDetection = Form.useWatch('semantic_detection_enabled', form);
  const detectionPlan = Form.useWatch('detection_plan', form);
  const memoryEnabled = Boolean(sessionMemory?.enabled);
  const summaryAllowed = memoryEnabled && dataPolicy === 'redacted_excerpt';
  const metadataOnly = dataPolicy === 'metadata_only';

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
            : '读取运行时安全配置失败',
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
    // 摘要依赖记忆投影和脱敏摘录；关闭任一项时同时关闭摘要，避免保存一个
    // 无法执行或只能摘要空内容的组合。
    if (!summaryAllowed) {
      value.session_memory.summary.enabled = false;
    }
    setSaving(true);
    try {
      // detection_product_plans 不是 Form.Item，validateFields 不会返回它；
      // 必须从表单存储显式取值，否则产品级覆盖会在保存时丢失。
      const productPlans =
        (form.getFieldValue('detection_product_plans') as
          | RuntimeJudgmentSettings['detection_product_plans']
          | undefined) ??
        value.detection_product_plans ??
        {};
      const saved = await saveJudgmentSettings({
        ...value,
        detection_product_plans: productPlans,
        // 控制点不交给用户逐项选择：所有已支持 Hook 默认纳入，Agent 再按
        // 产品能力和同步点决定是否实际调用。
        events: [...ALL_JUDGMENT_EVENTS],
      });
      form.setFieldsValue(saved);
      setUpdatedAt(saved?.updated_at ?? updatedAt);
      message.success('运行时安全配置已保存，后续事件与研判立即按新配置执行');
    } catch (error: unknown) {
      // 保存失败可能来自引用校验（invalid_reference）；展示后端原因，避免只提示“保存失败”。
      const err = error as {
        response?: { data?: { message?: string } };
      } | null;
      message.error(err?.response?.data?.message || '保存运行时安全配置失败');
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
          运行时安全与 AI 研判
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
          title="读取运行时安全配置失败"
          description={`${loadError}。当前未加载真实配置，保存已禁用；请重试。`}
          action={
            <Button size="small" onClick={load}>
              重试
            </Button>
          }
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Space wrap size={[8, 8]} style={{ marginBottom: 8 }}>
        <Tag color={syncEnabled ? 'green' : 'default'}>
          同步兜底 {syncEnabled ? '开启' : '关闭'}
        </Tag>
        <Tag color={asyncEnabled ? 'green' : 'default'}>
          异步研判 {asyncEnabled ? '开启' : '关闭'}
        </Tag>
        {shadow ? <Tag color="gold">影子模式</Tag> : null}
        <Tag
          color={
            semanticDetection
              ? detectionPlan?.mode === 'primary'
                ? 'blue'
                : 'gold'
              : 'default'
          }
        >
          语义检测
          {semanticDetection
            ? detectionPlan?.mode === 'primary'
              ? ' · Primary'
              : ' · Shadow'
            : ' · 关闭'}
        </Tag>
        <Tag color={memoryEnabled ? 'green' : 'default'}>
          会话记忆 {memoryEnabled ? '开启' : '关闭'}
        </Tag>
      </Space>
      <Typography.Text type="secondary">
        最近保存：{formatUpdatedAt(updatedAt)}
      </Typography.Text>
      {asyncAvailable === false ? (
        <Typography.Text type="secondary" style={{ display: 'block' }}>
          服务端异步研判 Worker 不可用，异步开关当前不可编辑。
        </Typography.Text>
      ) : null}

      <Form
        form={form}
        layout="vertical"
        disabled={!canEdit || Boolean(loadError)}
        initialValues={defaultJudgmentSettings}
        style={{ marginTop: 12 }}
      >
        <Tabs
          items={[
            {
              key: 'runtime',
              label: '研判执行',
              forceRender: true,
              children: (
                <RuntimeJudgmentSection asyncAvailable={asyncAvailable} />
              ),
            },
            {
              key: 'context',
              label: '模型与上下文',
              forceRender: true,
              children: <ContextSection metadataOnly={metadataOnly} />,
            },
            {
              key: 'semantic',
              label: '语义检测',
              forceRender: true,
              children: (
                <SemanticSection
                  enabled={Boolean(semanticDetection)}
                  mode={detectionPlan?.mode}
                  canEdit={canEdit}
                />
              ),
            },
            {
              key: 'memory',
              label: '会话记忆',
              forceRender: true,
              children: <MemorySection enabled={memoryEnabled} />,
            },
            {
              key: 'summary',
              label: '语义摘要',
              forceRender: true,
              children: (
                <SummarySection
                  memoryEnabled={memoryEnabled}
                  summaryAllowed={summaryAllowed}
                />
              ),
            },
          ]}
        />
      </Form>
    </Card>
  );
}
