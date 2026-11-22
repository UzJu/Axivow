import { ReloadOutlined, RocketOutlined } from '@ant-design/icons';
import { useModel, useNavigate, useParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Input,
  Modal,
  Progress,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type AgentRolloutDetail,
  getRollout,
  listRolloutTargets,
  type RolloutAction,
  type RolloutTarget,
  type RolloutWave,
  rolloutAction,
  rolloutProgress,
  type TargetStatus,
} from '@/services/axivow/rollouts';
import {
  availableRolloutActions,
  formatWindow,
  TARGET_STATUS_LABELS,
} from './model';
import { RolloutStatusTag, TargetStatusTag, WaveStatusTag } from './status';

const PAGE_SIZE = 20;

const ACTION_META: Record<
  RolloutAction,
  { label: string; hint: string; reasonRequired: boolean; danger?: boolean }
> = {
  start: {
    label: '启动',
    hint: '启动第一波，向当前波次端点投递升级 offer。',
    reasonRequired: false,
  },
  promote: {
    label: '推进下一波',
    hint: '要求当前波次所有端点进入终态；仍有未结束端点时返回 409，不会提前推进。',
    reasonRequired: false,
  },
  pause: {
    label: '暂停',
    hint: '暂停后不再激活新波次或物化新 offer；已物化的 offer 仍可投递，并由 Agent 完成当前升级。',
    reasonRequired: true,
  },
  resume: {
    label: '恢复',
    hint: '恢复后重新激活当前波次；窗口已过期导致的暂停不会因此自动推进，需手动推进或新建计划。',
    reasonRequired: false,
  },
  abort: {
    label: '中止',
    hint: '中止后不再物化新 offer；从未投递的 offered 端点会被置为 skipped，已投递/执行中的升级继续由 Agent 回报和 offer TTL 收敛。',
    reasonRequired: true,
    danger: true,
  },
  rollback: {
    label: '计划级回滚',
    hint: '按回滚版本创建反向计划，只对已 verified 且上报 agent:upgrade_offer_v2 的端点生成降级 offer。',
    reasonRequired: true,
    danger: true,
  },
};

const DASH = <Typography.Text type="secondary">—</Typography.Text>;

/** 详情信封只有 waves 统计，没有每波按端点计数的分项。 */
function WaveTable({ waves }: { waves: RolloutWave[] }) {
  return (
    <Table<RolloutWave>
      rowKey="id"
      size="small"
      pagination={false}
      dataSource={waves}
      locale={{ emptyText: '尚无波次' }}
      columns={[
        {
          title: '波次',
          dataIndex: 'seq',
          width: 90,
          render: (value: number) => `第 ${value} 波`,
        },
        {
          title: '比例',
          dataIndex: 'percent',
          width: 90,
          render: (value: number) => `${value}%`,
        },
        {
          title: '状态',
          dataIndex: 'status',
          width: 120,
          render: (value: RolloutWave['status']) => (
            <WaveStatusTag status={value} />
          ),
        },
        {
          title: '开始时间',
          width: 180,
          render: (_, wave) =>
            wave.started_at ? new Date(wave.started_at).toLocaleString() : DASH,
        },
        {
          title: '完成时间',
          width: 180,
          render: (_, wave) =>
            wave.completed_at
              ? new Date(wave.completed_at).toLocaleString()
              : DASH,
        },
      ]}
    />
  );
}

/** 端点 ID 是唯一可用标识：详情 API 不返回 hostname，不能编造主机名。 */
function EndpointID({ id }: { id: string }) {
  const short = id.length > 18 ? `${id.slice(0, 10)}…${id.slice(-4)}` : id;
  return (
    <Tooltip title={id}>
      <Typography.Text code>{short}</Typography.Text>
    </Tooltip>
  );
}

