import type { TableProps } from 'antd';
import {
  AutoComplete,
  Button,
  Drawer,
  Flex,
  Form,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ReactNode } from 'react';
import { useMemo, useState } from 'react';
import { SectionCard, StatStrip } from '@/components/SecurityPage';
import {
  AGENT_PRODUCT_OPTIONS,
  agentProductLabel,
  buildDetectionPlanSnapshot,
  type DetectionPlan,
  defaultJudgmentSettings,
  type RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';
import { ModelProfileSelect } from './ModelProfileSelect';
import { useRuntimeStyles } from './shared';

type SceneKey =
  | 'fast'
  | 'deep'
  | 'taint'
  | 'counterfactual'
  | 'baseline'
  | 'critic'
  | 'embedding'
  | 'confidence'
  | 'budget';

type SceneDefinition = {
  key: SceneKey;
  name: string;
  purpose: string;
  enabled: boolean;
  summary: string;
  fields: ReactNode;
};

/**
 * 语义检测：总开关、场景清单与输入范围优先展示；每个场景的详细参数放入
 * Drawer，避免首屏堆叠参数墙。结论去向由运行模式决定。
 */
export function SemanticTab({
  values,
  canEdit,
}: {
  values: RuntimeJudgmentSettings;
  canEdit: boolean;
}) {
  const { styles } = useRuntimeStyles();
  const enabled = values.semantic_detection_enabled;
  const plan = values.detection_plan;
  const primary = plan.mode === 'primary';
  const [activeScene, setActiveScene] = useState<SceneKey | null>(null);

  const fieldGrid = (children: ReactNode) => (
    <div className={styles.fieldGrid}>{children}</div>
  );

  const scenes = useMemo<SceneDefinition[]>(
    () => [
      {
        key: 'fast',
        name: 'Fast 语义扫描',
        purpose: '对当前事实做快速风险识别，决定是否进入 Deep 分析。',
        enabled: plan.fast_enabled,
        summary: `最多 ${plan.fast_max_facts} 条事实`,
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'fast_enabled']}
              label="启用 Fast"
              valuePropName="checked"
            >
              <Switch disabled={!enabled} />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'fast_max_facts']}
              label="Fast 事实数上限"
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: '需在 1–200 之间',
                },
              ]}
            >
              <InputNumber
                min={1}
                max={200}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'deep',
        name: 'Deep 语义分析',
        purpose: '对高风险或事实充分的会话做完整家族级分析。',
        enabled: plan.deep_enabled,
        summary: `最多 ${plan.deep_max_facts} 条事实`,
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'deep_enabled']}
              label="启用 Deep"
              valuePropName="checked"
            >
              <Switch disabled={!enabled} />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'deep_max_facts']}
              label="Deep 事实数上限"
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 500,
                  message: '需在 1–500 之间',
                },
              ]}
            >
              <InputNumber
                min={1}
                max={500}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'taint',
        name: '语义污点',
        purpose: '追踪不可信来源到敏感 sink 的传播关系。',
        enabled: plan.semantic_taint,
        summary: plan.semantic_taint ? '已启用' : '未启用',
        fields: (
          <Form.Item
            name={['detection_plan', 'semantic_taint']}
            label="语义污点"
            valuePropName="checked"
            extra="L0/L1 为确定性分析，不依赖模型。"
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        ),
      },
      {
        key: 'counterfactual',
        name: '反事实信号',
        purpose: '对高风险结论验证 source→sink 路径，降低误报。',
        enabled: plan.counterfactual,
        summary: `最多 ${plan.counterfactual_max_flows} 条 Flow`,
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'counterfactual']}
              label="启用反事实"
              valuePropName="checked"
            >
              <Switch disabled={!enabled} />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'counterfactual_max_flows']}
              label="Flow 上限"
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 10,
                  message: '需在 0–10 之间',
                },
              ]}
              extra="受模型调用预算约束。"
            >
              <InputNumber
                min={0}
                max={10}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'baseline',
        name: '行为基线',
        purpose: '对比会话历史行为，识别偏离基线的动作。',
        enabled: plan.behavior_baseline,
        summary: plan.behavior_baseline ? '已启用' : '未启用',
        fields: (
          <Form.Item
            name={['detection_plan', 'behavior_baseline']}
            label="行为基线"
            valuePropName="checked"
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        ),
      },
      {
        key: 'critic',
        name: '元数据 Critic',
        purpose: '仅凭元数据做第二意见，默认关闭。',
        enabled: plan.metadata_critic,
        summary: plan.metadata_critic ? '已启用' : '未启用',
        fields: (
          <Form.Item
            name={['detection_plan', 'metadata_critic']}
            label="元数据 Critic"
            valuePropName="checked"
            extra="不得成为唯一告警依据。"
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        ),
      },
      {
        key: 'embedding',
        name: 'Embedding 语义匹配',
        purpose: '为 L2 语义相似度提供向量模型；留空使用本地 feature-hash。',
        enabled: Boolean(plan.embedding_profile),
        summary: plan.embedding_profile || '本地 feature-hash',
        fields: (
          <Form.Item
            name={['detection_plan', 'embedding_profile']}
            label="Embedding Profile"
            extra="选择系统设置中 kind=embedding 的模型 Profile。"
          >
            <ModelProfileSelect
              kind="embedding"
              disabled={!enabled}
              placeholder="留空使用本地 embedding"
            />
          </Form.Item>
        ),
      },
      {
        key: 'confidence',
        name: '置信度与结论上限',
        purpose: '控制结论进入告警/执行链路的最小置信度和单次输出数量。',
        enabled: true,
        summary: `最低 ${plan.min_confidence} · 单次 ${plan.max_findings} 条`,
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'min_confidence']}
              label="最低置信度"
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 1,
                  message: '需在 0–1 之间',
                },
              ]}
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'benign_confidence']}
              label="Benign 置信度"
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 1,
                  message: '需在 0–1 之间',
                },
              ]}
              extra="模型未发现风险时的置信度，不代表安全。"
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'max_findings']}
              label="单次最大结论"
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 16,
                  message: '需在 1–16 之间',
                },
              ]}
            >
              <InputNumber
                min={1}
                max={16}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'budget',
        name: '预算与采样',
        purpose: '限制单轮模型调用、会话 token 消耗和检测覆盖率。',
        enabled: true,
        summary: `每轮 ${plan.max_model_calls_per_turn} 次 · 采样 ${plan.sampling_percent}%`,
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'max_model_calls_per_turn']}
              label="单轮模型调用"
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 3,
                  message: '需在 1–3 之间',
                },
              ]}
            >
              <InputNumber
                min={1}
                max={3}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'max_tokens_per_session']}
              label="会话 Token 预算"
              rules={[
                {
                  type: 'number',
                  min: 1000,
                  max: 10000000,
                  message: '需在 1000–10000000 之间',
                },
              ]}
            >
              <InputNumber
                min={1000}
                max={10000000}
                step={10000}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'sampling_percent']}
              label="检测采样比例"
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 100,
                  message: '需在 0–100 之间',
                },
              ]}
              extra="0/100 为全量；高风险事实始终进入分析。"
            >
              <InputNumber
                min={0}
                max={100}
                suffix="%"
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
    ],
    [enabled, plan, styles.fieldGrid],
  );

  const columns: TableProps<SceneDefinition>['columns'] = [
    {
      title: '场景',
      dataIndex: 'name',
      width: 210,
      render: (_: unknown, scene) => (
        <div>
          <div className={styles.sceneName}>{scene.name}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {scene.purpose}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '状态',
      key: 'status',
      width: 110,
      render: (_: unknown, scene) =>
        !enabled ? (
          <Tag>总开关关闭</Tag>
        ) : scene.enabled ? (
          <Tag color="green">开启</Tag>
        ) : (
          <Tag>关闭</Tag>
        ),
    },
    {
      title: '当前参数',
      dataIndex: 'summary',
      width: 210,
    },
    {
      title: '操作',
      key: 'action',
      width: 90,
      render: (_: unknown, scene) => (
        <Button
          type="link"
          size="small"
          onClick={() => setActiveScene(scene.key)}
        >
          配置
        </Button>
      ),
    },
  ];

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title="语义检测状态"
        subtitle="AI 语义全链路检测；结论是否进入执行链路由运行模式决定"
        extra={
          <Form.Item
            name="semantic_detection_enabled"
            valuePropName="checked"
            noStyle
          >
            <Switch
              checkedChildren="开启"
              unCheckedChildren="关闭"
              aria-label="语义检测"
            />
          </Form.Item>
        }
      >
        <div className={styles.fieldGrid} style={{ marginBottom: 16 }}>
          <Form.Item
            name={['detection_plan', 'mode']}
            label="运行模式"
            extra="Shadow 只落库；Primary 才进入告警与研判执行链路。"
          >
            <Select
              disabled={!enabled}
              options={[
                { label: 'Shadow（影子）', value: 'shadow' },
                { label: 'Primary（主路径）', value: 'primary' },
              ]}
            />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'risk_gating']}
            label="风险门控"
            valuePropName="checked"
            extra="跳过低信息事件；工具结果中的指令性内容、敏感来源和外联 sink 必须进入分析。"
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        </div>

        {!enabled ? (
          <Typography.Text type="secondary" className={styles.helper}>
            语义检测当前关闭：不运行语义模型，也不产生家族级 findings；
            下方场景参数保留，重新开启后生效。
          </Typography.Text>
        ) : primary ? (
          <Tag color="blue">
            Primary：findings 进入告警、会话风险与研判执行链路
          </Tag>
        ) : (
          <Tag color="gold">
            Shadow：findings 只落库展示，不改变告警、风险分或阻断
          </Tag>
        )}
      </SectionCard>

      <SectionCard
        title="检测场景与输入范围"
        subtitle="场景较多时按行管理，详细参数在抽屉中展开"
      >
        <StatStrip
          items={[
            {
              key: 'fast',
              label: 'Fast 事实上限',
              value: plan.fast_max_facts,
              unit: '条',
              note: plan.fast_enabled ? '已开启' : '已关闭',
            },
            {
              key: 'deep',
              label: 'Deep 事实上限',
              value: plan.deep_max_facts,
              unit: '条',
              note: plan.deep_enabled ? '已开启' : '已关闭',
            },
            {
              key: 'findings',
              label: '单次最大结论',
              value: plan.max_findings,
              unit: '条',
            },
            {
              key: 'calls',
              label: '单轮模型调用',
              value: plan.max_model_calls_per_turn,
              unit: '次',
            },
            {
              key: 'tokens',
              label: '会话 Token 预算',
              value: plan.max_tokens_per_session,
              unit: 'tokens',
            },
            {
              key: 'sampling',
              label: '检测采样',
              value: plan.sampling_percent,
              unit: '%',
              note: '0/100 为全量',
            },
          ]}
        />
        <Table<SceneDefinition>
          size="small"
          rowKey="key"
          pagination={false}
          columns={columns}
          dataSource={scenes}
          style={{ marginTop: 16 }}
        />
      </SectionCard>

      <ProductDetectionPlansSection
        values={values}
        semanticEnabled={enabled}
        canEdit={canEdit}
      />

      {scenes.map((scene) => (
        <Drawer
          key={scene.key}
          title={`配置：${scene.name}`}
          open={activeScene === scene.key}
          onClose={() => setActiveScene(null)}
          size={520}
          // 所有场景字段始终保持挂载：关闭的抽屉也要向父级 Form 注册字段，
          // 否则保存时未打开过的场景会被 validateFields 漏掉。
          forceRender
          footer={
            <Flex justify="flex-end">
              <Button type="primary" onClick={() => setActiveScene(null)}>
                完成
              </Button>
            </Flex>
          }
        >
          <Flex vertical gap={16}>
            <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
              {scene.purpose}
            </Typography.Paragraph>
            {!enabled ? (
              <Typography.Text type="warning">
                语义检测总开关关闭，以下参数会保留但不参与执行。
              </Typography.Text>
            ) : null}
            {scene.fields}
          </Flex>
        </Drawer>
      ))}
    </Flex>
  );
}

