import {
  ReloadOutlined,
  SearchOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { history, useIntl, useParams, useSearchParams } from '@umijs/max';
import {
  Alert,
  App,
  Badge,
  Button,
  DatePicker,
  Descriptions,
  Drawer,
  Empty,
  Grid,
  Input,
  Listy,
  Pagination,
  Segmented,
  Select,
  Skeleton,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import { productNames } from '@/components/AIInventory/model';
import EndpointIdentity, {
  endpointOwnerText,
} from '@/components/EndpointIdentity';
import { PageHeading } from '@/components/SecurityPage';
import {
  listRuntimeEndpoints,
  type RuntimeEndpoint,
} from '@/services/axivow/runtime';
import type {
  SessionEndpointCount,
  SessionQuery,
  SessionRange,
} from '../types';
import { useSessionPage } from '../use-session-page';
import { useSessionRefresh } from '../use-session-refresh';
import {
  type SessionSummaryQuery,
  useSessionSummary,
} from '../use-session-summary';
import {
  productDisplayName,
  toSessionListItem,
  toTerminal,
  toTerminalStatus,
} from './adapters';
import EvidenceDrawer from './EvidenceDrawer';
import SessionDetailBridge from './SessionDetailBridge';
import { useWorkbenchStyles } from './styles';
import type {
  AgentProduct,
  BrowserView,
  EvidenceSelection,
  QuickFilter,
  SessionListItem,
  SessionView,
  Terminal,
} from './types';
import {
  formatDateTime,
  formatRelative,
  statusLabel,
  terminalStatusLabel,
} from './utils';

const PAGE_SIZE = 20;

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** 时间窗口对应的后端范围枚举；仅用于查询签名与快照。 */
function rangeKeyOf(range: [Dayjs, Dayjs]): SessionRange {
  const hours = range[1].diff(range[0], 'hour', true);
  if (hours <= 1) return '1h';
  if (hours <= 24) return '24h';
  if (hours <= 24 * 7) return '7d';
  return '30d';
}

function SessionListPanel({
  sessions,
  total,
  maxPage = 200,
  page,
  loading,
  selectedId,
  onSelect,
  onPageChange,
  empty,
}: {
  sessions: SessionListItem[];
  total: number;
  maxPage?: number;
  page: number;
  loading: boolean;
  selectedId: string;
  onSelect: (id: string) => void;
  onPageChange: (page: number) => void;
  empty: ReactNode;
}) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const paginationTotal = Math.min(total, maxPage * PAGE_SIZE);

  return (
    <>
      <div className={styles.listHead}>
        <strong>
          {intl.formatMessage({
            id: 'pages.runtime.sessions.workbench.listTitle',
            defaultMessage: '会话列表',
          })}
        </strong>
        <span>
          {intl.formatMessage(
            {
              id: 'pages.runtime.sessions.workbench.listSummary',
              defaultMessage: '约 {total} 个 · 第 {page}/{totalPages} 页',
            },
            { total, page, totalPages: pageCount },
          )}
        </span>
      </div>
      <div className={styles.listScroll}>
        {loading ? (
          <Space orientation="vertical" size={10} style={{ width: '100%' }}>
            {['s1', 's2', 's3', 's4', 's5'].map((key) => (
              <div key={key} style={{ padding: '4px 6px' }}>
                <Skeleton active title paragraph={{ rows: 2 }} />
              </div>
            ))}
          </Space>
        ) : sessions.length === 0 ? (
          <div style={{ padding: '36px 12px' }}>{empty}</div>
        ) : (
          <Listy<SessionListItem>
            items={sessions}
            rowKey="id"
            itemRender={(session) => (
              <button
                type="button"
                aria-pressed={session.id === selectedId}
                className={`${styles.sessionRow} ${
                  session.id === selectedId ? styles.sessionRowSelected : ''
                }`}
                onClick={() => onSelect(session.id)}
              >
                <span className={styles.rowHead}>
                  <span
                    className={`${styles.dot} ${
                      session.status === 'active'
                        ? session.anomalyCount > 0
                          ? styles.dotWarn
                          : styles.dotActive
                        : styles.dotEnded
                    }`}
                  />
                  <Tooltip title={session.title}>
                    <span className={styles.rowTitle}>{session.title}</span>
                  </Tooltip>
                  <span className={styles.rowTime}>
                    {formatRelative(session.lastEventAt)}
                  </span>
                </span>
                <span className={styles.rowMeta}>
                  <ProductTag product={session.product} />
                  <EndpointIdentity
                    layout="inline"
                    hostname={session.terminalName}
                    endpointId={session.terminalId}
                    owner={session.terminalOwner}
                  />
                  <span>·</span>
                  <span className={styles.rowMetaText}>{session.osUser}</span>
                </span>
                <span className={styles.rowFoot}>
                  <Tag
                    color={session.status === 'active' ? 'orange' : 'default'}
                    style={{ marginInlineEnd: 0 }}
                  >
                    {statusLabel(session.status)}
                  </Tag>
                  {session.riskCount > 0 ? (
                    <Tag color="orange" style={{ marginInlineEnd: 0 }}>
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.workbench.riskCount',
                          defaultMessage: '风险 {count}',
                        },
                        { count: session.riskCount },
                      )}
                    </Tag>
                  ) : null}
                  {session.blockedCount > 0 ? (
                    <Tag color="red" style={{ marginInlineEnd: 0 }}>
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.workbench.blockedCount',
                          defaultMessage: '阻断 {count}',
                        },
                        { count: session.blockedCount },
                      )}
                    </Tag>
                  ) : null}
                  {session.anomalyCount > 0 ? (
                    <Tag color="gold" style={{ marginInlineEnd: 0 }}>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.workbench.collectionAnomaly',
                        defaultMessage: '采集异常',
                      })}
                    </Tag>
                  ) : null}
                  <Tooltip title={formatDateTime(session.lastEventAt)}>
                    <span>
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.workbench.lastReport',
                          defaultMessage: '最后上报 {time}',
                        },
                        { time: formatRelative(session.lastEventAt) },
                      )}
                    </span>
                  </Tooltip>
                </span>
              </button>
            )}
          />
        )}
      </div>
      {total > 0 ? (
        <div className={styles.paginationBar}>
          <Pagination
            size="small"
            current={page}
            pageSize={PAGE_SIZE}
            total={paginationTotal}
            showSizeChanger={false}
            showLessItems
            onChange={onPageChange}
          />
        </div>
      ) : null}
    </>
  );
}

