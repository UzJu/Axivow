import {
  ExperimentOutlined,
  ReloadOutlined,
  SyncOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Col,
  DatePicker,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Space,
  Switch,
  Table,
  Tooltip,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  EmptyState,
  MetricCard,
  SectionCard,
  StatusTag,
} from '@/components/SecurityPage';
import {
  type DetectionRollout,
  type DetectionRolloutAlertProjection,
  type DetectionRolloutArm,
  type DetectionRolloutGateReport,
  type DetectionRolloutScopeKind,
  getDetectionRolloutGate,
  listDetectionRollouts,
  saveDetectionRollout,
} from '@/services/axivow/detection-rollouts';
import {
  gateReasonLabel,
  isRolloutExpiringSoon,
  isRolloutScheduled,
  ROLLOUT_ARM_META,
  ROLLOUT_ARM_OPTIONS,
  ROLLOUT_CANARY_PERCENTAGE_HINT,
  ROLLOUT_PROJECTION_OPTIONS,
  ROLLOUT_SCOPE_OPTIONS,
  ROLLOUT_SEMANTICS,
  rolloutWindowState,
} from './detection-rollout-model';

type RolloutFormValues = {
  experiment_id: string;
  scope_kind: DetectionRolloutScopeKind;
  scope_value?: string;
  arm: DetectionRolloutArm;
  bucket_start: number;
  bucket_end: number;
  percentage?: number;
  alert_projection: DetectionRolloutAlertProjection;
  enabled: boolean;
  effective_window?: [Dayjs | null, Dayjs | null] | null;
};

type GateState =
  | { status: 'loading' }
  | { status: 'ready'; report: DetectionRolloutGateReport }
  | { status: 'error'; message: string };

/** 门禁统计窗口；只读，不改变灰度配置。 */
const GATE_DAYS = 30;

function formatTime(value?: string | null) {
  if (!value) return '—';
  const time = dayjs(value);
  // Go 零值时间 (0001-01-01) 表示“未设置”，不是真实时间。
  if (!time.isValid() || time.year() <= 1) return '—';
  return time.format('YYYY-MM-DD HH:mm:ss');
}

function formatWindow(row: DetectionRollout) {
  const from = formatTime(row.effective_from);
  const to = row.effective_to ? formatTime(row.effective_to) : '不设结束';
  return (
    <div>
      <div>{from === '—' ? '立即生效' : from}</div>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        → {to}
      </Typography.Text>
    </div>
  );
}

function messageOf(error: unknown) {
  return error instanceof Error && error.message
    ? error.message
    : '读取灰度门禁失败';
}

function GateCell({
  state,
  arm,
}: {
  state?: GateState;
  arm: DetectionRolloutArm;
}) {
  if (!state) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  if (state.status === 'loading') {
    return (
      <span>
        <SyncOutlined spin />{' '}
        <Typography.Text type="secondary">查询中</Typography.Text>
      </span>
    );
  }
  if (state.status === 'error') {
    return (
      <Tooltip title={state.message}>
        <StatusTag status="default" label="门禁不可用" />
      </Tooltip>
    );
  }
  const armReport = state.report.arms.find((item) => item.arm === arm);
  if (!armReport) {
    return (
      <Space orientation="vertical" size={2}>
        <StatusTag status="default" label="无该 arm 数据" />
        {state.report.reasons.length > 0 ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {state.report.reasons.map(gateReasonLabel).join('；')}
          </Typography.Text>
        ) : null}
      </Space>
    );
  }
  if (armReport.can_promote) {
    return <StatusTag status="success" label="可提升" />;
  }
  const insufficient = armReport.insufficient_data;
  const alreadyPrimary = armReport.reasons.includes('already_primary');
  const label = insufficient
    ? '数据不足'
    : alreadyPrimary
      ? '已全量'
      : '不可提升';
  const reasons = armReport.reasons.length
    ? armReport.reasons.map(gateReasonLabel)
    : ['后端未返回原因'];
  return (
    <Space orientation="vertical" size={2}>
      <StatusTag
        status={insufficient ? 'warning' : alreadyPrimary ? 'info' : 'error'}
        label={label}
      />
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {reasons.join('；')}
      </Typography.Text>
      {armReport.metric_gaps?.length ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          指标缺口：{armReport.metric_gaps.join('；')}
        </Typography.Text>
      ) : null}
    </Space>
  );
}

