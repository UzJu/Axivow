import {
  LineChartOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { getIntl, getLocale, history, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  DatePicker,
  Descriptions,
  Input,
  Pagination,
  Select,
  Space,
  Spin,
  Tabs,
  Tag,
  Typography,
  theme,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useEffect, useMemo, useState } from 'react';
import {
  type GatewayTrace,
  type GatewayTraceContent,
  getTraceContent,
  listTraces,
} from '@/services/axivow/gateway';
import {
  apiErrorText,
  EmptyState,
  formatDuration,
  formatTime,
  PageHeader,
  SectionCard,
  StatusTag,
  useGatewayStyles,
} from '../shared';
import { useObservabilityStyles } from './styles';

const MAX_PAGES = 200;
const PAGE_SIZES = [50, 100, 200];

type RangeKey = '1h' | '24h' | '7d';
type StatusFilter = 'all' | 'blocked' | 'error';

const RANGE_OPTIONS: { value: RangeKey; labelId: string; label: string }[] = [
  {
    value: '1h',
    labelId: 'pages.gateway.requests.range.last1h',
    label: '最近 1 小时',
  },
  {
    value: '24h',
    labelId: 'pages.gateway.requests.range.last24h',
    label: '最近 24 小时',
  },
  {
    value: '7d',
    labelId: 'pages.gateway.requests.range.last7d',
    label: '最近 7 天',
  },
];

// 后端 status 仅支持 blocked / error / 空；成功请求不传该参数。
const STATUS_OPTIONS: {
  value: StatusFilter;
  labelId: string;
  label: string;
}[] = [
  {
    value: 'all',
    labelId: 'pages.gateway.observability.status.all',
    label: '全部状态',
  },
  {
    value: 'blocked',
    labelId: 'pages.gateway.shared.decision.block',
    label: '阻断',
  },
  {
    value: 'error',
    labelId: 'pages.gateway.observability.status.error',
    label: '错误',
  },
];

function TraceStatusTag(props: { status?: string }) {
  const intl = useIntl();
  const status = (props.status || '').toLowerCase();
  if (status === 'success' || status === 'ok') {
    return (
      <Tag color="green">
        {intl.formatMessage({
          id: 'pages.gateway.observability.status.success',
          defaultMessage: '成功',
        })}
      </Tag>
    );
  }
  if (status === 'error') {
    return (
      <Tag color="red">
        {intl.formatMessage({
          id: 'pages.gateway.observability.status.error',
          defaultMessage: '错误',
        })}
      </Tag>
    );
  }
  if (status === 'blocked' || status === 'denied') {
    return (
      <Tag color="red">
        {intl.formatMessage({
          id: 'pages.gateway.shared.decision.block',
          defaultMessage: '阻断',
        })}
      </Tag>
    );
  }
  return <StatusTag status={props.status} />;
}

function totalTokens(trace: GatewayTrace): number | undefined {
  if (trace.input_tokens == null && trace.output_tokens == null) {
    return undefined;
  }
  return (trace.input_tokens ?? 0) + (trace.output_tokens ?? 0);
}

function formatTokens(value?: number): string {
  return value == null ? '—' : value.toLocaleString(getLocale());
}

function groupApps(traces: GatewayTrace[]): string {
  const apps = [
    ...new Set(traces.map((trace) => trace.app_id).filter(Boolean)),
  ];
  return apps.length > 0 ? apps.join(' / ') : '—';
}

type SpanPalette = {
  detect: string;
  upstream: string;
  stream: string;
  gateway: string;
  fallback: string;
};

function spanColor(name: string, index: number, palette: SpanPalette): string {
  const value = name.toLowerCase();
  if (/detect|inspect|检测|评分/.test(value)) return palette.detect;
  if (/upstream|首包/.test(value)) return palette.upstream;
  if (/stream|生成|转发/.test(value)) return palette.stream;
  if (/gateway|网关|认证|策略|接收/.test(value)) return palette.gateway;
  return index % 2 === 0 ? palette.fallback : palette.upstream;
}

function TraceOverview({ trace }: { trace: GatewayTrace }) {
  const intl = useIntl();
  const { styles } = useObservabilityStyles();
  const { token } = theme.useToken();
  const spanPalette: SpanPalette = {
    detect: token.purple,
    upstream: token.cyan,
    stream: token.colorPrimary,
    gateway: token.colorTextTertiary,
    fallback: token.colorPrimary,
  };
  const spans = trace.spans ?? [];
  const spanEnd = spans.reduce(
    (max, span) => Math.max(max, span.start_ms + span.duration_ms),
    0,
  );
  const totalMs =
    trace.latency_ms && trace.latency_ms > 0
      ? trace.latency_ms
      : Math.max(spanEnd, 1);

  return (
    <div>
      <h4 className={styles.panelTitle}>
        {intl.formatMessage({
          id: 'pages.gateway.observability.callChain',
          defaultMessage: '调用链',
        })}
      </h4>
      {spans.length === 0 ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.gateway.observability.noSpans',
            defaultMessage: '未记录 span',
          })}
        </Typography.Text>
      ) : (
        <div className={styles.waterfall}>
          {spans.map((span, index) => {
            const left = Math.min(
              100,
              Math.max(0, (span.start_ms / totalMs) * 100),
            );
            const width = Math.min(
              100 - left,
              Math.max(0.5, (span.duration_ms / totalMs) * 100),
            );
            return (
              <div
                key={`${span.name}-${span.start_ms}-${span.duration_ms}`}
                className={styles.wfRow}
              >
                <span className={styles.wfName} title={span.name}>
                  {span.name}
                </span>
                <div className={styles.wfTrack}>
                  <div
                    className={styles.wfBar}
                    title={`${span.name} · ${formatDuration(span.duration_ms)}${
                      span.status ? ` · ${span.status}` : ''
                    }`}
                    style={{
                      left: `${left}%`,
                      width: `${width}%`,
                      background: spanColor(span.name, index, spanPalette),
                    }}
                  />
                </div>
                <span className={styles.wfTime}>
                  {formatDuration(span.duration_ms)}
                </span>
              </div>
            );
          })}
        </div>
      )}
      <Descriptions
        size="small"
        column={2}
        style={{ marginTop: 18 }}
        items={[
          {
            key: 'model',
            label: intl.formatMessage({
              id: 'pages.gateway.requests.col.model',
              defaultMessage: '模型',
            }),
            children: trace.model || '—',
          },
          {
            key: 'io',
            label: intl.formatMessage({
              id: 'pages.gateway.observability.ioTokens',
              defaultMessage: '输入 / 输出 tokens',
            }),
            children: `${formatTokens(trace.input_tokens)} / ${formatTokens(
              trace.output_tokens,
            )}`,
          },
          {
            key: 'total',
            label: intl.formatMessage({
              id: 'pages.gateway.observability.totalTokens',
              defaultMessage: '总 tokens',
            }),
            children: formatTokens(totalTokens(trace)),
          },
          {
            key: 'ttft',
            label: 'TTFT',
            children: formatDuration(trace.ttft_ms),
          },
        ]}
      />
    </div>
  );
}

