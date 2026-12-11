import {
  AlertOutlined,
  ClockCircleOutlined,
  CloseCircleFilled,
  ExclamationCircleFilled,
  InfoCircleFilled,
  InfoCircleOutlined,
  ReloadOutlined,
  SafetyOutlined,
  WarningFilled,
} from '@ant-design/icons';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { getIntl, useIntl, useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Flex,
  Row,
  Space,
  Statistic,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { SecurityPage } from '@/components/SecurityPage';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import { listEndpoints } from '@/services/ant-design-pro/api';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import AlertDetailDrawer from './detail-drawer';
import RuntimeDetectionFindingsView from './findings-view';
import { JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  alertProductLabels,
  executionReviewMeta,
  formatAlertTime,
  formatAlertTimeShort,
  isMaliciousJudgment,
  policyModeMeta,
  scopeValue,
  severityMeta,
  statusMeta,
  triageStatusOptions,
} from './model';
import './style.less';

const PAGE_SIZE = 20;
const SCROLL_STORAGE_PREFIX = 'axivow.runtime.alerts.scroll';

function severityOptions() {
  return [
    {
      value: 'critical',
      label: getIntl().formatMessage({
        id: 'pages.runtime.alerts.severity.critical',
        defaultMessage: '严重',
      }),
    },
    {
      value: 'high',
      label: getIntl().formatMessage({
        id: 'pages.runtime.alerts.severity.high',
        defaultMessage: '高危',
      }),
    },
    {
      value: 'medium',
      label: getIntl().formatMessage({
        id: 'pages.runtime.alerts.severity.medium',
        defaultMessage: '中危',
      }),
    },
    {
      value: 'low',
      label: getIntl().formatMessage({
        id: 'pages.runtime.alerts.severity.low',
        defaultMessage: '低危',
      }),
    },
    {
      value: 'info',
      label: getIntl().formatMessage({
        id: 'pages.runtime.alerts.severity.info',
        defaultMessage: '提示',
      }),
    },
  ];
}

/** 严重度同时用图标与文字表达，不能只靠颜色区分。 */
const severityIcons: Record<string, ReactNode> = {
  critical: <CloseCircleFilled />,
  high: <ExclamationCircleFilled />,
  medium: <WarningFilled />,
  low: <InfoCircleFilled />,
  info: <InfoCircleFilled />,
};

function severityIcon(severity?: string): ReactNode {
  return severity ? (
    (severityIcons[severity] ?? <InfoCircleFilled />)
  ) : (
    <CloseCircleFilled />
  );
}

type QuickFilter = 'open' | 'malicious' | 'execution_pending';

const QUICK_FILTERS: Array<{
  value: QuickFilter;
  labelKey: string;
  label: string;
}> = [
  {
    value: 'open',
    labelKey: 'pages.runtime.alerts.quick.open',
    label: '待处理',
  },
  {
    value: 'malicious',
    labelKey: 'pages.runtime.alerts.quick.malicious',
    label: 'AI 判定恶意',
  },
  {
    value: 'execution_pending',
    labelKey: 'pages.runtime.alerts.quick.executionPending',
    label: '执行结果待核查',
  },
];

type SearchValues = {
  q?: string;
  hit_time?: unknown;
  endpoint_id?: string;
  agent?: string;
  status?: string;
  severity?: string;
};

function parseQuick(value: string | null): QuickFilter[] {
  const valid = new Set(QUICK_FILTERS.map((item) => item.value));
  return (value ?? '')
    .split(',')
    .map((item) => item.trim())
    .filter((item): item is QuickFilter => valid.has(item as QuickFilter));
}

function parseRange(params: URLSearchParams): [Dayjs, Dayjs] | null {
  const from = params.get('from');
  const to = params.get('to');
  if (!from || !to) return null;
  const start = dayjs(from);
  const end = dayjs(to);
  return start.isValid() && end.isValid() ? [start, end] : null;
}

/** ProTable 的 dateTimeRange 可能返回字符串或 Dayjs；非法值保持未筛选。 */
function toRange(value: unknown): [Dayjs, Dayjs] | null {
  if (!Array.isArray(value) || value.length < 2) return null;
  const start = dayjs(value[0] as string | Dayjs);
  const end = dayjs(value[1] as string | Dayjs);
  return start.isValid() && end.isValid() ? [start, end] : null;
}

function valueEnumOf(options: Array<{ value: string; label: string }>) {
  return Object.fromEntries(
    options.map((option) => [option.value, { text: option.label }]),
  );
}

/**
 * 运行时告警队列：先让人看出「AI 怎么判、策略怎么定、工具结果是否已核查」，
 * 再沿详情中的证据链完成调查。列表不读取会话 trace，因此执行结果只表达
 * "待核查"，不把未读取展示成未执行。
 */
export default function RuntimeAlertsPage() {
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canTriage = permissions.includes('runtime:triage');
  const canRunJudgment = permissions.includes('runtime:judgment_run');
  const canReadJudgment = permissions.includes('runtime:judgment_read');
  const [searchParams, setSearchParams] = useSearchParams();
  const view = searchParams.get('view') === 'findings' ? 'findings' : 'alerts';
  const [findingsRefreshKey, setFindingsRefreshKey] = useState(0);
  const actionRef = useRef<ActionType>(undefined);

  const [items, setItems] = useState<RuntimeAlert[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(() => {
    const value = Number(searchParams.get('page'));
    return Number.isInteger(value) && value > 0 ? value : 1;
  });
  const [pageSize, setPageSize] = useState(() => {
    const value = Number(searchParams.get('page_size'));
    return Number.isInteger(value) && value > 0 ? value : PAGE_SIZE;
  });
  const [status, setStatus] = useState<string | undefined>(
    () => searchParams.get('status') ?? undefined,
  );
  const [severity, setSeverity] = useState<string | undefined>(
    () => searchParams.get('severity') ?? undefined,
  );
  const [endpointId, setEndpointId] = useState<string | undefined>(
    () => searchParams.get('endpoint_id') ?? undefined,
  );
  const [sessionId, setSessionId] = useState<string | undefined>(
    () => searchParams.get('session_id') ?? undefined,
  );
  const [agent, setAgent] = useState<string | undefined>(
    () => searchParams.get('agent') ?? undefined,
  );
  const [range, setRange] = useState<[Dayjs, Dayjs] | null>(() =>
    parseRange(searchParams),
  );
  const [quick, setQuick] = useState<QuickFilter[]>(() =>
    parseQuick(searchParams.get('quick')),
  );
  const [q, setQ] = useState<string | undefined>(
    () => searchParams.get('q') ?? undefined,
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<RuntimeAlert | null>(null);
  const [endpointNames, setEndpointNames] = useState<
    ReadonlyMap<string, string>
  >(new Map());
  const requestId = useRef(0);

  const syncQuery = useCallback(
    (patch: Record<string, string | number | undefined>) => {
      const next = new URLSearchParams(searchParams);
      for (const [key, value] of Object.entries(patch)) {
        if (value === undefined || value === '') next.delete(key);
        else next.set(key, String(value));
      }
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const load = useCallback(async () => {
    const id = ++requestId.current;
    setLoading(true);
    try {
      const data = await listRuntimeAlerts({
        status,
        severity,
        endpoint_id: endpointId,
        session_id: sessionId,
        q,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      });
      if (id !== requestId.current) return;
      setItems(data.items ?? []);
      setTotal(data.total ?? 0);
      setError('');
    } catch (err) {
      if (id !== requestId.current) return;
      setError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.runtime.alerts.listLoadFailed',
              defaultMessage: '告警列表加载失败',
            }),
      );
    } finally {
      if (id === requestId.current) setLoading(false);
    }
  }, [intl, status, severity, endpointId, sessionId, q, page, pageSize]);

  // 端点主机名只用于可读映射；加载失败保持空映射，列回退原始 ID。
  const loadEndpoints = useCallback(async () => {
    try {
      const endpoints = await listEndpoints();
      setEndpointNames(
        new Map(
          (endpoints.items ?? []).map((endpoint) => [
            endpoint.id,
            endpoint.hostname,
          ]),
        ),
      );
    } catch {
      // 端点映射失败不影响告警本身；列回退展示 endpoint_id。
    }
  }, []);

  useEffect(() => {
    if (view === 'alerts') void load();
  }, [load, view]);

  useEffect(() => {
    void loadEndpoints();
  }, [loadEndpoints]);

  const refresh = () => {
    void load();
    void loadEndpoints();
  };

  /** 告警与检测结论共用页面头部，切换时清空不再适用的抽屉语义。 */
  const changeView = (next: string) => {
    if (next === 'findings') {
      setSelected(null);
      syncQuery({ view: 'findings', alert: undefined });
      return;
    }
    syncQuery({ view: undefined });
  };

  const refreshActiveView = () => {
    if (view === 'findings') {
      setFindingsRefreshKey((value) => value + 1);
      return;
    }
    refresh();
  };

  const resetLocalFilters = () => {
    setStatus(undefined);
    setSeverity(undefined);
    setEndpointId(undefined);
    setSessionId(undefined);
    setAgent(undefined);
    setRange(null);
    setQuick([]);
    setQ(undefined);
    setPage(1);
    syncQuery({
      status: undefined,
      severity: undefined,
      endpoint_id: undefined,
      session_id: undefined,
      agent: undefined,
      from: undefined,
      to: undefined,
      quick: undefined,
      q: undefined,
      page: undefined,
    });
  };

  /** ProTable 查询表单提交：服务端字段与仅本页字段一起写回 URL。 */
  const applySearch = (values: SearchValues) => {
    const nextQ = values.q?.trim() || undefined;
    const nextRange = toRange(values.hit_time);
    const nextEndpoint = values.endpoint_id || undefined;
    const nextAgent = values.agent || undefined;
    const nextStatus = values.status || undefined;
    const nextSeverity = values.severity || undefined;
    setQ(nextQ);
    setRange(nextRange);
    setEndpointId(nextEndpoint);
    setAgent(nextAgent);
    setStatus(nextStatus);
    setSeverity(nextSeverity);
    setPage(1);
    syncQuery({
      q: nextQ,
      from: nextRange?.[0].toISOString(),
      to: nextRange?.[1].toISOString(),
      endpoint_id: nextEndpoint,
      agent: nextAgent,
      status: nextStatus,
      severity: nextSeverity,
      page: undefined,
    });
  };

  const toggleQuick = (value: QuickFilter) => {
    const next = quick.includes(value)
      ? quick.filter((item) => item !== value)
      : [...quick, value];
    setQuick(next);
    syncQuery({ quick: next.length ? next.join(',') : undefined });
  };

  const clearSession = () => {
    setSessionId(undefined);
    setPage(1);
    syncQuery({ session_id: undefined, page: undefined });
  };

  const scrollKey = useMemo(
    () =>
      [
        SCROLL_STORAGE_PREFIX,
        status ?? '',
        severity ?? '',
        endpointId ?? '',
        sessionId ?? '',
        q ?? '',
        page,
        pageSize,
      ].join('|'),
    [status, severity, endpointId, sessionId, q, page, pageSize],
  );

  useEffect(() => {
    if (loading) return;
    const stored = sessionStorage.getItem(scrollKey);
    if (!stored) return;
    const top = Number(stored);
    if (Number.isFinite(top)) {
      requestAnimationFrame(() => window.scrollTo({ top, behavior: 'auto' }));
    }
  }, [loading, scrollKey]);

  const openAlert = (record: RuntimeAlert) => {
    sessionStorage.setItem(scrollKey, String(window.scrollY));
    setSelected(record);
    syncQuery({ alert: record.alert_id });
  };

  const closeAlert = () => {
    setSelected(null);
    syncQuery({ alert: undefined });
    const stored = sessionStorage.getItem(scrollKey);
    const top = stored ? Number(stored) : Number.NaN;
    if (Number.isFinite(top)) {
      requestAnimationFrame(() => window.scrollTo({ top, behavior: 'auto' }));
    }
  };

  // 刷新后按 URL 中的 alert 参数恢复详情；找不到时保持列表，不伪造详情。
  const alertParam = searchParams.get('alert');
  useEffect(() => {
    if (!alertParam) return;
    if (selected?.alert_id === alertParam) return;
    const match = items.find((item) => item.alert_id === alertParam);
    if (match) setSelected(match);
  }, [alertParam, items, selected]);

  const endpointOptions = useMemo(
    () =>
      [...endpointNames.entries()]
        .map(([value, label]) => ({ value, label }))
        .sort((left, right) => left.label.localeCompare(right.label)),
    [endpointNames],
  );

  const agentOptions = useMemo(() => {
    const values = new Set<string>(Object.keys(alertProductLabels));
    for (const item of items) {
      const value = scopeValue(item.scope, 'agent_product');
      if (value) values.add(value);
    }
    return [...values]
      .sort()
      .map((value) => ({ value, label: agentProductLabel(value) }));
  }, [items]);

  const visibleItems = useMemo(() => {
    return items.filter((item) => {
      if (agent) {
        if (scopeValue(item.scope, 'agent_product') !== agent) return false;
      }
      if (range) {
        const hitAt = dayjs(item.last_seen);
        if (
          !hitAt.isValid() ||
          hitAt.isBefore(range[0]) ||
          hitAt.isAfter(range[1])
        ) {
          return false;
        }
      }
      for (const filter of quick) {
        if (filter === 'open' && item.status !== 'open') return false;
        if (filter === 'malicious' && !isMaliciousJudgment(item.judgment)) {
          return false;
        }
        if (
          filter === 'execution_pending' &&
          !executionReviewMeta(item).reviewable
        ) {
          return false;
        }
      }
      return true;
    });
  }, [items, agent, range, quick]);

  const pageFiltered =
    visibleItems.length !== items.length ||
    Boolean(agent) ||
    Boolean(range) ||
    quick.length > 0;

  const stats = useMemo(
    () => ({
      open: visibleItems.filter((item) => item.status === 'open').length,
      malicious: visibleItems.filter((item) =>
        isMaliciousJudgment(item.judgment),
      ).length,
      pending: visibleItems.filter(
        (item) => executionReviewMeta(item).reviewable,
      ).length,
    }),
    [visibleItems],
  );

  const handleUpdated = (updated: RuntimeAlert) => {
    setSelected(updated);
    setItems((prev) =>
      prev.map((item) => (item.alert_id === updated.alert_id ? updated : item)),
    );
  };

  const statItems = [
    {
      key: 'total',
      label: intl.formatMessage({
        id: 'pages.runtime.alerts.stats.total',
        defaultMessage: '当前查询 · 告警总数',
      }),
      value: total,
      note: intl.formatMessage({
        id: 'pages.runtime.alerts.stats.totalNote',
        defaultMessage: '按终端、状态、严重度和关键词的服务端查询范围',
      }),
    },
    {
      key: 'open',
      label: intl.formatMessage({
        id: 'pages.runtime.alerts.stats.open',
        defaultMessage: '本页 · 待处理',
      }),
      value: stats.open,
      note: intl.formatMessage(
        {
          id: 'pages.runtime.alerts.stats.openNote',
          defaultMessage: '仅统计本页 {count} 条',
        },
        { count: items.length },
      ),
    },
    {
      key: 'malicious',
      label: intl.formatMessage({
        id: 'pages.runtime.alerts.stats.malicious',
        defaultMessage: '本页 · AI 判定恶意',
      }),
      value: canReadJudgment ? stats.malicious : '—',
      note: canReadJudgment
        ? intl.formatMessage({
            id: 'pages.runtime.alerts.stats.maliciousNote',
            defaultMessage: '仅统计本页最新研判',
          })
        : intl.formatMessage({
            id: 'pages.runtime.alerts.stats.missingJudgmentPermission',
            defaultMessage: '缺少 runtime:judgment_read',
          }),
    },
    {
      key: 'pending',
      label: intl.formatMessage({
        id: 'pages.runtime.alerts.stats.pending',
        defaultMessage: '本页 · 执行结果待核查',
      }),
      value: stats.pending,
      note: intl.formatMessage({
        id: 'pages.runtime.alerts.stats.pendingNote',
        defaultMessage: '未读取工具返回，不代表未执行',
      }),
    },
  ];

  const searchColumns: ProColumns<RuntimeAlert>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.search.keyword',
        defaultMessage: '关键词',
      }),
      dataIndex: 'q',
      key: 'q',
      hideInTable: true,
      fieldProps: {
        placeholder: intl.formatMessage({
          id: 'pages.runtime.alerts.search.keywordPlaceholder',
          defaultMessage: '搜索告警标题或 ID',
        }),
        allowClear: true,
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.search.hitTime',
        defaultMessage: '命中时间（本页）',
      }),
      dataIndex: 'hit_time',
      key: 'hit_time',
      valueType: 'dateTimeRange',
      hideInTable: true,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.search.endpoint',
        defaultMessage: '终端',
      }),
      dataIndex: 'endpoint_id',
      key: 'endpoint_id',
      valueType: 'select',
      hideInTable: true,
      valueEnum: valueEnumOf(endpointOptions),
      fieldProps: {
        allowClear: true,
        placeholder: intl.formatMessage({
          id: 'pages.runtime.alerts.search.allEndpoints',
          defaultMessage: '全部终端',
        }),
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.search.agent',
        defaultMessage: 'Agent（本页）',
      }),
      dataIndex: 'agent',
      key: 'agent',
      valueType: 'select',
      hideInTable: true,
      valueEnum: valueEnumOf(agentOptions),
      fieldProps: {
        allowClear: true,
        placeholder: intl.formatMessage({
          id: 'pages.runtime.alerts.search.allAgents',
          defaultMessage: '全部 Agent',
        }),
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.search.triageStatus',
        defaultMessage: '处置状态',
      }),
      dataIndex: 'status',
      key: 'status',
      valueType: 'select',
      hideInTable: true,
      valueEnum: valueEnumOf(triageStatusOptions()),
      fieldProps: {
        allowClear: true,
        placeholder: intl.formatMessage({
          id: 'pages.runtime.alerts.search.allTriageStatuses',
          defaultMessage: '全部处置状态',
        }),
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.search.rawSeverity',
        defaultMessage: '原始等级',
      }),
      dataIndex: 'severity',
      key: 'severity',
      valueType: 'select',
      hideInTable: true,
      valueEnum: valueEnumOf(severityOptions()),
      fieldProps: {
        allowClear: true,
        placeholder: intl.formatMessage({
          id: 'pages.runtime.alerts.search.allSeverities',
          defaultMessage: '全部原始等级',
        }),
      },
    },
  ];

  const severityColumn: ProColumns<RuntimeAlert> = {
    title: intl.formatMessage({
      id: 'pages.runtime.alerts.column.alert',
      defaultMessage: '告警',
    }),
    key: 'alert',
    width: 340,
    search: false,
    render: (_, record) => {
      const detection = record.detection;
      const title =
        detection?.display_title ||
        detection?.basis_title ||
        intl.formatMessage({
          id: 'pages.runtime.alerts.unnamedAlert',
          defaultMessage: '未命名告警',
        });
      const source = [detection?.source_label, detection?.category_label]
        .filter(Boolean)
        .join(' · ');
      const severity = severityMeta(record.severity);
      const shadow =
        detection?.shadow === true || record.judgment?.shadow === true;
      return (
        <Flex vertical gap={2} style={{ minWidth: 0 }}>
          <Space size={4} wrap>
            <Button
              type="link"
              size="small"
              style={{ padding: 0, height: 'auto', fontSize: 13 }}
              onClick={(event) => {
                event.stopPropagation();
                openAlert(record);
              }}
            >
              {title}
            </Button>
            {shadow ? (
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.runtime.alerts.shadowTooltip',
                  defaultMessage:
                    '影子告警：只记录判定，不改变告警、阻断或执行结果。',
                })}
              >
                <Tag color="purple" style={{ marginInlineEnd: 0 }}>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.shadow',
                    defaultMessage: '影子',
                  })}
                </Tag>
              </Tooltip>
            ) : null}
          </Space>
          <Space size={4} wrap>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {source ||
                intl.formatMessage({
                  id: 'pages.runtime.alerts.sourceNotReported',
                  defaultMessage: '检测来源未上报',
                })}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.runtime.alerts.rawSeverity',
                defaultMessage: '原始等级',
              })}
            </Typography.Text>
            <Tag
              color={severity.color}
              icon={severityIcon(record.severity)}
              style={{ marginInlineEnd: 0 }}
            >
              {severity.label}
            </Tag>
          </Space>
        </Flex>
      );
    },
  };

  const judgmentColumn: ProColumns<RuntimeAlert> = {
    title: intl.formatMessage({
      id: 'pages.runtime.alerts.column.judgment',
      defaultMessage: 'AI 研判',
    }),
    key: 'judgment',
    width: 200,
    search: false,
    render: (_, record) => {
      const judgment = record.judgment;
      if (!judgment) {
        return (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.notJudged',
              defaultMessage: '未研判',
            })}
          </Typography.Text>
        );
      }
      return (
        <Flex vertical gap={2} align="flex-start">
          {/* stretch 会把 Tooltip 触发元素拉伸到整格宽，弹层锚点随之偏移 */}
          <JudgmentTag
            judgment={judgment}
            compact
            showFlags={false}
            showShadow={false}
          />
          {judgment.stale ? (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.staleJudgmentTooltip',
                  defaultMessage:
                    '最新研判 {judgedAt} 早于最近命中 {lastSeen}；结论可能已过期。',
                },
                {
                  judgedAt: formatAlertTime(judgment.created_at),
                  lastSeen: formatAlertTime(record.last_seen),
                },
              )}
            >
              <Tag color="gold" icon={<ClockCircleOutlined />}>
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.latestHitPendingJudgment',
                  defaultMessage: '最新命中待研判',
                })}
              </Tag>
            </Tooltip>
          ) : null}
        </Flex>
      );
    },
  };

  const columns: ProColumns<RuntimeAlert>[] = [
    ...searchColumns,
    severityColumn,
    ...(canReadJudgment ? [judgmentColumn] : []),
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.column.policy',
        defaultMessage: '策略与执行',
      }),
      key: 'policy',
      width: 230,
      search: false,
      render: (_, record) => {
        const policy = policyModeMeta(record);
        const execution = executionReviewMeta(record);
        return (
          <Flex vertical gap={2} align="flex-start">
            {/* stretch 会把 Tooltip 触发元素拉伸到整格宽，弹层锚点随之偏移 */}
            <Typography.Text
              type={
                policy.tone === 'success'
                  ? 'success'
                  : policy.tone === 'warning'
                    ? 'warning'
                    : 'secondary'
              }
            >
              <SafetyOutlined /> {policy.modeLabel} · {policy.actionLabel}
            </Typography.Text>
            <Tooltip title={execution.note}>
              <Typography.Text
                type={
                  execution.tone === 'success'
                    ? 'success'
                    : execution.tone === 'warning'
                      ? 'warning'
                      : execution.tone === 'error'
                        ? 'danger'
                        : 'secondary'
                }
                style={{ fontSize: 12 }}
              >
                {execution.label}
              </Typography.Text>
            </Tooltip>
          </Flex>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.column.target',
        defaultMessage: '终端 / Agent',
      }),
      key: 'target',
      width: 220,
      search: false,
      render: (_, record) => {
        const id = scopeValue(record.scope, 'endpoint_id');
        const hostname = id ? endpointNames.get(id) : '';
        const product =
          agentProductLabel(scopeValue(record.scope, 'agent_product')) ||
          intl.formatMessage({
            id: 'pages.runtime.alerts.agentNotProvided',
            defaultMessage: 'Agent 未提供',
          });
        const user = scopeValue(record.scope, 'os_user_id');
        return (
          <Flex vertical gap={0}>
            <Typography.Text style={{ fontSize: 13 }}>
              {hostname ||
                id ||
                intl.formatMessage({
                  id: 'pages.runtime.alerts.endpointNotProvided',
                  defaultMessage: '终端未提供',
                })}
            </Typography.Text>
            {id ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {endpointOwnerText(record.endpoint_owner)
                  ? intl.formatMessage(
                      {
                        id: 'component.endpointIdentity.owner',
                        defaultMessage: '归属：{owner}',
                      },
                      { owner: endpointOwnerText(record.endpoint_owner) },
                    )
                  : intl.formatMessage({
                      id: 'component.endpointIdentity.unregistered',
                      defaultMessage: '归属：未登记',
                    })}
              </Typography.Text>
            ) : null}
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {product} ·{' '}
              {user ||
                intl.formatMessage({
                  id: 'pages.runtime.alerts.userNotReported',
                  defaultMessage: '用户未上报',
                })}
            </Typography.Text>
          </Flex>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.column.lastSeen',
        defaultMessage: '最近命中',
      }),
      dataIndex: 'last_seen',
      key: 'last_seen',
      width: 140,
      search: false,
      render: (_, record) => (
        <Tooltip title={formatAlertTime(record.last_seen)}>
          <Flex vertical gap={0}>
            <Typography.Text style={{ fontSize: 13 }}>
              {formatAlertTimeShort(record.last_seen)}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.cumulativeHits',
                  defaultMessage: '累计 {count} 次',
                },
                { count: record.count },
              )}
            </Typography.Text>
          </Flex>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.alerts.column.status',
        defaultMessage: '处置状态',
      }),
      dataIndex: 'status',
      key: 'status',
      width: 110,
      search: false,
      render: (_, record) => {
        const meta = statusMeta(record.status);
        return (
          <Tag color={meta.color} variant="outlined">
            {meta.label}
          </Tag>
        );
      },
    },
  ];

  const emptyText = error
    ? intl.formatMessage({
        id: 'pages.runtime.alerts.empty.error',
        defaultMessage: '告警加载失败。',
      })
    : loading
      ? intl.formatMessage({
          id: 'pages.runtime.alerts.empty.loading',
          defaultMessage: '正在加载告警…',
        })
      : pageFiltered && items.length > 0
        ? intl.formatMessage({
            id: 'pages.runtime.alerts.empty.filtered',
            defaultMessage:
              '本页没有符合快捷筛选的告警；可翻页、扩大时间范围或清除筛选。',
          })
        : intl.formatMessage({
            id: 'pages.runtime.alerts.empty.none',
            defaultMessage: '没有符合条件的告警。',
          });

  return (
    <SecurityPage
      icon={<AlertOutlined />}
      title={intl.formatMessage({
        id: 'pages.runtime.alerts.page.title',
        defaultMessage: '运行时告警',
      })}
      subtitle={intl.formatMessage({
        id: 'pages.runtime.alerts.page.subtitle',
        defaultMessage:
          '先看 AI 研判、策略决定与实际结果，再沿证据链核查和处置。',
      })}
      actions={
        <Button
          icon={<ReloadOutlined />}
          loading={view === 'alerts' && loading}
          onClick={refreshActiveView}
        >
          {intl.formatMessage({
            id: 'pages.runtime.alerts.page.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      }
    >
      <Tabs
        activeKey={view}
        onChange={changeView}
        items={[
          {
            key: 'alerts',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.page.tabAlerts',
              defaultMessage: '告警队列',
            }),
            children: (
              <>
                <Row gutter={[12, 12]}>
                  {statItems.map((item) => (
                    <Col key={item.key} xs={24} sm={12} xl={6}>
                      <Card
                        size="small"
                        variant="outlined"
                        styles={{ body: { padding: 16 } }}
                      >
                        <Statistic
                          title={item.label}
                          value={error ? '—' : item.value}
                          loading={loading}
                          styles={{ content: { fontSize: 22 } }}
                        />
                        <Typography.Text
                          type={error ? 'warning' : 'secondary'}
                          style={{ fontSize: 12 }}
                        >
                          {error
                            ? intl.formatMessage({
                                id: 'pages.runtime.alerts.stats.dataUnavailable',
                                defaultMessage: '数据不可用',
                              })
                            : item.note}
                        </Typography.Text>
                      </Card>
                    </Col>
                  ))}
                </Row>

                {error ? (
                  <Alert
                    type="error"
                    showIcon
                    title={intl.formatMessage({
                      id: 'pages.runtime.alerts.loadErrorTitle',
                      defaultMessage: '无法加载运行时告警',
                    })}
                    description={error}
                    action={
                      <Button size="small" onClick={refresh}>
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.retry',
                          defaultMessage: '重试',
                        })}
                      </Button>
                    }
                  />
                ) : null}

                <ProTable<RuntimeAlert>
                  actionRef={actionRef}
                  headerTitle={
                    <Space size={8}>
                      <Typography.Text strong>
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.queueTitle',
                          defaultMessage: '告警队列',
                        })}
                      </Typography.Text>
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 12, fontWeight: 400 }}
                      >
                        {intl.formatMessage(
                          {
                            id: 'pages.runtime.alerts.pageRange',
                            defaultMessage: '本页显示 {visible} / {total} 条',
                          },
                          {
                            visible: visibleItems.length,
                            total: items.length,
                          },
                        )}
                        {pageFiltered
                          ? intl.formatMessage({
                              id: 'pages.runtime.alerts.pageRangeFiltered',
                              defaultMessage: ' · 含本页快捷筛选',
                            })
                          : ''}
                      </Typography.Text>
                    </Space>
                  }
                  size="small"
                  rowKey="alert_id"
                  loading={loading}
                  dataSource={visibleItems}
                  columns={columns}
                  search={{
                    labelWidth: 'auto',
                    defaultCollapsed: false,
                    defaultColsNumber: 6,
                    collapseRender: false,
                  }}
                  form={{
                    initialValues: {
                      q,
                      hit_time: range ? [range[0], range[1]] : undefined,
                      endpoint_id: endpointId,
                      agent,
                      status,
                      severity,
                    },
                  }}
                  onSubmit={(values) => applySearch(values as SearchValues)}
                  onReset={resetLocalFilters}
                  options={{ reload: false, density: false, setting: false }}
                  toolBarRender={() => [
                    <Space key="quick" size={6} wrap>
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 12 }}
                      >
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.quickFilters',
                          defaultMessage: '快捷筛选',
                        })}
                      </Typography.Text>
                      {QUICK_FILTERS.map((filter) => (
                        <Tag.CheckableTag
                          key={filter.value}
                          checked={quick.includes(filter.value)}
                          onChange={() => toggleQuick(filter.value)}
                        >
                          {intl.formatMessage({
                            id: filter.labelKey,
                            defaultMessage: filter.label,
                          })}
                        </Tag.CheckableTag>
                      ))}
                    </Space>,
                    <Tooltip
                      key="hint"
                      title={intl.formatMessage({
                        id: 'pages.runtime.alerts.filterHint',
                        defaultMessage:
                          'Agent 与时间范围仅筛选本页；终端、处置状态、原始等级与关键词由服务端查询。',
                      })}
                    >
                      <InfoCircleOutlined
                        style={{ color: 'var(--ant-color-text-tertiary)' }}
                      />
                    </Tooltip>,
                    ...(sessionId
                      ? [
                          <Tag key="session" closable onClose={clearSession}>
                            {intl.formatMessage(
                              {
                                id: 'pages.runtime.alerts.sessionFilter',
                                defaultMessage: '会话：{sessionId}',
                              },
                              { sessionId },
                            )}
                          </Tag>,
                        ]
                      : []),
                  ]}
                  scroll={{ x: 1240 }}
                  locale={{ emptyText }}
                  rowClassName={(record) =>
                    record.alert_id === selected?.alert_id
                      ? 'alerts-page__selected'
                      : ''
                  }
                  pagination={{
                    current: page,
                    pageSize,
                    total,
                    showSizeChanger: true,
                    pageSizeOptions: [10, 20, 50],
                    showTotal: (value) =>
                      intl.formatMessage(
                        {
                          id: 'pages.runtime.alerts.total',
                          defaultMessage: '共 {total} 条',
                        },
                        { total: value },
                      ),
                    onChange: (nextPage, nextSize) => {
                      if (nextSize !== pageSize) {
                        setPageSize(nextSize);
                        setPage(1);
                        syncQuery({
                          page_size: nextSize,
                          page: undefined,
                        });
                        return;
                      }
                      setPage(nextPage);
                      syncQuery({ page: nextPage, page_size: pageSize });
                    },
                  }}
                  onRow={(record) => ({
                    tabIndex: 0,
                    onClick: () => openAlert(record),
                    onKeyDown: (event) => {
                      if (
                        event.target === event.currentTarget &&
                        (event.key === 'Enter' || event.key === ' ')
                      ) {
                        event.preventDefault();
                        openAlert(record);
                      }
                    },
                    style: { cursor: 'pointer' },
                  })}
                />

                <AlertDetailDrawer
                  alert={selected}
                  canTriage={canTriage}
                  canRunJudgment={canRunJudgment}
                  canReadJudgment={canReadJudgment}
                  endpointNames={endpointNames}
                  onClose={closeAlert}
                  onUpdated={handleUpdated}
                />
              </>
            ),
          },
          {
            key: 'findings',
            label: intl.formatMessage({
              id: 'pages.runtime.alerts.page.tabFindings',
              defaultMessage: '检测结论',
            }),
            children: (
              <RuntimeDetectionFindingsView
                refreshKey={findingsRefreshKey}
                onRefresh={() => setFindingsRefreshKey((value) => value + 1)}
                paramPrefix="finding_"
              />
            ),
          },
        ]}
      />
    </SecurityPage>
  );
}