type ProductPlanFormValues = {
  product: string;
  mode: DetectionPlan['mode'];
  min_confidence: number;
  benign_confidence: number;
  risk_gating: boolean;
  sampling_percent: number;
  fast_max_facts: number;
  deep_max_facts: number;
  max_findings: number;
  max_tokens_per_session: number;
};

type ProductPlanRow = { product: string; plan: DetectionPlan };

function planFormValues(
  product: string,
  plan: DetectionPlan,
): ProductPlanFormValues {
  return {
    product,
    mode: plan.mode,
    min_confidence: plan.min_confidence,
    benign_confidence: plan.benign_confidence,
    risk_gating: plan.risk_gating,
    sampling_percent: plan.sampling_percent,
    fast_max_facts: plan.fast_max_facts,
    deep_max_facts: plan.deep_max_facts,
    max_findings: plan.max_findings,
    max_tokens_per_session: plan.max_tokens_per_session,
  };
}

/**
 * 产品级检测计划：完整快照覆盖，按 agent_product 精确匹配。新增、编辑和
 * 删除只改表单，点击页面级“保存配置”后才写入后端。
 */
function ProductDetectionPlansSection({
  values,
  semanticEnabled,
  canEdit,
}: {
  values: RuntimeJudgmentSettings;
  semanticEnabled: boolean;
  canEdit: boolean;
}) {
  const { styles } = useRuntimeStyles();
  const form = Form.useFormInstance<RuntimeJudgmentSettings>();
  const plans = values.detection_product_plans;
  const [editingProduct, setEditingProduct] = useState<string | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [planForm] = Form.useForm<ProductPlanFormValues>();
  const disabled = !semanticEnabled || !canEdit;

  const rows = useMemo<ProductPlanRow[]>(
    () =>
      Object.entries(plans ?? {})
        .map(([product, plan]) => ({ product, plan }))
        .sort((a, b) => a.product.localeCompare(b.product)),
    [plans],
  );

  const basePlan = (): DetectionPlan => {
    const base = form.getFieldValue('detection_plan') as
      | DetectionPlan
      | undefined;
    return { ...defaultJudgmentSettings.detection_plan, ...base };
  };

  const openCreate = () => {
    setEditingProduct(null);
    planForm.setFieldsValue(planFormValues('', basePlan()));
    setDrawerOpen(true);
  };

  const openEdit = (product: string, plan: DetectionPlan) => {
    setEditingProduct(product);
    planForm.setFieldsValue(planFormValues(product, plan));
    setDrawerOpen(true);
  };

  const submit = async () => {
    let nextValues: ProductPlanFormValues;
    try {
      nextValues = await planForm.validateFields();
    } catch {
      return;
    }
    const product = nextValues.product.trim().toLowerCase();
    const current =
      (form.getFieldValue('detection_product_plans') as
        | Record<string, DetectionPlan>
        | undefined) ?? {};
    if (!product || (product !== editingProduct && current[product])) {
      planForm.setFields([
        {
          name: 'product',
          errors: [product ? '该产品已有覆盖' : '产品代码不能为空'],
        },
      ]);
      return;
    }
    const { product: _product, ...planValues } = nextValues;
    const next = { ...current };
    if (editingProduct && editingProduct !== product) {
      delete next[editingProduct];
    }
    next[product] = buildDetectionPlanSnapshot(basePlan(), planValues);
    form.setFieldValue('detection_product_plans', next);
    setDrawerOpen(false);
  };

  const remove = (product: string) => {
    const next = {
      ...((form.getFieldValue('detection_product_plans') as
        | Record<string, DetectionPlan>
        | undefined) ?? {}),
    };
    delete next[product];
    form.setFieldValue('detection_product_plans', next);
  };

  const columns: TableProps<ProductPlanRow>['columns'] = [
    {
      title: '产品',
      dataIndex: 'product',
      render: (product: string) => (
        <Space size={4}>
          <span>{agentProductLabel(product)}</span>
          <Typography.Text code>{product}</Typography.Text>
        </Space>
      ),
    },
    {
      title: '运行模式',
      key: 'mode',
      render: (_: unknown, row) => (
        <Tag color={row.plan.mode === 'primary' ? 'blue' : 'gold'}>
          {row.plan.mode === 'primary' ? 'Primary' : 'Shadow'}
        </Tag>
      ),
    },
    {
      title: '最低置信度',
      key: 'min_confidence',
      render: (_: unknown, row) => row.plan.min_confidence,
    },
    {
      title: '风险门控',
      key: 'risk_gating',
      render: (_: unknown, row) => (row.plan.risk_gating ? '开启' : '关闭'),
    },
    {
      title: '采样',
      key: 'sampling',
      render: (_: unknown, row) => `${row.plan.sampling_percent}%`,
    },
    {
      title: '会话 Token 预算',
      key: 'budget',
      render: (_: unknown, row) => row.plan.max_tokens_per_session,
    },
    {
      title: '操作',
      key: 'actions',
      width: 150,
      render: (_: unknown, row) => (
        <Space size={4}>
          <Button
            type="link"
            size="small"
            disabled={disabled}
            onClick={() => openEdit(row.product, row.plan)}
          >
            编辑
          </Button>
          <Popconfirm
            title="删除该产品覆盖？"
            description="删除后该产品沿用基础检测计划；点击页面“保存配置”后生效。"
            okText="删除"
            cancelText="取消"
            disabled={disabled}
            onConfirm={() => remove(row.product)}
          >
            <Button type="link" size="small" danger disabled={disabled}>
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <SectionCard
      title="产品级检测计划"
      subtitle="按 Agent 产品覆盖基础计划；未配置的产品沿用基础计划"
      extra={
        <Button size="small" disabled={disabled} onClick={openCreate}>
          新增产品覆盖
        </Button>
      }
    >
      <p className={styles.tableNote}>
        产品覆盖是完整计划快照，按 agent_product
        精确匹配（忽略大小写与首尾空格）。
        新增、编辑或删除只修改当前表单，点击页面“保存配置”后生效。
      </p>
      <Table<ProductPlanRow>
        size="small"
        rowKey="product"
        pagination={false}
        columns={columns}
        dataSource={rows}
        scroll={{ x: 860 }}
        locale={{
          emptyText: '尚未配置产品级覆盖，所有产品沿用基础检测计划',
        }}
      />

      <Drawer
        title={
          editingProduct
            ? `编辑产品覆盖：${agentProductLabel(editingProduct)}`
            : '新增产品覆盖'
        }
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        size={680}
        destroyOnHidden
        footer={
          <Flex justify="flex-end" gap={8}>
            <Button onClick={() => setDrawerOpen(false)}>取消</Button>
            <Button
              type="primary"
              disabled={disabled}
              onClick={() => void submit()}
            >
              确定
            </Button>
          </Flex>
        }
      >
        <Form
          form={planForm}
          layout="vertical"
          disabled={disabled}
          component={false}
        >
          <div className={styles.fieldGrid}>
            <Form.Item
              name="product"
              label="产品代码"
              tooltip="对应事件中的 agent_product，例如 claude-code"
              rules={[
                {
                  required: true,
                  whitespace: true,
                  message: '请输入产品代码',
                },
                { max: 64, message: '产品代码最多 64 个字符' },
              ]}
            >
              <AutoComplete
                allowClear
                options={[...AGENT_PRODUCT_OPTIONS]}
                placeholder="例如 claude-code"
                showSearch={{
                  filterOption: (input, option) =>
                    String(option?.value ?? '')
                      .toLowerCase()
                      .includes(input.toLowerCase()) ||
                    String(option?.label ?? '')
                      .toLowerCase()
                      .includes(input.toLowerCase()),
                }}
              />
            </Form.Item>
            <Form.Item name="mode" label="运行模式">
              <Select
                options={[
                  { label: 'Shadow（影子）', value: 'shadow' },
                  { label: 'Primary（主路径）', value: 'primary' },
                ]}
              />
            </Form.Item>
            <Form.Item name="min_confidence" label="最低置信度">
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name="benign_confidence"
              label="Benign 置信度"
              tooltip="模型未发现风险时的置信度，不代表安全"
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name="risk_gating"
              label="风险门控"
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="sampling_percent"
              label="采样比例"
              tooltip="0/100 表示全量；高风险事实始终进入分析"
            >
              <InputNumber
                min={0}
                max={100}
                suffix="%"
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item name="fast_max_facts" label="Fast 事实数">
              <InputNumber min={1} max={200} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="deep_max_facts" label="Deep 事实数">
              <InputNumber min={1} max={500} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="max_findings" label="单次最大结论">
              <InputNumber min={1} max={16} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="max_tokens_per_session" label="会话 Token 预算">
              <InputNumber
                min={1000}
                max={10000000}
                step={10000}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </div>
        </Form>
      </Drawer>
    </SectionCard>
  );
}