function TerminalBoard({
  terminals,
  sessions,
  endpointCounts,
  selectedTerminalId,
  onSelectTerminal,
  onOpenSession,
  narrow,
  loading,
}: {
  terminals: Terminal[];
  sessions: SessionListItem[];
  endpointCounts?: Map<string, SessionEndpointCount>;
  selectedTerminalId: string;
  onSelectTerminal: (id: string) => void;
  onOpenSession: (session: SessionListItem) => void;
  narrow: boolean;
  loading?: boolean;
}) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const selected =
    terminals.find((terminal) => terminal.id === selectedTerminalId) ??
    terminals[0];
  const terminalSessions = selected
    ? sessions.filter((session) => session.terminalId === selected.id)
    : [];
  const terminalCount = selected
    ? (endpointCounts?.get(selected.id)?.approx_total ??
      terminalSessions.length)
    : 0;
  const products = [
    ...new Set(terminalSessions.map((session) => session.product)),
  ];
  const ownerLabel = (owner: Terminal['owner']) => {
    const text = endpointOwnerText(owner);
    return text
      ? intl.formatMessage(
          {
            id: 'component.endpointIdentity.owner',
            defaultMessage: '归属：{owner}',
          },
          { owner: text },
        )
      : intl.formatMessage({
          id: 'component.endpointIdentity.unregistered',
          defaultMessage: '归属：未登记',
        });
  };

  return (
    <>
      <div className={styles.listPane}>
        <div className={styles.listHead}>
          <strong>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.terminalsTitle',
              defaultMessage: '终端',
            })}
          </strong>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.workbench.terminalCount',
                defaultMessage: '{count} 台',
              },
              { count: terminals.length },
            )}
          </span>
        </div>
        <div className={styles.listScroll}>
          {loading ? (
            <Space
              orientation="vertical"
              size={10}
              style={{ width: '100%', padding: 8 }}
            >
              {['t1', 't2', 't3'].map((key) => (
                <Skeleton
                  key={key}
                  active
                  title={false}
                  paragraph={{ rows: 2 }}
                />
              ))}
            </Space>
          ) : (
            terminals.map((terminal) => {
              const count =
                endpointCounts?.get(terminal.id)?.approx_total ??
                sessions.filter((session) => session.terminalId === terminal.id)
                  .length;
              return (
                <button
                  key={terminal.id}
                  type="button"
                  className={`${styles.terminalListRow} ${
                    selected?.id === terminal.id
                      ? styles.terminalRowSelected
                      : ''
                  }`}
                  onClick={() => onSelectTerminal(terminal.id)}
                >
                  <span className={styles.terminalHead}>
                    <Badge
                      status={
                        terminal.status === 'online' ? 'success' : 'default'
                      }
                    />
                    {terminal.hostname}
                    <Tag
                      color={terminal.status === 'online' ? 'green' : 'orange'}
                      style={{ marginInlineStart: 'auto' }}
                    >
                      {terminalStatusLabel(terminal.status)}
                    </Tag>
                  </span>
                  <span className={styles.rowMeta}>
                    <span>{terminal.os}</span>
                    <span>·</span>
                    <span>{ownerLabel(terminal.owner)}</span>
                    <span>·</span>
                    <span>
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.workbench.sessionCount',
                          defaultMessage: '{count} 个会话',
                        },
                        { count },
                      )}
                    </span>
                  </span>
                  <span className={styles.rowFoot}>
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.workbench.lastReport',
                        defaultMessage: '最后上报 {time}',
                      },
                      { time: formatRelative(terminal.lastReportAt) },
                    )}
                  </span>
                </button>
              );
            })
          )}
        </div>
      </div>

      <div className={styles.detailPane}>
        {selected ? (
          <div className={styles.terminalDetail}>
            {narrow ? (
              <Select
                value={selected.id}
                options={terminals.map((terminal) => ({
                  value: terminal.id,
                  label: `${terminal.hostname} · ${terminalStatusLabel(
                    terminal.status,
                  )}`,
                }))}
                onChange={onSelectTerminal}
                style={{ width: '100%' }}
              />
            ) : null}
            <div>
              <h2 className={styles.title}>{selected.hostname}</h2>
              <div className={styles.headerTags}>
                <Badge
                  status={selected.status === 'online' ? 'success' : 'default'}
                  text={
                    <Tag
                      color={selected.status === 'online' ? 'green' : 'orange'}
                    >
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.workbench.terminalWithStatus',
                          defaultMessage: '终端{status}',
                        },
                        { status: terminalStatusLabel(selected.status) },
                      )}
                    </Tag>
                  }
                />
                {selected.products.map((product) => (
                  <ProductTag key={product} product={product} />
                ))}
              </div>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {ownerLabel(selected.owner)}
              </Typography.Text>
              <Descriptions
                size="small"
                column={{ xs: 1, md: 2, xl: 3 }}
                style={{ marginTop: 12 }}
                items={[
                  {
                    key: 'id',
                    label: intl.formatMessage({
                      id: 'pages.runtime.sessions.workbench.terminalId',
                      defaultMessage: '终端 ID',
                    }),
                    children: selected.id,
                  },
                  {
                    key: 'ip',
                    label: intl.formatMessage({
                      id: 'pages.runtime.sessions.workbench.ip',
                      defaultMessage: 'IP',
                    }),
                    children: selected.ip,
                  },
                  {
                    key: 'os',
                    label: intl.formatMessage({
                      id: 'pages.runtime.sessions.workbench.os',
                      defaultMessage: '系统',
                    }),
                    children: `${selected.os} · ${selected.arch}`,
                  },
                  {
                    key: 'last',
                    label: intl.formatMessage({
                      id: 'pages.runtime.sessions.workbench.lastReportLabel',
                      defaultMessage: '最后上报',
                    }),
                    children: formatDateTime(selected.lastReportAt),
                  },
                  {
                    key: 'sessions',
                    label: intl.formatMessage({
                      id: 'pages.runtime.sessions.workbench.scopeSessions',
                      defaultMessage: '当前范围会话',
                    }),
                    children: intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.workbench.sessionCount',
                        defaultMessage: '{count} 个会话',
                      },
                      { count: terminalCount },
                    ),
                  },
                ]}
              />
            </div>

            {terminalCount > terminalSessions.length ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.workbench.listTruncated',
                    defaultMessage:
                      '当前范围共 {total} 个会话，列表展示最近 {shown} 个。',
                  },
                  { total: terminalCount, shown: terminalSessions.length },
                )}
              </Typography.Text>
            ) : null}

            {products.length === 0 ? (
              <Empty
                description={intl.formatMessage({
                  id: 'pages.runtime.sessions.workbench.noTerminalSessions',
                  defaultMessage: '当前时间范围内没有该终端的会话',
                })}
              />
            ) : (
              products.map((product) => {
                const productSessions = terminalSessions.filter(
                  (session) => session.product === product,
                );
                return (
                  <div key={product} className={styles.terminalAgent}>
                    <div className={styles.terminalAgentHead}>
                      <ProductTag product={product} />
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 12 }}
                      >
                        {intl.formatMessage(
                          {
                            id: 'pages.runtime.sessions.workbench.sessionCount',
                            defaultMessage: '{count} 个会话',
                          },
                          { count: productSessions.length },
                        )}
                      </Typography.Text>
                    </div>
                    {productSessions.map((session) => (
                      <button
                        key={session.id}
                        type="button"
                        className={styles.terminalSessionRow}
                        onClick={() => onOpenSession(session)}
                      >
                        <span
                          className={`${styles.dot} ${
                            session.status === 'active'
                              ? styles.dotActive
                              : styles.dotEnded
                          }`}
                        />
                        <span className={styles.terminalSessionTitle}>
                          {session.title}
                        </span>
                        <span className={styles.rowMeta}>{session.osUser}</span>
                        <Tag
                          color={
                            session.status === 'active' ? 'orange' : 'default'
                          }
                          style={{ marginInlineEnd: 0 }}
                        >
                          {statusLabel(session.status)}
                        </Tag>
                        {session.riskCount > 0 ? (
                          <Tag color="orange" style={{ marginInlineEnd: 0 }}>
                            {intl.formatMessage(
                              {
                                id: 'pages.runtime.sessions.workbench.riskCount',
                                defaultMessage: '风险 {count}',
                              },
                              { count: session.riskCount },
                            )}
                          </Tag>
                        ) : null}
                      </button>
                    ))}
                  </div>
                );
              })
            )}
          </div>
        ) : (
          <div className={styles.placeholder}>
            <Empty
              description={intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.selectTerminal',
                defaultMessage: '选择终端查看会话',
              })}
            />
          </div>
        )}
      </div>
    </>
  );
}

