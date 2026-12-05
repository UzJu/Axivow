import {
  BellOutlined,
  EditOutlined,
  ExclamationCircleOutlined,
  EyeOutlined,
  LockOutlined,
  RobotOutlined,
  SafetyCertificateOutlined,
  SaveOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App,
  Badge,
  Button,
  Card,
  Col,
  Form,
  type FormInstance,
  Modal,
  Row,
  Space,
  Table,
  type TableProps,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import {
  ALL_JUDGMENT_EVENTS,
  type ContentSources,
  type DetectionPlan,
  defaultJudgmentSettings,
  getJudgmentSettings,
  normalizeJudgmentSettings,
  type RuntimeJudgmentSettings,
  saveJudgmentSettings,
} from '@/services/axivow/judgment-settings';
import { BehaviorPreview } from './BehaviorPreview';
import { ContextTab } from './ContextTab';
import { ExecutionTab } from './ExecutionTab';
import { MemoryTab, SummaryTab } from './MemoryTabs';
import { SemanticTab } from './SemanticTab';
import {
  buildImpactChanges,
  formatUpdatedAt,
  type ImpactChange,
  settingsSignature,
  useRuntimeStyles,
} from './shared';

type PendingSave = {
  value: RuntimeJudgmentSettings;
  changes: ImpactChange[];
};

type TabKey = 'execution' | 'semantic' | 'context' | 'memory' | 'summary';

function errorMessage(error: unknown, fallback: string) {
  const err = error as
    | {
        response?: { data?: { message?: string } };
        message?: string;
      }
    | null
    | undefined;
  return err?.response?.data?.message || err?.message || fallback;
}

function isFieldError(error: unknown) {
  return Boolean(error && typeof error === 'object' && 'errorFields' in error);
}

/**
 * 保存失败时把后端可定位的错误映射到表单字段和对应标签页；无法定位的
 * 错误只通过顶部 Alert 展示，绝不丢弃用户当前修改。
 */
function applyFieldError(
  form: FormInstance<RuntimeJudgmentSettings>,
  message: string,
): TabKey | null {
  if (message.includes('detection_product_plans')) return 'semantic';
  if (
    message.includes('session_memory.summary.profile_id') ||
    message.includes('启用语义摘要')
  ) {
    form.setFields([
      {
        name: ['session_memory', 'summary', 'profile_id'],
        errors: [message],
      },
    ]);
    return 'summary';
  }
  if (message.includes('profile_id')) {
    form.setFields([{ name: ['profile_id'], errors: [message] }]);
    return 'context';
  }
  if (message.includes('embedding_profile')) {
    form.setFields([
      {
        name: ['detection_plan', 'embedding_profile'],
        errors: [message],
      },
    ]);
    return 'semantic';
  }
  return null;
}

const impactColumns: TableProps<ImpactChange>['columns'] = [
  {
    title: '变更',
    dataIndex: 'title',
    width: 210,
    render: (title: string, change) => (
      <Space size={6} align="start">
        <Tag
          icon={<ExclamationCircleOutlined />}
          color={change.color}
          style={{ marginInlineEnd: 0 }}
        >
          变更
        </Tag>
        <Typography.Text strong>{title}</Typography.Text>
      </Space>
    ),
  },
  { title: '对后续事件的影响', dataIndex: 'detail' },
];

/**
 * 运行时 AI 研判配置工作区：一份表单跨五个标签共享，右侧预览随草稿实时
 * 更新；保存前对会影响真实动作的差异做确认。保存立即写入后端。
 */
export function JudgmentSettingsWorkspace({ canEdit }: { canEdit: boolean }) {
  const { styles } = useRuntimeStyles();
  const { message } = App.useApp();
  const [form] = Form.useForm<RuntimeJudgmentSettings>();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [saveError, setSaveError] = useState('');
  const [saved, setSaved] = useState<RuntimeJudgmentSettings | null>(null);
  const [effectiveSources, setEffectiveSources] = useState<
    ContentSources | undefined
  >();
  const [updatedAt, setUpdatedAt] = useState<string | undefined>();
  const [tab, setTab] = useState<TabKey>('execution');
  const [pendingSave, setPendingSave] = useState<PendingSave | null>(null);

  const watched = Form.useWatch([], form) as
    | RuntimeJudgmentSettings
    | undefined;
  const values = watched ?? saved ?? defaultJudgmentSettings;
  const dirty = useMemo(
    () =>
      Boolean(
        saved &&
          watched &&
          settingsSignature(watched) !== settingsSignature(saved),
      ),
    [saved, watched],
  );

  const load = useCallback(() => {
    setLoading(true);
    setLoadError('');
    getJudgmentSettings()
      .then((item) => {
        form.setFieldsValue(item);
        setSaved(item);
        setEffectiveSources(item.effective_content_sources);
        setUpdatedAt(item.updated_at);
      })
      .catch((err: unknown) => {
        // 读取失败时保留表单现状并禁用保存：不能用默认值覆盖真实配置。
        setLoadError(errorMessage(err, '读取运行时 AI 研判配置失败'));
      })
      .finally(() => setLoading(false));
  }, [form]);

  useEffect(() => {
    load();
  }, [load]);

  const collect = useCallback(async () => {
    const raw = await form.validateFields();
    const current = normalizeJudgmentSettings(raw);
    const memoryEnabled = Boolean(raw.session_memory?.enabled);
    const summaryAllowed =
      memoryEnabled && raw.data_policy === 'redacted_excerpt';
    const productPlans =
      (form.getFieldValue('detection_product_plans') as
        | Record<string, DetectionPlan>
        | undefined) ?? current.detection_product_plans;

    return normalizeJudgmentSettings({
      ...current,
      // 控制点不交给用户逐项选择：所有已支持 Hook 默认纳入，Agent 再按
      // 产品能力和同步点决定是否实际调用。
      events: [...ALL_JUDGMENT_EVENTS],
      // 摘要依赖记忆投影与脱敏摘录；依赖不满足时保存为关闭，避免保存一个
      // 无法执行或只能摘要空内容的组合。
      session_memory: {
        ...current.session_memory,
        summary: {
          ...current.session_memory.summary,
          enabled: summaryAllowed
            ? current.session_memory.summary.enabled
            : false,
        },
      },
      detection_product_plans: productPlans,
    });
  }, [form]);

  const commit = useCallback(
    async (value: RuntimeJudgmentSettings) => {
      setSaving(true);
      try {
        const result = await saveJudgmentSettings(value);
        form.setFieldsValue(result);
        setSaved(result);
        setEffectiveSources(result.effective_content_sources);
        setUpdatedAt(result.updated_at);
        setPendingSave(null);
        setSaveError('');
        message.success(
          '配置已保存；Backend 侧后续事件按新配置处理，端点在下一次策略同步后执行',
        );
      } catch (err: unknown) {
        const detail = errorMessage(err, '保存运行时 AI 研判配置失败');
        setPendingSave(null);
        setSaveError(detail);
        const errorTab = applyFieldError(form, detail);
        if (errorTab) setTab(errorTab);
        message.error(detail);
      } finally {
        setSaving(false);
      }
    },
    [form, message],
  );

  const requestSave = useCallback(async () => {
    if (!canEdit || loadError) return;
    setSaveError('');
    let next: RuntimeJudgmentSettings;
    try {
      next = await collect();
    } catch (err: unknown) {
      if (!isFieldError(err)) {
        setSaveError(errorMessage(err, '校验运行时 AI 研判配置失败'));
      }
      return;
    }
    const changes = buildImpactChanges(saved ?? defaultJudgmentSettings, next);
    if (changes.length) {
      setPendingSave({ value: next, changes });
      return;
    }
    await commit(next);
  }, [canEdit, collect, commit, loadError, saved]);

  const status = loading
    ? { status: 'processing' as const, text: '正在读取配置' }
    : loadError
      ? { status: 'error' as const, text: '配置读取失败' }
      : dirty
        ? { status: 'warning' as const, text: '有未保存修改' }
        : { status: 'success' as const, text: '与已保存配置一致' };

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <PageHeading
        icon={<SafetyCertificateOutlined />}
        title="运行时 AI 研判"
        subtitle="配置 AI 何时介入、读取哪些上下文，以及研判结果如何参与运行时决策。"
        meta={
          <>
            <Tag
              icon={canEdit ? <EditOutlined /> : <LockOutlined />}
              color={canEdit ? 'blue' : undefined}
            >
              {canEdit ? '可编辑配置' : '只读访问'}
            </Tag>
            <Badge status={status.status} text={status.text} />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              最近保存：{formatUpdatedAt(updatedAt)}
            </Typography.Text>
            <Tag
              icon={<RobotOutlined />}
              color={values.enabled ? 'green' : undefined}
            >
              同步 AI {values.enabled ? '开启' : '关闭'}
            </Tag>
            <Tag
              icon={<BellOutlined />}
              color={values.async_enabled ? 'blue' : undefined}
            >
              异步研判 {values.async_enabled ? '开启' : '关闭'}
            </Tag>
            {values.shadow ? (
              <Tag icon={<EyeOutlined />} color="gold">
                影子模式
              </Tag>
            ) : null}
          </>
        }
        actions={
          canEdit ? (
            <Button
              type="primary"
              icon={<SaveOutlined />}
              loading={saving}
              disabled={loading || Boolean(loadError) || !dirty}
              onClick={() => void requestSave()}
            >
              保存配置
            </Button>
          ) : undefined
        }
      />

      {loadError ? (
        <Alert
          type="error"
          showIcon
          title="读取运行时 AI 研判配置失败"
          description={`${loadError}。当前未加载真实配置，保存已禁用；请重试。`}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}

      {saveError ? (
        <Alert
          type="error"
          showIcon
          closable={{ onClose: () => setSaveError('') }}
          title="保存失败，当前修改已保留"
          description={saveError}
          action={
            <Button size="small" onClick={() => void requestSave()}>
              重试保存
            </Button>
          }
        />
      ) : null}

      <Form
        form={form}
        layout="vertical"
        initialValues={defaultJudgmentSettings}
        disabled={!canEdit || loading || Boolean(loadError)}
      >
        <Card
          variant="outlined"
          className={styles.tabsCard}
          styles={{ body: { padding: 16 } }}
        >
          <Tabs
            activeKey={tab}
            onChange={(key) => setTab(key as TabKey)}
            items={[
              {
                key: 'execution',
                label: '研判与执行',
                forceRender: true,
                children: (
                  <Row gutter={[16, 16]}>
                    <Col xs={24} xl={15}>
                      <ExecutionTab values={values} />
                    </Col>
                    <Col xs={24} xl={9}>
                      <div className={styles.sticky}>
                        <BehaviorPreview
                          values={values}
                          effectiveSources={effectiveSources}
                          loading={loading}
                        />
                      </div>
                    </Col>
                  </Row>
                ),
              },
              {
                key: 'semantic',
                label: '语义检测',
                forceRender: true,
                children: <SemanticTab values={values} canEdit={canEdit} />,
              },
              {
                key: 'context',
                label: '模型与上下文',
                forceRender: true,
                children: (
                  <ContextTab
                    values={values}
                    effectiveSources={effectiveSources}
                  />
                ),
              },
              {
                key: 'memory',
                label: '会话记忆',
                forceRender: true,
                children: <MemoryTab values={values} />,
              },
              {
                key: 'summary',
                label: '语义摘要',
                forceRender: true,
                children: (
                  <SummaryTab
                    values={values}
                    summaryAllowed={
                      values.session_memory.enabled &&
                      values.data_policy === 'redacted_excerpt'
                    }
                  />
                ),
              },
            ]}
          />
        </Card>
      </Form>

      <Modal
        title="保存前确认执行影响"
        open={Boolean(pendingSave)}
        onCancel={() => setPendingSave(null)}
        onOk={() => pendingSave && void commit(pendingSave.value)}
        confirmLoading={saving}
        okText="确认保存"
        cancelText="返回检查"
        width={640}
        destroyOnHidden
      >
        <Typography.Paragraph type="secondary">
          保存后 Backend
          侧立即按新配置处理后续事件，端点在下一次策略同步后执行。
          以下变更会影响真实动作、模型调用范围或数据外发范围。
        </Typography.Paragraph>
        <Table<ImpactChange>
          size="small"
          rowKey="key"
          pagination={false}
          dataSource={pendingSave?.changes ?? []}
          columns={impactColumns}
        />
      </Modal>
    </Space>
  );
}
