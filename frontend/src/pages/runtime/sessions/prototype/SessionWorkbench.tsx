import {
  ReloadOutlined,
  SearchOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { history, useParams, useSearchParams } from '@umijs/max';
import {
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
import { PageHeading } from '@/components/SecurityPage';
import { getSessionDetail, productLabel, SESSIONS, TERMINALS } from './data';
import EvidenceDrawer from './EvidenceDrawer';
import SessionDetailPanel from './SessionDetailPanel';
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
  formatTime,
  statusLabel,
  terminalStatusLabel,
} from './utils';

const PAGE_SIZE = 6;

const QUICK_FILTERS: Array<{ value: QuickFilter; label: string }> = [
  { value: 'all', label: '全部会话' },
  { value: 'active', label: '进行中' },
  { value: 'risky', label: '有风险' },
  { value: 'blocked', label: '已阻断' },
  { value: 'anomaly', label: '采集异常' },
];

const PRODUCT_OPTIONS = [
  { value: 'claude-code', label: 'Claude Code' },
  { value: 'openclaw', label: 'OpenClaw' },
];

const USER_OPTIONS = [
  ...new Set(SESSIONS.map((session) => session.osUser)),
].map((value) => ({ value, label: value }));

function matchesSearch(session: SessionListItem, query: string): boolean {
  const value = query.trim().toLowerCase();
  if (!value) return true;
  return (
    session.title.toLowerCase().includes(value) ||
    session.id.toLowerCase().includes(value) ||
    session.shortId.toLowerCase().includes(value) ||
    session.terminalName.toLowerCase().includes(value) ||
    session.osUser.toLowerCase().includes(value)
  );
}

function matchesQuick(session: SessionListItem, quick: QuickFilter): boolean {
  switch (quick) {
    case 'active':
      return session.status === 'active';
    case 'risky':
      return session.riskCount > 0;
    case 'blocked':
      return session.blockedCount > 0;
    case 'anomaly':
      return session.anomalyCount > 0;
    default:
      return true;
  }
}

function SessionListPanel({
  sessions,
  total,
  page,
  loading,
  selectedId,
  onSelect,
  onPageChange,
  empty,
}: {
  sessions: SessionListItem[];
  total: number;
  page: number;
  loading: boolean;
  selectedId: string;
  onSelect: (id: string) => void;
  onPageChange: (page: number) => void;
  empty: ReactNode;
}) {
  const { styles } = useWorkbenchStyles();
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE));

  return (
    <>
      <div className={styles.listHead}>
        <strong>会话列表</strong>
        <span>
          共 {total} 个 · 第 {page}/{pageCount} 页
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
                  <Tooltip
                    title={`${session.terminalName} · ${session.terminalId}`}
                  >
                    <span className={styles.rowMetaText}>
                      {session.terminalName}
                    </span>
                  </Tooltip>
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
                      风险 {session.riskCount}
                    </Tag>
                  ) : null}
                  {session.blockedCount > 0 ? (
                    <Tag color="red" style={{ marginInlineEnd: 0 }}>
                      阻断 {session.blockedCount}
                    </Tag>
                  ) : null}
                  {session.anomalyCount > 0 ? (
                    <Tag color="gold" style={{ marginInlineEnd: 0 }}>
                      采集异常
                    </Tag>
                  ) : null}
                  <Tooltip title={formatDateTime(session.lastEventAt)}>
                    <span>最后上报 {formatRelative(session.lastEventAt)}</span>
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
            total={total}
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
  selectedTerminalId,
  onSelectTerminal,
  onOpenSession,
  narrow,
}: {
  terminals: Terminal[];
  sessions: SessionListItem[];
  selectedTerminalId: string;
  onSelectTerminal: (id: string) => void;
  onOpenSession: (session: SessionListItem) => void;
  narrow: boolean;
}) {
  const { styles } = useWorkbenchStyles();
  const selected =
    terminals.find((terminal) => terminal.id === selectedTerminalId) ??
    terminals[0];
  const terminalSessions = selected
    ? sessions.filter((session) => session.terminalId === selected.id)
    : [];
  const products = [
    ...new Set(terminalSessions.map((session) => session.product)),
  ];

  return (
    <>
      <div className={styles.listPane}>
        <div className={styles.listHead}>
          <strong>终端</strong>
          <span>{terminals.length} 台</span>
        </div>
        <div className={styles.listScroll}>
          {terminals.map((terminal) => {
            const count = sessions.filter(
              (session) => session.terminalId === terminal.id,
            ).length;
            return (
              <button
                key={terminal.id}
                type="button"
                className={`${styles.terminalListRow} ${
                  selected?.id === terminal.id ? styles.terminalRowSelected : ''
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
                  <span>{count} 个会话</span>
                </span>
                <span className={styles.rowFoot}>
                  最后上报 {formatRelative(terminal.lastReportAt)}
                </span>
              </button>
            );
          })}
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
                      终端{terminalStatusLabel(selected.status)}
                    </Tag>
                  }
                />
                {selected.products.map((product) => (
                  <ProductTag key={product} product={product} />
                ))}
              </div>
              <Descriptions
                size="small"
                column={{ xs: 1, md: 2, xl: 3 }}
                style={{ marginTop: 12 }}
                items={[
                  { key: 'id', label: '终端 ID', children: selected.id },
                  { key: 'ip', label: 'IP', children: selected.ip },
                  {
                    key: 'os',
                    label: '系统',
                    children: `${selected.os} · ${selected.arch}`,
                  },
                  {
                    key: 'last',
                    label: '最后上报',
                    children: formatDateTime(selected.lastReportAt),
                  },
                  {
                    key: 'sessions',
                    label: '当前范围会话',
                    children: `${terminalSessions.length} 个`,
                  },
                ]}
              />
            </div>

            {products.length === 0 ? (
              <Empty description="当前时间范围内没有该终端的会话" />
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
                        {productSessions.length} 个会话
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
                            风险 {session.riskCount}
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
            <Empty description="选择终端查看会话" />
          </div>
        )}
      </div>
    </>
  );
}

/** Agent 会话重设计原型：筛选、会话列表 / 终端视图与四页签详情。 */
export default function SessionWorkbench() {
  const { message } = App.useApp();
  const { styles } = useWorkbenchStyles();
  const screens = Grid.useBreakpoint();
  const narrow = screens.lg === false;

  const route = useParams<{ id?: string }>();
  const [searchParams, setSearchParams] = useSearchParams();

  const initialSession =
    route.id || searchParams.get('session') || SESSIONS[0]?.id || '';
  const initialEvent = searchParams.get('event') ?? undefined;

  const [range, setRange] = useState<[Dayjs, Dayjs]>([
    dayjs().subtract(24, 'hour'),
    dayjs(),
  ]);
  const [terminalId, setTerminalId] = useState('');
  const [product, setProduct] = useState<AgentProduct | ''>('');
  const [userId, setUserId] = useState('');
  const [quick, setQuick] = useState<QuickFilter>('all');
  const [search, setSearch] = useState('');
  const [view, setView] = useState<BrowserView>('sessions');
  const [page, setPage] = useState(1);

  const [selectedId, setSelectedId] = useState(initialSession);
  const [activeTab, setActiveTab] = useState<SessionView>('replay');
  const [focusItemId, setFocusItemId] = useState<string | undefined>(
    initialEvent,
  );
  const [evidence, setEvidence] = useState<EvidenceSelection | null>(null);
  const [listDrawerOpen, setListDrawerOpen] = useState(false);
  const [terminalFocus, setTerminalFocus] = useState<string>(
    SESSIONS.find((session) => session.id === initialSession)?.terminalId ??
      TERMINALS[0]?.id ??
      '',
  );

  const [booting, setBooting] = useState(true);
  const [detailLoading, setDetailLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshedAt, setRefreshedAt] = useState(new Date());

  useEffect(() => {
    const timer = window.setTimeout(() => setBooting(false), 420);
    return () => window.clearTimeout(timer);
  }, []);

  useEffect(() => {
    setDetailLoading(true);
    const timer = window.setTimeout(() => setDetailLoading(false), 360);
    return () => window.clearTimeout(timer);
  }, [selectedId]);

  useEffect(() => {
    if (route.id) setSelectedId(route.id);
  }, [route.id]);

  const rangeStart = range[0].valueOf();
  const rangeEnd = range[1].valueOf();

  const baseSessions = useMemo(
    () =>
      SESSIONS.filter((session) => {
        const last = Date.parse(session.lastEventAt);
        if (last < rangeStart || last > rangeEnd) return false;
        if (terminalId && session.terminalId !== terminalId) return false;
        if (product && session.product !== product) return false;
        if (userId && session.osUser !== userId) return false;
        return matchesSearch(session, search);
      }).sort(
        (left, right) =>
          Date.parse(right.lastEventAt) - Date.parse(left.lastEventAt),
      ),
    [rangeStart, rangeEnd, terminalId, product, userId, search],
  );

  const rangeSessions = useMemo(
    () =>
      SESSIONS.filter((session) => {
        const last = Date.parse(session.lastEventAt);
        return (
          last >= rangeStart &&
          last <= rangeEnd &&
          matchesSearch(session, search)
        );
      }),
    [rangeStart, rangeEnd, search],
  );

  const counts = useMemo(
    () => ({
      total: baseSessions.length,
      active: baseSessions.filter((session) => session.status === 'active')
        .length,
      risky: baseSessions.filter((session) => session.riskCount > 0).length,
      blocked: baseSessions.filter((session) => session.blockedCount > 0)
        .length,
      anomaly: baseSessions.filter((session) => session.anomalyCount > 0)
        .length,
    }),
    [baseSessions],
  );

  const filteredSessions = useMemo(
    () => baseSessions.filter((session) => matchesQuick(session, quick)),
    [baseSessions, quick],
  );

  const pageCount = Math.max(1, Math.ceil(filteredSessions.length / PAGE_SIZE));
  const safePage = Math.min(page, pageCount);
  const pageSessions = filteredSessions.slice(
    (safePage - 1) * PAGE_SIZE,
    safePage * PAGE_SIZE,
  );

  useEffect(() => {
    setPage(1);
  }, [rangeStart, rangeEnd, terminalId, product, userId, quick, search]);

  useEffect(() => {
    if (!filteredSessions.length) return;
    if (filteredSessions.some((session) => session.id === selectedId)) return;
    setSelectedId(filteredSessions[0].id);
    setActiveTab('replay');
    setFocusItemId(undefined);
  }, [filteredSessions, selectedId]);

  const selectedSession =
    SESSIONS.find((session) => session.id === selectedId) ??
    filteredSessions[0] ??
    SESSIONS[0];
  const detail = selectedSession
    ? getSessionDetail(selectedSession.id)
    : undefined;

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
    if (!selectedSession) return;
    const url = new URL(
      `/runtime/sessions/${selectedSession.id}`,
      window.location.origin,
    );
    if (focusItemId) url.searchParams.set('event', focusItemId);
    try {
      await navigator.clipboard.writeText(url.toString());
      message.success(
        focusItemId ? '已复制会话链接，并定位到当前事件' : '已复制会话链接',
      );
    } catch {
      message.warning('当前环境无法访问剪贴板，请手动复制地址栏链接');
    }
  };

  const refresh = () => {
    setRefreshing(true);
    window.setTimeout(() => {
      setRefreshing(false);
      setRefreshedAt(new Date());
    }, 700);
  };

  const handleSearch = (value: string) => {
    const query = value.trim();
    setSearch(query);
    if (!query) return;
    const exact = SESSIONS.find(
      (session) =>
        session.id.toLowerCase() === query.toLowerCase() ||
        session.shortId.toLowerCase() === query.toLowerCase(),
    );
    if (exact) {
      setView('sessions');
      selectSession(exact.id);
      message.success(`已打开会话 ${exact.shortId}`);
    }
  };

  const clearFilters = () => {
    setRange([dayjs().subtract(24, 'hour'), dayjs()]);
    setTerminalId('');
    setProduct('');
    setUserId('');
    setSearch('');
    setQuick('all');
    setPage(1);
  };

  const listPanel = (
    <SessionListPanel
      sessions={pageSessions}
      total={filteredSessions.length}
      page={safePage}
      loading={booting}
      selectedId={selectedSession?.id ?? ''}
      onSelect={selectSession}
      onPageChange={setPage}
      empty={
        <Empty description="当前筛选下没有会话">
          <Space>
            <Button size="small" onClick={clearFilters}>
              清除筛选
            </Button>
            <Button
              size="small"
              disabled={range[1].diff(range[0], 'hour') >= 720}
              onClick={() =>
                setRange([range[0].subtract(24, 'hour'), range[1]])
              }
            >
              扩大时间范围
            </Button>
          </Space>
        </Empty>
      }
    />
  );

  const activeFilterChips = [
    terminalId ? (
      <Tag key="terminal" closable onClose={() => setTerminalId('')}>
        终端{' '}
        {TERMINALS.find((terminal) => terminal.id === terminalId)?.hostname}
      </Tag>
    ) : null,
    product ? (
      <Tag key="product" closable onClose={() => setProduct('')}>
        {productLabel(product)}
      </Tag>
    ) : null,
    userId ? (
      <Tag key="user" closable onClose={() => setUserId('')}>
        用户 {userId}
      </Tag>
    ) : null,
    search ? (
      <Tag key="search" closable onClose={() => setSearch('')}>
        搜索 “{search}”
      </Tag>
    ) : null,
  ].filter(Boolean);

  return (
    <div className={styles.page}>
      <PageHeading
        icon={<ThunderboltOutlined />}
        title="Agent 会话"
        subtitle="定位会话、回放 Agent 行为，查看 AI 实时研判与处置结果，并回查原始证据。"
        actions={
          <Space size={8} wrap>
            <Segmented
              aria-label="页面视图"
              value={view}
              onChange={(value) => setView(value as BrowserView)}
              options={[
                { value: 'sessions', label: '按会话' },
                { value: 'terminals', label: '按终端' },
              ]}
            />
            <Button
              icon={<ReloadOutlined />}
              loading={refreshing}
              onClick={refresh}
            >
              刷新
            </Button>
          </Space>
        }
      />
      <div className={styles.filterCard}>
        <div className={styles.filterRow}>
          <DatePicker.RangePicker
            showTime={{ format: 'HH:mm' }}
            format="MM-DD HH:mm"
            allowClear={false}
            value={range}
            presets={[
              {
                label: '近 1 小时',
                value: [dayjs().subtract(1, 'hour'), dayjs()],
              },
              {
                label: '近 24 小时',
                value: [dayjs().subtract(24, 'hour'), dayjs()],
              },
              {
                label: '近 7 天',
                value: [dayjs().subtract(7, 'day'), dayjs()],
              },
            ]}
            onChange={(values) => {
              if (values?.[0] && values[1]) {
                setRange([values[0], values[1]]);
              }
            }}
            style={{ width: 300 }}
          />
          <Select
            allowClear
            aria-label="终端"
            placeholder="全部终端"
            value={terminalId || undefined}
            options={TERMINALS.map((terminal) => ({
              value: terminal.id,
              label: `${terminal.hostname} · ${
                terminal.status === 'online' ? '在线' : '离线'
              }`,
            }))}
            onChange={(value) => setTerminalId(value ?? '')}
            style={{ width: 190 }}
          />
          <Select
            allowClear
            aria-label="Agent 产品"
            placeholder="全部 Agent"
            value={product || undefined}
            options={PRODUCT_OPTIONS}
            onChange={(value) => setProduct((value as AgentProduct) ?? '')}
            style={{ width: 160 }}
          />
          <Select
            allowClear
            aria-label="用户"
            placeholder="全部用户"
            value={userId || undefined}
            options={USER_OPTIONS}
            onChange={(value) => setUserId(value ?? '')}
            style={{ width: 140 }}
          />
          <Input.Search
            allowClear
            aria-label="搜索会话"
            enterButton={
              <span>
                <SearchOutlined /> 搜索
              </span>
            }
            placeholder="搜索标题 / 会话 ID / 终端 / 用户；完整 ID 可直接打开"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            onSearch={handleSearch}
            style={{ flex: 1, minWidth: 280 }}
          />
          {narrow ? (
            <Button onClick={() => setListDrawerOpen(true)}>
              会话列表 {filteredSessions.length}
            </Button>
          ) : null}
        </div>

        <div className={styles.summaryBar}>
          {QUICK_FILTERS.map((filter) => {
            const count =
              filter.value === 'all'
                ? counts.total
                : filter.value === 'active'
                  ? counts.active
                  : filter.value === 'risky'
                    ? counts.risky
                    : filter.value === 'blocked'
                      ? counts.blocked
                      : counts.anomaly;
            return (
              <Tag.CheckableTag
                key={filter.value}
                checked={quick === filter.value}
                className={styles.summaryTag}
                onChange={(checked) => setQuick(checked ? filter.value : 'all')}
              >
                {filter.label}
                <span className={styles.summaryCount}>{count}</span>
              </Tag.CheckableTag>
            );
          })}
          <span className={styles.filterSpacer} />
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            刷新于 {formatTime(refreshedAt.toISOString())} · 数据为本地样例
          </Typography.Text>
        </div>

        <div className={styles.activeFilterBar}>
          <span>当前筛选</span>
          <Tag color="blue">{`${range[0].format(
            'MM-DD HH:mm',
          )} – ${range[1].format('MM-DD HH:mm')}`}</Tag>
          {activeFilterChips}
          {quick !== 'all' ? (
            <Tag color="blue">
              {QUICK_FILTERS.find((filter) => filter.value === quick)?.label}
            </Tag>
          ) : null}
          <Button
            type="link"
            size="small"
            style={{ paddingInline: 4, height: 20 }}
            onClick={clearFilters}
          >
            清除筛选
          </Button>
        </div>
      </div>

      <div className={`${styles.main} ${narrow ? styles.mainNarrow : ''}`}>
        {narrow ? null : view === 'sessions' ? (
          <div className={styles.listPane}>{listPanel}</div>
        ) : (
          <TerminalBoard
            terminals={TERMINALS}
            sessions={rangeSessions}
            selectedTerminalId={terminalFocus}
            onSelectTerminal={setTerminalFocus}
            onOpenSession={openSessionFromTerminal}
            narrow={false}
          />
        )}

        {view === 'sessions' ? (
          <div className={styles.detailPane}>
            {refreshing ? <div className={styles.progressLine} /> : null}
            {selectedSession ? (
              <SessionDetailPanel
                session={selectedSession}
                detail={detail}
                loading={booting || detailLoading}
                activeTab={activeTab}
                focusItemId={focusItemId}
                onTabChange={setActiveTab}
                onSelectEvidence={setEvidence}
                onCopyLink={copyLink}
                onViewTerminal={() => {
                  setTerminalFocus(selectedSession.terminalId);
                  setView('terminals');
                  setListDrawerOpen(false);
                }}
                onJumpToItem={jumpToItem}
                onOpenCoverage={() => setActiveTab('coverage')}
              />
            ) : (
              <div className={styles.placeholder}>
                <Empty description="选择左侧会话，查看回放、执行链路与安全研判" />
              </div>
            )}
          </div>
        ) : narrow ? (
          <TerminalBoard
            terminals={TERMINALS}
            sessions={rangeSessions}
            selectedTerminalId={terminalFocus}
            onSelectTerminal={setTerminalFocus}
            onOpenSession={openSessionFromTerminal}
            narrow
          />
        ) : null}
      </div>

      <Drawer
        title="会话列表"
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
