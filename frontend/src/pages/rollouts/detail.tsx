import { ReloadOutlined, RocketOutlined } from '@ant-design/icons';
import { useIntl, useModel, useNavigate, useParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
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
import { useCallback, useEffect, useMemo, useState } from 'react';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { apiErrorMessage } from '@/services/axivow/actions';
import { listUserReferences } from '@/services/axivow/references';
import {
  type AgentRolloutDetail,
  getRollout,
  listRolloutTargets,
  type RolloutAction,
  type RolloutTarget,
  type RolloutWave,
  rolloutAction,
  type TargetStatus,
} from '@/services/axivow/rollouts';
import {
  availableRolloutActions,
  focusedWave,
  formatDateTime,
  formatProgressLine,
  formatWindow,
  progressPercent,
  rolloutNextStep,
  rolloutStatusDetail,
  stageCountsFromTotals,
  TARGET_STAGE_ORDER,
  TARGET_STATUS_ORDER,
  targetStageGroup,
  targetStageLabel,
  targetStageText,
  targetStatusLabel,
} from './model';
import { type EndpointGroup, listEndpointGroups } from './service';
import {
  RolloutStatusTag,
  TargetStageTag,
  TargetStatusTag,
  WaveStatusTag,
} from './status';

const PAGE_SIZE = 20;

const ACTION_META: Record<
  RolloutAction,
  {
    label: { id: string; defaultMessage: string };
    hint: { id: string; defaultMessage: string };
    reasonRequired: boolean;
    danger?: boolean;
  }
> = {
  start: {
    label: { id: 'pages.rollouts.action.start', defaultMessage: '启动' },
    hint: {
      id: 'pages.rollouts.action.startHint',
      defaultMessage:
        '启动第 1 批，并向该批终端投递升级 offer。启动后仍可暂停或中止。',
    },
    reasonRequired: false,
  },
  promote: {
    label: {
      id: 'pages.rollouts.action.promote',
      defaultMessage: '推进下一批',
    },
    hint: {
      id: 'pages.rollouts.action.promoteHint',
      defaultMessage:
        '仅当当前批全部终端进入终态后才能推进；仍有未结束终端时服务端返回 409，不会提前推进。',
    },
    reasonRequired: false,
  },
  pause: {
    label: { id: 'pages.rollouts.action.pause', defaultMessage: '暂停' },
    hint: {
      id: 'pages.rollouts.action.pauseHint',
      defaultMessage:
        '暂停后不再激活新批次，也不再物化新的 offer；已物化但尚未投递的 offer 仍可能送达，已投递的升级由 Agent 完成当前升级。',
    },
    reasonRequired: true,
  },
  resume: {
    label: { id: 'pages.rollouts.action.resume', defaultMessage: '恢复' },
    hint: {
      id: 'pages.rollouts.action.resumeHint',
      defaultMessage:
        '恢复后重新激活当前批次。因执行窗口已结束而暂停的计划，恢复后 Worker 会在下一轮扫描再次自动暂停；需要继续升级请新建计划。',
    },
    reasonRequired: false,
  },
  abort: {
    label: { id: 'pages.rollouts.action.abort', defaultMessage: '中止' },
    hint: {
      id: 'pages.rollouts.action.abortHint',
      defaultMessage:
        '中止后不再投递新 offer；未投递和已投递但未执行的终端标记为已跳过；已进入下载/替换阶段的终端继续由 Agent 完成并回报。',
    },
    reasonRequired: true,
    danger: true,
  },
  rollback: {
    label: {
      id: 'pages.rollouts.action.rollback',
      defaultMessage: '计划级回滚',
    },
    hint: {
      id: 'pages.rollouts.action.rollbackHint',
      defaultMessage:
        '按回滚版本创建反向计划；只对源计划中已验证且上报 agent:upgrade_offer_v2 的端点生成降级 offer，其余端点会被排除。',
    },
    reasonRequired: true,
    danger: true,
  },
};

const DASH = <Typography.Text type="secondary">—</Typography.Text>;

function EndpointLabel({ id, hostname }: { id: string; hostname?: string }) {
  const intl = useIntl();
  if (hostname) {
    return (
      <Space orientation="vertical" size={0}>
        <span>{hostname}</span>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.rollouts.detail.viewFullId',
            defaultMessage: '详情查看完整 ID',
          })}
        </Typography.Text>
      </Space>
    );
  }
  const short = id.length > 18 ? `${id.slice(0, 10)}…${id.slice(-4)}` : id;
  return (
    <Tooltip title={id}>
      <Typography.Text code>{short}</Typography.Text>
    </Tooltip>
  );
}