export default function RolloutDetailPage() {
  const { id = '' } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制读取与按钮可见性；写操作授权由 Backend 重新校验。
  const canRead = permissions.includes('endpoints:read');
  const canUpdate = permissions.includes('endpoints:update');

  const [detail, setDetail] = useState<AgentRolloutDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [targetStatus, setTargetStatus] = useState<string>();
  const [targetOS, setTargetOS] = useState<string>();
  const [pending, setPending] = useState<RolloutAction | null>(null);
  const [reason, setReason] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const loadRollout = useCallback(async () => {
    if (!canRead || !id) return;
    setLoading(true);
    try {
      setDetail(await getRollout(id));
      setError('');
    } catch (caught) {
      setError(apiErrorMessage(caught, '加载升级计划失败'));
    } finally {
      setLoading(false);
    }
  }, [canRead, id]);

  useEffect(() => {
    void loadRollout();
  }, [loadRollout]);

  const targets = usePagedList<RolloutTarget>({
    key: `${id}|${targetStatus ?? ''}|${targetOS ?? ''}`,
    fetcher: (cursor) =>
      listRolloutTargets(id, {
        cursor,
        limit: PAGE_SIZE,
        status: targetStatus,
        os: targetOS,
      }),
    enabled: Boolean(id) && canRead,
  });

  const rollout = detail?.rollout ?? null;
  const waves = detail?.waves ?? [];
  const progress = detail ? rolloutProgress(detail) : null;
  const actions = canUpdate ? availableRolloutActions(rollout) : [];
  const waveSeq = new Map(waves.map((wave) => [wave.id, wave.seq]));
  const countRows = detail
    ? (Object.keys(TARGET_STATUS_LABELS) as TargetStatus[])
        .map((status) => ({
          status,
          count: detail.target_counts[status] ?? 0,
        }))
        .filter((row) => row.count > 0)
    : [];

  const refresh = () => {
    void loadRollout();
    targets.reload();
  };

  const submitAction = async () => {
    if (!pending) return;
    const meta = ACTION_META[pending];
    const trimmed = reason.trim();
    if (meta.reasonRequired && !trimmed) {
      message.error('请填写原因');
      return;
    }
    setSubmitting(true);
    try {
      // 动作响应本身就是详情信封：直接用它刷新，不额外信任本地推断。
      const next = await rolloutAction(
        id,
        pending,
        trimmed ? { reason: trimmed } : undefined,
      );
      setDetail(next);
      message.success(`${meta.label}请求已提交，端点回报后状态才会变化`);
      setPending(null);
      setReason('');
      targets.reload();
    } catch (caught) {
      // 501（如计划级回滚未实现）必须原样展示服务端错误，不能提示成功。
      message.error(apiErrorMessage(caught, `${meta.label}失败`));
    } finally {
      setSubmitting(false);
    }
  };

  if (!canRead) {
    return (
      <>
        <PageHeading
          icon={<RocketOutlined />}
          title="升级计划"
          subtitle="查看计划详情"
        />
        <Alert
          type="warning"
          showIcon
          title="无权访问"
          description="查看升级计划需要 endpoints:read 权限。"
        />
      </>
    );
  }

  return (
    <>
      <PageHeading
        icon={<RocketOutlined />}
        title="升级计划"
        subtitle={
          rollout
            ? `目标版本 v${rollout.target_version} · 创建于 ${new Date(rollout.created_at).toLocaleString()}`
            : '加载中'
        }
        actions={
          <Space>
            <Button onClick={() => navigate('/inventory/rollouts')}>
              返回列表
            </Button>
            <Button
              icon={<ReloadOutlined />}
              onClick={refresh}
              loading={loading}
            >
              刷新
            </Button>
          </Space>
        }
      />
      {error ? (
        <Alert
          type="error"
          showIcon
          title="加载升级计划失败"
          description={error}
          action={
            <Button size="small" onClick={() => void loadRollout()}>
              重试
            </Button>
          }
        />
      ) : null}
      {rollout ? (
        <>
          {rollout.status === 'paused' ? (
            <Alert
              type="warning"
              showIcon
              title="计划已暂停"
              description={
                rollout.pause_reason ||
                '暂停后不再投递新 offer，恢复后继续投递当前波次。'
              }
            />
          ) : null}
          <Descriptions
            bordered
            size="small"
            column={3}
            items={[
              {
                key: 'status',
                label: '状态',
                children: <RolloutStatusTag status={rollout.status} />,
              },
              {
                key: 'target',
                label: '目标版本',
                children: `v${rollout.target_version}`,
              },
              {
                key: 'rollback',
                label: '回滚版本',
                children: rollout.rollback_version
                  ? `v${rollout.rollback_version}`
                  : '未指定',
              },
              {
                key: 'threshold',
                label: '失败阈值',
                children: `${Math.round(rollout.failure_threshold * 100)}%`,
              },
              {
                key: 'auto',
                label: '自动推进',
                children: rollout.auto_advance ? '是' : '否',
              },
              {
                key: 'window',
                label: '执行窗口',
                children: formatWindow(
                  rollout.window_start,
                  rollout.window_end,
                ),
              },
            ]}
          />
          {progress && progress.total > 0 ? (
            <>
              <Progress
                percent={progress.percent}
                format={() =>
                  `${progress.verified}/${progress.total} 已验证，${progress.failed} 失败`
                }
              />
              {/* 目标计数只来自详情的 target_counts（全量聚合），不按波次臆造。 */}
              <Space wrap>
                <Typography.Text type="secondary">
                  目标端点 {progress.total} 台
                </Typography.Text>
                {countRows.map((row) => (
                  <Tag key={row.status}>
                    {TARGET_STATUS_LABELS[row.status]} {row.count}
                  </Tag>
                ))}
              </Space>
            </>
          ) : null}
          {actions.length > 0 ? (
            <Space wrap>
              {actions.map((action) => (
                <Button
                  key={action}
                  danger={ACTION_META[action].danger}
                  onClick={() => {
                    setReason('');
                    setPending(action);
                  }}
                >
                  {ACTION_META[action].label}
                </Button>
              ))}
            </Space>
          ) : null}
          <div>
            <Typography.Title level={5}>波次</Typography.Title>
            <WaveTable waves={waves} />
          </div>
          <div>
            <Typography.Title level={5}>目标端点</Typography.Title>
            <Space wrap style={{ marginBottom: 8 }}>
              <Select
                aria-label="目标状态"
                placeholder="全部状态"
                allowClear
                value={targetStatus}
                onChange={setTargetStatus}
                style={{ width: 170 }}
                options={(
                  Object.keys(TARGET_STATUS_LABELS) as TargetStatus[]
                ).map((value) => ({
                  value,
                  label: TARGET_STATUS_LABELS[value],
                }))}
              />
              <Select
                aria-label="目标系统"
                placeholder="全部系统"
                allowClear
                value={targetOS}
                onChange={setTargetOS}
                style={{ width: 140 }}
                options={[
                  { value: 'darwin', label: 'macOS' },
                  { value: 'windows', label: 'Windows' },
                  { value: 'linux', label: 'Linux' },
                ]}
              />
            </Space>
            {targets.error ? (
              <Alert
                type="error"
                showIcon
                title="目标端点加载失败"
                description={pagedFailureNote(
                  targets.error,
                  targets.lastSuccessAt,
                )}
                style={{ marginBottom: 8 }}
                action={
                  <Button size="small" onClick={targets.reload}>
                    重试
                  </Button>
                }
              />
            ) : null}
            <Table<RolloutTarget>
              rowKey="id"
              loading={targets.loading}
              dataSource={targets.items}
              pagination={false}
              scroll={{ x: 1140 }}
              locale={{ emptyText: '没有匹配的目标端点' }}
              columns={[
                {
                  title: '端点',
                  width: 200,
                  render: (_, target) => <EndpointID id={target.endpoint_id} />,
                },
                {
                  title: '波次',
                  width: 90,
                  render: (_, target) => {
                    const seq = waveSeq.get(target.wave_id);
                    return seq === undefined ? DASH : `第 ${seq} 波`;
                  },
                },
                {
                  title: '系统',
                  width: 150,
                  render: (_, target) => `${target.os}/${target.arch}`,
                },
                {
                  title: '来源版本',
                  dataIndex: 'from_version',
                  width: 110,
                  render: (value: string) => `v${value}`,
                },
                {
                  title: '状态',
                  dataIndex: 'status',
                  width: 130,
                  render: (value: RolloutTarget['status']) => (
                    <TargetStatusTag status={value} />
                  ),
                },
                {
                  title: '阶段',
                  dataIndex: 'stage',
                  width: 120,
                  render: (value?: string) => value || DASH,
                },
                {
                  title: '错误',
                  width: 200,
                  render: (_, target) =>
                    target.error_code ? (
                      <Tooltip title={target.error_detail || target.error_code}>
                        <Typography.Text type="danger">
                          {target.error_code}
                        </Typography.Text>
                      </Tooltip>
                    ) : (
                      DASH
                    ),
                },
                {
                  title: '更新时间',
                  dataIndex: 'updated_at',
                  width: 180,
                  render: (value: string) => new Date(value).toLocaleString(),
                },
              ]}
            />
            <Space style={{ marginTop: 12 }}>
              <Button
                size="small"
                disabled={!targets.hasPrev}
                onClick={targets.prev}
              >
                上一页
              </Button>
              <Button
                size="small"
                disabled={!targets.hasNext}
                onClick={targets.next}
              >
                下一页
              </Button>
              <Typography.Text type="secondary">
                第 {targets.page} 页
              </Typography.Text>
            </Space>
          </div>
        </>
      ) : null}
      <Modal
        open={pending !== null}
        title={pending ? ACTION_META[pending].label : ''}
        okText="确认执行"
        cancelText="取消"
        okButtonProps={{
          danger: pending ? ACTION_META[pending].danger : false,
        }}
        confirmLoading={submitting}
        destroyOnHidden
        onCancel={() => {
          if (!submitting) {
            setPending(null);
            setReason('');
          }
        }}
        onOk={() => void submitAction()}
      >
        {pending ? (
          <>
            <Typography.Paragraph>
              {ACTION_META[pending].hint}
            </Typography.Paragraph>
            {ACTION_META[pending].reasonRequired ? (
              <>
                <label htmlFor="rollout-action-reason">
                  原因（必填，写入审计）
                </label>
                <Input.TextArea
                  id="rollout-action-reason"
                  value={reason}
                  onChange={(event) => setReason(event.target.value)}
                  rows={3}
                  maxLength={200}
                  placeholder="操作原因（写入审计）"
                  style={{ marginTop: 8 }}
                />
              </>
            ) : null}
          </>
        ) : null}
      </Modal>
    </>
  );
}
