import {
  ProfileOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { history, useIntl, useSearchParams } from '@umijs/max';
import type { TableColumnsType } from 'antd';
import {
  Alert,
  App,
  Button,
  DatePicker,
  Flex,
  Input,
  Pagination,
  Segmented,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  exportGatewayAudit,
  type GatewayAudit,
  type GatewayAuditKindCounts,
  listAudit,
} from '@/services/axivow/gateway';
import {
  apiErrorText,
  DecisionTag,
  EmptyState,
  formatTimeBySpan,
  PageHeader,
  SectionCard,
  StatusTag,
  useGatewayStyles,
} from '../shared';
import { RequestDetailDrawer } from './detail-drawer';
import {
  type AppliedRange,
  actionLabel,
  buildQueryString,
  findingLabels,
  formatDuration,
  formatRangeLabel,
  HOUR_MS,
  type KindFilter,
  parseSearchParams,
  type QueryInput,
  RANGE_PRESETS,
  type RangeKey,
  recordKind,
  recordKindLabel,
  resolveRange,
} from './model';

const MAX_PAGE = 200;

function shortID(value: string): string {
  if (value.length <= 22) return value;
  return `${value.slice(0, 10)}…${value.slice(-6)}`;
}

export default function GatewayRequestsPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const { styles } = useGatewayStyles();
  const [searchParams] = useSearchParams();
  const [boot] = useState(() => parseSearchParams(searchParams));

  const [rows, setRows] = useState<GatewayAudit[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [page, setPage] = useState(boot.page);
  const [pageSize, setPageSize] = useState(boot.pageSize);
  const [hasMore, setHasMore] = useState(false);
  const [serverTotal, setServerTotal] = useState<number | null>(null);
  const [serverKindCounts, setServerKindCounts] =
    useState<Partial<GatewayAuditKindCounts> | null>(null);
  const [search, setSearch] = useState(boot.input.search);
  const [searchDraft, setSearchDraft] = useState(boot.input.search);
  const [decision, setDecision] = useState(boot.input.decision);
  const [status, setStatus] = useState(boot.input.status);
  const [kind, setKind] = useState<KindFilter>(boot.input.kind);
  const [rangeKey, setRangeKey] = useState<RangeKey>(boot.input.rangeKey);
  const [customRange, setCustomRange] = useState<AppliedRange | null>(() =>
    boot.input.custom
      ? {
          ...boot.input.custom,
          label: formatRangeLabel(boot.input.custom.from, boot.input.custom.to),
          custom: true,
        }
      : null,
  );
  const [scope, setScope] = useState(boot.input.scope ?? '');
  const [routeId, setRouteId] = useState(boot.input.routeId ?? '');
  const [routeLabel, setRouteLabel] = useState(boot.input.routeLabel ?? '');
  const [locateValue, setLocateValue] = useState<Dayjs | null>(null);
  const [detail, setDetail] = useState<GatewayAudit | null>(null);

  const decisionOptions = [
    {
      value: '',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.decision.all',
        defaultMessage: '全部决策',
      }),
    },
    {
      value: 'allow',
      label: intl.formatMessage({
        id: 'pages.gateway.shared.decision.allow',
        defaultMessage: '放行',
      }),
    },
    {
      value: 'redact',
      label: intl.formatMessage({
        id: 'pages.gateway.shared.decision.redact',
        defaultMessage: '脱敏',
      }),
    },
    {
      value: 'alert',
      label: intl.formatMessage({
        id: 'pages.gateway.shared.decision.alert',
        defaultMessage: '告警',
      }),
    },
    {
      value: 'block',
      label: intl.formatMessage({
        id: 'pages.gateway.shared.decision.block',
        defaultMessage: '阻断',
      }),
    },
    {
      value: 'deny',
      label: intl.formatMessage({
        id: 'pages.gateway.shared.decision.deny',
        defaultMessage: '拒绝',
      }),
    },
    {
      value: 'observe',
      label: intl.formatMessage({
        id: 'pages.gateway.shared.decision.observe',
        defaultMessage: '仅记录',
      }),
    },
  ];

  const statusOptions = [
    {
      value: '',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.status.all',
        defaultMessage: '全部 HTTP 状态',
      }),
    },
    ...[
      '200',
      '2xx',
      '400',
      '401',
      '403',
      '413',
      '429',
      '4xx',
      '500',
      '502',
      '503',
      '504',
      '5xx',
    ].map((value) => ({ value, label: value })),
  ];

  const currentInput = useCallback(
    (overrides: Partial<QueryInput> = {}): QueryInput => ({
      search,
      decision,
      status,
      kind,
      rangeKey,
      custom:
        customRange?.from && customRange.to
          ? { from: customRange.from, to: customRange.to }
          : undefined,
      scope,
      routeId,
      routeLabel,
      ...overrides,
    }),
    [
      search,
      decision,
      status,
      kind,
      rangeKey,
      customRange,
      scope,
      routeId,
      routeLabel,
    ],
  );

  const runQuery = useCallback(
    async (input: QueryInput, nextPage: number, nextPageSize: number) => {
      const range = resolveRange(input);
      setLoading(true);
      setError('');
      try {
        const res = await listAudit({
          q: input.search || undefined,
          route_id: input.routeId || undefined,
          decision: input.decision || undefined,
          kind: input.kind === 'all' ? undefined : input.kind,
          http_status: input.status || undefined,
          from: range.from,
          to: range.to,
          limit: nextPageSize,
          offset: (nextPage - 1) * nextPageSize,
        });
        setRows((res.items ?? []) as GatewayAudit[]);
        setHasMore(Boolean(res.has_more));
        setServerTotal(typeof res.total === 'number' ? res.total : null);
        setServerKindCounts(res.kind_counts ?? null);
        setPage(nextPage);
        setPageSize(nextPageSize);
        setSearch(input.search);
        setDecision(input.decision);
        setStatus(input.status);
        setKind(input.kind);
        setRangeKey(input.rangeKey);
        setCustomRange(
          input.custom
            ? { ...input.custom, label: range.label, custom: true }
            : null,
        );
        setScope(input.scope ?? '');
        setRouteId(input.routeId ?? '');
        setRouteLabel(input.routeLabel ?? '');
        history.replace({
          pathname: '/gateway/requests',
          search: buildQueryString(input, nextPage, nextPageSize),
        });
      } catch (err: unknown) {
        setRows([]);
        setHasMore(false);
        setServerTotal(null);
        setServerKindCounts(null);
        setError(
          apiErrorText(
            err,
            intl.formatMessage({
              id: 'pages.gateway.requests.loadFailed',
              defaultMessage: '加载失败',
            }),
          ),
        );
      } finally {
        setLoading(false);
      }
    },
    [intl],
  );

  const booted = useRef(false);
  useEffect(() => {
    if (booted.current) return;
    booted.current = true;
    void runQuery(boot.input, boot.page, boot.pageSize);
  }, [boot, runQuery]);

  // 服务端搜索：输入停顿后按 q 重新查询；搜索词变化后不再保留跳转 scope。
  useEffect(() => {
    const next = searchDraft.trim();
    if (next === search) return;
    const timer = window.setTimeout(() => {
      setSearch(next);
      void runQuery(currentInput({ search: next, scope: '' }), 1, pageSize);
    }, 450);
    return () => window.clearTimeout(timer);
  }, [searchDraft, search, pageSize, currentInput, runQuery]);

  const refresh = () => {
    void runQuery(currentInput(), page, pageSize);
  };

  const changeRange = (value: RangeKey) => {
    setRangeKey(value);
    setCustomRange(null);
    setLocateValue(null);
    void runQuery(
      currentInput({ rangeKey: value, custom: undefined }),
      1,
      pageSize,
    );
  };

  const changeDecision = (value: string) => {
    setDecision(value);
    void runQuery(currentInput({ decision: value }), 1, pageSize);
  };

  const changeStatus = (value: string) => {
    setStatus(value);
    void runQuery(currentInput({ status: value }), 1, pageSize);
  };

  const changeKind = (value: KindFilter) => {
    setKind(value);
    void runQuery(currentInput({ kind: value }), 1, pageSize);
  };

  const clearScope = () => {
    setScope('');
    setSearch('');
    setSearchDraft('');
    void runQuery(currentInput({ search: '', scope: '' }), 1, pageSize);
  };

  const clearRoute = () => {
    setRouteId('');
    setRouteLabel('');
    void runQuery(currentInput({ routeId: '', routeLabel: '' }), 1, pageSize);
  };

  const locate = (value: Dayjs | null) => {
    setLocateValue(value);
    if (!value) return;
    const custom = {
      from: new Date(value.valueOf() - HOUR_MS).toISOString(),
      to: new Date(value.valueOf() + HOUR_MS).toISOString(),
    };
    setCustomRange({
      ...custom,
      label: formatRangeLabel(custom.from, custom.to),
      custom: true,
    });
    void runQuery(currentInput({ custom }), 1, pageSize);
  };

  const changePage = (nextPage: number, nextSize: number) => {
    if (nextSize !== pageSize) {
      void runQuery(currentInput(), 1, nextSize);
      return;
    }
    if (nextPage > MAX_PAGE) {
      message.warning(
        intl.formatMessage({
          id: 'pages.gateway.requests.pageLimitReached',
          defaultMessage: '最多浏览前 200 页，请缩小时间范围或增加筛选',
        }),
      );
      return;
    }
    if (nextPage < 1) return;
    void runQuery(currentInput(), nextPage, nextSize);
  };

  const searchByRequestId = (row: GatewayAudit, requestId: string) => {
    setDetail(null);
    const at = new Date(row.occurred_at).getTime();
    if (Number.isNaN(at)) {
      setSearch(requestId);
      setSearchDraft(requestId);
      setScope('');
      void runQuery(
        currentInput({ search: requestId, scope: '' }),
        1,
        pageSize,
      );
      return;
    }
    const custom = {
      from: new Date(at - HOUR_MS).toISOString(),
      to: new Date(at + HOUR_MS).toISOString(),
    };
    setLocateValue(dayjs(at));
    setCustomRange({
      ...custom,
      label: formatRangeLabel(custom.from, custom.to),
      custom: true,
    });
    setSearch(requestId);
    setSearchDraft(requestId);
    setDecision('');
    setStatus('');
    setKind('all');
    setScope('');
    void runQuery(
      {
        search: requestId,
        decision: '',
        status: '',
        kind: 'all',
        rangeKey,
        custom,
        scope: '',
      },
      1,
      pageSize,
    );
  };

  // 类型与 HTTP 状态已由服务端过滤；当前页即当前视图。
  const visibleRows = rows;

  const kindCounts = useMemo<Record<KindFilter, number | null>>(() => {
    if (!serverKindCounts) {
      return {
        all: null,
        request: null,
        management: null,
        body_read: null,
        other: null,
      };
    }
    const request = serverKindCounts.request ?? 0;
    const management = serverKindCounts.management ?? 0;
    const bodyRead = serverKindCounts.body_read ?? 0;
    const other = serverKindCounts.other ?? 0;
    return {
      all: request + management + bodyRead + other,
      request,
      management,
      body_read: bodyRead,
      other,
    };
  }, [serverKindCounts]);

  const kindLabel = (label: string, count: number | null) =>
    count == null ? label : `${label} ${count}`;

  const kindOptions = [
    {
      value: 'request',
      label: kindLabel(recordKindLabel('request'), kindCounts.request),
    },
    {
      value: 'all',
      label:
        kindCounts.all == null
          ? intl.formatMessage({
              id: 'pages.gateway.requests.kind.allPlain',
              defaultMessage: '全部记录',
            })
          : intl.formatMessage(
              {
                id: 'pages.gateway.requests.kind.all',
                defaultMessage: '全部记录 {count}',
              },
              { count: kindCounts.all },
            ),
    },
    {
      value: 'management',
      label: kindLabel(recordKindLabel('management'), kindCounts.management),
    },
    {
      value: 'body_read',
      label: kindLabel(recordKindLabel('body_read'), kindCounts.body_read),
    },
    ...(kindCounts.other == null || kindCounts.other > 0 || kind === 'other'
      ? [
          {
            value: 'other',
            label: kindLabel(recordKindLabel('other'), kindCounts.other),
          },
        ]
      : []),
  ];

  const exportView = async () => {
    if (serverTotal === 0) {
      message.warning(
        intl.formatMessage({
          id: 'pages.gateway.requests.noExportData',
          defaultMessage: '当前筛选范围没有可导出的记录',
        }),
      );
      return;
    }
    try {
      const range = resolveRange(currentInput());
      const { blob, truncated } = await exportGatewayAudit({
        q: search || undefined,
        route_id: routeId || undefined,
        decision: decision || undefined,
        kind: kind === 'all' ? undefined : kind,
        http_status: status || undefined,
        from: range.from,
        to: range.to,
      });
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = `gateway-audit-${kind}-${dayjs().format('YYYYMMDD-HHmmss')}.csv`;
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
      if (truncated) {
        message.warning(
          intl.formatMessage({
            id: 'pages.gateway.requests.exportTruncated',
            defaultMessage:
              '导出达到 10000 行上限，已截断；请缩小时间范围或筛选',
          }),
        );
      }
    } catch (err: unknown) {
      message.error(
        apiErrorText(
          err,
          intl.formatMessage({
            id: 'pages.gateway.requests.exportFailed',
            defaultMessage: '导出失败',
          }),
        ),
      );
    }
  };

  const rangePreset =
    RANGE_PRESETS.find((item) => item.value === rangeKey) ?? RANGE_PRESETS[1];
  const rangeLabel =
    customRange?.from && customRange.to
      ? formatRangeLabel(customRange.from, customRange.to)
      : intl.formatMessage({
          id: rangePreset.labelId,
          defaultMessage: rangePreset.label,
        });

  const longRange =
    customRange?.from && customRange.to
      ? new Date(customRange.to).getTime() -
          new Date(customRange.from).getTime() >
        48 * HOUR_MS
      : rangeKey === '7d';

  const kindColumn: TableColumnsType<GatewayAudit> =
    kind !== 'request'
      ? [
          {
            title: intl.formatMessage({
              id: 'pages.gateway.requests.col.recordKind',
              defaultMessage: '类型',
            }),
            key: 'kind',
            width: 128,
            render: (_, row) => {
              const rowKind = recordKind(row);
              return (
                <div>
                  <Tag>{recordKindLabel(rowKind)}</Tag>
                  {rowKind !== 'request' && row.action ? (
                    <div className={styles.muted}>
                      {actionLabel(row.action)}
                    </div>
                  ) : null}
                </div>
              );
            },
          },
        ]
      : [];

  const columns: TableColumnsType<GatewayAudit> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.time',
        defaultMessage: '时间',
      }),
      dataIndex: 'occurred_at',
      width: 120,
      render: (value?: string) => (
        <span className={styles.num}>{formatTimeBySpan(value, longRange)}</span>
      ),
    },
    ...kindColumn,
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.appKey',
        defaultMessage: '应用 / Key',
      }),
      key: 'app',
      render: (_, row) => {
        const isRequest = recordKind(row) === 'request';
        const identity = row.app_id || row.key_id;
        const id = row.request_id || row.event_id;
        return (
          <div>
            <div style={{ fontWeight: 600 }}>
              {identity ||
                (isRequest
                  ? intl.formatMessage({
                      id: 'pages.gateway.requests.detail.unreported',
                      defaultMessage: '未上报',
                    })
                  : '—')}
            </div>
            <Tooltip title={id}>
              <span
                onClick={(event) => event.stopPropagation()}
                style={{ display: 'inline-flex' }}
              >
                <Typography.Text
                  type="secondary"
                  className={styles.mono}
                  copyable={{
                    text: id,
                    tooltips: ['复制 Request ID', '已复制'],
                  }}
                >
                  {shortID(id)}
                </Typography.Text>
              </span>
            </Tooltip>
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.modelProtocol',
        defaultMessage: '模型 / 协议',
      }),
      key: 'model',
      render: (_, row) => {
        const isRequest = recordKind(row) === 'request';
        return (
          <div>
            <div>
              {row.model ||
                (isRequest
                  ? intl.formatMessage({
                      id: 'pages.gateway.requests.detail.unreported',
                      defaultMessage: '未上报',
                    })
                  : '—')}
            </div>
            {row.protocol ? (
              <div className={styles.muted}>{row.protocol}</div>
            ) : null}
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.httpResult',
        defaultMessage: 'HTTP 结果',
      }),
      dataIndex: 'http_status',
      width: 100,
      render: (value: number | undefined, row) =>
        value == null ? (
          <Typography.Text type="secondary">
            {recordKind(row) === 'request'
              ? intl.formatMessage({
                  id: 'pages.gateway.requests.detail.httpUnrecorded',
                  defaultMessage: '未记录',
                })
              : '—'}
          </Typography.Text>
        ) : (
          <StatusTag status={String(value)} />
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.decision',
        defaultMessage: '安全决策',
      }),
      dataIndex: 'decision',
      width: 150,
      render: (value: string | undefined, row) => {
        const labels = findingLabels(row.findings);
        return (
          <div>
            <DecisionTag decision={value} />
            {labels.length > 0 ? (
              <Typography.Text
                type="secondary"
                className={styles.mono}
                ellipsis={{ tooltip: labels.join('、') }}
                style={{ maxWidth: 136, marginTop: 2 }}
              >
                {labels.slice(0, 2).join('、')}
                {labels.length > 2 ? ` +${labels.length - 2}` : ''}
              </Typography.Text>
            ) : null}
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.latency',
        defaultMessage: '耗时',
      }),
      dataIndex: 'latency_ms',
      width: 108,
      render: (value: number | undefined, row) => (
        <div>
          <div className={styles.num}>{formatDuration(value)}</div>
          {recordKind(row) === 'request' && row.stream ? (
            <div className={styles.muted}>
              TTFT{' '}
              {row.ttft_ms
                ? formatDuration(row.ttft_ms)
                : intl.formatMessage({
                    id: 'pages.gateway.requests.detail.unreported',
                    defaultMessage: '未上报',
                  })}
            </div>
          ) : null}
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail',
        defaultMessage: '详情',
      }),
      key: 'action',
      width: 70,
      render: (_, row) => (
        <Button
          type="link"
          size="small"
          onClick={(event) => {
            event.stopPropagation();
            setDetail(row);
          }}
        >
          {intl.formatMessage({
            id: 'pages.gateway.requests.detail',
            defaultMessage: '详情',
          })}
        </Button>
      ),
    },
  ];

  const emptyText = search.trim() ? (
    <EmptyState
      title={intl.formatMessage({
        id: 'pages.gateway.requests.emptySearchTitle',
        defaultMessage: '没有匹配的请求',
      })}
      description={intl.formatMessage({
        id: 'pages.gateway.requests.emptySearchDescription',
        defaultMessage:
          '服务端按 event id / 应用 / 模型 / Key 搜索，调整关键词后重试。',
      })}
      icon={<ProfileOutlined />}
    />
  ) : (
    <EmptyState
      title={intl.formatMessage({
        id: 'pages.gateway.requests.emptyTitle',
        defaultMessage: '当前筛选范围没有记录',
      })}
      description={intl.formatMessage({
        id: 'pages.gateway.requests.emptyDescription',
        defaultMessage: '调整时间范围、搜索或筛选条件后重试。',
      })}
      icon={<ProfileOutlined />}
    />
  );

  const timeRangeValue = customRange ? undefined : rangeKey;
  const scopeVisible = Boolean(scope);
  const routeVisible = Boolean(routeId);
  const truncatedNote = hasMore
    ? page >= MAX_PAGE
      ? intl.formatMessage({
          id: 'pages.gateway.requests.truncatedPageLimit',
          defaultMessage: '已达 200 页上限，请缩小范围',
        })
      : intl.formatMessage({
          id: 'pages.gateway.requests.truncatedHint',
          defaultMessage: '结果可能被截断，请缩小范围或增加筛选',
        })
    : null;

  return (
    <div className={styles.page}>
      <PageHeader
        icon={<ProfileOutlined />}
        title={intl.formatMessage({
          id: 'pages.gateway.requests.title',
          defaultMessage: '请求记录',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.requests.description',
          defaultMessage:
            '只记录实际经过 Gateway 的请求与安全决策；不包含端点 Agent 的本地观测。',
        })}
        actions={
          <>
            <Button
              icon={<ReloadOutlined />}
              onClick={refresh}
              loading={loading}
            >
              {intl.formatMessage({
                id: 'pages.gateway.requests.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
            <Button onClick={exportView}>
              {serverTotal == null
                ? intl.formatMessage({
                    id: 'pages.gateway.requests.exportCsv',
                    defaultMessage: '导出筛选结果（CSV）',
                  })
                : intl.formatMessage(
                    {
                      id: 'pages.gateway.requests.exportView',
                      defaultMessage: '导出筛选结果（{count} 条）',
                    },
                    { count: serverTotal },
                  )}
            </Button>
          </>
        }
      />

      <Flex align="center" justify="space-between" gap={12} wrap>
        <Space size={6} wrap>
          <Segmented
            value={kind}
            options={kindOptions}
            onChange={(value) => changeKind(value as KindFilter)}
          />
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.gateway.requests.kindFilterHelp',
              defaultMessage:
                '记录类型与 HTTP 状态由服务端过滤；分页、类型计数与导出都按当前完整筛选范围计算。',
            })}
          >
            <QuestionCircleOutlined
              style={{ color: token.colorTextTertiary }}
            />
          </Tooltip>
        </Space>
        <Space size={4} wrap>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.gateway.requests.managementHint',
              defaultMessage: '管理与正文读取事件也可在',
            })}
          </Typography.Text>
          <Button
            type="link"
            size="small"
            style={{ padding: 0, height: 'auto' }}
            onClick={() => history.push('/system/audit')}
          >
            {intl.formatMessage({
              id: 'pages.gateway.requests.openAudit',
              defaultMessage: '审计日志',
            })}
          </Button>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.gateway.requests.managementHintSuffix',
              defaultMessage: '中查询。',
            })}
          </Typography.Text>
        </Space>
      </Flex>

      <div className={styles.toolbar}>
        <Select
          value={timeRangeValue}
          placeholder={
            customRange
              ? intl.formatMessage({
                  id: 'pages.gateway.requests.customRange',
                  defaultMessage: '自定义时间范围',
                })
              : undefined
          }
          options={RANGE_PRESETS.map(({ value, labelId, label }) => ({
            value,
            label: intl.formatMessage({ id: labelId, defaultMessage: label }),
          }))}
          style={{ width: 150 }}
          onChange={changeRange}
        />
        <Select
          value={decision}
          options={decisionOptions}
          style={{ width: 140 }}
          onChange={changeDecision}
        />
        <Space size={4}>
          <Select
            showSearch={{ optionFilterProp: 'label' }}
            value={status}
            options={statusOptions}
            style={{ width: 150 }}
            onChange={changeStatus}
          />
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.gateway.requests.statusFilterHelp',
              defaultMessage:
                'HTTP 状态筛选只作用于当前已加载的记录；服务端尚未提供状态查询参数。',
            })}
          >
            <QuestionCircleOutlined
              style={{ color: token.colorTextTertiary }}
            />
          </Tooltip>
        </Space>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: token.colorTextTertiary }} />}
          placeholder={intl.formatMessage({
            id: 'pages.gateway.requests.searchPlaceholder',
            defaultMessage: '搜索 Request ID / Key / 应用 / 模型',
          })}
          value={searchDraft}
          onChange={(event) => setSearchDraft(event.target.value)}
          onPressEnter={() => {
            const next = searchDraft.trim();
            if (next !== search) {
              setSearch(next);
              void runQuery(
                currentInput({ search: next, scope: '' }),
                1,
                pageSize,
              );
            }
          }}
          style={{ width: 280 }}
        />
        <Space size={6}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.gateway.requests.locateTime',
              defaultMessage: '定位时间',
            })}
          </Typography.Text>
          <DatePicker
            showTime={{ format: 'HH:mm' }}
            format="YYYY-MM-DD HH:mm"
            value={locateValue}
            onChange={locate}
            placeholder={intl.formatMessage({
              id: 'pages.gateway.requests.selectMoment',
              defaultMessage: '选择时刻',
            })}
            style={{ width: 190 }}
          />
        </Space>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.gateway.requests.loadFailedTitle',
            defaultMessage: '请求记录加载失败',
          })}
          description={error}
          action={<Button onClick={refresh}>重试</Button>}
        />
      ) : null}

      <div className={styles.queryNote}>
        <span>
          {intl.formatMessage(
            {
              id: 'pages.gateway.requests.queryRange',
              defaultMessage: '查询 {range}',
            },
            { range: rangeLabel },
          )}
        </span>
        {search ? (
          <>
            <span>|</span>
            <span>
              {intl.formatMessage(
                {
                  id: 'pages.gateway.requests.querySearch',
                  defaultMessage: '搜索 q={query}',
                },
                { query: search },
              )}
            </span>
          </>
        ) : null}
        {routeVisible ? (
          <Tag
            color="blue"
            closable
            onClose={(event) => {
              event.preventDefault();
              clearRoute();
            }}
          >
            {intl.formatMessage({
              id: 'pages.gateway.requests.scope.route',
              defaultMessage: '按路由筛选',
            })}
            : {routeLabel || routeId}
          </Tag>
        ) : null}
        {scopeVisible ? (
          <Tag
            color="blue"
            closable
            onClose={(event) => {
              event.preventDefault();
              clearScope();
            }}
          >
            {scope === 'app'
              ? intl.formatMessage({
                  id: 'pages.gateway.requests.scope.app',
                  defaultMessage: '按应用筛选',
                })
              : intl.formatMessage({
                  id: 'pages.gateway.requests.scope.key',
                  defaultMessage: '按 Key 筛选',
                })}
            : {search}
          </Tag>
        ) : null}
        <span>|</span>
        <span>
          {serverTotal == null
            ? intl.formatMessage(
                {
                  id: 'pages.gateway.requests.loadedCount',
                  defaultMessage: '已加载 {count} 条',
                },
                { count: rows.length },
              )
            : intl.formatMessage(
                {
                  id: 'pages.gateway.requests.filteredCount',
                  defaultMessage: '筛选结果 {count} 条',
                },
                { count: serverTotal },
              )}
        </span>
        <span>|</span>
        <span>
          {hasMore
            ? intl.formatMessage({
                id: 'pages.gateway.requests.moreAvailable',
                defaultMessage: '还有更多',
              })
            : intl.formatMessage({
                id: 'pages.gateway.requests.reachedEnd',
                defaultMessage: '已到末尾',
              })}
        </span>
        {truncatedNote ? <Tag color="orange">{truncatedNote}</Tag> : null}
        <span className={styles.spacer} />
        <span>
          {intl.formatMessage({
            id: 'pages.gateway.requests.exportNote',
            defaultMessage: '导出由服务端按当前筛选条件生成，最多 10000 行',
          })}
        </span>
      </div>

      <SectionCard noPadding>
        <Table<GatewayAudit>
          rowKey="event_id"
          size="medium"
          loading={loading}
          dataSource={visibleRows}
          columns={columns}
          pagination={false}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: error ? ' ' : emptyText }}
          onRow={(row) => ({
            onClick: () => setDetail(row),
            style: { cursor: 'pointer' },
          })}
        />
        <div className={styles.pager}>
          <span className={styles.pagerTotal}>
            {intl.formatMessage(
              {
                id: 'pages.gateway.requests.pagerTotal',
                defaultMessage: '共 {count} 条 · 点击一行查看请求详情',
              },
              { count: serverTotal ?? rows.length },
            )}
          </span>
          <Pagination
            disabled={loading}
            current={page}
            pageSize={pageSize}
            pageSizeOptions={[50, 100, 200]}
            showQuickJumper
            showSizeChanger
            size="small"
            total={serverTotal ?? MAX_PAGE * pageSize}
            onChange={(nextPage, nextSize) => changePage(nextPage, nextSize)}
          />
        </div>
        <div className={styles.pagerNote}>
          {intl.formatMessage({
            id: 'pages.gateway.requests.pagerNote',
            defaultMessage:
              '分页、类型计数与总数按当前筛选条件的服务端范围计算；导出生成同一范围的 CSV，最多 10000 行。',
          })}
        </div>
      </SectionCard>

      <RequestDetailDrawer
        record={detail}
        onClose={() => setDetail(null)}
        onOpenRecord={(row) => setDetail(row)}
        onSearchRequestId={searchByRequestId}
        onOpenObservability={() => history.push('/gateway/observability')}
        onOpenAudit={() => history.push('/system/audit')}
      />
    </div>
  );
}