/**
 * 终端视图的数据层：按当前筛选（不计顶部终端筛选）取会话分组计数，
 * 并为选中的终端加载该范围内最近的会话。
 */
function TerminalBoardData({
  query,
  summaryQuery,
  endpoints,
  selectedTerminalId,
  onSelectTerminal,
  onOpenSession,
  narrow,
}: {
  query: SessionQuery;
  summaryQuery: SessionSummaryQuery;
  endpoints: RuntimeEndpoint[];
  selectedTerminalId: string;
  onSelectTerminal: (id: string) => void;
  onOpenSession: (session: SessionListItem) => void;
  narrow: boolean;
}) {
  const effectiveTerminalId = selectedTerminalId || endpoints[0]?.id || '';

  useEffect(() => {
    if (!selectedTerminalId && endpoints.length) {
      onSelectTerminal(endpoints[0].id);
    }
  }, [selectedTerminalId, endpoints, onSelectTerminal]);

  const summaryState = useSessionSummary(summaryQuery);
  const pageQuery = useMemo<SessionQuery>(
    () => ({
      ...query,
      endpointId: effectiveTerminalId || undefined,
      page: 1,
      pageSize: 100,
    }),
    [query, effectiveTerminalId],
  );
  const pageState = useSessionPage(pageQuery);
  const endpointById = useMemo(
    () => new Map(endpoints.map((endpoint) => [endpoint.id, endpoint])),
    [endpoints],
  );
  const items = useMemo(
    () =>
      (pageState.data?.items ?? []).map((item) =>
        toSessionListItem(item, endpointById.get(item.endpoint_id)),
      ),
    [pageState.data?.items, endpointById],
  );
  const terminals = useMemo(
    () =>
      endpoints.map((endpoint) =>
        toTerminal(
          endpoint,
          items.filter((session) => session.terminalId === endpoint.id),
        ),
      ),
    [endpoints, items],
  );
  const endpointCounts = useMemo(
    () =>
      new Map<string, SessionEndpointCount>(
        (summaryState.data?.endpoint_counts ?? []).map((count) => [
          count.endpoint_id,
          count,
        ]),
      ),
    [summaryState.data],
  );

  return (
    <TerminalBoard
      terminals={terminals}
      sessions={items}
      endpointCounts={endpointCounts}
      selectedTerminalId={effectiveTerminalId}
      onSelectTerminal={onSelectTerminal}
      onOpenSession={onOpenSession}
      narrow={narrow}
      loading={pageState.loading && !pageState.data}
    />
  );
}

