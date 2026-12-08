import {
  CheckCircleFilled,
  ClockCircleOutlined,
  CloseCircleFilled,
  ExclamationCircleFilled,
  ReloadOutlined,
  RollbackOutlined,
  SafetyCertificateOutlined,
  SendOutlined,
  StopOutlined,
  SyncOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useIntl, useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Descriptions,
  Drawer,
  Flex,
  Form,
  Input,
  Modal,
  Select,
  Skeleton,
  Table,
  Timeline,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { createStyles } from 'antd-style';
import dayjs from 'dayjs';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  EmptyState,
  SectionCard,
  SecurityPage,
  StatStrip,
  StatusTag,
} from '@/components/SecurityPage';
import type {
  ActionOverview,
  ControlActionIntent,
} from '@/services/axivow/actions';
import {
  actionStateOf,
  actionTypeOf,
  apiErrorMessage,
  cancelControlAction,
  getControlAction,
  listControlActions,
  loadActionOverview,
  recoverControlAction,
} from '@/services/axivow/actions';
import {
  actionStateMeta,
  actionStateOptions,
  actionTypeLabelOf,
  actionTypeOptions,
  canCancelAction,
  canRecoverAction,
  formatAbsoluteTime,
  formatRelativeTime,
  shortId,
  targetTypeLabel,
  targetTypeOptions,
} from './service';
import UninstallControls, { UninstallObservation } from './UninstallControls';

const PAGE_SIZE = 30;

type ReasonFormValues = {
  reason: string;
};

type ActionModalMode = 'cancel' | 'recover';

function isFormValidationError(error: unknown) {
  return Boolean(
    error &&
      typeof error === 'object' &&
      'errorFields' in (error as Record<string, unknown>),
  );
}

/** 状态图标补充语义；颜色之外始终有文字标签。 */
const stateIcons: Record<string, ReactNode> = {
  requested: <SendOutlined />,
  approved: <SafetyCertificateOutlined />,
  dispatched: <SendOutlined />,
  acknowledged: <CheckCircleFilled />,
  executing: <SyncOutlined spin />,
  succeeded: <CheckCircleFilled />,
  partial: <ExclamationCircleFilled />,
  failed: <CloseCircleFilled />,
  unsupported: <StopOutlined />,
  expired: <ClockCircleOutlined />,
  recovery_requested: <RollbackOutlined />,
  recovering: <SyncOutlined spin />,
  recovered: <CheckCircleFilled />,
  verified: <SafetyCertificateOutlined />,
  cancelled: <StopOutlined />,
};

function displayedState(state: string, actionType?: string) {
  if (actionType === 'uninstall') {
    if (state === 'succeeded' || state === 'verified')
      return { label: '旧版回报，待核验', tone: 'warning' as const };
    if (state === 'partial')
      return { label: '清理未完成或待核验', tone: 'warning' as const };
    if (state === 'acknowledged')
      return { label: '端点已收件', tone: 'info' as const };
  }
  return actionStateMeta[state] ?? { label: state, tone: 'default' as const };
}

function stateTag(state: string, actionType?: string) {
  const meta = displayedState(state, actionType);
  return (
    <StatusTag status={meta.tone} label={meta.label} icon={stateIcons[state]} />
  );
}

function stateLabel(state?: string | null) {
  if (!state) return '—';
  return actionStateMeta[state]?.label ?? state;
}

