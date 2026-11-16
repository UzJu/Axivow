import {
  AuditOutlined,
  ClockCircleOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { Link, useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Descriptions,
  Drawer,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Table,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { createStyles } from 'antd-style';
import dayjs from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  EmptyState,
  SectionCard,
  SecurityPage,
  StatStrip,
  StatusTag,
} from '@/components/SecurityPage';
import type {
  ApprovalGrant,
  ApprovalMetricsReport,
  ApprovalRequest,
} from '@/services/axivow/approvals';
import {
  apiErrorMessage,
  approveApprovalRequest,
  denyApprovalRequest,
  getApprovalMetrics,
  listApprovalRequests,
  revokeApprovalGrant,
} from '@/services/axivow/approvals';
import {
  actionLabelOf,
  approvalStatusMeta,
  approvalStatusOptions,
  effectiveApprovalStatus,
  formatAbsoluteTime,
  formatDurationSeconds,
  formatRatioPercent,
  formatRelativeTime,
  grantState,
  isGrantRevocable,
  shortId,
  targetTypeLabel,
  targetTypeOptions,
  ttlMinutesToSeconds,
} from './service';

const PAGE_SIZE = 30;

type DecisionFormValues = {
  reason: string;
  ttl_minutes: number;
};

type RevokeFormValues = {
  reason: string;
};

function isFormValidationError(error: unknown) {
  return Boolean(
    error &&
      typeof error === 'object' &&
      'errorFields' in (error as Record<string, unknown>),
  );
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
    margin: 0;
    font-size: 14px;
    font-weight: 600;
    color: ${token.colorTextHeading};
  `,
  grantList: css`
    display: flex;
    flex-direction: column;
    gap: 10px;
  `,
  grantCard: css`
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 12px;
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
  grantHead: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  `,
  decisionPanel: css`
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 14px;
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
  notice: css`
    margin: 0;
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

function HashValue({
  value,
  className,
}: {
  value?: string | null;
  className: string;
}) {
  if (!value) return <span>—</span>;
  return (
    <Tooltip title={value}>
      <span className={className}>{shortId(value, 24)}</span>
    </Tooltip>
  );
}

export default function ApprovalsPage() {
  const { message } = AntApp.useApp();
  const { initialState } = useModel('@@initialState');
  const { styles } = useStyles();
  const [searchParams, setSearchParams] = useSearchParams();

  const permissions = initialState?.currentUser?.permissions ?? [];
  const canGrant = permissions.includes('approvals:grant');
  const canRevoke = permissions.includes('approvals:revoke');
  const currentUserId = initialState?.currentUser?.id;
  const linkedRequestId = searchParams.get('request_id') ?? '';

  const [rows, setRows] = useState<ApprovalRequest[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [listError, setListError] = useState('');
  const [status, setStatus] = useState<string | undefined>(
    () => searchParams.get('status') ?? undefined,
  );
  const [targetType, setTargetType] = useState<string | undefined>(
    () => searchParams.get('target_type') ?? undefined,
  );
  const [query, setQuery] = useState('');
  const [updatedAt, setUpdatedAt] = useState<dayjs.Dayjs | null>(null);

  const [metrics, setMetrics] = useState<ApprovalMetricsReport | null>(null);
  const [metricsLoading, setMetricsLoading] = useState(true);
  const [metricsError, setMetricsError] = useState('');

  const [selected, setSelected] = useState<ApprovalRequest | null>(null);
  const [decisionForm] = Form.useForm<DecisionFormValues>();
  const [decisionError, setDecisionError] = useState('');
  const [submitting, setSubmitting] = useState<'approve' | 'deny' | null>(null);

  const [revokeTarget, setRevokeTarget] = useState<ApprovalGrant | null>(null);
  const [revokeForm] = Form.useForm<RevokeFormValues>();
  const [revokeError, setRevokeError] = useState('');
  const [revoking, setRevoking] = useState(false);

  const listSeq = useRef(0);
  const autoOpened = useRef<string | null>(null);

  const loadList = useCallback(
    async (append = false) => {
      const seq = ++listSeq.current;
      if (append) setLoadingMore(true);
      else setLoading(true);
      try {
        const data = await listApprovalRequests({
          status,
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
        if (!append) {
          setRows([]);
          setNextCursor(null);
        }
        setListError(apiErrorMessage(error, '审批请求加载失败，请稍后重试'));
      } finally {
        if (seq === listSeq.current) {
          setLoading(false);
          setLoadingMore(false);
        }
      }
    },
    [status, targetType, nextCursor],
  );

  const loadMetrics = useCallback(async () => {
    setMetricsLoading(true);
    try {
      const report = await getApprovalMetrics();
      setMetrics(report);
      setMetricsError('');
    } catch (error) {
      setMetrics(null);
      setMetricsError(apiErrorMessage(error, '审批指标不可用'));
    } finally {
      setMetricsLoading(false);
    }
  }, []);

  // 筛选变化时从第一页重新加载；continue 只在显式“加载更多”时发生。
  useEffect(() => {
    void loadList(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status, targetType]);

  useEffect(() => {
    void loadMetrics();
  }, [loadMetrics]);

  // 从响应动作跳转时定位并打开对应审批请求；只在当前已加载窗口中查找。
  useEffect(() => {
    if (!linkedRequestId || loading) return;
    if (autoOpened.current === linkedRequestId) return;
    const match = rows.find((row) => row.id === linkedRequestId);
    if (match) {
      autoOpened.current = linkedRequestId;
      setSelected(match);
    }
  }, [linkedRequestId, loading, rows]);

  useEffect(() => {
    if (!selected) return;
    setDecisionError('');
    decisionForm.resetFields();
  }, [selected?.id, decisionForm, selected]);

  const refreshAll = () => {
    void loadList(false);
    void loadMetrics();
  };

  const clearFilters = () => {
    setStatus(undefined);
    setTargetType(undefined);
    setQuery('');
    const next = new URLSearchParams(searchParams);
    next.delete('status');
    next.delete('target_type');
    setSearchParams(next, { replace: true });
  };

  const updateFilter = (key: 'status' | 'target_type', value?: string) => {
    if (key === 'status') setStatus(value);
    else setTargetType(value);
    const next = new URLSearchParams(searchParams);
    if (value) next.set(key, value);
    else next.delete(key);
    setSearchParams(next, { replace: true });
  };

  const hasFilters = Boolean(status || targetType || query);
  const filteredRows = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return rows;
    return rows.filter((row) =>
      [row.id, row.action, row.target_id, row.requested_by, row.reason ?? '']
        .join(' ')
        .toLowerCase()
        .includes(needle),
    );
  }, [query, rows]);
  const linkedFound = rows.some((row) => row.id === linkedRequestId);

  const replaceRequest = useCallback((updated: ApprovalRequest) => {
    setRows((prev) =>
      prev.map((row) => (row.id === updated.id ? updated : row)),
    );
    setSelected((prev) => (prev && prev.id === updated.id ? updated : prev));
  }, []);

  const submitDecision = async (kind: 'approve' | 'deny') => {
    if (!selected) return;
    setDecisionError('');
    try {
      if (kind === 'approve') {
        const values = await decisionForm.validateFields();
        setSubmitting('approve');
        const updated = await approveApprovalRequest(selected.id, {
          reason: values.reason.trim(),
          ttl_seconds: ttlMinutesToSeconds(values.ttl_minutes),
        });
        replaceRequest(updated);
        message.success(
          updated.status === 'pending'
            ? '已记录本次批准，仍需其他审批人确认'
            : '已批准并签发 grant',
        );
      } else {
        const values = await decisionForm.validateFields(['reason']);
        setSubmitting('deny');
        const updated = await denyApprovalRequest(selected.id, {
          reason: values.reason.trim(),
        });
        replaceRequest(updated);
        message.success('已拒绝该审批请求');
      }
      void loadMetrics();
    } catch (error) {
      if (isFormValidationError(error)) return;
      setDecisionError(apiErrorMessage(error, '审批操作失败，请重试'));
    } finally {
      setSubmitting(null);
    }
  };

  const openRevoke = (grant: ApprovalGrant) => {
    setRevokeTarget(grant);
    setRevokeError('');
    revokeForm.resetFields();
  };

  const closeRevoke = () => {
    if (revoking) return;
    setRevokeTarget(null);
    setRevokeError('');
  };

  const submitRevoke = async () => {
    if (!revokeTarget) return;
    setRevokeError('');
    try {
      const values = await revokeForm.validateFields();
      setRevoking(true);
      const updated = await revokeApprovalGrant(revokeTarget.id, {
        reason: values.reason.trim(),
      });
      setSelected((prev) =>
        prev
          ? {
              ...prev,
              grants: prev.grants?.map((grant) =>
                grant.id === updated.id ? updated : grant,
              ),
            }
          : prev,
      );
      setRevokeTarget(null);
      message.success('已撤销该 grant，后续分发不能依赖它');
      void loadMetrics();
      void loadList(false);
    } catch (error) {
      if (isFormValidationError(error)) return;
      setRevokeError(apiErrorMessage(error, '撤销 grant 失败，请重试'));
    } finally {
      setRevoking(false);
    }
  };

  const clearLinkedRequest = () => {
    autoOpened.current = null;
    setSearchParams({}, { replace: true });
  };

  const windowLabel = useMemo(() => {
    if (!metrics?.since) return '近 24 小时';
    const since = dayjs(metrics.since);
    if (!since.isValid()) return '统计窗口';
    if (Math.abs(dayjs().diff(since, 'hour')) >= 20) return '近 24 小时';
    return `${since.format('MM-DD HH:mm')} 起`;
  }, [metrics?.since]);

  const columns: ColumnsType<ApprovalRequest> = [
    {
      title: '请求 ID',
      key: 'id',
      width: 150,
      render: (_, record) => (
        <Tooltip title={record.id}>
          <span className={styles.mono}>{shortId(record.id, 12)}</span>
        </Tooltip>
      ),
    },
    {
      title: '动作',
      key: 'action',
      width: 150,
      render: (_, record) => (
        <div className={styles.cellStack}>
          <span>{actionLabelOf(record.action)}</span>
          {actionLabelOf(record.action) !== record.action ? (
            <span className={styles.subtle}>{record.action}</span>
          ) : null}
        </div>
      ),
    },
    {
      title: '目标',
      key: 'target',
      width: 180,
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
      title: '申请人',
      key: 'requested_by',
      width: 140,
      render: (_, record) => (
        <Tooltip title={record.requested_by}>
          <span className={styles.mono}>
            {shortId(record.requested_by, 12)}
          </span>
        </Tooltip>
      ),
    },
    {
      title: '所需审批',
      key: 'required_approvals',
      width: 100,
      align: 'right',
      render: (_, record) => (
        <span title={`需要 ${record.required_approvals} 位审批人`}>
          {record.required_approvals}
        </span>
      ),
    },
    {
      title: '状态',
      key: 'status',
      width: 120,
      render: (_, record) => {
        const display = effectiveApprovalStatus(record.status, record.expires_at);
        const meta = approvalStatusMeta[display] ?? {
          label: display,
          tone: 'default' as const,
        };
        return <StatusTag status={meta.tone} label={meta.label} />;
      },
    },
    {
      title: '过期时间',
      key: 'expires_at',
      width: 140,
      render: (_, record) => <RelativeTime value={record.expires_at} />,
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
          aria-label={`查看审批请求 ${record.id} 的详情`}
          onClick={(event) => {
            event.stopPropagation();
            setSelected(record);
          }}
        >
          详情
        </Button>
      ),
    },
  ];

  const emptyText = (
    <EmptyState
      description={hasFilters ? '没有匹配的审批请求' : '暂无审批请求'}
      action={
        hasFilters ? (
          <Button size="small" onClick={clearFilters}>
            清除筛选
          </Button>
        ) : undefined
      }
    />
  );

  const selectedStatus = selected
    ? effectiveApprovalStatus(selected.status, selected.expires_at)
    : '';
  const selectedMeta = selected
    ? (approvalStatusMeta[selectedStatus] ?? {
        label: selectedStatus,
        tone: 'default' as const,
      })
    : null;
  const isSelfRequest = Boolean(
    selected && currentUserId && selected.requested_by === currentUserId,
  );
  const alreadyApproved = Boolean(
    selected?.decided_by?.some((id) => id === currentUserId),
  );
  const selectedGrants = selected?.grants ?? [];

  const decisionPanel = (() => {
    if (!selected) return null;
    if (selectedStatus !== 'pending') {
      return (
        <Typography.Text type="secondary" style={{ display: 'block' }}>
          该请求已处理（{selectedMeta?.label ?? selectedStatus}
          ），不能再次审批；如 grant 未消费，可在下方撤销。
        </Typography.Text>
      );
    }
    if (!canGrant) {
      return (
        <Typography.Text type="secondary" style={{ display: 'block' }}>
          当前账号缺少 approvals:grant，无法审批该请求。
        </Typography.Text>
      );
    }
    if (isSelfRequest) {
      return (
        <Alert
          type="warning"
          showIcon
          title="不能审批自己发起的请求"
          description="该请求的申请人是当前账号；请由其他审批人处理。Backend 会拒绝自审批。"
        />
      );
    }
    return (
      <div className={styles.decisionPanel}>
        {alreadyApproved ? (
          <Typography.Text
            type="warning"
            style={{ display: 'block', marginBottom: 12 }}
          >
            你已批准过该请求，仍需其他审批人完成剩余审批；你仍可以拒绝。
          </Typography.Text>
        ) : null}
        <Form<DecisionFormValues>
          form={decisionForm}
          layout="vertical"
          initialValues={{ ttl_minutes: 15 }}
          requiredMark
        >
          <Form.Item
            name="reason"
            label="审批理由"
            rules={[
              { required: true, whitespace: true, message: '请填写审批理由' },
              { max: 2000, message: '理由不能超过 2000 字符' },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={2000}
              showCount
              placeholder="说明批准或拒绝的依据；理由会进入审计记录"
            />
          </Form.Item>
          {alreadyApproved ? null : (
            <Form.Item
              name="ttl_minutes"
              label="Grant 有效期"
              extra="1–15 分钟，默认 15 分钟；grant 单次使用，过期后需重新审批"
              rules={[{ required: true, message: '请填写 grant 有效期' }]}
            >
              <InputNumber
                min={1}
                max={15}
                precision={0}
                suffix="分钟"
                style={{ width: '100%' }}
                aria-label="Grant 有效期（分钟）"
              />
            </Form.Item>
          )}
        </Form>
        {decisionError ? (
          <Alert
            type="error"
            showIcon
            title="操作失败"
            description={decisionError}
          />
        ) : null}
        <Flex gap={8} wrap>
          {alreadyApproved ? null : (
            <Button
              type="primary"
              loading={submitting === 'approve'}
              disabled={submitting === 'deny'}
              onClick={() => void submitDecision('approve')}
            >
              批准
            </Button>
          )}
          <Button
            danger
            loading={submitting === 'deny'}
            disabled={submitting === 'approve'}
            onClick={() => void submitDecision('deny')}
          >
            拒绝
          </Button>
        </Flex>
      </div>
    );
  })();

  return (
    <SecurityPage
      icon={<AuditOutlined />}
      title="审批中心"
      subtitle="高风险动作的审批收件箱：确认请求绑定、grant 有效期与审批延迟"
      meta={
        <span>
          <ClockCircleOutlined /> 更新于{' '}
          {updatedAt ? updatedAt.format('HH:mm:ss') : '—'}
        </span>
      }
      actions={
        <Button
          icon={<ReloadOutlined />}
          loading={loading || metricsLoading}
          onClick={refreshAll}
        >
          刷新
        </Button>
      }
    >
      <StatStrip
        loading={metricsLoading}
        error={metricsError || undefined}
        items={[
          {
            key: 'pending',
            label: '待审批请求',
            value: metrics ? metrics.pending : '—',
            unit: '条',
            note: `统计窗口：${windowLabel}`,
          },
          {
            key: 'oldest',
            label: '最老待审批时长',
            value: formatDurationSeconds(metrics?.oldest_pending_age_seconds),
            note: metrics?.pending
              ? '最老未过期请求距今'
              : '当前没有待审批请求',
          },
          {
            key: 'p50',
            label: '审批延迟 p50',
            value: formatDurationSeconds(metrics?.latency_p50_seconds),
            note: `样本 ${metrics?.latency_samples ?? '—'} · created → decided`,
          },
          {
            key: 'p95',
            label: '审批延迟 p95',
            value: formatDurationSeconds(metrics?.latency_p95_seconds),
            note: `样本 ${metrics?.latency_samples ?? '—'} · 长尾需关注`,
          },
          {
            key: 'denied',
            label: '拒绝比例',
            value: formatRatioPercent(metrics?.denied_ratio),
            note: metrics
              ? `${metrics.denied} 拒绝 / ${metrics.decided} 已决定`
              : '暂无已决定请求',
          },
        ]}
      />

      {metricsError ? (
        <Alert
          type="warning"
          showIcon
          title="审批指标不可用"
          description={metricsError}
          action={
            <Button size="small" onClick={() => void loadMetrics()}>
              重试
            </Button>
          }
        />
      ) : null}

      {linkedRequestId ? (
        <Alert
          type={linkedFound ? 'info' : 'warning'}
          showIcon
          title="来自响应动作的审批请求"
          description={
            linkedFound
              ? `已定位请求 ${linkedRequestId} 并打开详情。`
              : nextCursor
                ? `当前已加载的审批请求中没有 ${linkedRequestId}；可继续加载更早记录，或该请求已被清理。`
                : `当前审批请求中没有 ${linkedRequestId}；可能已被清理或超出当前账号可见范围。`
          }
          action={
            <Button size="small" onClick={clearLinkedRequest}>
              清除定位
            </Button>
          }
        />
      ) : null}

      {listError ? (
        <Alert
          type="error"
          showIcon
          title="审批请求加载失败"
          description={listError}
          action={
            <Button size="small" onClick={() => void loadList(false)}>
              重试
            </Button>
          }
        />
      ) : null}

      <SectionCard
        title="审批请求"
        subtitle="列表不加载 grants；批准/拒绝响应会带回 grant 详情"
        extra={
          <Flex gap={8} wrap>
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder="搜索本页请求"
              aria-label="搜索本页审批请求"
              style={{ width: 190 }}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
            <Select
              allowClear
              placeholder="全部状态"
              aria-label="按审批状态筛选"
              style={{ width: 130 }}
              value={status}
              onChange={(value) => updateFilter('status', value)}
              options={approvalStatusOptions}
            />
            <Select
              allowClear
              placeholder="全部目标类型"
              aria-label="按目标类型筛选"
              style={{ width: 150 }}
              value={targetType}
              onChange={(value) => updateFilter('target_type', value)}
              options={targetTypeOptions}
            />
            {hasFilters ? (
              <Button type="link" onClick={clearFilters}>
                清除筛选
              </Button>
            ) : null}
          </Flex>
        }
      >
        <Table<ApprovalRequest>
          rowKey="id"
          size="small"
          columns={columns}
          dataSource={filteredRows}
          loading={loading}
          pagination={false}
          locale={{ emptyText }}
          scroll={{ x: 1056 }}
          onRow={(record) => ({
            onClick: () => setSelected(record),
            style: { cursor: 'pointer' },
          })}
        />
        <Flex justify="space-between" align="center" gap={12} wrap>
          <span className={styles.subtle}>
            已加载 {rows.length} 条
            {nextCursor ? '，还有更早的审批请求' : '，已到最早记录'}
          </span>
          {nextCursor ? (
            <Button loading={loadingMore} onClick={() => void loadList(true)}>
              加载更早记录
            </Button>
          ) : null}
        </Flex>
      </SectionCard>

      <Drawer
        open={Boolean(selected)}
        onClose={() => setSelected(null)}
        title="审批请求详情"
        size="min(680px, 100vw)"
        destroyOnHidden
        forceRender
        extra={
          selectedMeta ? (
            <StatusTag status={selectedMeta.tone} label={selectedMeta.label} />
          ) : null
        }
      >
        {selected ? (
          <div className={styles.drawerBody}>
            <Descriptions
              bordered
              size="small"
              column={1}
              items={[
                {
                  key: 'action',
                  label: '动作',
                  children: (
                    <span>
                      {actionLabelOf(selected.action)}
                      {actionLabelOf(selected.action) !== selected.action ? (
                        <span className={styles.subtle}>
                          {' '}
                          {selected.action}
                        </span>
                      ) : null}
                    </span>
                  ),
                },
                {
                  key: 'target',
                  label: '目标',
                  children: (
                    <div className={styles.cellStack}>
                      <span>
                        {targetTypeLabel[selected.target_type] ??
                          selected.target_type}
                      </span>
                      <Tooltip title={selected.target_id}>
                        <span className={styles.mono}>
                          {selected.target_id}
                        </span>
                      </Tooltip>
                    </div>
                  ),
                },
                {
                  key: 'requested_by',
                  label: '申请人',
                  children: (
                    <div className={styles.cellStack}>
                      <Tooltip title={selected.requested_by}>
                        <span className={styles.mono}>
                          {selected.requested_by}
                        </span>
                      </Tooltip>
                      {selected.tool_context ? (
                        <span className={styles.subtle}>
                          {selected.tool_context.principal_type ?? 'principal'}{' '}
                          · {selected.tool_context.tool ?? '未知工具'} ·{' '}
                          {selected.tool_context.action ?? '未知动作'}
                        </span>
                      ) : null}
                    </div>
                  ),
                },
                {
                  key: 'reason',
                  label: '申请原因',
                  children: selected.reason || '—',
                },
                {
                  key: 'approvals',
                  label: '所需审批',
                  children: (
                    <span>
                      {selected.required_approvals} 位
                      {selected.approver_role
                        ? ` · 角色 ${selected.approver_role}`
                        : ' · 未限定角色'}
                    </span>
                  ),
                },
                {
                  key: 'decided_by',
                  label: '审批人',
                  children: selected.decided_by?.length
                    ? selected.decided_by.join(', ')
                    : '—',
                },
                {
                  key: 'params_hash',
                  label: 'Params hash',
                  children: (
                    <HashValue
                      value={selected.params_hash}
                      className={styles.mono}
                    />
                  ),
                },
                {
                  key: 'intent_hash',
                  label: 'Intent hash',
                  children: (
                    <HashValue
                      value={selected.intent_hash}
                      className={styles.mono}
                    />
                  ),
                },
                {
                  key: 'created_at',
                  label: '创建时间',
                  children: formatAbsoluteTime(selected.created_at),
                },
                {
                  key: 'expires_at',
                  label: '过期时间',
                  children: (
                    <span>
                      {formatAbsoluteTime(selected.expires_at)}
                      <span className={styles.subtle}>
                        {' '}
                        ({formatRelativeTime(selected.expires_at)})
                      </span>
                    </span>
                  ),
                },
                {
                  key: 'decided_at',
                  label: '决定时间',
                  children: formatAbsoluteTime(selected.decided_at),
                },
                {
                  key: 'related_actions',
                  label: '关联响应动作',
                  children: (
                    <Link
                      to={`/runtime/actions?approval_request_id=${encodeURIComponent(selected.id)}`}
                    >
                      按该审批请求筛选响应动作
                    </Link>
                  ),
                },
              ]}
            />

            <section aria-labelledby="approval-grants-heading">
              <h3
                id="approval-grants-heading"
                className={styles.sectionHeading}
              >
                审批 Grant
              </h3>
              {selectedGrants.length ? (
                <div className={styles.grantList}>
                  {selectedGrants.map((grant) => {
                    const state = grantState(grant);
                    return (
                      <div key={grant.id} className={styles.grantCard}>
                        <div className={styles.grantHead}>
                          <Tooltip title={grant.id}>
                            <span className={styles.mono}>
                              {shortId(grant.id, 18)}
                            </span>
                          </Tooltip>
                          <StatusTag status={state.tone} label={state.label} />
                        </div>
                        <Descriptions
                          size="small"
                          column={1}
                          items={[
                            {
                              key: 'approved_by',
                              label: '审批人',
                              children: grant.approved_by || '—',
                            },
                            {
                              key: 'granted_at',
                              label: '授予时间',
                              children: formatAbsoluteTime(grant.granted_at),
                            },
                            {
                              key: 'expires_at',
                              label: '过期时间',
                              children: (
                                <span>
                                  {formatAbsoluteTime(grant.expires_at)}
                                  <span className={styles.subtle}>
                                    {' '}
                                    ({formatRelativeTime(grant.expires_at)})
                                  </span>
                                </span>
                              ),
                            },
                            {
                              key: 'consumed_at',
                              label: '消费时间',
                              children: grant.consumed_at
                                ? formatAbsoluteTime(grant.consumed_at)
                                : '—',
                            },
                            {
                              key: 'revoked_at',
                              label: '撤销时间',
                              children: grant.revoked_at
                                ? formatAbsoluteTime(grant.revoked_at)
                                : '—',
                            },
                          ]}
                        />
                        {grant.revoke_reason ? (
                          <span className={styles.subtle}>
                            撤销原因：{grant.revoke_reason}
                          </span>
                        ) : null}
                        {canRevoke && isGrantRevocable(grant) ? (
                          <Flex justify="flex-end">
                            <Button
                              danger
                              size="small"
                              aria-label={`撤销 grant ${grant.id}`}
                              onClick={() => openRevoke(grant)}
                            >
                              撤销 Grant
                            </Button>
                          </Flex>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              ) : (
                <EmptyState description="暂无 grant。列表接口不加载 grant；批准后会签发，拒绝不会产生 grant。" />
              )}
            </section>

            <section aria-labelledby="approval-decision-heading">
              <h3
                id="approval-decision-heading"
                className={styles.sectionHeading}
                style={{ marginBottom: 10 }}
              >
                审批决定
              </h3>
              {decisionPanel}
            </section>
          </div>
        ) : (
          // Drawer 关闭时也保持 decisionForm 与真实 Form 元素连接，
          // 避免 antd useForm 未连接 Form 的运行时告警。
          <Form form={decisionForm} />
        )}
      </Drawer>

      <Modal
        open={Boolean(revokeTarget)}
        title="撤销审批 Grant"
        okText="撤销"
        cancelText="取消"
        okButtonProps={{ danger: true }}
        confirmLoading={revoking}
        onOk={() => void submitRevoke()}
        onCancel={closeRevoke}
        forceRender
      >
        <Typography.Paragraph type="secondary">
          撤销只阻止后续依赖该 grant
          的分发；已经下发的命令仍保留在审计账本中，不会被撤回。
        </Typography.Paragraph>
        <Form<RevokeFormValues> form={revokeForm} layout="vertical">
          <Form.Item
            name="reason"
            label="撤销原因"
            rules={[
              { required: true, whitespace: true, message: '请填写撤销原因' },
              { max: 2000, message: '原因不能超过 2000 字符' },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={2000}
              showCount
              placeholder="说明撤销 grant 的原因；会写入审计记录"
            />
          </Form.Item>
        </Form>
        {revokeError ? (
          <Alert
            type="error"
            showIcon
            title="撤销失败"
            description={revokeError}
          />
        ) : null}
      </Modal>
    </SecurityPage>
  );
}