export default function GatewayObservabilityPage() {
  const intl = useIntl();
  const { styles, cx } = useObservabilityStyles();
  const { token } = theme.useToken();
  const { styles: pageStyles } = useGatewayStyles();
  const [items, setItems] = useState<GatewayTrace[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [pagerNotice, setPagerNotice] = useState('');
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [tab, setTab] = useState('overview');
  const [content, setContent] = useState<GatewayTraceContent | null>(null);

  const [range, setRange] = useState<RangeKey>('24h');
  const [pinTime, setPinTime] = useState<Dayjs | null>(null);
  const [search, setSearch] = useState('');
  const [appliedSearch, setAppliedSearch] = useState('');
  const [appDraft, setAppDraft] = useState('');
  const [modelDraft, setModelDraft] = useState('');
  const [appliedApp, setAppliedApp] = useState('');
  const [appliedModel, setAppliedModel] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [cursorStack, setCursorStack] = useState<string[]>([]);
  const [pageSize, setPageSize] = useState(50);
  const [reloadTick, setReloadTick] = useState(0);

  const cursor = cursorStack[cursorStack.length - 1];
  const page = cursorStack.length + 1;

  const rangeWindow = useMemo(() => {
    const t = getIntl();
    if (pinTime) {
      return {
        from: pinTime.subtract(1, 'hour'),
        to: pinTime.add(1, 'hour'),
        label: t.formatMessage(
          {
            id: 'pages.gateway.observability.pinRangeLabel',
            defaultMessage: '定位 {time} ±1 小时',
          },
          { time: pinTime.format('YYYY-MM-DD HH:mm') },
        ),
      };
    }
    const hours = range === '1h' ? 1 : range === '24h' ? 24 : 24 * 7;
    const to = dayjs();
    const label =
      range === '1h'
        ? t.formatMessage({
            id: 'pages.gateway.requests.range.last1h',
            defaultMessage: '最近 1 小时',
          })
        : range === '24h'
          ? t.formatMessage({
              id: 'pages.gateway.requests.range.last24h',
              defaultMessage: '最近 24 小时',
            })
          : t.formatMessage({
              id: 'pages.gateway.requests.range.last7d',
              defaultMessage: '最近 7 天',
            });
    return { from: to.subtract(hours, 'hour'), to, label };
  }, [range, pinTime, reloadTick]);

  useEffect(() => {
    let cancelled = false;
    const run = async () => {
      setLoading(true);
      setError('');
      try {
        const res = await listTraces({
          q: appliedSearch || undefined,
          status: statusFilter === 'all' ? undefined : statusFilter,
          from: rangeWindow.from.toISOString(),
          to: rangeWindow.to.toISOString(),
          app: appliedApp || undefined,
          model: appliedModel || undefined,
          limit: pageSize,
          ...(cursor ? { cursor } : {}),
        });
        if (cancelled) return;
        const list = res.items ?? [];
        setItems(list);
        setNextCursor(res.next_cursor ?? null);
        setHasMore(Boolean(res.has_more) || Boolean(res.next_cursor));
        setSelectedId((prev) => {
          const found = prev
            ? list.find((item) => item.id === prev)
            : undefined;
          return found?.id ?? list[0]?.id ?? null;
        });
      } catch (err) {
        if (cancelled) return;
        setItems([]);
        setHasMore(false);
        setNextCursor(null);
        setSelectedId(null);
        if (cursor) {
          const t = getIntl();
          setCursorStack([]);
          setPagerNotice(
            t.formatMessage(
              {
                id: 'pages.gateway.observability.cursorExpired',
                defaultMessage:
                  '当前页游标已失效或加载失败（{error}），已回到第一页。',
              },
              {
                error: apiErrorText(
                  err,
                  t.formatMessage({
                    id: 'pages.gateway.observability.unknownError',
                    defaultMessage: '未知错误',
                  }),
                ),
              },
            ),
          );
        } else {
          setError(
            apiErrorText(
              err,
              getIntl().formatMessage({
                id: 'pages.gateway.observability.loadFailed',
                defaultMessage: 'trace 加载失败',
              }),
            ),
          );
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    };
    void run();
    return () => {
      cancelled = true;
    };
  }, [rangeWindow, appliedApp, appliedModel, appliedSearch, statusFilter, cursor, pageSize]);

  const selected = useMemo(
    () => items.find((item) => item.id === selectedId) ?? null,
    [items, selectedId],
  );

  useEffect(() => {
    if (!selected) {
      setContent(null);
      return;
    }
    let alive = true;
    void getTraceContent(selected.id).then((value) => {
      if (alive) setContent(value);
    });
    return () => {
      alive = false;
    };
  }, [selected]);

  const groups = useMemo(() => {
    const map = new Map<string, GatewayTrace[]>();
    for (const trace of items) {
      const key = trace.session_id || '';
      const list = map.get(key) ?? [];
      list.push(trace);
      map.set(key, list);
    }
    return [...map.entries()].map(([key, traces]) => ({
      key,
      label:
        key ||
        getIntl().formatMessage({
          id: 'pages.gateway.observability.ungroupedSession',
          defaultMessage: '未分组会话',
        }),
      traces,
      apps: groupApps(traces),
    }));
  }, [items]);

  const resetPaging = () => {
    setCursorStack([]);
    setPagerNotice('');
  };

  // 服务端搜索：输入停顿后按 q 重新查询并回到第一页。
  useEffect(() => {
    const next = search.trim();
    if (next === appliedSearch) return;
    const timer = window.setTimeout(() => {
      setCursorStack([]);
      setPagerNotice('');
      setAppliedSearch(next);
    }, 450);
    return () => window.clearTimeout(timer);
  }, [search, appliedSearch]);

  const applyFilters = () => {
    setAppliedApp(appDraft.trim());
    setAppliedModel(modelDraft.trim());
    resetPaging();
    setReloadTick((tick) => tick + 1);
  };

  const changeStatus = (value: StatusFilter) => {
    setStatusFilter(value);
    resetPaging();
  };

  const refresh = () => {
    setPagerNotice('');
    setReloadTick((tick) => tick + 1);
  };

  const changeRange = (value: RangeKey) => {
    setRange(value);
    setPinTime(null);
    resetPaging();
  };

  const changePinTime = (value: Dayjs | null) => {
    setPinTime(value);
    resetPaging();
  };

  const changePageSize = (value: number) => {
    setPageSize(value);
    resetPaging();
  };

  const goNextPage = () => {
    if (!nextCursor || page >= MAX_PAGES) return;
    setPagerNotice('');
    setCursorStack((stack) => [...stack, nextCursor]);
  };

  // Cursors are only handed forward, so antd page clicks can revisit loaded
  // pages by trimming the cursor stack, or advance exactly one page.
  const goToPage = (target: number) => {
    if (target === page) return;
    setPagerNotice('');
    if (target < page) {
      setCursorStack((stack) => stack.slice(0, target - 1));
      return;
    }
    goNextPage();
  };

  const selectTrace = (id: string) => {
    setSelectedId(id);
    setTab('overview');
  };

  const noTrace = !loading && !error && items.length === 0;
  const pageCapReached = page >= MAX_PAGES;

  return (
    <div className={pageStyles.page}>
      <PageHeader
        icon={<LineChartOutlined />}
        title={intl.formatMessage({
          id: 'pages.gateway.observability.title',
          defaultMessage: '可观测',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.observability.description',
          defaultMessage:
            '按请求追踪模型调用：调用链、Token、延迟与元数据。正文捕获由网关配置决定。',
        })}
        actions={
          <Space size={8} wrap>
            <span className={styles.actionLabel}>
              {intl.formatMessage({
                id: 'pages.gateway.observability.captureConfigNote',
                defaultMessage:
                  '正文捕获由网关 trace.captureEnabled/captureSample 配置决定',
              })}
            </span>
            <Select
              value={range}
              onChange={changeRange}
              style={{ width: 136 }}
              options={RANGE_OPTIONS.map(({ value, labelId, label }) => ({
                value,
                label: intl.formatMessage({
                  id: labelId,
                  defaultMessage: label,
                }),
              }))}
            />
            <Button icon={<ReloadOutlined />} onClick={refresh}>
              {intl.formatMessage({
                id: 'pages.gateway.requests.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          </Space>
        }
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.gateway.observability.loadFailed',
            defaultMessage: 'trace 加载失败',
          })}
          description={error}
          action={
            <Button onClick={refresh}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      {pagerNotice ? (
        <Alert type="warning" showIcon title={pagerNotice} />
      ) : null}

      <div className={styles.toolbar}>
        <Input
          allowClear
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.gateway.observability.searchPlaceholder',
            defaultMessage: '搜索 trace / 会话 / 应用',
          })}
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          style={{ width: 240 }}
        />
        <Input
          placeholder={intl.formatMessage({
            id: 'pages.gateway.observability.appFilterPlaceholder',
            defaultMessage: '应用（回车查询）',
          })}
          value={appDraft}
          allowClear
          style={{ width: 180 }}
          onChange={(event) => setAppDraft(event.target.value)}
          onPressEnter={applyFilters}
        />
        <Input
          placeholder={intl.formatMessage({
            id: 'pages.gateway.observability.modelFilterPlaceholder',
            defaultMessage: '模型（回车查询）',
          })}
          value={modelDraft}
          allowClear
          style={{ width: 180 }}
          onChange={(event) => setModelDraft(event.target.value)}
          onPressEnter={applyFilters}
        />
        <Select
          value={statusFilter}
          onChange={changeStatus}
          style={{ width: 120 }}
          options={STATUS_OPTIONS.map(({ value, labelId, label }) => ({
            value,
            label: intl.formatMessage({
              id: labelId,
              defaultMessage: label,
            }),
          }))}
        />
        <Space size={6}>
          <span className={styles.muted}>
            {intl.formatMessage({
              id: 'pages.gateway.observability.pinTime',
              defaultMessage: '定位时间',
            })}
          </span>
          <DatePicker
            showTime
            value={pinTime}
            onChange={changePinTime}
            placeholder={intl.formatMessage({
              id: 'pages.gateway.observability.pinTimePlaceholder',
              defaultMessage: '选择时刻（±1 小时）',
            })}
            style={{ width: 210 }}
          />
          {pinTime ? (
            <Button
              type="link"
              size="small"
              onClick={() => changePinTime(null)}
            >
              {intl.formatMessage({
                id: 'pages.gateway.observability.clearPin',
                defaultMessage: '清除定位',
              })}
            </Button>
          ) : null}
        </Space>
      </div>

      <div className={styles.queryNote}>
        <span>
          {intl.formatMessage(
            {
              id: 'pages.gateway.requests.queryRange',
              defaultMessage: '查询 {range}',
            },
            { range: rangeWindow.label },
          )}
        </span>
        {appliedSearch ? (
          <>
            <span className={styles.sep}>|</span>
            <span>
              {intl.formatMessage(
                {
                  id: 'pages.gateway.requests.querySearch',
                  defaultMessage: '搜索 q={query}',
                },
                { query: appliedSearch },
              )}
            </span>
          </>
        ) : null}
        {statusFilter !== 'all' ? (
          <>
            <span className={styles.sep}>|</span>
            <span>
              {intl.formatMessage(
                {
                  id: 'pages.gateway.observability.statusFilter',
                  defaultMessage: '状态 {status}',
                },
                { status: statusFilter },
              )}
            </span>
          </>
        ) : null}
        <span className={styles.sep}>|</span>
        <span>
          {intl.formatMessage(
            {
              id: 'pages.gateway.requests.loadedCount',
              defaultMessage: '已加载 {count} 条',
            },
            { count: items.length },
          )}
        </span>
        <span className={styles.sep}>|</span>
        <span>
          {hasMore
            ? intl.formatMessage({
                id: 'pages.gateway.observability.moreResults',
                defaultMessage: '还有更多结果',
              })
            : intl.formatMessage({
                id: 'pages.gateway.requests.reachedEnd',
                defaultMessage: '已到末尾',
              })}
        </span>
        {hasMore ? (
          <Tag color="orange">
            {pageCapReached
              ? intl.formatMessage({
                  id: 'pages.gateway.requests.truncatedPageLimit',
                  defaultMessage: '已达 200 页上限，请缩小范围',
                })
              : intl.formatMessage({
                  id: 'pages.gateway.observability.notFullyLoaded',
                  defaultMessage: '结果未加载完，请翻页或缩小范围',
                })}
          </Tag>
        ) : null}
        <span className={styles.spacer} />
        <span>
          {intl.formatMessage({
            id: 'pages.gateway.observability.capturePolicyNote',
            defaultMessage: '正文捕获与保留策略由 Gateway 配置控制',
          })}
        </span>
      </div>

      {noTrace ? (
        <SectionCard>
          <EmptyState
            title={intl.formatMessage({
              id: 'pages.gateway.observability.noTraceTitle',
              defaultMessage: '所选时间范围内没有 trace',
            })}
            description={intl.formatMessage({
              id: 'pages.gateway.observability.noTraceDescription',
              defaultMessage:
                '这里只显示真实经过网关的请求，不用示例数据填充；如已有流量，请检查 trace 存储是否开启。',
            })}
            icon={<LineChartOutlined />}
          />
        </SectionCard>
      ) : (
        <div className={styles.traceLayout}>
          <SectionCard noPadding>
            <div className={styles.traceListHead}>
              <span>
                {intl.formatMessage({
                  id: 'pages.gateway.observability.groupedBySession',
                  defaultMessage: '按会话分组',
                })}
              </span>
              <span>
                {intl.formatMessage({
                  id: 'pages.gateway.observability.newestFirst',
                  defaultMessage: '最近优先',
                })}
              </span>
            </div>
            <Spin spinning={loading}>
              <div className={styles.listBody}>
                {groups.length === 0 ? (
                  <EmptyState
                    title={
                      error
                        ? intl.formatMessage({
                            id: 'pages.gateway.observability.loadFailed',
                            defaultMessage: 'trace 加载失败',
                          })
                        : intl.formatMessage({
                            id: 'pages.gateway.observability.noTraceFiltered',
                            defaultMessage: '当前筛选下没有 trace',
                          })
                    }
                    description={
                      error
                        ? intl.formatMessage({
                            id: 'pages.gateway.observability.loadFailedHint',
                            defaultMessage:
                              '请稍后重试或检查 Gateway 服务状态。',
                          })
                        : intl.formatMessage({
                            id: 'pages.gateway.observability.noTraceFilteredHint',
                            defaultMessage: '调整状态筛选或时间范围后重试。',
                          })
                    }
                  />
                ) : (
                  groups.map((group) => (
                    <div key={group.key || '__ungrouped__'}>
                      <div className={styles.sessionLabel}>
                        {intl.formatMessage(
                          {
                            id: 'pages.gateway.observability.sessionLabel',
                            defaultMessage: '{session} · {apps} · {count} 条',
                          },
                          {
                            session: group.label,
                            apps: group.apps,
                            count: group.traces.length,
                          },
                        )}
                      </div>
                      {group.traces.map((trace) => (
                        <div
                          key={trace.id}
                          className={cx(
                            styles.traceRow,
                            selected?.id === trace.id && styles.traceRowActive,
                          )}
                          onClick={() => selectTrace(trace.id)}
                        >
                          <div className={styles.traceRowTop}>
                            <span className={styles.traceRowTitle}>
                              {formatTime(trace.started_at)} ·{' '}
                              {trace.model ||
                                intl.formatMessage({
                                  id: 'pages.gateway.usage.unknownModel',
                                  defaultMessage: '未知模型',
                                })}
                            </span>
                            <TraceStatusTag status={trace.status} />
                          </div>
                          <div className={styles.traceRowMeta}>
                            <span>{formatDuration(trace.latency_ms)}</span>
                            <span>{formatTokens(totalTokens(trace))} tok</span>
                            <span>TTFT {formatDuration(trace.ttft_ms)}</span>
                          </div>
                        </div>
                      ))}
                    </div>
                  ))
                )}
              </div>
              <div className={styles.pager}>
                <span className={styles.pagerTotal}>
                  {intl.formatMessage(
                    {
                      id: 'pages.gateway.requests.loadedCount',
                      defaultMessage: '已加载 {count} 条',
                    },
                    { count: items.length },
                  )}
                </span>
                <Pagination
                  disabled={loading}
                  current={page}
                  pageSize={pageSize}
                  pageSizeOptions={PAGE_SIZES}
                  showLessItems
                  showSizeChanger
                  size="small"
                  total={
                    pageCapReached
                      ? page * pageSize
                      : page * pageSize + (hasMore && nextCursor ? 1 : 0)
                  }
                  onChange={(nextPage, nextSize) => {
                    if (nextSize !== pageSize) {
                      changePageSize(nextSize);
                      return;
                    }
                    goToPage(nextPage);
                  }}
                />
              </div>
              <div className={styles.pagerNote}>
                {intl.formatMessage({
                  id: 'pages.gateway.observability.pagerNote',
                  defaultMessage:
                    '最多浏览前 200 页；更早数据请用上方「定位时间」或缩小时间范围。',
                })}
              </div>
            </Spin>
          </SectionCard>

          <SectionCard>
            {selected ? (
              <>
                <div className={styles.detailHead}>
                  <div className={styles.detailHeadMain}>
                    <Space size={8} wrap>
                      <span className={styles.traceId}>{selected.id}</span>
                      <TraceStatusTag status={selected.status} />
                    </Space>
                    <div className={styles.detailMeta}>
                      <span>{selected.app_id || '—'}</span>
                      <span>·</span>
                      <span>{selected.model || '—'}</span>
                      <span>·</span>
                      <span className={styles.mono}>
                        {selected.session_id ||
                          intl.formatMessage({
                            id: 'pages.gateway.observability.ungroupedSession',
                            defaultMessage: '未分组会话',
                          })}
                      </span>
                      <span>·</span>
                      <span>{formatTime(selected.started_at)}</span>
                    </div>
                  </div>
                  <div className={styles.detailStats}>
                    <div>
                      <span className={styles.latency}>
                        {formatDuration(selected.latency_ms)}
                      </span>{' '}
                      {intl.formatMessage({
                        id: 'pages.gateway.observability.totalLatency',
                        defaultMessage: '总延迟',
                      })}
                    </div>
                    <div>{formatTokens(totalTokens(selected))} tokens</div>
                    <div>TTFT {formatDuration(selected.ttft_ms)}</div>
                  </div>
                </div>
                <Tabs
                  size="small"
                  tabBarGutter={20}
                  activeKey={tab}
                  onChange={setTab}
                  items={[
                    {
                      key: 'overview',
                      label: intl.formatMessage({
                        id: 'pages.gateway.requests.overview',
                        defaultMessage: '概览',
                      }),
                      children: <TraceOverview trace={selected} />,
                    },
                    {
                      key: 'io',
                      label: intl.formatMessage({
                        id: 'pages.gateway.observability.tab.io',
                        defaultMessage: '输入输出',
                      }),
                      children:
                        content && (content.request || content.response) ? (
                          <Space
                            orientation="vertical"
                            size={12}
                            style={{ width: '100%' }}
                          >
                            <Typography.Text
                              type="secondary"
                              style={{ fontSize: 12 }}
                            >
                              {intl.formatMessage({
                                id: 'pages.gateway.observability.capturedNote',
                                defaultMessage:
                                  '正文已捕获（脱敏后）· 读取需要 gateway:read · 原始值不落库',
                              })}
                            </Typography.Text>
                            {content.request ? (
                              <div>
                                <Typography.Text strong>
                                  {intl.formatMessage({
                                    id: 'pages.gateway.observability.request',
                                    defaultMessage: '请求',
                                  })}
                                </Typography.Text>
                                <pre
                                  style={{
                                    margin: '6px 0 0',
                                    padding: 12,
                                    background: token.colorFillQuaternary,
                                    borderRadius: token.borderRadius,
                                    fontSize: 12,
                                    lineHeight: '20px',
                                    whiteSpace: 'pre-wrap',
                                    wordBreak: 'break-all',
                                  }}
                                >
                                  {content.request}
                                </pre>
                              </div>
                            ) : null}
                            {content.response ? (
                              <div>
                                <Typography.Text strong>
                                  {intl.formatMessage({
                                    id: 'pages.gateway.observability.response',
                                    defaultMessage: '响应',
                                  })}
                                </Typography.Text>
                                <pre
                                  style={{
                                    margin: '6px 0 0',
                                    padding: 12,
                                    background: token.colorFillQuaternary,
                                    borderRadius: token.borderRadius,
                                    fontSize: 12,
                                    lineHeight: '20px',
                                    whiteSpace: 'pre-wrap',
                                    wordBreak: 'break-all',
                                  }}
                                >
                                  {content.response}
                                </pre>
                              </div>
                            ) : null}
                          </Space>
                        ) : (
                          <EmptyState
                            title={intl.formatMessage({
                              id: 'pages.gateway.observability.notCapturedTitle',
                              defaultMessage: '正文未捕获',
                            })}
                            description={intl.formatMessage({
                              id: 'pages.gateway.observability.notCapturedDescription',
                              defaultMessage:
                                '该 trace 未命中采样或正文捕获关闭；正文捕获由网关 trace.captureEnabled/captureSample 配置决定，命中敏感决策的请求会 100% 捕获脱敏后的内容。',
                            })}
                          />
                        ),
                    },
                    {
                      key: 'detect',
                      label: intl.formatMessage({
                        id: 'pages.gateway.observability.tab.detect',
                        defaultMessage: '检测与评分',
                      }),
                      children:
                        selected.findings && selected.findings.length > 0 ? (
                          <Space
                            orientation="vertical"
                            size={12}
                            style={{ width: '100%' }}
                          >
                            {selected.findings.map((finding) => (
                              <div
                                key={`${finding.rule_id}-${finding.field_path ?? ''}`}
                                style={{
                                  border: `1px solid ${token.colorSplit}`,
                                  borderRadius: token.borderRadiusLG,
                                  padding: '10px 12px',
                                }}
                              >
                                <Space size={8}>
                                  <span className={styles.mono}>
                                    {finding.rule_id}
                                  </span>
                                  <Tag
                                    color={
                                      finding.action === 'block'
                                        ? 'red'
                                        : finding.action === 'redact'
                                          ? 'blue'
                                          : 'orange'
                                    }
                                  >
                                    {finding.action}
                                  </Tag>
                                </Space>
                                <div
                                  className={styles.muted}
                                  style={{ marginTop: 4 }}
                                >
                                  {intl.formatMessage(
                                    {
                                      id: 'pages.gateway.observability.findingField',
                                      defaultMessage: '字段 {field} · 命中 {count} 处',
                                    },
                                    {
                                      field: finding.field_path || '—',
                                      count: finding.count ?? 0,
                                    },
                                  )}
                                </div>
                              </div>
                            ))}
                            <div>
                              <Button
                                type="link"
                                style={{ padding: 0 }}
                                onClick={() =>
                                  history.push('/gateway/requests')
                                }
                              >
                                {intl.formatMessage({
                                  id: 'pages.gateway.observability.viewDecisionInRequests',
                                  defaultMessage:
                                    '在请求记录中查看安全决策',
                                })}
                              </Button>
                            </div>
                          </Space>
                        ) : (
                          <>
                            <EmptyState
                              title={intl.formatMessage({
                                id: 'pages.gateway.observability.noFindingTitle',
                                defaultMessage: '该 trace 未命中检测规则',
                              })}
                              description={intl.formatMessage({
                                id: 'pages.gateway.observability.noFindingDescription',
                                defaultMessage:
                                  'trace 未关联 findings；检测结论与执行结果请以请求记录中的安全决策为准。',
                              })}
                            />
                            <div className={styles.center}>
                              <Button
                                type="link"
                                onClick={() =>
                                  history.push('/gateway/requests')
                                }
                              >
                                {intl.formatMessage({
                                  id: 'pages.gateway.observability.goToRequests',
                                  defaultMessage: '前往请求记录',
                                })}
                              </Button>
                            </div>
                          </>
                        ),
                    },
                    {
                      key: 'meta',
                      label: intl.formatMessage({
                        id: 'pages.gateway.observability.tab.meta',
                        defaultMessage: '元数据',
                      }),
                      children: (
                        <Descriptions
                          size="small"
                          bordered
                          column={1}
                          items={[
                            {
                              key: 'id',
                              label: 'trace id',
                              children: (
                                <span className={styles.mono}>
                                  {selected.id}
                                </span>
                              ),
                            },
                            {
                              key: 'session',
                              label: 'session',
                              children: (
                                <span className={styles.mono}>
                                  {selected.session_id ||
                                    intl.formatMessage({
                                      id: 'pages.gateway.observability.ungroupedSession',
                                      defaultMessage: '未分组会话',
                                    })}
                                </span>
                              ),
                            },
                            {
                              key: 'app',
                              label: intl.formatMessage({
                                id: 'pages.gateway.apps.col.app',
                                defaultMessage: '应用',
                              }),
                              children: selected.app_id || '—',
                            },
                            {
                              key: 'model',
                              label: intl.formatMessage({
                                id: 'pages.gateway.requests.col.model',
                                defaultMessage: '模型',
                              }),
                              children: selected.model || '—',
                            },
                            {
                              key: 'status',
                              label: intl.formatMessage({
                                id: 'pages.gateway.apps.col.status',
                                defaultMessage: '状态',
                              }),
                              children: (
                                <TraceStatusTag status={selected.status} />
                              ),
                            },
                            {
                              key: 'started',
                              label: 'started_at',
                              children: (
                                <span className={styles.mono}>
                                  {selected.started_at}
                                </span>
                              ),
                            },
                            {
                              key: 'latency',
                              label: intl.formatMessage({
                                id: 'pages.gateway.observability.totalLatency',
                                defaultMessage: '总延迟',
                              }),
                              children: formatDuration(selected.latency_ms),
                            },
                            {
                              key: 'ttft',
                              label: 'TTFT',
                              children: formatDuration(selected.ttft_ms),
                            },
                          ]}
                        />
                      ),
                    },
                  ]}
                />
              </>
            ) : (
              <div className={styles.detailEmpty}>
                {intl.formatMessage({
                  id: 'pages.gateway.observability.selectTrace',
                  defaultMessage:
                    '选择左侧 trace 查看调用链、Token 与元数据。',
                })}
              </div>
            )}
          </SectionCard>
        </div>
      )}
    </div>
  );
}