function renderParamValue(value: unknown): string {
  if (value == null) return '—';
  if (typeof value === 'string') return value;
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

const useStyles = createStyles(({ token, css }) => ({
  mono: css`
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
    overflow-wrap: anywhere;
  `,
  cellStack: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  `,
  subtle: css`
    font-size: 12px;
    color: ${token.colorTextTertiary};
  `,
  timeCell: css`
    font-variant-numeric: tabular-nums;
  `,
  drawerBody: css`
    display: flex;
    flex-direction: column;
    gap: 20px;
  `,
  sectionHeading: css`
    margin: 0 0 10px;
    font-size: 14px;
    font-weight: 600;
    color: ${token.colorTextHeading};
  `,
  actionBar: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  `,
  eventContent: css`
    display: flex;
    flex-direction: column;
    gap: 4px;
  `,
  eventTransition: css`
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 13px;
  `,
  eventMeta: css`
    font-size: 12px;
    color: ${token.colorTextTertiary};
    overflow-wrap: anywhere;
  `,
}));

function RelativeTime({ value }: { value?: string | null }) {
  const { styles } = useStyles();
  if (!value) return <span className={styles.timeCell}>—</span>;
  return (
    <Tooltip title={formatAbsoluteTime(value)}>
      <span className={styles.timeCell}>{formatRelativeTime(value)}</span>
    </Tooltip>
  );
}

export default function ActionsPage() {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const { initialState } = useModel('@@initialState');
  const { styles } = useStyles();
  const [searchParams, setSearchParams] = useSearchParams();

  const permissions = initialState?.currentUser?.permissions ?? [];
  const canCancel = permissions.includes('actions:cancel');
  const canRecover = permissions.includes('actions:recover');

  const [rows, setRows] = useState<ControlActionIntent[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [listError, setListError] = useState('');
  const [statuses, setStatuses] = useState<string[]>(() =>
    searchParams.getAll('status'),
  );
  const [actionType, setActionType] = useState<string | undefined>(
    () => searchParams.get('type') ?? undefined,
  );
  const [targetType, setTargetType] = useState<string | undefined>(
    () => searchParams.get('target_type') ?? undefined,
  );
  const [updatedAt, setUpdatedAt] = useState<dayjs.Dayjs | null>(null);

  const [overview, setOverview] = useState<ActionOverview | null>(null);
  const [overviewLoading, setOverviewLoading] = useState(true);
  const [overviewError, setOverviewError] = useState('');

  const [selected, setSelected] = useState<ControlActionIntent | null>(null);
  const [detail, setDetail] = useState<ControlActionIntent | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState('');

  const [modalMode, setModalMode] = useState<ActionModalMode | null>(null);
  const [reasonForm] = Form.useForm<ReasonFormValues>();
  const [modalError, setModalError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const listSeq = useRef(0);
  const detailSeq = useRef(0);

  const loadList = useCallback(
    async (append = false) => {
      const seq = ++listSeq.current;
      if (append) setLoadingMore(true);
      else setLoading(true);
      try {
        const data = await listControlActions({
          status: statuses.length ? statuses : undefined,
          type: actionType,
          target_type: targetType,
          cursor: append ? (nextCursor ?? undefined) : undefined,
          limit: PAGE_SIZE,
        });
        if (seq !== listSeq.current) return;
        setRows((prev) => (append ? [...prev, ...data.items] : data.items));
        setNextCursor(data.next_cursor ?? null);
        setListError('');
        setUpdatedAt(dayjs());
      } catch (error) {
        if (seq !== listSeq.current) return;
        setListError(
          apiErrorMessage(
            error,
            intl.formatMessage({
              id: 'pages.actions.listLoadFailedRetry',
              defaultMessage: '响应动作加载失败，请稍后重试',
            }),
          ),
        );
      } finally {
        if (seq === listSeq.current) {
          setLoading(false);
          setLoadingMore(false);
        }
      }
    },
    [statuses, actionType, targetType, nextCursor, intl],
  );

  const loadOverview = useCallback(async () => {
    setOverviewLoading(true);
    try {
      setOverview(await loadActionOverview());
      setOverviewError('');
    } catch (error) {
      setOverview(null);
      setOverviewError(
        apiErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.actions.overviewUnavailable',
            defaultMessage: '动作指标不可用',
          }),
        ),
      );
    } finally {
      setOverviewLoading(false);
    }
  }, [intl]);

  const loadDetail = useCallback(
    async (actionId: string) => {
      const seq = ++detailSeq.current;
      setDetailLoading(true);
      try {
        const action = await getControlAction(actionId);
        if (seq !== detailSeq.current) return;
        setDetail(action);
        setDetailError('');
      } catch (error) {
        if (seq !== detailSeq.current) return;
        setDetailError(
          apiErrorMessage(
            error,
            intl.formatMessage({
              id: 'pages.actions.detailLoadFailed',
              defaultMessage: '动作详情加载失败',
            }),
          ),
        );
      } finally {
        if (seq === detailSeq.current) setDetailLoading(false);
      }
    },
    [intl],
  );

  const statusKey = statuses.join(',');

  // 筛选变化时清空旧结果再从第一页加载。刷新失败则保留上一次行。
  useEffect(() => {
    setRows([]);
    setNextCursor(null);
    setUpdatedAt(null);
    void loadList(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [statusKey, actionType, targetType]);

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  const openDetail = (action: ControlActionIntent) => {
    setSelected(action);
    setDetail(action);
    setDetailError('');
    void loadDetail(action.id);
  };

  const closeDetail = () => {
    setSelected(null);
    setDetail(null);
    setDetailError('');
  };

  const refreshAll = () => {
    void loadList(false);
    void loadOverview();
  };

  const clearFilters = () => {
    setStatuses([]);
    setActionType(undefined);
    setTargetType(undefined);
  };

  useEffect(() => {
    const next = new URLSearchParams();
    for (const value of statuses) next.append('status', value);
    if (actionType) next.set('type', actionType);
    if (targetType) next.set('target_type', targetType);
    setSearchParams(next, { replace: true });
  }, [statuses, actionType, targetType, setSearchParams]);

  const hasFilters = Boolean(statuses.length || actionType || targetType);

  const replaceRow = useCallback((updated: ControlActionIntent) => {
    setRows((prev) =>
      prev.map((row) => (row.id === updated.id ? updated : row)),
    );
    setSelected((prev) => (prev && prev.id === updated.id ? updated : prev));
    setDetail((prev) => (prev && prev.id === updated.id ? updated : prev));
  }, []);

  const current = detail ?? selected;
  const currentState = current ? actionStateOf(current) : '';
  const currentEvents = useMemo(
    () => [...(detail?.events ?? [])].sort((a, b) => a.seq - b.seq),
    [detail?.events],
  );

  const openActionModal = (mode: ActionModalMode) => {
    setModalMode(mode);
    setModalError('');
    reasonForm.resetFields();
  };

  const closeActionModal = () => {
    if (submitting) return;
    setModalMode(null);
    setModalError('');
  };

  const submitActionModal = async () => {
    if (!current || !modalMode) return;
    setModalError('');
    try {
      const values = await reasonForm.validateFields();
      setSubmitting(true);
      const reason = values.reason.trim();
      if (modalMode === 'cancel') {
        const updated = await cancelControlAction(current.id, {
          reason,
          idempotency_key: `cancel-${current.id}-${Date.now()}`,
        });
        replaceRow(updated);
        message.success(
          intl.formatMessage({
            id: 'pages.actions.cancelSuccess',
            defaultMessage: '已取消动作，后续分发不会继续',
          }),
        );
        void loadDetail(updated.id);
      } else {
        await recoverControlAction(current.id, {
          reason,
          idempotency_key: `recover-${current.id}-${Date.now()}`,
        });
        message.success(
          intl.formatMessage({
            id: 'pages.actions.recoverSuccess',
            defaultMessage: '已提交恢复请求，等待 Agent 确认后才算已恢复',
          }),
        );
        void loadDetail(current.id);
      }
      setModalMode(null);
      void loadList(false);
      void loadOverview();
    } catch (error) {
      if (isFormValidationError(error)) return;
      setModalError(
        apiErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.actions.actionFailed',
            defaultMessage: '操作失败，请重试',
          }),
        ),
      );
    } finally {
      setSubmitting(false);
    }
  };

  const columns: ColumnsType<ControlActionIntent> = [
    {
      title: intl.formatMessage({
        id: 'pages.actions.column.type',
        defaultMessage: '类型',
      }),
      key: 'type',
      width: 170,
      render: (_, record) => {
        const type = actionTypeOf(record);
        return (
          <div className={styles.cellStack}>
            <span>{actionTypeLabelOf(type)}</span>
            {actionTypeLabelOf(type) !== type ? (
              <span className={styles.subtle}>{type}</span>
            ) : null}
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.actions.column.target',
        defaultMessage: '目标',
      }),
      key: 'target',
      width: 200,
      render: (_, record) => (
        <div className={styles.cellStack}>
          <span>
            {targetTypeLabel[record.target_type] ?? record.target_type}
          </span>
          <Tooltip title={record.target_id}>
            <span className={styles.mono}>{shortId(record.target_id, 14)}</span>
          </Tooltip>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.actions.column.state',
        defaultMessage: '状态',
      }),
      key: 'state',
      width: 140,
      render: (_, record) =>
        stateTag(actionStateOf(record), actionTypeOf(record)),
    },
    {
      title: intl.formatMessage({
        id: 'pages.actions.column.createdAt',
        defaultMessage: '创建时间',
      }),
      key: 'created_at',
      width: 140,
      render: (_, record) => <RelativeTime value={record.created_at} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.actions.column.completedAt',
        defaultMessage: '完成时间',
      }),
      key: 'completed_at',
      width: 140,
      render: (_, record) => <RelativeTime value={record.completed_at} />,
    },
    {
      title: '',
      key: 'open',
      width: 76,
      align: 'right',
      render: (_, record) => (
        <Button
          type="link"
          size="small"
          aria-label={intl.formatMessage(
            {
              id: 'pages.actions.viewDetailAria',
              defaultMessage: '查看响应动作 {id} 的详情',
            },
            { id: record.id },
          )}
          onClick={(event) => {
            event.stopPropagation();
            openDetail(record);
          }}
        >
          {intl.formatMessage({
            id: 'pages.actions.viewDetail',
            defaultMessage: '详情',
          })}
        </Button>
      ),
    },
  ];

  const emptyText = (
    <EmptyState
      description={intl.formatMessage(
        hasFilters
          ? {
              id: 'pages.actions.emptyFiltered',
              defaultMessage: '没有匹配的响应动作',
            }
          : {
              id: 'pages.actions.empty',
              defaultMessage: '暂无响应动作',
            },
      )}
      action={
        hasFilters ? (
          <Button size="small" onClick={clearFilters}>
            {intl.formatMessage({
              id: 'pages.actions.clearFilters',
              defaultMessage: '清除筛选',
            })}
          </Button>
        ) : undefined
      }
    />
  );

  const overviewFooter = (text: string) => (
    <span>
      {text}
      {overview?.truncated
        ? intl.formatMessage({
            id: 'pages.actions.truncatedSuffix',
            defaultMessage: ' · 统计已截断',
          })
        : ''}
    </span>
  );

  const cancelAllowed =
    Boolean(current) && canCancel && canCancelAction(currentState);
  const recoverAllowed =
    Boolean(current) && canRecover && canRecoverAction(currentState);
  const actionNote = (() => {
    if (!current) return null;
    if (canCancelAction(currentState) && !canCancel) {
      return intl.formatMessage({
        id: 'pages.actions.note.needCancelPermission',
        defaultMessage: '当前状态可取消，但需要 actions:cancel 权限。',
      });
    }
    if (canRecoverAction(currentState) && !canRecover) {
      return intl.formatMessage({
        id: 'pages.actions.note.needRecoverPermission',
        defaultMessage: '当前状态可恢复，但需要 actions:recover 权限。',
      });
    }
    if (currentState === 'executing' || currentState === 'recovering') {
      return intl.formatMessage({
        id: 'pages.actions.note.executing',
        defaultMessage: '动作正在执行，不能取消；请等待 Agent 回报结果。',
      });
    }
    if (!canCancelAction(currentState) && !canRecoverAction(currentState)) {
      return intl.formatMessage({
        id: 'pages.actions.note.noActions',
        defaultMessage: '当前状态不提供取消或恢复操作。',
      });
    }
    return null;
  })();

  const currentMeta = current
    ? displayedState(currentState, actionTypeOf(current))
    : null;

  return (
    <SecurityPage
      icon={<ThunderboltOutlined />}
      title={intl.formatMessage({
        id: 'pages.actions.title',
        defaultMessage: '响应动作',
      })}
      subtitle={intl.formatMessage({
        id: 'pages.actions.subtitle',
        defaultMessage:
          '控制动作的状态、下发与 Agent 执行结果；下发不等于已生效',
      })}
      meta={
        <span>
          <ClockCircleOutlined />{' '}
          {intl.formatMessage(
            {
              id: 'pages.actions.updatedAt',
              defaultMessage: '更新于 {time}',
            },
            { time: updatedAt ? updatedAt.format('HH:mm:ss') : '—' },
          )}
        </span>
      }
      actions={
        <Button
          icon={<ReloadOutlined />}
          loading={loading || overviewLoading}
          onClick={refreshAll}
        >
          {intl.formatMessage({
            id: 'pages.actions.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      }
    >
      <StatStrip
        loading={overviewLoading}
        error={overviewError || undefined}
        items={[
          {
            key: 'total',
            label: intl.formatMessage({
              id: 'pages.actions.stat.total',
              defaultMessage: '动作总数',
            }),
            value: overview ? overview.total : '—',
            unit: intl.formatMessage({
              id: 'pages.actions.unitItems',
              defaultMessage: '条',
            }),
            note: overviewFooter(
              overview
                ? intl.formatMessage(
                    {
                      id: 'pages.actions.stat.loaded',
                      defaultMessage: '{count} 条已加载',
                    },
                    { count: overview.loaded },
                  )
                : intl.formatMessage({
                    id: 'pages.actions.stat.pagedNote',
                    defaultMessage: '按动作列表分页统计',
                  }),
            ),
          },
          {
            key: 'executing',
            label: intl.formatMessage({
              id: 'pages.actions.stat.executing',
              defaultMessage: '执行中',
            }),
            value: overview ? overview.executing : '—',
            unit: intl.formatMessage({
              id: 'pages.actions.unitItems',
              defaultMessage: '条',
            }),
            note: overviewFooter(
              intl.formatMessage({
                id: 'pages.actions.stat.executingNote',
                defaultMessage: '执行中 · executing',
              }),
            ),
          },
          {
            key: 'failed',
            label: intl.formatMessage({
              id: 'pages.actions.stat.failed',
              defaultMessage: '失败',
            }),
            value: overview ? overview.failed : '—',
            unit: intl.formatMessage({
              id: 'pages.actions.unitItems',
              defaultMessage: '条',
            }),
            note: overviewFooter(
              intl.formatMessage({
                id: 'pages.actions.stat.failedNote',
                defaultMessage: '失败 · failed',
              }),
            ),
          },
        ]}
      />

      {overviewError ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.actions.overviewUnavailable',
            defaultMessage: '动作指标不可用',
          })}
          description={overviewError}
          action={
            <Button size="small" onClick={() => void loadOverview()}>
              {intl.formatMessage({
                id: 'pages.actions.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      {listError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.actions.listLoadFailed',
            defaultMessage: '响应动作加载失败',
          })}
          description={
            rows.length > 0
              ? updatedAt
                ? intl.formatMessage(
                    {
                      id: 'pages.actions.listLoadFailedWithTime',
                      defaultMessage:
                        '{error}。刷新失败，仍显示 {time} 的结果。',
                    },
                    {
                      error: listError,
                      time: updatedAt.format('HH:mm:ss'),
                    },
                  )
                : intl.formatMessage(
                    {
                      id: 'pages.actions.listLoadFailedPrevious',
                      defaultMessage: '{error}。刷新失败，仍显示上一次的结果。',
                    },
                    { error: listError },
                  )
              : listError
          }
          action={
            <Button size="small" onClick={() => void loadList(false)}>
              {intl.formatMessage({
                id: 'pages.actions.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.actions.sectionTitle',
          defaultMessage: '控制动作',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.actions.sectionSubtitle',
          defaultMessage:
            '按状态、类型与目标筛选；终态不能取消，可恢复状态由后端判定',
        })}
        extra={
          <Flex gap={8} wrap>
            <Select
              mode="multiple"
              allowClear
              maxTagCount="responsive"
              placeholder={intl.formatMessage({
                id: 'pages.actions.filter.allStatuses',
                defaultMessage: '全部状态',
              })}
              aria-label={intl.formatMessage({
                id: 'pages.actions.filter.statusAria',
                defaultMessage: '按动作状态筛选',
              })}
              style={{ minWidth: 180 }}
              value={statuses}
              onChange={(value) => setStatuses(value)}
              options={actionStateOptions}
            />
            <Select
              allowClear
              placeholder={intl.formatMessage({
                id: 'pages.actions.filter.allTypes',
                defaultMessage: '全部类型',
              })}
              aria-label={intl.formatMessage({
                id: 'pages.actions.filter.typeAria',
                defaultMessage: '按动作类型筛选',
              })}
              style={{ width: 150 }}
              value={actionType}
              onChange={(value) => setActionType(value)}
              options={actionTypeOptions}
            />
            <Select
              allowClear
              placeholder={intl.formatMessage({
                id: 'pages.actions.filter.allTargetTypes',
                defaultMessage: '全部目标类型',
              })}
              aria-label={intl.formatMessage({
                id: 'pages.actions.filter.targetTypeAria',
                defaultMessage: '按目标类型筛选',
              })}
              style={{ width: 150 }}
              value={targetType}
              onChange={(value) => setTargetType(value)}
              options={targetTypeOptions}
            />
            {hasFilters ? (
              <Button type="link" onClick={clearFilters}>
                {intl.formatMessage({
                  id: 'pages.actions.clearFilters',
                  defaultMessage: '清除筛选',
                })}
              </Button>
            ) : null}
          </Flex>
        }
      >
        <Table<ControlActionIntent>
          rowKey="id"
          size="small"
          columns={columns}
          dataSource={rows}
          loading={loading}
          pagination={false}
          locale={{ emptyText }}
          scroll={{ x: 1040 }}
          onRow={(record) => ({
            onClick: () => openDetail(record),
            style: { cursor: 'pointer' },
          })}
        />
        <Flex justify="space-between" align="center" gap={12} wrap>
          <span className={styles.subtle}>
            {intl.formatMessage(
              {
                id: 'pages.actions.loadedCount',
                defaultMessage: '已加载 {count} 条',
              },
              { count: rows.length },
            )}
            {nextCursor
              ? intl.formatMessage({
                  id: 'pages.actions.moreEarlier',
                  defaultMessage: '，还有更早的响应动作',
                })
              : intl.formatMessage({
                  id: 'pages.actions.reachedEarliest',
                  defaultMessage: '，已到最早记录',
                })}
          </span>
          {nextCursor ? (
            <Button loading={loadingMore} onClick={() => void loadList(true)}>
              {intl.formatMessage({
                id: 'pages.actions.loadEarlier',
                defaultMessage: '加载更早记录',
              })}
            </Button>
          ) : null}
        </Flex>
      </SectionCard>

      <Drawer
        open={Boolean(selected)}
        onClose={closeDetail}
        title={intl.formatMessage({
          id: 'pages.actions.drawer.title',
          defaultMessage: '响应动作详情',
        })}
        size="min(720px, 100vw)"
        destroyOnHidden
        extra={
          currentMeta ? (
            <StatusTag
              status={currentMeta.tone}
              label={currentMeta.label}
              icon={stateIcons[currentState]}
            />
          ) : null
        }
      >
        {current ? (
          <div className={styles.drawerBody}>
            <div className={styles.actionBar}>
              {cancelAllowed ? (
                <Button danger onClick={() => openActionModal('cancel')}>
                  {intl.formatMessage({
                    id: 'pages.actions.cancelAction',
                    defaultMessage: '取消动作',
                  })}
                </Button>
              ) : null}
              {recoverAllowed ? (
                <Button
                  type="primary"
                  onClick={() => openActionModal('recover')}
                >
                  {intl.formatMessage({
                    id: 'pages.actions.startRecover',
                    defaultMessage: '发起恢复',
                  })}
                </Button>
              ) : null}
              {actionNote ? (
                <span className={styles.subtle}>{actionNote}</span>
              ) : null}
            </div>

            <Descriptions
              bordered
              size="small"
              column={1}
              items={[
                {
                  key: 'action',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.action',
                    defaultMessage: '动作',
                  }),
                  children: (
                    <span>
                      {actionTypeLabelOf(actionTypeOf(current))}
                      {actionTypeLabelOf(actionTypeOf(current)) !==
                      actionTypeOf(current) ? (
                        <span className={styles.subtle}>
                          {' '}
                          {actionTypeOf(current)}
                        </span>
                      ) : null}
                    </span>
                  ),
                },
                {
                  key: 'target',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.target',
                    defaultMessage: '目标',
                  }),
                  children: (
                    <div className={styles.cellStack}>
                      <span>
                        {targetTypeLabel[current.target_type] ??
                          current.target_type}
                      </span>
                      <Tooltip title={current.target_id}>
                        <span className={styles.mono}>{current.target_id}</span>
                      </Tooltip>
                    </div>
                  ),
                },
                {
                  key: 'created_by',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.createdBy',
                    defaultMessage: '发起人',
                  }),
                  children: current.created_by || '—',
                },
                {
                  key: 'reason',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.reason',
                    defaultMessage: '原因',
                  }),
                  children: current.reason || '—',
                },
                {
                  key: 'command_id',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.commandId',
                    defaultMessage: 'Command ID',
                  }),
                  children: current.command_id ? (
                    <Tooltip title={current.command_id}>
                      <span className={styles.mono}>
                        {shortId(current.command_id, 24)}
                      </span>
                    </Tooltip>
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'required_capability',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.requiredCapability',
                    defaultMessage: '所需能力',
                  }),
                  children: current.required_capability || '—',
                },
                {
                  key: 'params_hash',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.paramsHash',
                    defaultMessage: 'Params hash',
                  }),
                  children: current.params_hash ? (
                    <Tooltip title={current.params_hash}>
                      <span className={styles.mono}>
                        {shortId(current.params_hash, 24)}
                      </span>
                    </Tooltip>
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'intent_hash',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.intentHash',
                    defaultMessage: 'Intent hash',
                  }),
                  children: current.intent_hash ? (
                    <Tooltip title={current.intent_hash}>
                      <span className={styles.mono}>
                        {shortId(current.intent_hash, 24)}
                      </span>
                    </Tooltip>
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'created_at',
                  label: intl.formatMessage({
                    id: 'pages.actions.column.createdAt',
                    defaultMessage: '创建时间',
                  }),
                  children: formatAbsoluteTime(current.created_at),
                },
                {
                  key: 'expires_at',
                  label: intl.formatMessage({
                    id: 'pages.actions.field.expiresAt',
                    defaultMessage: '过期时间',
                  }),
                  children: current.expires_at
                    ? `${formatAbsoluteTime(current.expires_at)} (${formatRelativeTime(current.expires_at)})`
                    : '—',
                },
                {
                  key: 'completed_at',
                  label: intl.formatMessage({
                    id: 'pages.actions.column.completedAt',
                    defaultMessage: '完成时间',
                  }),
                  children: formatAbsoluteTime(current.completed_at),
                },
              ]}
            />

            {current.parameters &&
            Object.keys(current.parameters).length > 0 ? (
              <section aria-labelledby="action-parameters-heading">
                <h3
                  id="action-parameters-heading"
                  className={styles.sectionHeading}
                >
                  {intl.formatMessage({
                    id: 'pages.actions.parameters',
                    defaultMessage: '动作参数',
                  })}
                </h3>
                <Descriptions
                  bordered
                  size="small"
                  column={1}
                  items={Object.entries(current.parameters).map(
                    ([key, value]) => ({
                      key,
                      label: key,
                      children: (
                        <span className={styles.mono}>
                          {renderParamValue(value)}
                        </span>
                      ),
                    }),
                  )}
                />
              </section>
            ) : null}

            {actionTypeOf(current) === 'uninstall' && (
              <UninstallControls
                key={current.id}
                action={current}
                allowed={permissions.includes('endpoints:revoke')}
                onChange={() => void loadDetail(current.id)}
              />
            )}
            <section aria-labelledby="action-events-heading">
              <h3 id="action-events-heading" className={styles.sectionHeading}>
                {intl.formatMessage({
                  id: 'pages.actions.timeline',
                  defaultMessage: '事件时间线',
                })}
              </h3>
              {detailLoading && !detail?.events?.length ? (
                <Skeleton active paragraph={{ rows: 4 }} />
              ) : detailError ? (
                <Alert
                  type="error"
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.actions.timelineLoadFailed',
                    defaultMessage: '事件时间线加载失败',
                  })}
                  description={detailError}
                  action={
                    <Button
                      size="small"
                      onClick={() => void loadDetail(current.id)}
                    >
                      {intl.formatMessage({
                        id: 'pages.actions.retry',
                        defaultMessage: '重试',
                      })}
                    </Button>
                  }
                />
              ) : currentEvents.length === 0 ? (
                <EmptyState
                  description={intl.formatMessage({
                    id: 'pages.actions.noEvents',
                    defaultMessage: '暂无事件记录；空时间线不代表动作未执行。',
                  })}
                />
              ) : (
                <Timeline
                  items={currentEvents.map((event, index) => {
                    const from =
                      index === 0 ? null : currentEvents[index - 1].state;
                    return {
                      key: event.id,
                      icon: <span aria-hidden>{stateIcons[event.state]}</span>,
                      title: (
                        <span className={styles.subtle}>
                          {formatAbsoluteTime(event.occurred_at)}
                        </span>
                      ),
                      content: (
                        <div className={styles.eventContent}>
                          <div className={styles.eventTransition}>
                            {stateTag(event.state, actionTypeOf(current))}
                            {from ? (
                              <span className={styles.subtle}>
                                {stateLabel(from)} → {stateLabel(event.state)}
                              </span>
                            ) : (
                              <span className={styles.subtle}>
                                {intl.formatMessage({
                                  id: 'pages.actions.initialEvent',
                                  defaultMessage: '起始事件',
                                })}
                              </span>
                            )}
                          </div>
                          {event.uninstall_evidence?.report && (
                            <UninstallObservation
                              report={event.uninstall_evidence.report}
                              heartbeat={
                                current.uninstall_target?.last_heartbeat_at
                              }
                            />
                          )}
                          {event.outcome ===
                            'uninstall_legacy_reclassified' && (
                            <Alert
                              type="warning"
                              title="旧卸载记录已改为待核验"
                              description={`原状态：${event.uninstall_evidence?.legacy_uninstall_status ?? '未知'} · 原来源：${event.uninstall_evidence?.source ?? '未知'}`}
                            />
                          )}
                          {event.outcome === 'uninstall_credential_revoked' && (
                            <div>管理员撤销了派发凭据</div>
                          )}
                          {event.outcome ? (
                            <span className={styles.mono}>{event.outcome}</span>
                          ) : null}
                          <span className={styles.eventMeta}>
                            {[
                              event.actor_type
                                ? `actor: ${event.actor_type}`
                                : null,
                              event.actor_id || null,
                              event.source ? `source: ${event.source}` : null,
                              event.reason ? `reason: ${event.reason}` : null,
                              `seq ${event.seq}`,
                            ]
                              .filter(Boolean)
                              .join(' · ')}
                          </span>
                        </div>
                      ),
                    };
                  })}
                />
              )}
            </section>
          </div>
        ) : null}
      </Drawer>

      <Modal
        open={Boolean(modalMode)}
        title={intl.formatMessage(
          modalMode === 'cancel'
            ? {
                id: 'pages.actions.modal.cancelTitle',
                defaultMessage: '取消响应动作',
              }
            : {
                id: 'pages.actions.startRecover',
                defaultMessage: '发起恢复',
              },
        )}
        okText={intl.formatMessage(
          modalMode === 'cancel'
            ? {
                id: 'pages.actions.modal.confirmCancel',
                defaultMessage: '确认取消',
              }
            : {
                id: 'pages.actions.startRecover',
                defaultMessage: '发起恢复',
              },
        )}
        cancelText={intl.formatMessage({
          id: 'pages.actions.modal.back',
          defaultMessage: '返回',
        })}
        okButtonProps={{ danger: modalMode === 'cancel' }}
        confirmLoading={submitting}
        onOk={() => void submitActionModal()}
        onCancel={closeActionModal}
        destroyOnHidden
      >
        <Typography.Paragraph type="secondary">
          {intl.formatMessage(
            modalMode === 'cancel'
              ? {
                  id: 'pages.actions.modal.cancelDescription',
                  defaultMessage:
                    '取消只阻止后续分发；已被 Agent 确认的命令不会被召回，其最终结果仍会记录。',
                }
              : {
                  id: 'pages.actions.modal.recoverDescription',
                  defaultMessage:
                    '恢复会创建一条新的恢复命令；原动作只进入 recovery_requested，Agent 确认后才算已恢复。',
                },
          )}
        </Typography.Paragraph>
        <Form<ReasonFormValues> form={reasonForm} layout="vertical">
          <Form.Item
            name="reason"
            label={intl.formatMessage(
              modalMode === 'cancel'
                ? {
                    id: 'pages.actions.modal.cancelReason',
                    defaultMessage: '取消原因',
                  }
                : {
                    id: 'pages.actions.modal.recoverReason',
                    defaultMessage: '恢复原因',
                  },
            )}
            rules={[
              {
                required: true,
                whitespace: true,
                message: intl.formatMessage(
                  modalMode === 'cancel'
                    ? {
                        id: 'pages.actions.modal.cancelReasonRequired',
                        defaultMessage: '请填写取消原因',
                      }
                    : {
                        id: 'pages.actions.modal.recoverReasonRequired',
                        defaultMessage: '请填写恢复原因',
                      },
                ),
              },
              {
                max: 2000,
                message: intl.formatMessage({
                  id: 'pages.actions.modal.reasonMax',
                  defaultMessage: '原因不能超过 2000 字符',
                }),
              },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={2000}
              showCount
              placeholder={intl.formatMessage({
                id: 'pages.actions.modal.reasonPlaceholder',
                defaultMessage: '说明操作依据；原因会写入审计记录',
              })}
            />
          </Form.Item>
        </Form>
        {modalError ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.actions.modal.failed',
              defaultMessage: '操作失败',
            })}
            description={modalError}
          />
        ) : null}
      </Modal>
    </SecurityPage>
  );
}
