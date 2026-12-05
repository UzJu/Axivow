import {
  DownloadOutlined,
  ReloadOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { history, useIntl, useParams, useSearchParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Empty,
  Flex,
  Input,
  Pagination,
  Segmented,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import {
  applyBrowserPatch,
  browserPageCount,
  browserStateToSearchParams,
  browserTotal,
  clampMaxPage,
  formatCount,
  parseBrowserState,
  RANGE_SHORT_LABEL_KEYS,
  rangeShortLabel,
  type SessionBrowserState,
  type SessionBrowserView,
  WIDER_RANGE,
} from './browser-model';
import SessionFilters from './SessionFilters';
import SessionList from './SessionList';
import SessionSummaryPanel from './SessionSummary';
import TerminalView from './TerminalView';
import {
  SESSION_PAGE_SIZES,
  type SessionPageItem,
  type SessionPageSize,
  type SessionQuery,
  type SessionRange,
} from './types';
import { useNewSessions } from './use-new-sessions';
import { useSessionPage } from './use-session-page';
import { useSessionSummary } from './use-session-summary';
import SessionWorkspace from './workspace/SessionWorkspace';
import './browser.less';

const RANGE_VALUES = Object.keys(RANGE_SHORT_LABEL_KEYS) as SessionRange[];

/**
 * Agent 会话浏览器。URL 是筛选、分页和选中会话的唯一来源；
 * 列表查询与摘要/新会话计数分离，新会话只提示、不自动插入当前页。
 */
export default function SessionBrowser() {
  const intl = useIntl();
  const { message } = App.useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const routeParams = useParams<{ id?: string }>();

  const state = useMemo(() => parseBrowserState(searchParams), [searchParams]);
  const routeSessionId = routeParams?.id ?? '';
  const selectedSessionId = routeSessionId || state.session;

  const rangeOptions = useMemo(
    () =>
      RANGE_VALUES.map((value) => ({
        value,
        label: rangeShortLabel(value),
      })),
    [],
  );
  const viewOptions = useMemo(
    () => [
      {
        value: 'sessions' as const,
        label: intl.formatMessage({
          id: 'pages.runtime.sessions.browser.view.sessions',
          defaultMessage: '会话',
        }),
      },
      {
        value: 'terminals' as const,
        label: intl.formatMessage({
          id: 'pages.runtime.sessions.browser.view.terminals',
          defaultMessage: '终端',
        }),
      },
    ],
    [intl],
  );

  const update = useCallback(
    (patch: Partial<SessionBrowserState>) => {
      const next = applyBrowserPatch(state, patch);
      setSearchParams(browserStateToSearchParams(next), { replace: true });
    },
    [setSearchParams, state],
  );

  const selectSession = useCallback(
    (sessionId: string) => {
      const next = applyBrowserPatch(state, { session: sessionId });
      const params = browserStateToSearchParams(next);
      if (routeSessionId) {
        history.push(`/runtime/sessions?${params.toString()}`);
      } else {
        setSearchParams(params, { replace: true });
      }
    },
    [routeSessionId, setSearchParams, state],
  );

  const pageQuery = useMemo<SessionQuery>(
    () => ({
      page: state.page,
      pageSize: state.pageSize,
      range: state.range,
      endpointId: state.endpoint || undefined,
      agentProduct: state.product || undefined,
      osUserId: state.user || undefined,
      status: state.status,
      risk: state.risk,
      order: state.order,
      search: state.q || undefined,
    }),
    [
      state.page,
      state.pageSize,
      state.range,
      state.endpoint,
      state.product,
      state.user,
      state.status,
      state.risk,
      state.order,
      state.q,
    ],
  );

  const summaryQuery = useMemo(
    () => ({
      range: state.range,
      endpointId: state.endpoint || undefined,
      agentProduct: state.product || undefined,
      osUserId: state.user || undefined,
      status: state.status,
      risk: state.risk,
      search: state.q || undefined,
    }),
    [
      state.range,
      state.endpoint,
      state.product,
      state.user,
      state.status,
      state.risk,
      state.q,
    ],
  );

  const pageState = useSessionPage(pageQuery);
  const summaryState = useSessionSummary(summaryQuery);
  const newSessions = useNewSessions({
    asOf: pageState.data?.as_of,
    endpointId: state.endpoint || undefined,
    agentProduct: state.product || undefined,
    osUserId: state.user || undefined,
    enabled: state.view === 'sessions',
    pollIntervalMs: 45_000,
  });

  const data = pageState.data;
  const items = data?.items ?? [];
  const maxPage = clampMaxPage(data?.max_page);
  const pageCount = browserPageCount(data);
  const total = browserTotal(data);
  const currentPage = data?.page ?? state.page;

  // 翻页或深链打开时，选中行可能不在当前页。缓存只保存已加载过的真实行，
  // 让工作区头部继续显示该会话的风险/覆盖上下文；绝不合成缺失数据。
  const sessionCache = useRef(new Map<string, SessionPageItem>());
  useEffect(() => {
    for (const item of data?.items ?? []) {
      sessionCache.current.set(item.id, item);
    }
  }, [data?.items]);
  const selectedItem =
    items.find((item) => item.id === selectedSessionId) ??
    sessionCache.current.get(selectedSessionId);

  const refreshAll = useCallback(() => {
    update({ page: 1 });
    pageState.refresh();
    summaryState.refresh();
    newSessions.refresh();
  }, [update, pageState.refresh, summaryState.refresh, newSessions.refresh]);

  // 没有深链 session 参数时默认选中当前页第一个进行中会话（否则第一行），
  // 避免右侧工作区首次打开就是一大块空态。用户点选后 URL 会保留选择。
  useEffect(() => {
    if (selectedSessionId || !data || data.items.length === 0) return;
    const first =
      data.items.find(
        (item) => item.status === 'active' || item.status === 'resumed',
      ) ?? data.items[0];
    if (!first) return;
    setSearchParams(
      browserStateToSearchParams({ ...state, session: first.id }),
      { replace: true },
    );
  }, [selectedSessionId, data, state, setSearchParams]);

  // 后端把越界页码夹到可用范围后，把 URL 同步回真实页码；翻页请求期间
  // 旧页仍可交互，不能把仍在加载的新页码覆盖掉。
  useEffect(() => {
    if (!data || pageState.error || pageState.fetching) return;
    if (data.page === state.page) return;
    setSearchParams(browserStateToSearchParams({ ...state, page: data.page }), {
      replace: true,
    });
  }, [data, pageState.fetching, state, setSearchParams]);

  const clearFilters = useCallback(() => {
    update({
      endpoint: '',
      product: '',
      user: '',
      status: 'all',
      risk: 'all',
      q: '',
      page: 1,
    });
  }, [update]);

  const handlePageChange = useCallback(
    (page: number, pageSize: number) => {
      if (pageSize !== state.pageSize) {
        update({ pageSize: pageSize as SessionPageSize, page: 1 });
        return;
      }
      update({ page });
    },
    [state.pageSize, update],
  );

  const handleSelectEndpoint = useCallback(
    (endpointId: string) => {
      update({
        endpoint: endpointId,
        view: 'sessions',
        session: '',
        page: 1,
      });
    },
    [update],
  );

  return (
    <Flex vertical gap={12} className="session-browser">
      <PageHeading
        icon={<ThunderboltOutlined />}
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.browser.title',
          defaultMessage: 'Agent 会话',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.runtime.sessions.browser.subtitle',
          defaultMessage:
            '按终端、用户、Agent 产品与时间浏览会话，查看对话、执行链路与采集覆盖。',
        })}
        actions={
          <Space wrap size={8}>
            <Segmented
              aria-label={intl.formatMessage({
                id: 'pages.runtime.sessions.browser.viewLabel',
                defaultMessage: '视图',
              })}
              value={state.view}
              options={viewOptions}
              onChange={(value) =>
                update({ view: value as SessionBrowserView })
              }
            />
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.runtime.sessions.browser.rangeLabel',
                defaultMessage: '时间范围',
              })}
              value={state.range}
              options={rangeOptions}
              onChange={(value) => update({ range: value })}
              style={{ width: 132 }}
            />
            <Button
              icon={<ReloadOutlined />}
              loading={pageState.fetching}
              onClick={refreshAll}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.browser.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
            <Button
              icon={<DownloadOutlined />}
              onClick={() => {
                message.info(
                  intl.formatMessage({
                    id: 'pages.runtime.sessions.browser.exportUnavailable',
                    defaultMessage: '会话导出将在后续版本开放',
                  }),
                );
              }}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.browser.export',
                defaultMessage: '导出',
              })}
            </Button>
          </Space>
        }
      />

      <SessionSummaryPanel
        summary={summaryState.data}
        loading={summaryState.loading}
      />

      <div className="session-browser-rangebar">
        <Space size={12} wrap>
          <Typography.Text type="secondary">
            {rangeShortLabel(state.range)}
          </Typography.Text>
          <span>
            {intl.formatMessage({
              id:
                data?.count_precision === 'approx'
                  ? 'pages.runtime.sessions.browser.hitsApprox'
                  : 'pages.runtime.sessions.browser.hits',
              defaultMessage:
                data?.count_precision === 'approx' ? '命中约' : '命中',
            })}{' '}
            <strong>{formatCount(data?.approx_total)}</strong>
            {data?.count_precision === 'approx' ? (
              <Tag className="session-browser-approx">
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.browser.approx',
                  defaultMessage: '近似',
                })}
              </Tag>
            ) : null}
          </span>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.browser.pageOf',
                defaultMessage: '第 {current} / {total} 页',
              },
              { current: currentPage, total: pageCount },
            )}
          </span>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.browser.maxPages',
                defaultMessage: '最多 {max} 页',
              },
              { max: maxPage },
            )}
          </span>
          {newSessions.count > 0 ? (
            <Button size="small" type="link" onClick={refreshAll}>
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.browser.newSessions',
                  defaultMessage: '有 {count} 个新会话',
                },
                { count: newSessions.count },
              )}
            </Button>
          ) : null}
        </Space>
        <Space size={8} wrap>
          <Input.Search
            allowClear
            aria-label={intl.formatMessage({
              id: 'pages.runtime.sessions.browser.jumpSessionId',
              defaultMessage: '跳转会话 ID',
            })}
            enterButton={intl.formatMessage({
              id: 'pages.runtime.sessions.browser.jump',
              defaultMessage: '跳转',
            })}
            placeholder={intl.formatMessage({
              id: 'pages.runtime.sessions.browser.jumpSessionId',
              defaultMessage: '跳转会话 ID',
            })}
            size="small"
            onSearch={(value) => {
              const id = value.trim();
              if (!id) return;
              history.push(`/runtime/sessions/${encodeURIComponent(id)}`);
            }}
            style={{ width: 248 }}
          />
        </Space>
      </div>

      {summaryState.error || newSessions.error ? (
        <Space orientation="vertical" size={4} style={{ width: '100%' }}>
          {summaryState.error ? (
            <Alert
              showIcon
              title={
                summaryState.data
                  ? intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.browser.summaryRefreshFailed',
                        defaultMessage:
                          '摘要刷新失败，显示的是上一次计数：{error}',
                      },
                      { error: summaryState.error },
                    )
                  : intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.browser.summaryUnavailable',
                        defaultMessage: '摘要计数不可用：{error}',
                      },
                      { error: summaryState.error },
                    )
              }
              type="warning"
            />
          ) : null}
          {newSessions.error ? (
            <Alert
              showIcon
              title={intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.browser.newSessionsUnavailable',
                  defaultMessage: '新会话计数暂不可用：{error}',
                },
                { error: newSessions.error },
              )}
              type="warning"
            />
          ) : null}
        </Space>
      ) : null}

      {pageState.error && data ? (
        <Alert
          banner
          showIcon
          title={intl.formatMessage(
            {
              id: 'pages.runtime.sessions.browser.refreshFailed',
              defaultMessage: '刷新失败，显示的是上一次数据：{error}',
            },
            { error: pageState.error },
          )}
          type="warning"
        />
      ) : null}

      {data?.truncated ? (
        <Alert
          showIcon
          title={intl.formatMessage(
            {
              id: 'pages.runtime.sessions.browser.truncated',
              defaultMessage:
                '结果超过可浏览范围，最多浏览前 {max} 页；请缩小时间范围或增加终端/产品筛选。',
            },
            { max: maxPage },
          )}
          type="info"
        />
      ) : null}

      {state.view === 'sessions' && pageState.fetching && data ? (
        <div
          aria-label={intl.formatMessage({
            id: 'pages.runtime.sessions.browser.loadingSessions',
            defaultMessage: '正在加载会话',
          })}
          className="session-browser-progress"
          role="progressbar"
        />
      ) : null}

      {state.view === 'terminals' ? (
        <TerminalView onSelectEndpoint={handleSelectEndpoint} />
      ) : (
        <div className="session-browser-layout">
          <aside className="session-browser-sidebar">
            <div className="session-browser-sidebar-head">
              <strong>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.browser.listTitle',
                  defaultMessage: '会话列表',
                })}
              </strong>
              <span>
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.browser.listSummary',
                    defaultMessage: '{count} 个 · 第 {current}/{total} 页',
                  },
                  {
                    count: formatCount(data?.approx_total),
                    current: currentPage,
                    total: pageCount,
                  },
                )}
              </span>
            </div>
            <SessionFilters state={state} onChange={update} />
            {pageState.error && !data ? (
              <Alert
                action={
                  <Button size="small" onClick={refreshAll}>
                    {intl.formatMessage({
                      id: 'pages.runtime.sessions.browser.retry',
                      defaultMessage: '重试',
                    })}
                  </Button>
                }
                showIcon
                title={pageState.error}
                type="error"
              />
            ) : (
              <>
                <SessionList
                  empty={
                    <Empty
                      description={intl.formatMessage({
                        id: 'pages.runtime.sessions.browser.empty',
                        defaultMessage: '当前筛选下没有会话',
                      })}
                    >
                      <Space>
                        <Button onClick={clearFilters}>
                          {intl.formatMessage({
                            id: 'pages.runtime.sessions.browser.clearFilters',
                            defaultMessage: '清除筛选',
                          })}
                        </Button>
                        <Button
                          disabled={state.range === '30d'}
                          onClick={() =>
                            update({ range: WIDER_RANGE[state.range] })
                          }
                        >
                          {intl.formatMessage({
                            id: 'pages.runtime.sessions.browser.widenRange',
                            defaultMessage: '扩大时间范围',
                          })}
                        </Button>
                      </Space>
                    </Empty>
                  }
                  items={items}
                  loading={pageState.loading && !data}
                  selectedId={selectedSessionId}
                  serverTime={data?.server_time}
                  onSelect={selectSession}
                />
                {total > 0 ? (
                  <Pagination
                    current={currentPage}
                    pageSize={state.pageSize}
                    pageSizeOptions={[...SESSION_PAGE_SIZES]}
                    responsive
                    showLessItems
                    showQuickJumper
                    showSizeChanger
                    showTotal={(count) =>
                      intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.browser.totalApprox',
                          defaultMessage: '共约 {count} 条',
                        },
                        { count: formatCount(count) },
                      )
                    }
                    size="small"
                    total={total}
                    onChange={handlePageChange}
                  />
                ) : null}
              </>
            )}
          </aside>

          <section
            aria-label={intl.formatMessage({
              id: 'pages.runtime.sessions.browser.workspaceLabel',
              defaultMessage: '会话工作区',
            })}
            className="session-browser-workspace"
          >
            {selectedSessionId ? (
              <SessionWorkspace
                session={selectedItem}
                sessionId={selectedSessionId}
              />
            ) : (
              <div className="session-browser-workspace-empty">
                <Empty
                  description={intl.formatMessage({
                    id: 'pages.runtime.sessions.browser.workspaceEmpty',
                    defaultMessage:
                      '选择左侧会话，查看对话、执行链路与采集覆盖',
                  })}
                />
              </div>
            )}
          </section>
        </div>
      )}
    </Flex>
  );
}