/** 批次台数与验证/失败数直接来自服务端的批次统计。 */
function WaveTable({
  waves,
  selectedWaveID,
  onSelect,
}: {
  waves: RolloutWave[];
  selectedWaveID?: string;
  onSelect: (waveID: string) => void;
}) {
  const intl = useIntl();
  return (
    <Table<RolloutWave>
      rowKey="id"
      size="small"
      pagination={false}
      dataSource={waves}
      onRow={(wave) => ({
        onClick: () => onSelect(wave.id),
        style: { cursor: 'pointer' },
      })}
      locale={{
        emptyText: intl.formatMessage({
          id: 'pages.rollouts.waveTable.empty',
          defaultMessage: '尚无批次',
        }),
      }}
      columns={[
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.waveTable.wave',
            defaultMessage: '批次',
          }),
          width: 130,
          render: (_, wave) => (
            <Space size={4}>
              <span>
                {intl.formatMessage(
                  {
                    id: 'pages.rollouts.wave.waveNumber',
                    defaultMessage: '第 {seq} 批',
                  },
                  { seq: wave.seq },
                )}
              </span>
              {wave.id === selectedWaveID ? (
                <Tag color="blue">
                  {intl.formatMessage({
                    id: 'pages.rollouts.waveTable.filtering',
                    defaultMessage: '筛选中',
                  })}
                </Tag>
              ) : null}
            </Space>
          ),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.waveTable.ratio',
            defaultMessage: '比例 / 实际台数',
          }),
          width: 180,
          render: (_, wave) => (
            <Space size={4} wrap>
              <span>{wave.percent}%</span>
              <Typography.Text type="secondary">·</Typography.Text>
              <span>
                {intl.formatMessage(
                  {
                    id: 'pages.rollouts.count.endpoints',
                    defaultMessage: '{count} 台',
                  },
                  { count: wave.target_count },
                )}
              </span>
              {wave.target_count === 0 ? (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.rollouts.wave.noTargets',
                    defaultMessage: '无目标终端',
                  })}
                </Tag>
              ) : null}
            </Space>
          ),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.waveTable.status',
            defaultMessage: '状态',
          }),
          dataIndex: 'status',
          width: 110,
          render: (_, wave) => <WaveStatusTag status={wave.status} />,
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.waveTable.verifiedFailed',
            defaultMessage: '已验证 / 失败',
          }),
          width: 140,
          render: (_, wave) => (
            <span>
              {wave.verified_count} /{' '}
              {wave.failed_count > 0 ? (
                <Typography.Text type="danger">
                  {wave.failed_count}
                </Typography.Text>
              ) : (
                0
              )}
            </span>
          ),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.waveTable.times',
            defaultMessage: '开始 / 完成时间',
          }),
          width: 240,
          render: (_, wave) => (
            <Space orientation="vertical" size={0}>
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.rollouts.waveTable.startedAt',
                    defaultMessage: '开始 {time}',
                  },
                  { time: formatDateTime(wave.started_at) ?? '—' },
                )}
              </Typography.Text>
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.rollouts.waveTable.completedAt',
                    defaultMessage: '完成 {time}',
                  },
                  { time: formatDateTime(wave.completed_at) ?? '—' },
                )}
              </Typography.Text>
            </Space>
          ),
        },
      ]}
    />
  );
}