/**
 * 运行时检测灰度卡片。语义以计划 4.5 和 OpenAPI 为准，控件只负责提交
 * experiment/scope/arm/bucket/percentage/window；是否正确告警或阻断由
 * Backend rollout resolver 决定，前端不做本地推断。门禁来自只读 gate
 * 端点，按实验查询，用于展示是否可提升及原因。
 */
export default function DetectionRolloutCard({
  canEdit,
}: {
  canEdit: boolean;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<RolloutFormValues>();
  const [rollouts, setRollouts] = useState<DetectionRollout[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<DetectionRollout>();
  const [saving, setSaving] = useState(false);
  const [gates, setGates] = useState<Record<string, GateState>>({});
  const arm = Form.useWatch('arm', form);
  const scopeKind = Form.useWatch('scope_kind', form);

  const experimentIDs = useMemo(
    () =>
      Array.from(new Set(rollouts.map((row) => row.experiment_id))).sort(
        (a, b) => a.localeCompare(b),
      ),
    [rollouts],
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const result = await listDetectionRollouts({ limit: 200 });
      setRollouts(result.items ?? []);
    } catch (cause) {
      setError(
        cause instanceof Error && cause.message
          ? cause.message
          : '读取运行时灰度配置失败',
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // 门禁按实验查询；每个实验只查一次，失败只影响该实验的“门禁”单元格。
  useEffect(() => {
    if (experimentIDs.length === 0) {
      setGates({});
      return;
    }
    let alive = true;
    setGates(
      Object.fromEntries(
        experimentIDs.map((id) => [id, { status: 'loading' as const }]),
      ),
    );
    void Promise.allSettled(
      experimentIDs.map((id) =>
        getDetectionRolloutGate(id, { days: GATE_DAYS }),
      ),
    ).then((results) => {
      if (!alive) return;
      const next: Record<string, GateState> = {};
      results.forEach((result, index) => {
        const id = experimentIDs[index];
        next[id] =
          result.status === 'fulfilled'
            ? { status: 'ready', report: result.value }
            : { status: 'error', message: messageOf(result.reason) };
      });
      setGates(next);
    });
    return () => {
      alive = false;
    };
  }, [experimentIDs]);

  const nowMs = Date.now();
  const activeRows = rollouts.filter(
    (row) => rolloutWindowState(row, nowMs) === 'active',
  );
  const activeExperiments = new Set(activeRows.map((row) => row.experiment_id))
    .size;
  const canaryCount = activeRows.filter((row) => row.arm === 'canary').length;
  const controlCount = activeRows.filter(
    (row) => row.arm === 'control_no_alert',
  ).length;
  const scheduledCount = rollouts.filter((row) =>
    isRolloutScheduled(row, nowMs),
  ).length;
  const expiringCount = rollouts.filter((row) =>
    isRolloutExpiringSoon(row, nowMs),
  ).length;

  const openCreate = () => {
    setEditing(undefined);
    form.resetFields();
    form.setFieldsValue({
      scope_kind: 'organization',
      arm: 'control_no_alert',
      bucket_start: 0,
      bucket_end: 99,
      percentage: 0,
      alert_projection: 'off',
      enabled: true,
      effective_window: null,
    });
    setModalOpen(true);
  };

  const openEdit = (row: DetectionRollout) => {
    setEditing(row);
    form.resetFields();
    form.setFieldsValue({
      experiment_id: row.experiment_id,
      scope_kind: row.scope_kind,
      scope_value: row.scope_value,
      arm: row.arm,
      bucket_start: row.bucket_start ?? 0,
      bucket_end: row.bucket_end ?? 99,
      percentage: row.percentage,
      alert_projection: row.alert_projection,
      enabled: row.enabled,
      effective_window: [
        row.effective_from ? dayjs(row.effective_from) : null,
        row.effective_to ? dayjs(row.effective_to) : null,
      ],
    });
    setModalOpen(true);
  };

  const submit = async () => {
    const values = await form.validateFields();
    const [from, to] = values.effective_window ?? [];
    if (from && to && !to.isAfter(from)) {
      message.error('结束时间必须晚于开始时间');
      return;
    }
    setSaving(true);
    try {
      await saveDetectionRollout({
        experiment_id: values.experiment_id.trim(),
        scope_kind: values.scope_kind,
        scope_value:
          values.scope_kind === 'organization'
            ? undefined
            : values.scope_value?.trim(),
        arm: values.arm,
        bucket_start: values.bucket_start ?? 0,
        bucket_end: values.bucket_end ?? 99,
        percentage: values.arm === 'canary' ? (values.percentage ?? 0) : 0,
        alert_projection: values.alert_projection,
        enabled: values.enabled,
        effective_from: from ? from.toISOString() : undefined,
        effective_to: to ? to.toISOString() : undefined,
      });
      message.success('灰度配置已保存，后续研判按新 arm 生效');
      setModalOpen(false);
      await load();
    } catch {
      // requestErrorConfig 已提示后端错误；保留弹窗以便修正。
    } finally {
      setSaving(false);
    }
  };

  const armLegend = (
    <Space orientation="vertical" size={2}>
      {(
        [
          'control_no_alert',
          'shadow',
          'canary',
          'primary',
        ] as DetectionRolloutArm[]
      ).map((value) => {
        const meta = ROLLOUT_ARM_META[value];
        return (
          <span key={value}>
            <StatusTag status={meta.tone} label={meta.label} />{' '}
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {meta.description}
            </Typography.Text>
          </span>
        );
      })}
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {ROLLOUT_SEMANTICS}
      </Typography.Text>
    </Space>
  );

  return (
    <SectionCard
      title="运行时检测灰度实验"
      subtitle="灰度 arm、分桶范围与生效窗口；是否告警/阻断由 Backend rollout resolver 决定。"
      extra={
        <Space>
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => void load()}
          >
            刷新
          </Button>
          {canEdit ? (
            <Button type="primary" onClick={openCreate}>
              新建灰度配置
            </Button>
          ) : null}
        </Space>
      }
      loading={loading && rollouts.length === 0}
      empty={
        !loading && !error && rollouts.length === 0 ? (
          <EmptyState
            description="尚未配置灰度实验，当前按 primary 默认行为运行。"
            action={
              canEdit ? (
                <Button type="primary" onClick={openCreate}>
                  新建灰度配置
                </Button>
              ) : undefined
            }
          />
        ) : undefined
      }
    >
      {error ? (
        <Alert
          type="error"
          showIcon
          title="读取灰度配置失败"
          description={`${error}。当前未展示真实配置；请重试。`}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}
      <Alert
        type="info"
        showIcon
        title="灰度 arm 语义"
        description={armLegend}
      />

      <Row gutter={[16, 16]}>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="活动实验"
            icon={<ExperimentOutlined />}
            value={activeExperiments}
            unit="个"
            error={error || undefined}
            footer={
              <span>
                共 {experimentIDs.length} 个实验 · {rollouts.length} 条配置
              </span>
            }
          />
        </Col>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="Canary 组"
            icon={<ExperimentOutlined />}
            color="#1677ff"
            value={canaryCount}
            unit="条"
            error={error || undefined}
            footer={<span>当前生效中的 canary 配置</span>}
          />
        </Col>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="Control 组"
            icon={<ExperimentOutlined />}
            color="#8c8c8c"
            value={controlCount}
            unit="条"
            error={error || undefined}
            footer={<span>当前生效中的 control_no_alert 配置</span>}
          />
        </Col>
        <Col xs={24} sm={12} xl={6}>
          <MetricCard
            title="即将生效 / 过期"
            icon={<ExperimentOutlined />}
            color="#faad14"
            value={scheduledCount + expiringCount}
            unit="条"
            error={error || undefined}
            footer={
              <span>
                待生效 {scheduledCount} · 7 天内过期 {expiringCount}
              </span>
            }
          />
        </Col>
      </Row>

      <Table<DetectionRollout>
        rowKey={(row) => row.id}
        size="small"
        dataSource={rollouts}
        loading={loading}
        pagination={false}
        scroll={{ x: 1060 }}
        locale={{
          emptyText: (
            <EmptyState description="尚未配置灰度实验，当前按 primary 默认行为运行。" />
          ),
        }}
        columns={[
          {
            title: '实验',
            dataIndex: 'experiment_id',
            width: 150,
          },
          {
            title: 'Arm',
            dataIndex: 'arm',
            width: 150,
            render: (value: DetectionRolloutArm, row) => {
              const meta = ROLLOUT_ARM_META[value];
              const projection =
                row.alert_projection === 'off'
                  ? '不投影告警'
                  : row.alert_projection === 'count_only'
                    ? '仅实验计数'
                    : '正常告警';
              return (
                <Space orientation="vertical" size={2}>
                  <Tooltip title={meta?.description}>
                    <StatusTag
                      status={meta?.tone ?? 'default'}
                      label={meta?.label ?? value}
                    />
                  </Tooltip>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    告警：{projection}
                  </Typography.Text>
                </Space>
              );
            },
          },
          {
            title: '分桶范围',
            width: 100,
            render: (_, row) => (
              <Space orientation="vertical" size={2}>
                <span>{`${row.bucket_start ?? 0}–${row.bucket_end ?? 99}`}</span>
                {row.arm === 'canary' ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {row.percentage}%
                  </Typography.Text>
                ) : null}
              </Space>
            ),
          },
          {
            title: '作用域',
            width: 140,
            render: (_, row) => (
              <span>
                {row.scope_kind}
                {row.scope_value ? ` / ${row.scope_value}` : ''}
              </span>
            ),
          },
          {
            title: '生效窗口',
            width: 160,
            render: (_, row) => formatWindow(row),
          },
          {
            title: '状态',
            width: 90,
            render: (_, row) => {
              const state = rolloutWindowState(row, nowMs);
              const meta = {
                active: { status: 'success', label: '生效中' },
                scheduled: { status: 'processing', label: '待生效' },
                expired: { status: 'default', label: '已过期' },
                disabled: { status: 'default', label: '已停用' },
              }[state];
              return <StatusTag status={meta.status} label={meta.label} />;
            },
          },
          {
            title: (
              <Tooltip
                title={`只读门禁，统计近 ${GATE_DAYS} 天；不修改灰度配置`}
              >
                <span>Gate 状态</span>
              </Tooltip>
            ),
            width: 200,
            render: (_, row) => (
              <GateCell state={gates[row.experiment_id]} arm={row.arm} />
            ),
          },
          {
            title: '操作',
            width: 70,
            render: (_, row) =>
              canEdit ? (
                <Button size="small" type="link" onClick={() => openEdit(row)}>
                  编辑
                </Button>
              ) : (
                '—'
              ),
          },
        ]}
      />
      <Typography.Text type="secondary" style={{ display: 'block' }}>
        门禁统计窗口为近 {GATE_DAYS} 天，来自只读 gate 端点；不可提升时显示后端
        原因，不按颜色单独表达结论。创建/更新以 (experiment_id, scope_kind,
        scope_value) 为唯一键；同一 experiment/scope 内各 arm 的 bucket 范围不能
        重叠，重叠会返回 409 rollout_bucket_overlap。
      </Typography.Text>

      <Modal
        title={editing ? '编辑灰度配置' : '新建灰度配置'}
        open={modalOpen}
        forceRender
        okText="保存"
        cancelText="取消"
        confirmLoading={saving}
        onOk={() => void submit()}
        onCancel={() => setModalOpen(false)}
        width={680}
      >
        <Form<RolloutFormValues>
          form={form}
          layout="vertical"
          onValuesChange={(changed) => {
            if ('arm' in changed && changed.arm !== 'canary') {
              form.setFieldValue('percentage', 0);
            }
            if (
              'scope_kind' in changed &&
              changed.scope_kind === 'organization'
            ) {
              form.setFieldValue('scope_value', '');
            }
          }}
        >
          <Form.Item
            name="experiment_id"
            label="实验 ID"
            rules={[
              { required: true, whitespace: true, message: '请输入实验 ID' },
              { max: 200, message: '实验 ID 最长 200 字符' },
            ]}
          >
            <Input
              disabled={Boolean(editing)}
              placeholder="例如 runtime-semantic-2026-11"
            />
          </Form.Item>
          <Space wrap size="large" align="start">
            <Form.Item
              name="scope_kind"
              label="作用域"
              rules={[{ required: true, message: '请选择作用域' }]}
            >
              <Select
                style={{ width: 240 }}
                disabled={Boolean(editing)}
                options={ROLLOUT_SCOPE_OPTIONS}
              />
            </Form.Item>
            {scopeKind !== 'organization' ? (
              <Form.Item
                name="scope_value"
                label={
                  scopeKind === 'session_bucket'
                    ? '分桶值（0-99）'
                    : '作用域取值'
                }
                rules={[
                  {
                    required: true,
                    whitespace: true,
                    message: '请输入作用域取值',
                  },
                  { max: 500, message: '作用域取值最长 500 字符' },
                ]}
              >
                <Input
                  style={{ width: 240 }}
                  disabled={Boolean(editing)}
                  placeholder={
                    scopeKind === 'endpoint'
                      ? '端点 ID'
                      : scopeKind === 'device_group'
                        ? '设备组 ID'
                        : scopeKind === 'agent_product'
                          ? '例如 claude-code'
                          : scopeKind === 'surface'
                            ? '例如 hook 或 mods'
                            : '0-99'
                  }
                />
              </Form.Item>
            ) : null}
            <Form.Item
              name="arm"
              label="Arm"
              rules={[{ required: true, message: '请选择 arm' }]}
            >
              <Select style={{ width: 320 }} options={ROLLOUT_ARM_OPTIONS} />
            </Form.Item>
          </Space>
          <Space wrap size="large" align="start">
            <Form.Item
              name="bucket_start"
              label="分桶起点"
              tooltip="该 arm 覆盖的稳定分桶起点（含，0-99）；同一 experiment/scope 内各 arm 不得重叠"
              rules={[{ required: true, message: '请输入分桶起点' }]}
            >
              <InputNumber min={0} max={99} style={{ width: 140 }} />
            </Form.Item>
            <Form.Item
              name="bucket_end"
              label="分桶终点"
              tooltip="该 arm 覆盖的稳定分桶终点（含，0-99）"
              dependencies={['bucket_start']}
              rules={[
                { required: true, message: '请输入分桶终点' },
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    const start = Number(getFieldValue('bucket_start') ?? 0);
                    if (Number(value ?? 0) < start) {
                      return Promise.reject(new Error('分桶终点不能小于起点'));
                    }
                    return Promise.resolve();
                  },
                }),
              ]}
            >
              <InputNumber min={0} max={99} style={{ width: 140 }} />
            </Form.Item>
            <Form.Item
              name="percentage"
              label="Canary 百分比"
              tooltip={ROLLOUT_CANARY_PERCENTAGE_HINT}
              extra={ROLLOUT_CANARY_PERCENTAGE_HINT}
              dependencies={['arm', 'bucket_start']}
              rules={[
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    if (getFieldValue('arm') !== 'canary') {
                      return Promise.resolve();
                    }
                    const percentage = Number(value ?? 0);
                    const bucketStart = Number(
                      getFieldValue('bucket_start') ?? 0,
                    );
                    if (percentage > 0 && percentage <= bucketStart) {
                      return Promise.reject(
                        new Error(
                          'percentage 必须大于 bucket_start；canary 使用全局 bucket 阈值，否则该范围不会执行。',
                        ),
                      );
                    }
                    return Promise.resolve();
                  },
                }),
              ]}
            >
              <InputNumber
                min={0}
                max={100}
                disabled={arm !== 'canary'}
                style={{ width: 160 }}
              />
            </Form.Item>
            <Form.Item
              name="alert_projection"
              label="告警投影"
              rules={[{ required: true, message: '请选择告警投影' }]}
            >
              <Select
                style={{ width: 240 }}
                options={ROLLOUT_PROJECTION_OPTIONS}
              />
            </Form.Item>
            <Form.Item name="enabled" label="启用" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Space>
          <Form.Item
            name="effective_window"
            label="生效窗口"
            tooltip="留空表示立即生效且不设结束；已结束的窗口不能创建为启用状态"
          >
            <DatePicker.RangePicker
              showTime
              format="YYYY-MM-DD HH:mm:ss"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Form>
      </Modal>
    </SectionCard>
  );
}
