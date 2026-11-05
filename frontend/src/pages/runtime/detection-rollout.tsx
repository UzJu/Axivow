import { ExperimentOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  DatePicker,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useState } from 'react';
import {
  type DetectionRollout,
  type DetectionRolloutAlertProjection,
  type DetectionRolloutArm,
  type DetectionRolloutScopeKind,
  listDetectionRollouts,
  saveDetectionRollout,
} from '@/services/axivow/detection-rollouts';
import {
  ROLLOUT_ARM_COLORS,
  ROLLOUT_ARM_OPTIONS,
  ROLLOUT_PROJECTION_OPTIONS,
  ROLLOUT_SCOPE_OPTIONS,
  ROLLOUT_SEMANTICS,
} from './detection-rollout-model';

type RolloutFormValues = {
  experiment_id: string;
  scope_kind: DetectionRolloutScopeKind;
  scope_value?: string;
  arm: DetectionRolloutArm;
  percentage?: number;
  alert_projection: DetectionRolloutAlertProjection;
  enabled: boolean;
  effective_window?: [Dayjs | null, Dayjs | null] | null;
};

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
  return `${from === '—' ? '立即生效' : from} → ${to}`;
}

/**
 * 运行时检测灰度卡片。语义以计划 4.5 和 OpenAPI 为准，控件只负责提交
 * experiment/scope/arm/percentage/window；是否正确告警或阻断由 Backend
 * rollout resolver 决定，前端不做本地推断。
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
  const arm = Form.useWatch('arm', form);
  const scopeKind = Form.useWatch('scope_kind', form);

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

  const openCreate = () => {
    setEditing(undefined);
    form.resetFields();
    form.setFieldsValue({
      scope_kind: 'organization',
      arm: 'control_no_alert',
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

  return (
    <Card
      size="small"
      loading={loading}
      className="runtime-detection-rollout"
      title={
        <Space>
          <ExperimentOutlined aria-hidden="true" />
          运行时检测灰度实验
        </Space>
      }
      extra={
        canEdit ? (
          <Button type="primary" size="small" onClick={openCreate}>
            新建灰度配置
          </Button>
        ) : null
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
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Alert
        type="info"
        showIcon
        title="灰度 arm 语义"
        description={ROLLOUT_SEMANTICS}
        style={{ marginBottom: 12 }}
      />
      <Table<DetectionRollout>
        rowKey={(row) => row.id}
        size="small"
        dataSource={rollouts}
        pagination={false}
        scroll={{ x: 1000 }}
        locale={{ emptyText: '尚未配置灰度实验，当前按 primary 默认行为运行' }}
        columns={[
          { title: '实验', dataIndex: 'experiment_id' },
          {
            title: 'Arm',
            dataIndex: 'arm',
            width: 150,
            render: (value: DetectionRolloutArm) => (
              <Tag color={ROLLOUT_ARM_COLORS[value] ?? 'default'}>{value}</Tag>
            ),
          },
          {
            title: '作用域',
            width: 240,
            render: (_, row) => (
              <span>
                {row.scope_kind}
                {row.scope_value ? ` / ${row.scope_value}` : ''}
              </span>
            ),
          },
          {
            title: '百分比',
            dataIndex: 'percentage',
            width: 90,
            render: (value: number, row) =>
              row.arm === 'canary' ? `${value}%` : '—',
          },
          {
            title: '告警投影',
            dataIndex: 'alert_projection',
            width: 120,
          },
          {
            title: '生效窗口',
            width: 320,
            render: (_, row) => formatWindow(row),
          },
          {
            title: '状态',
            dataIndex: 'enabled',
            width: 80,
            render: (value: boolean) =>
              value ? <Tag color="green">启用</Tag> : <Tag>停用</Tag>,
          },
          {
            title: '操作',
            width: 80,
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
      <Typography.Text
        type="secondary"
        style={{ display: 'block', marginTop: 8 }}
      >
        创建/更新以 (experiment_id, scope_kind, scope_value) 为唯一键；降低 arm
        是回滚第一步，只影响后续研判，已产生的 findings/告警保留原实验归属。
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
        width={640}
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
              name="percentage"
              label="Canary 百分比"
              tooltip="仅 canary 使用；分桶键为 sha256(org + native_session_id + experiment_id)"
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
    </Card>
  );
}