export default function RolloutDetailPage() {
  const intl = useIntl();
  const { id = '' } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制读取与按钮可见性；写操作授权由 Backend 重新校验。
  const canRead = permissions.includes('endpoints:read');
  const canUpdate = permissions.includes('endpoints:update');
  const canReadReferences = permissions.includes('references:read');

  const [detail, setDetail] = useState<AgentRolloutDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [waveFilter, setWaveFilter] = useState<string>();
  const [statusFilter, setStatusFilter] = useState<TargetStatus>();
  const [selectedTarget, setSelectedTarget] = useState<RolloutTarget | null>(
    null,
  );
  const [pending, setPending] = useState<RolloutAction | null>(null);
  const [reason, setReason] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [creatorNames, setCreatorNames] = useState<Record<string, string>>({});
  const [groupNames, setGroupNames] = useState<Record<string, string>>({});

  // 批次与阶段筛选都由服务端执行；筛选变化时重置到第一页。
  const targetsPaged = usePagedList<RolloutTarget>({
    key: `${id}|${waveFilter ?? ''}|${statusFilter ?? ''}`,
    fetcher: (cursor) =>
      listRolloutTargets(id, {
        cursor,
        limit: PAGE_SIZE,
        wave_id: waveFilter,
        status: statusFilter,
      }),
    enabled: canRead && Boolean(id),
  });

  const loadRollout = useCallback(async () => {
    if (!canRead || !id) return;
    setLoading(true);
    try {
      setDetail(await getRollout(id));
      setError('');
    } catch (caught) {
      setError(
        apiErrorMessage(
          caught,
          intl.formatMessage({
            id: 'pages.rollouts.error.load',
            defaultMessage: '加载升级计划失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [canRead, id]);

  useEffect(() => {
    void loadRollout();
  }, [loadRollout]);

  useEffect(() => {
    // 计划切换时不保留上一计划专属的批次筛选。
    setWaveFilter(undefined);
    setStatusFilter(undefined);
    setSelectedTarget(null);
  }, [id]);

  useEffect(() => {
    if (!canReadReferences) return;
    let alive = true;
    void listUserReferences({ silent: true })
      .then((result) => {
        if (!alive) return;
        setCreatorNames(
          Object.fromEntries(
            result.items.map((user) => [
              user.id,
              user.display_name || user.username,
            ]),
          ),
        );
      })
      .catch(() => {
        // 创建人名称不可用时回退显示用户 ID。
      });
    return () => {
      alive = false;
    };
  }, [canReadReferences]);

  useEffect(() => {
    if (!canRead) return;
    let alive = true;
    void listEndpointGroups()
      .then((result) => {
        if (!alive) return;
        setGroupNames(
          Object.fromEntries(
            (result.items ?? []).map((group: EndpointGroup) => [
              group.id,
              group.name,
            ]),
          ),
        );
      })
      .catch(() => {
        // 组名不可用时回退显示组 ID。
      });
    return () => {
      alive = false;
    };
  }, [canRead]);

  const rollout = detail?.rollout ?? null;
  const waves = detail?.waves ?? [];
  const counts = detail?.target_counts ?? {};
  const stage = stageCountsFromTotals(counts);
  const actions = canUpdate ? availableRolloutActions(rollout) : [];
  const waveSeq = useMemo(
    () => new Map(waves.map((wave) => [wave.id, wave.seq])),
    [waves],
  );

  const refresh = () => {
    void loadRollout();
    targetsPaged.reload();
  };

  const submitAction = async () => {
    if (!pending) return;
    const meta = ACTION_META[pending];
    const trimmed = reason.trim();
    if (meta.reasonRequired && !trimmed) {
      message.error(
        intl.formatMessage({
          id: 'pages.rollouts.confirm.reasonRequired',
          defaultMessage: '请填写原因',
        }),
      );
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
      setPending(null);
      setReason('');
      if (pending === 'rollback' && next.rollout.id !== id) {
        message.success(
          intl.formatMessage({
            id: 'pages.rollouts.message.rollbackCreated',
            defaultMessage: '已创建反向回滚计划，请在反向计划中启动',
          }),
        );
        navigate(`/inventory/rollouts/${next.rollout.id}`);
        return;
      }
      setDetail(next);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.rollouts.message.actionSubmitted',
            defaultMessage: '{action}请求已提交，端点回报后状态才会变化',
          },
          { action: intl.formatMessage(meta.label) },
        ),
      );
      targetsPaged.reload();
    } catch (caught) {
      // 服务端拒绝（如回滚无可用端点、批次未结束）必须原样展示，不能提示成功。
      message.error(
        apiErrorMessage(
          caught,
          intl.formatMessage(
            {
              id: 'pages.rollouts.message.actionFailed',
              defaultMessage: '{action}失败',
            },
            { action: intl.formatMessage(meta.label) },
          ),
        ),
      );
    } finally {
      setSubmitting(false);
    }
  };

  if (!canRead) {
    return (
      <>
        <PageHeading
          icon={<RocketOutlined />}
          title={intl.formatMessage({
            id: 'pages.rollouts.title',
            defaultMessage: '升级计划',
          })}
          subtitle={intl.formatMessage({
            id: 'pages.rollouts.detail.noAccessSubtitle',
            defaultMessage: '查看计划详情',
          })}
        />
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.rollouts.alert.noAccessTitle',
            defaultMessage: '无权访问',
          })}
          description={intl.formatMessage({
            id: 'pages.rollouts.alert.noAccessDesc',
            defaultMessage: '查看升级计划需要 endpoints:read 权限。',
          })}
        />
      </>
    );
  }

  const separator = intl.formatMessage({
    id: 'pages.rollouts.listSeparator',
    defaultMessage: '、',
  });
  const scopeNames =
    rollout?.scope?.group_ids
      ?.map((groupID) => groupNames[groupID] ?? groupID)
      .join(separator) || '—';

  return (
    <>
      <PageHeading
        icon={<RocketOutlined />}
        title={intl.formatMessage({
          id: 'pages.rollouts.title',
          defaultMessage: '升级计划',
        })}
        subtitle={
          rollout
            ? intl.formatMessage(
                {
                  id: 'pages.rollouts.detail.subtitle',
                  defaultMessage: '目标版本 v{version} · 创建于 {time}',
                },
                {
                  version: rollout.target_version,
                  time: formatDateTime(rollout.created_at) ?? '—',
                },
              )
            : intl.formatMessage({
                id: 'common.status.loading',
                defaultMessage: '加载中',
              })
        }
        actions={
          <Space wrap>
            <Button onClick={() => navigate('/inventory/rollouts')}>
              {intl.formatMessage({
                id: 'pages.rollouts.action.backToList',
                defaultMessage: '返回列表',
              })}
            </Button>
            <Button
              icon={<ReloadOutlined />}
              onClick={refresh}
              loading={loading}
            >
              {intl.formatMessage({
                id: 'common.action.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
            {actions.map((action) => (
              <Button
                key={action}
                danger={ACTION_META[action].danger}
                onClick={() => {
                  setReason('');
                  setPending(action);
                }}
              >
                {intl.formatMessage(ACTION_META[action].label)}
              </Button>
            ))}
          </Space>
        }
      />
      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.rollouts.error.loadTitle',
            defaultMessage: '加载升级计划失败',
          })}
          description={error}
          action={
            <Button size="small" onClick={() => void loadRollout()}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}
      {rollout ? (
        <Space
          orientation="vertical"
          size="middle"
          style={{ width: '100%', marginTop: 12 }}
        >
          <div>
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.rollouts.summary.title',
                defaultMessage: '计划摘要',
              })}
            </Typography.Title>
            <Descriptions
              bordered
              size="small"
              column={{ xs: 1, sm: 2, lg: 3 }}
              items={[
                {
                  key: 'status',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.status',
                    defaultMessage: '计划状态',
                  }),
                  children: (
                    <Space orientation="vertical" size={0}>
                      <RolloutStatusTag status={rollout.status} />
                      {rolloutStatusDetail(rollout, waves, counts) ? (
                        <Typography.Text type="secondary">
                          {rolloutStatusDetail(rollout, waves, counts)}
                        </Typography.Text>
                      ) : null}
                    </Space>
                  ),
                },
                {
                  key: 'target',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.targetVersion',
                    defaultMessage: '目标版本',
                  }),
                  children: `v${rollout.target_version}`,
                },
                {
                  key: 'rollback',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.rollbackVersion',
                    defaultMessage: '回滚版本',
                  }),
                  children: rollout.rollback_version
                    ? `v${rollout.rollback_version}`
                    : intl.formatMessage({
                        id: 'pages.rollouts.state.unspecified',
                        defaultMessage: '未指定',
                      }),
                },
                {
                  key: 'scope',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.scope',
                    defaultMessage: '目标设备组',
                  }),
                  children: scopeNames,
                },
                {
                  key: 'total',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.total',
                    defaultMessage: '目标终端',
                  }),
                  children: intl.formatMessage(
                    {
                      id: 'pages.rollouts.count.endpoints',
                      defaultMessage: '{count} 台',
                    },
                    { count: stage.total },
                  ),
                },
                {
                  key: 'current',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.currentWave',
                    defaultMessage: '当前批次',
                  }),
                  children: focusedWave(waves)
                    ? intl.formatMessage(
                        {
                          id: 'pages.rollouts.wave.waveNumber',
                          defaultMessage: '第 {seq} 批',
                        },
                        { seq: focusedWave(waves)?.seq },
                      )
                    : '—',
                },
                {
                  key: 'advance',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.advance',
                    defaultMessage: '推进方式',
                  }),
                  children: rollout.auto_advance
                    ? intl.formatMessage({
                        id: 'pages.rollouts.summary.auto',
                        defaultMessage: '自动推进',
                      })
                    : intl.formatMessage({
                        id: 'pages.rollouts.summary.manual',
                        defaultMessage: '手动推进',
                      }),
                },
                {
                  key: 'threshold',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.threshold',
                    defaultMessage: '失败阈值',
                  }),
                  children: intl.formatMessage(
                    {
                      id: 'pages.rollouts.summary.thresholdValue',
                      defaultMessage: '{percent}%（自动推进时生效）',
                    },
                    { percent: Math.round(rollout.failure_threshold * 100) },
                  ),
                },
                {
                  key: 'window',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.window',
                    defaultMessage: '执行窗口',
                  }),
                  children: formatWindow(
                    rollout.window_start,
                    rollout.window_end,
                  ),
                },
                {
                  key: 'creator',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.creator',
                    defaultMessage: '创建人',
                  }),
                  children:
                    (rollout.created_by && creatorNames[rollout.created_by]) ||
                    rollout.created_by ||
                    '—',
                },
                {
                  key: 'created',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.createdAt',
                    defaultMessage: '创建时间',
                  }),
                  children: formatDateTime(rollout.created_at),
                },
                {
                  key: 'started',
                  label: intl.formatMessage({
                    id: 'pages.rollouts.summary.startedAt',
                    defaultMessage: '启动时间',
                  }),
                  children:
                    formatDateTime(rollout.started_at) ??
                    intl.formatMessage({
                      id: 'pages.rollouts.state.notStarted',
                      defaultMessage: '未启动',
                    }),
                },
              ]}
            />
          </div>

          <div>
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.rollouts.progress.title',
                defaultMessage: '验证进度',
              })}
            </Typography.Title>
            <Progress
              percent={progressPercent(counts)}
              format={() =>
                intl.formatMessage(
                  {
                    id: 'pages.rollouts.progress.verified',
                    defaultMessage: '{verified}/{total} 已验证',
                  },
                  { verified: stage.verified, total: stage.total },
                )
              }
            />
            <Space orientation="vertical" size={4} style={{ width: '100%' }}>
              <Typography.Text type="secondary">
                {formatProgressLine(counts)}
              </Typography.Text>
              <Typography.Text type="secondary">
                {rolloutNextStep(rollout, waves, counts)}
              </Typography.Text>
              <Space wrap>
                {TARGET_STAGE_ORDER.filter((group) => stage[group] > 0).map(
                  (group) => (
                    <Tag key={group}>
                      {targetStageLabel(group)} {stage[group]}
                    </Tag>
                  ),
                )}
              </Space>
            </Space>
          </div>

          <div>
            <Space align="center" size={8} wrap>
              <Typography.Title level={5} style={{ margin: 0 }}>
                {intl.formatMessage({
                  id: 'pages.rollouts.section.waveProgress',
                  defaultMessage: '批次进度',
                })}
              </Typography.Title>
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.rollouts.section.waveHint',
                  defaultMessage:
                    '点击批次可筛选下方终端；台数与验证数由服务端统计',
                })}
              </Typography.Text>
            </Space>
            <WaveTable
              waves={waves}
              selectedWaveID={waveFilter}
              onSelect={(waveID) => {
                setWaveFilter((previous) =>
                  previous === waveID ? undefined : waveID,
                );
              }}
            />
          </div>

          <div>
            <Space align="center" size={8} wrap>
              <Typography.Title level={5} style={{ margin: 0 }}>
                {intl.formatMessage({
                  id: 'pages.rollouts.section.targets',
                  defaultMessage: '终端执行',
                })}
              </Typography.Title>
              <Select
                aria-label={intl.formatMessage({
                  id: 'pages.rollouts.detail.targetStatusAria',
                  defaultMessage: '终端状态',
                })}
                placeholder={intl.formatMessage({
                  id: 'pages.rollouts.detail.statusPlaceholder',
                  defaultMessage: '全部状态',
                })}
                allowClear
                value={statusFilter}
                onChange={setStatusFilter}
                style={{ width: 160 }}
                options={TARGET_STATUS_ORDER.map((status) => ({
                  value: status,
                  label: targetStatusLabel(status),
                }))}
              />
              <Select
                aria-label={intl.formatMessage({
                  id: 'pages.rollouts.detail.waveAria',
                  defaultMessage: '批次',
                })}
                placeholder={intl.formatMessage({
                  id: 'pages.rollouts.detail.wavePlaceholder',
                  defaultMessage: '全部批次',
                })}
                allowClear
                value={waveFilter}
                onChange={setWaveFilter}
                style={{ width: 150 }}
                options={waves.map((wave) => ({
                  value: wave.id,
                  label: intl.formatMessage(
                    {
                      id: 'pages.rollouts.wave.waveNumber',
                      defaultMessage: '第 {seq} 批',
                    },
                    { seq: wave.seq },
                  ),
                }))}
              />
            </Space>
            {targetsPaged.error ? (
              <Alert
                type="error"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.rollouts.detail.targetsLoadFailed',
                  defaultMessage: '终端执行数据加载失败',
                })}
                description={pagedFailureNote(
                  targetsPaged.error,
                  targetsPaged.lastSuccessAt,
                )}
                style={{ margin: '8px 0' }}
                action={
                  <Button size="small" onClick={targetsPaged.reload}>
                    {intl.formatMessage({
                      id: 'common.action.retry',
                      defaultMessage: '重试',
                    })}
                  </Button>
                }
              />
            ) : null}
            <Table<RolloutTarget>
              rowKey="id"
              loading={targetsPaged.loading}
              dataSource={targetsPaged.items}
              pagination={false}
              scroll={{ x: 1080 }}
              locale={{
                emptyText: targetsPaged.error
                  ? intl.formatMessage({
                      id: 'pages.rollouts.empty.loadFailed',
                      defaultMessage: '加载失败，暂无数据',
                    })
                  : intl.formatMessage({
                      id: 'pages.rollouts.targets.empty',
                      defaultMessage: '没有匹配的终端',
                    }),
              }}
              onRow={(target) => ({
                onClick: () => setSelectedTarget(target),
                style: { cursor: 'pointer' },
              })}
              columns={[
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.endpoint',
                    defaultMessage: '终端',
                  }),
                  width: 180,
                  render: (_, target) => (
                    <EndpointLabel
                      id={target.endpoint_id}
                      hostname={target.hostname}
                    />
                  ),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.osArch',
                    defaultMessage: '系统 / 架构',
                  }),
                  width: 130,
                  render: (_, target) => `${target.os}/${target.arch}`,
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.fromVersion',
                    defaultMessage: '来源版本',
                  }),
                  dataIndex: 'from_version',
                  width: 110,
                  render: (value: string) => `v${value}`,
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.wave',
                    defaultMessage: '批次',
                  }),
                  width: 90,
                  render: (_, target) => {
                    const seq = waveSeq.get(target.wave_id);
                    return seq === undefined
                      ? DASH
                      : intl.formatMessage(
                          {
                            id: 'pages.rollouts.wave.waveNumber',
                            defaultMessage: '第 {seq} 批',
                          },
                          { seq },
                        );
                  },
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.stage',
                    defaultMessage: '当前阶段',
                  }),
                  width: 170,
                  render: (_, target) => (
                    <Space orientation="vertical" size={0}>
                      <TargetStatusTag status={target.status} />
                      {targetStageText(target.stage) ? (
                        <Typography.Text type="secondary">
                          {targetStageText(target.stage)}
                        </Typography.Text>
                      ) : null}
                    </Space>
                  ),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.error',
                    defaultMessage: '错误摘要',
                  }),
                  width: 220,
                  render: (_, target) =>
                    target.error_code ? (
                      <Typography.Text
                        type="danger"
                        ellipsis={{
                          tooltip: target.error_detail || target.error_code,
                        }}
                      >
                        {target.error_code}
                      </Typography.Text>
                    ) : (
                      DASH
                    ),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.rollouts.column.updated',
                    defaultMessage: '最近更新',
                  }),
                  dataIndex: 'updated_at',
                  width: 180,
                  render: (value: string) => new Date(value).toLocaleString(),
                },
              ]}
            />
            <PagedFooter
              list={targetsPaged}
              pageSize={PAGE_SIZE}
              totalUnit={intl.formatMessage({
                id: 'pages.rollouts.footer.unitEndpoints',
                defaultMessage: '台终端',
              })}
              style={{ marginTop: 12 }}
            />
          </div>
        </Space>
      ) : null}

      <Drawer
        open={selectedTarget !== null}
        title={intl.formatMessage({
          id: 'pages.rollouts.drawer.title',
          defaultMessage: '终端执行回执',
        })}
        size={560}
        destroyOnHidden
        onClose={() => setSelectedTarget(null)}
      >
        {selectedTarget ? (
          <Descriptions
            bordered
            size="small"
            column={1}
            items={[
              {
                key: 'endpoint',
                label: intl.formatMessage({
                  id: 'pages.rollouts.column.endpoint',
                  defaultMessage: '终端',
                }),
                children: (
                  <Space orientation="vertical" size={0}>
                    <span>
                      {selectedTarget.hostname ??
                        intl.formatMessage({
                          id: 'pages.rollouts.drawer.noHostname',
                          defaultMessage: '未返回主机名',
                        })}
                    </span>
                    <Typography.Text code>
                      {selectedTarget.endpoint_id}
                    </Typography.Text>
                  </Space>
                ),
              },
              {
                key: 'os',
                label: intl.formatMessage({
                  id: 'pages.rollouts.column.osArch',
                  defaultMessage: '系统 / 架构',
                }),
                children: `${selectedTarget.os}/${selectedTarget.arch}`,
              },
              {
                key: 'from',
                label: intl.formatMessage({
                  id: 'pages.rollouts.column.fromVersion',
                  defaultMessage: '来源版本',
                }),
                children: `v${selectedTarget.from_version}`,
              },
              {
                key: 'wave',
                label: intl.formatMessage({
                  id: 'pages.rollouts.column.wave',
                  defaultMessage: '批次',
                }),
                children:
                  waveSeq.get(selectedTarget.wave_id) === undefined
                    ? '—'
                    : intl.formatMessage(
                        {
                          id: 'pages.rollouts.wave.waveNumber',
                          defaultMessage: '第 {seq} 批',
                        },
                        { seq: waveSeq.get(selectedTarget.wave_id) },
                      ),
              },
              {
                key: 'status',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.status',
                  defaultMessage: '状态',
                }),
                children: (
                  <Space size={4} wrap>
                    <TargetStatusTag status={selectedTarget.status} />
                    <TargetStageTag
                      stage={targetStageGroup(selectedTarget.status)}
                    />
                  </Space>
                ),
              },
              {
                key: 'stage',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.stage',
                  defaultMessage: '阶段',
                }),
                children: targetStageText(selectedTarget.stage) ?? '—',
              },
              {
                key: 'error_code',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.errorCode',
                  defaultMessage: '错误码',
                }),
                children: selectedTarget.error_code || '—',
              },
              {
                key: 'error_detail',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.errorDetail',
                  defaultMessage: '错误详情',
                }),
                children: selectedTarget.error_detail || '—',
              },
              {
                key: 'offered',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.offeredAt',
                  defaultMessage: '投递时间',
                }),
                children: formatDateTime(selectedTarget.offered_at) ?? '—',
              },
              {
                key: 'restarted',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.restartedAt',
                  defaultMessage: '重启时间',
                }),
                children: formatDateTime(selectedTarget.restarted_at) ?? '—',
              },
              {
                key: 'verified',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.verifiedAt',
                  defaultMessage: '验证时间',
                }),
                children: formatDateTime(selectedTarget.verified_at) ?? '—',
              },
              {
                key: 'updated',
                label: intl.formatMessage({
                  id: 'pages.rollouts.column.updated',
                  defaultMessage: '最近更新',
                }),
                children: formatDateTime(selectedTarget.updated_at) ?? '—',
              },
              {
                key: 'action',
                label: intl.formatMessage({
                  id: 'pages.rollouts.drawer.actionId',
                  defaultMessage: '关联动作',
                }),
                children: selectedTarget.action_id || '—',
              },
            ]}
          />
        ) : null}
      </Drawer>

      <Modal
        open={pending !== null}
        title={pending ? intl.formatMessage(ACTION_META[pending].label) : ''}
        okText={intl.formatMessage({
          id: 'pages.rollouts.modal.ok',
          defaultMessage: '确认执行',
        })}
        cancelText={intl.formatMessage({
          id: 'common.action.cancel',
          defaultMessage: '取消',
        })}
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
              {intl.formatMessage(ACTION_META[pending].hint)}
            </Typography.Paragraph>
            {ACTION_META[pending].reasonRequired ? (
              <>
                <label htmlFor="rollout-action-reason">
                  {intl.formatMessage({
                    id: 'pages.rollouts.modal.reasonLabel',
                    defaultMessage: '原因（必填，写入审计）',
                  })}
                </label>
                <Input.TextArea
                  id="rollout-action-reason"
                  value={reason}
                  onChange={(event) => setReason(event.target.value)}
                  rows={3}
                  maxLength={2000}
                  placeholder={intl.formatMessage({
                    id: 'pages.rollouts.modal.reasonPlaceholder',
                    defaultMessage: '操作原因（写入审计）',
                  })}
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
