import { SafetyCertificateOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Divider,
  Form,
  Input,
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
  const sessionMemory = Form.useWatch('session_memory', form);
  const dataPolicy = Form.useWatch('data_policy', form);
  const semanticDetection = Form.useWatch('semantic_detection_enabled', form);
  const detectionPlan = Form.useWatch('detection_plan', form);
  const memoryEnabled = Boolean(sessionMemory?.enabled);
  const summaryAllowed = memoryEnabled && dataPolicy === 'redacted_excerpt';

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
      const saved = await saveJudgmentSettings({
        ...value,
        // 控制点不交给用户逐项选择：所有已支持 Hook 默认纳入，Agent 再按
        // 产品能力和同步点决定是否实际调用。
        events: [...ALL_JUDGMENT_EVENTS],
      });
      form.setFieldsValue(saved);
      setUpdatedAt(saved?.updated_at ?? updatedAt);
      message.success('运行时安全配置已保存，后续事件与研判立即按新配置执行');
    } catch {
      message.error('保存运行时安全配置失败');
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
      <Typography.Paragraph type="secondary" style={{ marginBottom: 8 }}>
        同步兜底只在检测没有给出决策时调用模型；异步研判在告警产生后由 Worker
        分析，仅提供建议，不改变策略阻断。控制点自动覆盖所有已支持的 Hook，
        不需要逐项选择。
      </Typography.Paragraph>
      {asyncAvailable === false ? (
        <Typography.Text
          type="secondary"
          style={{ display: 'block', marginBottom: 12 }}
        >
          服务端异步研判 Worker 不可用，异步开关当前不可编辑。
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
            tooltip="检测未给出决策时，在动作执行前调用模型；可阻断"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="async_enabled"
            label="启用异步告警研判"
            valuePropName="checked"
            tooltip="告警产生后由 Worker 分析；只提供建议，不阻断"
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
                { label: '观察（不改变策略决定）', value: 'observe' },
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

        <Divider orientation="horizontal" plain>
          模型与上下文
        </Divider>
        {dataPolicy === 'metadata_only' ? (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 16 }}
            message="仅元数据模式不会发送提示正文"
            description="模型只能看到事件类型、工具名和检测信号，无法判断多轮意图变化、命令内容或工具输出。需要上下文检测时请选择脱敏摘录。"
          />
        ) : null}
        <Space wrap size="large" align="start">
          <Form.Item
            name="profile_id"
            label="研判模型 Profile"
            tooltip="留空使用系统默认模型"
          >
            <Input allowClear placeholder="留空使用系统默认模型" />
          </Form.Item>
          <Form.Item
            name="data_policy"
            label="内容采集策略"
            tooltip="metadata_only 只发送结构字段；redacted_excerpt 才发送脱敏摘录"
          >
            <Select
              options={[
                { label: '仅元数据（metadata_only）', value: 'metadata_only' },
                {
                  label: '脱敏摘录（redacted_excerpt）',
                  value: 'redacted_excerpt',
                },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="context_profile"
            label="上下文档位"
            tooltip="minimal 只发结构；balanced 发脱敏摘要；extended 允许更长摘录"
          >
            <Select
              options={[
                { label: 'minimal（仅结构）', value: 'minimal' },
                { label: 'balanced（推荐）', value: 'balanced' },
                { label: 'extended（更长摘录）', value: 'extended' },
              ]}
            />
          </Form.Item>
          <Form.Item name="max_events" label="最大事件数">
            <InputNumber min={1} max={200} />
          </Form.Item>
          <Form.Item name="max_input_tokens" label="研判输入上限 (tokens)">
            <InputNumber min={1000} max={32000} step={1000} />
          </Form.Item>
        </Space>
        <Divider orientation="horizontal" plain>
          内容来源
        </Divider>
        <Space wrap size="large" align="start">
          {[
            ['user_prompt', '用户提示'],
            ['tool_input', '工具输入'],
            ['tool_result', '工具输出'],
            ['memory_excerpt', '会话记忆'],
            ['rule_observation', '检测观察文本'],
          ].map(([name, label]) => (
            <Form.Item
              key={name}
              name={['content_sources', name]}
              label={label}
            >
              <Select
                style={{ width: 150 }}
                options={[
                  { label: '不发送', value: 'off' },
                  { label: '仅摘要', value: 'digest' },
                  { label: '脱敏摘录', value: 'bounded' },
                ]}
              />
            </Form.Item>
          ))}
          <Form.Item
            name={['content_sources', 'memory_summary']}
            label="记忆摘要"
          >
            <Select
              style={{ width: 150 }}
              options={[
                { label: '不发送', value: 'off' },
                { label: '仅结论', value: 'claims_only' },
                { label: '摘要正文', value: 'bounded' },
              ]}
            />
          </Form.Item>
        </Space>

        <Divider orientation="horizontal" plain>
          AI 语义全链路检测
        </Divider>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          title="检测以家族级 AI findings 为主"
          description="一次模型调用基于规范化事实、会话图、语义状态与覆盖率输出 0..N 个家族结论。shadow 只记录不影响告警；primary 才进入现有研判与执行链路。覆盖率不足时不会判为安全。"
        />
        <Space wrap size="large" align="start">
          <Form.Item
            name="semantic_detection_enabled"
            label="启用语义检测"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'mode']}
            label="运行模式"
            tooltip="shadow 只落库不改变告警；primary 成为主结果"
          >
            <Select
              style={{ width: 170 }}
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
            tooltip="跳过低信息事件，降低模型调用量"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'fast_max_facts']}
            label="Fast 事实数"
          >
            <InputNumber min={1} max={200} />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'deep_max_facts']}
            label="Deep 事实数"
          >
            <InputNumber min={1} max={500} />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'min_confidence']}
            label="最低置信度"
          >
            <InputNumber min={0} max={1} step={0.05} />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'max_findings']}
            label="单次最大结论"
          >
            <InputNumber min={1} max={16} />
          </Form.Item>
        </Space>
        <Space wrap size="large" align="start">
          <Form.Item
            name={['detection_plan', 'semantic_taint']}
            label="语义污点"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'counterfactual']}
            label="反事实信号"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'counterfactual_max_flows']}
            label="反事实 flow 上限"
            tooltip="每次高风险分析最多验证多少条 source→sink；受模型调用预算约束"
          >
            <InputNumber min={0} max={10} />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'embedding_profile']}
            label="Embedding Profile"
            tooltip="留空使用本地 feature-hash embedding；填写 models.yaml 中 kind=embedding 的 profile 可通过 /embeddings 做 L2"
          >
            <Input allowClear placeholder="留空使用本地 embedding" />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'behavior_baseline']}
            label="行为基线"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'metadata_critic']}
            label="元数据 Critic"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'max_tokens_per_session']}
            label="会话 Token 预算"
          >
            <InputNumber min={1000} max={10000000} step={10000} />
          </Form.Item>
        </Space>
        {semanticDetection && detectionPlan?.mode === 'shadow' ? (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 12 }}
            title="当前为 Shadow 模式"
            description="检测结论会落库并展示，但不会改变现有告警、风险分或阻断。确认指标后切换到 Primary。"
          />
        ) : null}

        <Divider orientation="horizontal" plain>
          会话记忆
        </Divider>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          title="会话记忆只用于长会话上下文"
          description="关闭后不采集记忆，也不提供会话记忆 API；已采集的派生数据按保留策略清理。"
        />
        <Space wrap size="large" align="start">
          <Form.Item
            name={['session_memory', 'enabled']}
            label="启用会话记忆"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'recent_window_events']}
            label="最近窗口事件数"
          >
            <InputNumber min={1} max={200} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'relevance_limit']}
            label="相关性事件上限"
          >
            <InputNumber min={1} max={100} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'max_input_tokens']}
            label="记忆上下文上限 (tokens)"
          >
            <InputNumber min={1000} max={32000} step={1000} />
          </Form.Item>
        </Space>

        <Divider orientation="horizontal" plain>
          语义摘要
        </Divider>
        <Alert
          type={summaryAllowed ? 'info' : 'warning'}
          showIcon
          style={{ marginBottom: 12 }}
          title={
            summaryAllowed
              ? '摘要只作为索引'
              : memoryEnabled
                ? '先启用脱敏摘录'
                : '先启用会话记忆'
          }
          description={
            summaryAllowed
              ? '摘要由 Worker 异步生成，claim 必须回查原始事件；摘要不能单独触发恶意或阻断结论。'
              : memoryEnabled
                ? '内容采集策略为 metadata_only 时不生成语义摘要；保存时会自动关闭摘要。'
                : '未启用会话记忆时不能生成语义摘要；保存时会自动关闭摘要。'
          }
        />
        <Space wrap size="large" align="start">
          <Form.Item
            name={['session_memory', 'summary', 'enabled']}
            label="启用语义摘要"
            valuePropName="checked"
          >
            <Switch disabled={!summaryAllowed} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'summary', 'profile_id']}
            label="摘要模型 Profile"
            tooltip="留空使用系统默认模型或部署配置"
          >
            <Input allowClear placeholder="留空使用默认模型" />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'summary', 'segment_events']}
            label="分段事件数"
          >
            <InputNumber min={1} max={200} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'summary', 'segment_bytes']}
            label="分段字节上限"
          >
            <InputNumber min={4096} max={262144} step={4096} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'summary', 'max_calls_per_session']}
            label="每会话调用上限"
          >
            <InputNumber min={1} max={500} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'summary', 'max_input_tokens']}
            label="摘要输入上限 (tokens)"
          >
            <InputNumber min={1000} max={32000} step={1000} />
          </Form.Item>
          <Form.Item
            name={['session_memory', 'summary', 'idle_timeout_seconds']}
            label="空闲触发 (秒)"
            tooltip="会话停止上报后，超过该时长由 Worker 补一次最终摘要"
          >
            <InputNumber min={60} max={86400} step={60} />
          </Form.Item>
        </Space>
      </Form>
    </Card>
  );
}
