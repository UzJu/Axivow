import {
  PlusOutlined,
  ReloadOutlined,
  UnlockOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App as AntApp,
  AutoComplete,
  Button,
  Empty,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Table,
  Tooltip,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { EndpointSelect, UserSelect } from '@/components/ResourceSelect';
import type {
  AuditLegalHold,
  AuditLegalHoldRequest,
  AuditLegalHoldScope,
} from '@/services/axivow/audit';
import {
  createAuditLegalHold,
  listAuditLegalHolds,
  releaseAuditLegalHold,
} from '@/services/axivow/audit';
import {
  formatDateTime,
  messageOf,
  StatusTag,
  shortHash,
  TimeText,
} from './shared';
import './style.less';

const scopeMeta: Record<AuditLegalHoldScope, { label: string; hint: string }> =
  {
    global: { label: '全局', hint: '组织内全部账本事件' },
    action: { label: '按动作', hint: '精确动作或点分前缀' },
    target: { label: '按目标', hint: '目标 ID，可限定目标类型' },
    range: { label: '按 seq 区间', hint: '0 表示开区间' },
  };

const scopeOptions = Object.entries(scopeMeta).map(([value, meta]) => ({
  value,
  label: `${meta.label} · ${meta.hint}`,
}));

/**
 * 后端审计账本已使用的目标类型，作为输入建议；target_type 仍是自由字符串，
 * 新类型不需要改前端即可使用。
 */
const targetTypeOptions = [
  'endpoint',
  'user',
  'asset',
  'policy',
  'finding',
  'assessment',
  'runtime_alert',
  'runtime_detection_finding',
  'agent_session',
  'model_profile',
  'model_configuration',
  'organization',
].map((value) => ({ value }));

function scopeDetail(hold: AuditLegalHold) {
  if (hold.scope === 'action') return hold.action || '未指定动作';
  if (hold.scope === 'target') {
    return (
      [hold.target_type, hold.target_id].filter(Boolean).join(' · ') ||
      '未指定目标'
    );
  }
  if (hold.scope === 'range') {
    return `seq ${hold.from_seq || '∞'} – ${hold.to_seq || '∞'}`;
  }
  return '组织全部账本事件';
}

function validity(hold: AuditLegalHold) {
  if (hold.active) {
    return { from: `自 ${formatDateTime(hold.created_at)}`, to: '持续生效' };
  }
  return {
    from: formatDateTime(hold.created_at),
    to: `至 ${formatDateTime(hold.released_at)}`,
  };
}

/**
 * 法律保留：命中范围的账本事件不会被保留策略删除。所有操作都需要
 * audit:verify；创建必须写明原因，释放是危险操作，需要再次确认。
 */
export default function AuditLegalHoldsPanel({
  canManage,
}: {
  canManage: boolean;
}) {
  const { message } = AntApp.useApp();
  const [createForm] = Form.useForm<
    AuditLegalHoldRequest & { from_seq?: number; to_seq?: number }
  >();
  const [releaseForm] = Form.useForm<{ reason: string }>();
  const [holds, setHolds] = useState<AuditLegalHold[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [releaseTarget, setReleaseTarget] = useState<AuditLegalHold>();
  const [releasing, setReleasing] = useState(false);
  const scope = Form.useWatch('scope', createForm);
  const targetType = Form.useWatch('target_type', createForm);

  const load = useCallback(async () => {
    if (!canManage) return;
    setLoading(true);
    setError('');
    try {
      const data = await listAuditLegalHolds();
      setHolds(data.items ?? []);
    } catch (err) {
      setHolds([]);
      setError(messageOf(err, '法律保留加载失败，请稍后重试'));
    } finally {
      setLoading(false);
    }
  }, [canManage]);

  useEffect(() => {
    void load();
  }, [load]);

  const submitCreate = async (
    values: AuditLegalHoldRequest & {
      from_seq?: number;
      to_seq?: number;
    },
  ) => {
    setCreating(true);
    try {
      const payload: AuditLegalHoldRequest = {
        scope: values.scope,
        reason: values.reason.trim(),
      };
      if (values.scope === 'action') payload.action = values.action?.trim();
      if (values.scope === 'target') {
        payload.target_type = values.target_type?.trim() || undefined;
        payload.target_id = values.target_id?.trim();
      }
      if (values.scope === 'range') {
        payload.from_seq = values.from_seq ?? 0;
        payload.to_seq = values.to_seq ?? 0;
      }
      const hold = await createAuditLegalHold(payload);
      message.success(`已创建法律保留 ${shortHash(hold.id)}`);
      setCreateOpen(false);
      createForm.resetFields();
      await load();
    } catch {
      // 全局请求错误已提示。
    } finally {
      setCreating(false);
    }
  };

  const submitRelease = async () => {
    if (!releaseTarget) return;
    let values: { reason: string };
    try {
      values = await releaseForm.validateFields();
    } catch {
      return;
    }
    if (!values.reason?.trim()) return;
    setReleasing(true);
    try {
      await releaseAuditLegalHold(releaseTarget.id);
      message.success('法律保留已释放');
      setReleaseTarget(undefined);
      releaseForm.resetFields();
      await load();
    } catch {
      // 全局请求错误已提示。
    } finally {
      setReleasing(false);
    }
  };

  const columns: ColumnsType<AuditLegalHold> = [
    {
      title: '范围',
      key: 'scope',
      width: 200,
      render: (_, hold) => (
        <div className="audit-hold-scope">
          <strong>{scopeMeta[hold.scope]?.label ?? hold.scope}</strong>
          <small>{scopeDetail(hold)}</small>
        </div>
      ),
    },
    {
      title: '原因',
      dataIndex: 'reason',
      key: 'reason',
      width: 210,
      ellipsis: true,
      render: (value: string) => (
        <Tooltip title={value}>
          <span>{value}</span>
        </Tooltip>
      ),
    },
    {
      title: '有效期',
      key: 'validity',
      width: 200,
      render: (_, hold) => {
        const range = validity(hold);
        return (
          <div className="audit-hold-validity">
            <span className="audit-time">{range.from}</span>
            <span className="audit-time">{range.to}</span>
          </div>
        );
      },
    },
    {
      title: '状态',
      key: 'status',
      width: 90,
      render: (_, hold) => (
        <StatusTag
          status={hold.active ? 'success' : 'default'}
          label={hold.active ? '生效中' : '已释放'}
        />
      ),
    },
    {
      title: '创建人',
      dataIndex: 'created_by',
      key: 'created_by',
      width: 100,
      render: (value?: string) => (
        <Tooltip title={value || '未上报'}>
          <code className="audit-hash">{shortHash(value)}</code>
        </Tooltip>
      ),
    },
    {
      title: '创建时间',
      dataIndex: 'created_at',
      key: 'created_at',
      width: 150,
      render: (value: string) => <TimeText value={value} />,
    },
    {
      title: '操作',
      key: 'actions',
      width: 90,
      render: (_, hold) =>
        hold.active && canManage ? (
          <Button
            type="link"
            size="small"
            danger
            icon={<UnlockOutlined />}
            onClick={() => {
              releaseForm.resetFields();
              setReleaseTarget(hold);
            }}
          >
            释放
          </Button>
        ) : (
          <span className="audit-time">—</span>
        ),
    },
  ];

  if (!canManage) {
    return (
      <Alert
        type="warning"
        showIcon
        title="需要 audit:verify 权限"
        description="法律保留的查询、创建与释放都受 audit:verify 控制。"
      />
    );
  }

  const activeCount = holds.filter((hold) => hold.active).length;

  return (
    <section className="audit-panel" aria-label="法律保留">
      <div className="audit-panel__head">
        <div className="audit-panel__title">
          <UnlockOutlined />
          <strong>法律保留</strong>
          <span className="audit-panel__hint">
            命中范围的账本不会被保留策略删除；当前 {activeCount} 条生效中。
          </span>
        </div>
        <div className="audit-panel__actions">
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => void load()}
          >
            刷新
          </Button>
          <Button
            size="small"
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => setCreateOpen(true)}
          >
            创建保留
          </Button>
        </div>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          title="法律保留加载失败"
          description={error}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Table<AuditLegalHold>
        className="access-table audit-table"
        rowKey="id"
        size="medium"
        columns={columns}
        dataSource={holds}
        loading={loading}
        pagination={false}
        scroll={{ x: 1040 }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="还没有法律保留。需要对特定动作、目标或 seq 区间保留证据时创建。"
            />
          ),
        }}
      />

      <Modal
        open={createOpen}
        title="创建法律保留"
        okText="创建保留"
        cancelText="取消"
        confirmLoading={creating}
        destroyOnHidden
        onOk={() => createForm.submit()}
        onCancel={() => {
          setCreateOpen(false);
          createForm.resetFields();
        }}
      >
        <Form
          form={createForm}
          layout="vertical"
          requiredMark={false}
          initialValues={{ scope: 'global' }}
          onFinish={submitCreate}
        >
          <Form.Item
            name="scope"
            label="保留范围"
            rules={[{ required: true, message: '请选择保留范围' }]}
          >
            <Select options={scopeOptions} />
          </Form.Item>
          {scope === 'action' ? (
            <Form.Item
              name="action"
              label="动作"
              extra="按精确动作或点分前缀匹配，如 endpoint 匹配 endpoint.disable。"
              rules={[{ required: true, message: '请输入动作' }]}
            >
              <Input placeholder="如 endpoint.disable" />
            </Form.Item>
          ) : null}
          {scope === 'target' ? (
            <>
              <Form.Item
                name="target_type"
                label="目标类型（可选）"
                extra="endpoint、user 可从已注册资源选择；其他类型按后端定义填写 ID。"
              >
                <AutoComplete
                  allowClear
                  options={targetTypeOptions}
                  placeholder="如 endpoint"
                  onChange={() =>
                    createForm.setFieldValue('target_id', undefined)
                  }
                />
              </Form.Item>
              <Form.Item
                name="target_id"
                label="目标 ID"
                rules={[{ required: true, message: '请选择或输入目标 ID' }]}
              >
                {targetType === 'endpoint' ? (
                  <EndpointSelect placeholder="选择端点" />
                ) : targetType === 'user' ? (
                  <UserSelect placeholder="选择用户" />
                ) : (
                  <Input placeholder="目标 ID" />
                )}
              </Form.Item>
            </>
          ) : null}
          {scope === 'range' ? (
            <div className="audit-form-row">
              <Form.Item name="from_seq" label="起始 seq">
                <InputNumber
                  min={0}
                  precision={0}
                  controls={false}
                  placeholder="0 = 开区间"
                  style={{ width: '100%' }}
                />
              </Form.Item>
              <Form.Item
                name="to_seq"
                label="结束 seq"
                dependencies={['from_seq']}
                rules={[
                  ({ getFieldValue }) => ({
                    validator(_, value) {
                      const from = getFieldValue('from_seq') as
                        | number
                        | undefined;
                      if (value && from && value < from) {
                        return Promise.reject(
                          new Error('结束 seq 不能小于起始 seq'),
                        );
                      }
                      return Promise.resolve();
                    },
                  }),
                ]}
              >
                <InputNumber
                  min={0}
                  precision={0}
                  controls={false}
                  placeholder="0 = 开区间"
                  style={{ width: '100%' }}
                />
              </Form.Item>
            </div>
          ) : null}
          <Form.Item
            name="reason"
            label="保留原因"
            rules={[
              { required: true, whitespace: true, message: '请填写保留原因' },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={500}
              showCount
              placeholder="说明调查、诉讼或合规要求"
            />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={Boolean(releaseTarget)}
        title="释放法律保留"
        okText="确认释放"
        cancelText="取消"
        okButtonProps={{ danger: true }}
        confirmLoading={releasing}
        destroyOnHidden
        onOk={() => void submitRelease()}
        onCancel={() => {
          setReleaseTarget(undefined);
          releaseForm.resetFields();
        }}
      >
        <Alert
          type="warning"
          showIcon
          title="释放后该范围的账本会重新受保留策略约束"
          description="请确认相关调查或合规流程已经结束。释放原因仅用于本次操作确认，接口不接收该字段，也不会写入审计记录。"
          style={{ marginBottom: 16 }}
        />
        {releaseTarget ? (
          <p className="audit-panel__note">
            范围：{scopeMeta[releaseTarget.scope]?.label ?? releaseTarget.scope}{' '}
            · {scopeDetail(releaseTarget)}
          </p>
        ) : null}
        <Form form={releaseForm} layout="vertical" requiredMark={false}>
          <Form.Item
            name="reason"
            label="释放原因"
            rules={[
              { required: true, whitespace: true, message: '请填写释放原因' },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={500}
              showCount
              placeholder="说明释放依据或审批编号"
            />
          </Form.Item>
        </Form>
      </Modal>
    </section>
  );
}