/** Agent 会话重设计原型：筛选、会话列表 / 终端视图与四页签详情。 */
export default function SessionWorkbench() {
  const intl = useIntl();
  const { message } = App.useApp();
  const { styles } = useWorkbenchStyles();
  const screens = Grid.useBreakpoint();
  const narrow = screens.lg === false;

  const quickFilters: Array<{ value: QuickFilter; label: string }> = [
    {
      value: 'all',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workbench.quick.all',
        defaultMessage: '全部会话',
      }),
    },
    {
      value: 'active',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workbench.quick.active',
        defaultMessage: '进行中',
      }),
    },
    {
      value: 'ended',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workbench.quick.ended',
        defaultMessage: '已结束',
      }),
    },
    {
      value: 'risky',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workbench.quick.risky',
        defaultMessage: '有风险',
      }),
    },
    {
      value: 'anomaly',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workbench.quick.anomaly',
        defaultMessage: '采集异常',
      }),
    },
  ];

  const route = useParams<{ id?: string }>();
  const [searchParams, setSearchParams] = useSearchParams();

  const initialSession = route.id || searchParams.get('session') || '';
  const initialEvent = searchParams.get('event') ?? undefined;

  // null 表示不按时间筛选（全部时间）。时间窗口的默认上界不能固定在
  // 页面打开时刻，否则之后产生的新会话永远落在窗口之外。
  const [range, setRange] = useState<[Dayjs, Dayjs] | null>(null);
  const [terminalId, setTerminalId] = useState('');
  const [product, setProduct] = useState<AgentProduct | ''>('');
  const [userId, setUserId] = useState('');
  const [quick, setQuick] = useState<QuickFilter>('all');
  const [search, setSearch] = useState('');
  const [searchInput, setSearchInput] = useState('');
  const [view, setView] = useState<BrowserView>('sessions');
  const [page, setPage] = useState(1);

  const [selectedId, setSelectedId] = useState(initialSession);
  const [activeTab, setActiveTab] = useState<SessionView>('replay');
  const [focusItemId, setFocusItemId] = useState<string | undefined>(
    initialEvent,
  );
  const [evidence, setEvidence] = useState<EvidenceSelection | null>(null);
  const [listDrawerOpen, setListDrawerOpen] = useState(false);
  const [terminalFocus, setTerminalFocus] = useState('');
  const [refreshToken, setRefreshToken] = useState(0);
  const [lastRefreshAt, setLastRefreshAt] = useState(new Date());

  useEffect(() => {
    if (route.id) setSelectedId(route.id);
  }, [route.id]);

  // 搜索输入防抖后才作为服务端查询条件，避免每次按键都发起请求。
  useEffect(() => {
    const timer = window.setTimeout(() => {
      const next = searchInput.trim();
      setSearch((current) => {
        if (current === next) return current;
        setPage(1);
        return next;
      });
    }, 300);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  const endpointState = useSessionRefresh('runtime-endpoints', () =>
    listRuntimeEndpoints(),
  );
  const endpoints = endpointState.data?.items ?? [];
  const endpointById = useMemo(
    () => new Map(endpoints.map((endpoint) => [endpoint.id, endpoint])),
    [endpoints],
  );

  const query = useMemo<SessionQuery>(() => {
    // 未选择时间范围时不传 from/to：下界由 useSessionPage 按 range 推导，
    // 上界交给后端取快照 as_of（服务端当前时间），刷新后即可看到最新会话。
    // '30d' 只是后端允许的最大窗口。
    const rangeKey: SessionRange = range ? rangeKeyOf(range) : '30d';
    return {
      page,
      pageSize: PAGE_SIZE,
      range: rangeKey,
      from: range?.[0].toISOString(),
      to: range?.[1].toISOString(),
      endpointId: terminalId || undefined,
      agentProduct: product || undefined,
      osUserId: userId || undefined,
      status:
        quick === 'active' ? 'active' : quick === 'ended' ? 'ended' : 'all',
      risk: quick === 'risky' ? 'risk' : quick === 'anomaly' ? 'gap' : 'all',
      order: 'recent',
      search: search || undefined,
    };
  }, [page, range, terminalId, product, userId, quick, search]);

  const summaryQuery = useMemo(
    () => ({
      range: query.range,
      from: query.from,
      to: query.to,
      endpointId: query.endpointId,
      agentProduct: query.agentProduct,
      osUserId: query.osUserId,
      status: query.status,
      risk: query.risk,
      search: query.search,
    }),
    [query],
  );

  const pageState = useSessionPage(query);
  const summaryState = useSessionSummary(summaryQuery);

  const items = useMemo(
    () =>
      (pageState.data?.items ?? []).map((item) =>
        toSessionListItem(item, endpointById.get(item.endpoint_id)),
      ),
    [pageState.data?.items, endpointById],
  );

  useEffect(() => {
    if (pageState.data) setLastRefreshAt(new Date());
  }, [pageState.data]);

  const selectedSession = useMemo(
    () => items.find((session) => session.id === selectedId),
    [items, selectedId],
  );

  // 终端视图按同一时间/用户/产品筛选统计，但不叠加顶部终端筛选，
  // 否则选中终端后其他终端会被当作 0。
  const terminalViewQuery = useMemo<SessionQuery>(
    () => ({ ...query, endpointId: undefined, page: 1, pageSize: 100 }),
    [query],
  );
  const terminalSummaryQuery = useMemo<SessionSummaryQuery>(
    () => ({
      range: terminalViewQuery.range,
      from: terminalViewQuery.from,
      to: terminalViewQuery.to,
      agentProduct: terminalViewQuery.agentProduct,
      osUserId: terminalViewQuery.osUserId,
      status: terminalViewQuery.status,
      risk: terminalViewQuery.risk,
      search: terminalViewQuery.search,
    }),
    [terminalViewQuery],
  );

  const userOptions = useMemo(() => {
    const values = new Set(
      items.map((session) => session.osUser).filter(Boolean),
    );
    if (userId) values.add(userId);
    return [...values].sort().map((value) => ({ value, label: value }));
  }, [items, userId]);

  const productOptions = useMemo(
    () =>
      Object.entries(productNames).map(([value, label]) => ({ value, label })),
    [],
  );

  const counts = {
    total: summaryState.data?.approx_total ?? pageState.data?.approx_total ?? 0,
    active: summaryState.data?.approx_active ?? 0,
    ended: summaryState.data?.approx_ended,
    risky: summaryState.data?.approx_risky ?? 0,
    anomaly: summaryState.data?.approx_coverage_gaps ?? 0,
  };
  const total =
    summaryState.data?.approx_total ?? pageState.data?.approx_total ?? 0;
  const currentPage = pageState.data?.page ?? page;
  const refreshing = pageState.fetching || summaryState.loading;

  useEffect(() => {
    // 翻页请求期间 data 仍是 keepPreviousData 保留的上一页占位数据，
    // 只有真实响应才能表示服务端夹页；否则会把页码改回旧页并连带
    // 取消刚发出的新页请求（表现为 axios "canceled"）。
    if (!pageState.data || pageState.isPlaceholder) return;
    if (pageState.data.page !== page) setPage(pageState.data.page);
  }, [pageState.data, pageState.isPlaceholder, page]);

  // 选中的会话不在当前页（翻页或时间/筛选变化）时回到当前页第一行；
  // 深链 /runtime/sessions/:id 打开时保留该会话，即使它不在列表中。
  useEffect(() => {
    if (!items.length) return;
    if (items.some((session) => session.id === selectedId)) return;
    if (route.id) return;
    const first =
      items.find((session) => session.status === 'active') ?? items[0];
    if (!first) return;
    setSelectedId(first.id);
    const next = new URLSearchParams(searchParams);
    next.set('session', first.id);
    history.replace(`/runtime/sessions?${next.toString()}`);
  }, [items, selectedId, route.id, searchParams]);

  const selectSession = useCallback(
    (sessionId: string) => {
      setSelectedId(sessionId);
      setActiveTab('replay');
      setFocusItemId(undefined);
      setEvidence(null);
      setListDrawerOpen(false);
      const next = new URLSearchParams(searchParams);
      next.set('session', sessionId);
      next.delete('event');
      if (route.id) {
        history.push(`/runtime/sessions?${next.toString()}`);
      } else {
        setSearchParams(next, { replace: true });
      }
    },
    [route.id, searchParams, setSearchParams],
  );

  const openSessionFromTerminal = useCallback(
    (session: SessionListItem) => {
      setTerminalId(session.terminalId);
      setView('sessions');
      setQuick('all');
      selectSession(session.id);
    },
    [selectSession],
  );

  const jumpToItem = useCallback((itemId: string) => {
    setActiveTab('replay');
    setFocusItemId(undefined);
    window.setTimeout(() => setFocusItemId(itemId), 30);
  }, []);

  const copyLink = async () => {
    if (!selectedId) return;
    const url = new URL(
      `/runtime/sessions/${selectedId}`,
      window.location.origin,
    );
    if (focusItemId) url.searchParams.set('event', focusItemId);
    try {
      await navigator.clipboard.writeText(url.toString());
      message.success(
        focusItemId
          ? intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.copiedWithEvent',
              defaultMessage: '已复制会话链接，并定位到当前事件',
            })
          : intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.copied',
              defaultMessage: '已复制会话链接',
            }),
      );
    } catch {
      message.warning(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workbench.clipboardUnavailable',
          defaultMessage: '当前环境无法访问剪贴板，请手动复制地址栏链接',
        }),
      );
    }
  };

  const refresh = () => {
    pageState.refresh();
    summaryState.refresh();
    endpointState.refresh();
    setRefreshToken((value) => value + 1);
  };

  const handleSearch = (value: string) => {
    const next = value.trim();
    setSearchInput(next);
    setSearch(next);
    setPage(1);
    if (UUID_PATTERN.test(next)) {
      history.push(`/runtime/sessions/${next}`);
    }
  };

  const handleRangeChange = (values?: [Dayjs | null, Dayjs | null] | null) => {
    const [from, to] = values ?? [];
    if (!from || !to) {
      // 清除时间范围即回到“全部会话”，不再按时间筛选。
      setRange(null);
      setPage(1);
      return;
    }
    if (to.diff(from, 'day', true) > 30) {
      message.warning(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workbench.rangeTooWide',
          defaultMessage: '查询时间范围不能超过 30 天',
        }),
      );
      return;
    }
    setRange([from, to]);
    setPage(1);
  };

  const clearFilters = () => {
    setRange(null);
    setTerminalId('');
    setProduct('');
    setUserId('');
    setSearch('');
    setSearchInput('');
    setQuick('all');
    setPage(1);
  };

  const widenRange = () => {
    if (!range) return;
    setRange([dayjs().subtract(30, 'day'), range[1]]);
    setPage(1);
  };

  const maxPage = pageState.data?.max_page ?? 200;
  const listPanel = (
    <SessionListPanel
      sessions={items}
      total={total}
      maxPage={maxPage}
      page={currentPage}
      loading={pageState.loading && !pageState.data}
      selectedId={selectedId}
      onSelect={selectSession}
      onPageChange={(next) => setPage(next)}
      empty={
        <Empty
          description={
            pageState.error ??
            intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.empty',
              defaultMessage: '当前筛选下没有会话',
            })
          }
        >
          <Space>
            <Button size="small" onClick={clearFilters}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.clearFilters',
                defaultMessage: '清除筛选',
              })}
            </Button>
            <Button
              size="small"
              disabled={!range || range[1].diff(range[0], 'day', true) >= 30}
              onClick={widenRange}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.widenRange',
                defaultMessage: '扩大时间范围',
              })}
            </Button>
          </Space>
        </Empty>
      }
    />
  );

  const activeFilterChips = [
    terminalId ? (
      <Tag key="terminal" closable onClose={() => setTerminalId('')}>
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessions.workbench.terminalChip',
            defaultMessage: '终端 {name}',
          },
          { name: endpointById.get(terminalId)?.hostname ?? terminalId },
        )}
      </Tag>
    ) : null,
    product ? (
      <Tag key="product" closable onClose={() => setProduct('')}>
        {productDisplayName(product)}
      </Tag>
    ) : null,
    userId ? (
      <Tag key="user" closable onClose={() => setUserId('')}>
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessions.workbench.userChip',
            defaultMessage: '用户 {user}',
          },
          { user: userId },
        )}
      </Tag>
    ) : null,
    search ? (
      <Tag
        key="search"
        closable
        onClose={() => {
          setSearch('');
          setSearchInput('');
        }}
      >
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessions.workbench.searchChip',
            defaultMessage: '搜索 “{query}”',
          },
          { query: search },
        )}
      </Tag>
    ) : null,
  ].filter(Boolean);

  return (
    <div className={styles.page}>
      <PageHeading
        icon={<ThunderboltOutlined />}
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.workbench.title',
          defaultMessage: 'Agent 会话',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.runtime.sessions.workbench.subtitle',
          defaultMessage:
            '定位会话、回放 Agent 行为，查看 AI 实时研判与处置结果，并回查原始证据。',
        })}
        actions={
          <Space size={8} wrap>
            <Segmented
              aria-label={intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.viewLabel',
                defaultMessage: '页面视图',
              })}
              value={view}
              onChange={(value) => setView(value as BrowserView)}
              options={[
                {
                  value: 'sessions',
                  label: intl.formatMessage({
                    id: 'pages.runtime.sessions.workbench.view.sessions',
                    defaultMessage: '按会话',
                  }),
                },
                {
                  value: 'terminals',
                  label: intl.formatMessage({
                    id: 'pages.runtime.sessions.workbench.view.terminals',
                    defaultMessage: '按终端',
                  }),
                },
              ]}
            />
            <Button
              icon={<ReloadOutlined />}
              loading={refreshing}
              onClick={refresh}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          </Space>
        }
      />
      <div className={styles.filterCard}>
        <div className={styles.filterRow}>
          <DatePicker.RangePicker
            showTime={{ format: 'HH:mm' }}
            format="MM-DD HH:mm"
            allowClear
            placeholder={[
              intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.allTime',
                defaultMessage: '全部时间',
              }),
              intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.allTime',
                defaultMessage: '全部时间',
              }),
            ]}
            value={range}
            presets={[
              {
                label: intl.formatMessage({
                  id: 'pages.runtime.sessions.range.1h',
                  defaultMessage: '近 1 小时',
                }),
                value: [dayjs().subtract(1, 'hour'), dayjs()],
              },
              {
                label: intl.formatMessage({
                  id: 'pages.runtime.sessions.range.24h',
                  defaultMessage: '近 24 小时',
                }),
                value: [dayjs().subtract(24, 'hour'), dayjs()],
              },
              {
                label: intl.formatMessage({
                  id: 'pages.runtime.sessions.range.7d',
                  defaultMessage: '近 7 天',
                }),
                value: [dayjs().subtract(7, 'day'), dayjs()],
              },
            ]}
            onChange={handleRangeChange}
            style={{ width: 300 }}
          />
          <Select
            allowClear
            aria-label={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.terminal',
              defaultMessage: '终端',
            })}
            placeholder={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.allTerminals',
              defaultMessage: '全部终端',
            })}
            value={terminalId || undefined}
            options={endpoints.map((endpoint) => ({
              value: endpoint.id,
              label: `${endpoint.hostname || endpoint.id} · ${terminalStatusLabel(
                toTerminalStatus(endpoint.status),
              )}`,
            }))}
            onChange={(value) => {
              setTerminalId(value ?? '');
              setPage(1);
            }}
            style={{ width: 190 }}
          />
          <Select
            allowClear
            aria-label={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.agentProduct',
              defaultMessage: 'Agent 产品',
            })}
            placeholder={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.allAgents',
              defaultMessage: '全部 Agent',
            })}
            showSearch={{ optionFilterProp: 'label' }}
            value={product || undefined}
            options={productOptions}
            onChange={(value) => {
              setProduct((value as AgentProduct) ?? '');
              setPage(1);
            }}
            style={{ width: 160 }}
          />
          <Select
            allowClear
            aria-label={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.user',
              defaultMessage: '用户',
            })}
            placeholder={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.allUsers',
              defaultMessage: '全部用户',
            })}
            value={userId || undefined}
            options={userOptions}
            onChange={(value) => {
              setUserId(value ?? '');
              setPage(1);
            }}
            style={{ width: 140 }}
          />
          <Input.Search
            allowClear
            aria-label={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.searchLabel',
              defaultMessage: '搜索会话',
            })}
            enterButton={
              <span>
                <SearchOutlined />{' '}
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.workbench.search',
                  defaultMessage: '搜索',
                })}
              </span>
            }
            placeholder={intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.searchPlaceholder',
              defaultMessage:
                '搜索标题 / 会话 ID / 终端 / 用户；完整 ID 可直接打开',
            })}
            value={searchInput}
            onChange={(event) => setSearchInput(event.target.value)}
            onSearch={handleSearch}
            style={{ flex: 1, minWidth: 280 }}
          />
          {narrow ? (
            <Button onClick={() => setListDrawerOpen(true)}>
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.workbench.sessionListButton',
                  defaultMessage: '会话列表 {total}',
                },
                { total },
              )}
            </Button>
          ) : null}
        </div>

        <div className={styles.summaryBar}>
          {quickFilters.map((filter) => {
            const count =
              filter.value === 'all'
                ? counts.total
                : filter.value === 'active'
                  ? counts.active
                  : filter.value === 'ended'
                    ? counts.ended
                    : filter.value === 'risky'
                      ? counts.risky
                      : counts.anomaly;
            return (
              <Tag.CheckableTag
                key={filter.value}
                checked={quick === filter.value}
                className={styles.summaryTag}
                onChange={(checked) => {
                  setQuick(checked ? filter.value : 'all');
                  setPage(1);
                }}
              >
                {filter.label}
                <span className={styles.summaryCount}>
                  {typeof count === 'number' ? count : '—'}
                </span>
              </Tag.CheckableTag>
            );
          })}
          <span className={styles.filterSpacer} />
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.workbench.dataSnapshot',
                defaultMessage: '数据快照 {time}',
              },
              {
                time: formatDateTime(
                  pageState.data?.as_of ?? lastRefreshAt.toISOString(),
                ),
              },
            )}
          </Typography.Text>
        </div>

        <div className={styles.activeFilterBar}>
          <span>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.currentFilters',
              defaultMessage: '当前筛选',
            })}
          </span>
          {range ? (
            <Tag color="blue">{`${range[0].format(
              'MM-DD HH:mm',
            )} – ${range[1].format('MM-DD HH:mm')}`}</Tag>
          ) : (
            <Tag color="blue">
              {intl.formatMessage({
                id: 'pages.runtime.sessions.workbench.allTime',
                defaultMessage: '全部时间',
              })}
            </Tag>
          )}
          {activeFilterChips}
          {quick !== 'all' ? (
            <Tag color="blue">
              {quickFilters.find((filter) => filter.value === quick)?.label}
            </Tag>
          ) : null}
          <Button
            type="link"
            size="small"
            style={{ paddingInline: 4, height: 20 }}
            onClick={clearFilters}
          >
            {intl.formatMessage({
              id: 'pages.runtime.sessions.workbench.clearFilters',
              defaultMessage: '清除筛选',
            })}
          </Button>
        </div>
      </div>

      {pageState.error && pageState.data ? (
        <Alert
          banner
          showIcon
          title={intl.formatMessage(
            {
              id: 'pages.runtime.sessions.workbench.refreshFailed',
              defaultMessage: '刷新失败，显示的是上一次数据：{error}',
            },
            { error: pageState.error },
          )}
          type="warning"
        />
      ) : null}
      {summaryState.error ? (
        <Alert
          showIcon
          title={intl.formatMessage(
            {
              id: 'pages.runtime.sessions.workbench.summaryUnavailable',
              defaultMessage: '摘要计数不可用：{error}',
            },
            { error: summaryState.error },
          )}
          type="warning"
        />
      ) : null}

      <div className={`${styles.main} ${narrow ? styles.mainNarrow : ''}`}>
        {narrow ? null : view === 'sessions' ? (
          <div className={styles.listPane}>{listPanel}</div>
        ) : (
          <TerminalBoardData
            query={terminalViewQuery}
            summaryQuery={terminalSummaryQuery}
            endpoints={endpoints}
            selectedTerminalId={terminalFocus}
            onSelectTerminal={setTerminalFocus}
            onOpenSession={openSessionFromTerminal}
            narrow={false}
          />
        )}

        {view === 'sessions' ? (
          <div className={styles.detailPane}>
            {refreshing ? <div className={styles.progressLine} /> : null}
            {selectedId ? (
              <SessionDetailBridge
                sessionId={selectedId}
                item={selectedSession}
                activeTab={activeTab}
                focusItemId={focusItemId}
                refreshToken={refreshToken}
                onTabChange={setActiveTab}
                onSelectEvidence={setEvidence}
                onCopyLink={copyLink}
                onViewTerminal={() => {
                  if (!selectedSession?.terminalId) {
                    message.info(
                      intl.formatMessage({
                        id: 'pages.runtime.sessions.workbench.noTerminalReported',
                        defaultMessage: '该会话未上报终端',
                      }),
                    );
                    return;
                  }
                  setTerminalFocus(selectedSession.terminalId);
                  setView('terminals');
                  setListDrawerOpen(false);
                }}
                onJumpToItem={jumpToItem}
                onOpenCoverage={() => setActiveTab('coverage')}
              />
            ) : (
              <div className={styles.placeholder}>
                <Empty
                  description={intl.formatMessage({
                    id: 'pages.runtime.sessions.workbench.workspaceEmpty',
                    defaultMessage:
                      '选择左侧会话，查看回放、执行链路与安全研判',
                  })}
                />
              </div>
            )}
          </div>
        ) : narrow ? (
          <TerminalBoardData
            query={terminalViewQuery}
            summaryQuery={terminalSummaryQuery}
            endpoints={endpoints}
            selectedTerminalId={terminalFocus}
            onSelectTerminal={setTerminalFocus}
            onOpenSession={openSessionFromTerminal}
            narrow
          />
        ) : null}
      </div>

      <Drawer
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.workbench.listTitle',
          defaultMessage: '会话列表',
        })}
        placement="left"
        size={380}
        open={listDrawerOpen}
        onClose={() => setListDrawerOpen(false)}
        styles={{
          body: { padding: 0, display: 'flex', flexDirection: 'column' },
        }}
      >
        {listPanel}
      </Drawer>

      <EvidenceDrawer selection={evidence} onClose={() => setEvidence(null)} />
    </div>
  );
}
