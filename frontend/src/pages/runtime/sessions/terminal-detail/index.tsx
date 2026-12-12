import { DesktopOutlined } from '@ant-design/icons';
import {
  getIntl,
  getLocale,
  history,
  useIntl,
  useParams,
  useSearchParams,
} from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Input,
  Select,
  Space,
  Spin,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import { PageHeading } from '@/components/SecurityPage';
import SessionObservability from '@/components/SessionTrace/SessionObservability';
import {
  getSessionTree,
  listRuntimeEndpoints,
  listRuntimeSessions,
  type RuntimeEndpoint,
  type SessionTreeResponse,
} from '@/services/axivow/runtime';
import {
  type AgentNode,
  agentSessionKey,
  canLoadMoreSessions,
  fromApiSessionTree,
  type LoadedSessionMap,
  mergeLoadedSessions,
  mergeSessionPages,
  sessionPageCursor,
  sessionTitle,
  type UserNode,
} from '../model';
import { useSessionRefresh } from '../use-session-refresh';
import '../workspace.less';

function shortId(id: string) {
  return id.length > 10 ? `${id.slice(0, 8)}…` : id;
}

function timeLabel(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString(getLocale());
}

function compactTime(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString(getLocale(), {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function agentVersionLabel(value?: string) {
  const version = value?.trim();
  if (!version || version === 'dev' || version === 'unknown')
    return getIntl().formatMessage({
      id: 'pages.runtime.sessions.terminalDetail.notReported',
      defaultMessage: '未上报',
    });
  return version;
}

type AgentPagingState = {
  loading: boolean;
  error?: string;
  exhausted?: boolean;
};

export default function TerminalSessionsPage() {
  const intl = useIntl();
  const { endpointId } = useParams<{ endpointId: string }>();
  const [searchParams] = useSearchParams();
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [expandedAgents, setExpandedAgents] = useState<Set<string>>(new Set());
  // 树接口只返回最近 N 个会话；按实例累计继续拉取的更早会话。
  const [extraSessions, setExtraSessions] = useState<LoadedSessionMap>({});
  const [agentPaging, setAgentPaging] = useState<
    Record<string, AgentPagingState>
  >({});
  const inFlightAgents = useRef<Set<string>>(new Set());

  // 端点元信息只加载一次，不随会话刷新重复请求。
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  useEffect(() => {
    let active = true;
    listRuntimeEndpoints()
      .then((page) => {
        if (active) setEndpoints(page.items ?? []);
      })
      .catch(() => {
        // 元信息失败不影响会话读取。
      });
    return () => {
      active = false;
    };
  }, []);

  // 终端页与列表页共用刷新调度器：可见时每 10 秒重读一次，选中会话由
  // querySession 保持，不会跳到最新记录。
  const load = useCallback(async () => {
    const treePage = await getSessionTree(200);
    return { apiTree: treePage as SessionTreeResponse | null };
  }, []);
  const { data, loading, error, refresh } = useSessionRefresh(
    endpointId ?? 'terminal',
    load,
  );
  const apiTree: SessionTreeResponse | null = data?.apiTree ?? null;

  const tree = useMemo(
    () =>
      apiTree
        ? mergeLoadedSessions(
            fromApiSessionTree(apiTree, endpoints),
            extraSessions,
          )
        : null,
    [apiTree, endpoints, extraSessions],
  );
  const terminal = useMemo(
    () => tree?.terminals.find((item) => item.endpointId === endpointId),
    [tree, endpointId],
  );
  const endpoint = useMemo(
    () => endpoints.find((item) => item.id === endpointId),
    [endpoints, endpointId],
  );

  const sessions = useMemo(() => {
    if (!terminal) return [];
    return terminal.users.flatMap((user) =>
      user.agents.flatMap((agent) =>
        agent.sessions.map((session) => ({ session, agent, user })),
      ),
    );
  }, [terminal]);

  const querySession = searchParams.get('session');
  const selected = useMemo(() => {
    if (!sessions.length) return undefined;
    const requested = sessions.find((item) => item.session.id === querySession);
    if (requested) return requested.session;
    // Open the session with the most recent activity: a fresh session often
    // has one event and renders an empty graph, which looks like a defect.
    const byActivity = [...sessions].sort((left, right) => {
      const leftAt =
        left.session.last_event_at ?? left.session.started_at ?? '';
      const rightAt =
        right.session.last_event_at ?? right.session.started_at ?? '';
      if (leftAt !== rightAt) return rightAt.localeCompare(leftAt);
      if (left.session.status !== right.session.status) {
        return left.session.status === 'active' ? -1 : 1;
      }
      return 0;
    });
    return byActivity[0].session;
  }, [sessions, querySession]);

  const selectSession = (sessionId: string) => {
    history.replace(
      `/runtime/sessions/terminals/${endpointId}?session=${sessionId}`,
    );
  };

  // 以当前列表最旧的会话 id 作为游标，按最近活动继续向更早分页。
  const loadMoreSessions = useCallback(
    async (terminalId: string, user: UserNode, agent: AgentNode) => {
      const key = agentSessionKey(
        terminalId,
        user.osUserId,
        agent.product,
        agent.instanceId,
      );
      if (agentPaging[key]?.loading || inFlightAgents.current.has(key)) return;
      const cursor = sessionPageCursor(agent.sessions);
      if (!cursor) return;

      inFlightAgents.current.add(key);
      setAgentPaging((previous) => ({
        ...previous,
        [key]: { loading: true },
      }));
      try {
        const page = await listRuntimeSessions({
          endpoint_id: terminalId,
          agent_product: agent.product,
          os_user_id: user.osUserId,
          agent_instance_id: agent.instanceId,
          order: 'recent',
          cursor,
          limit: 20,
        });
        const items = page.items ?? [];
        const loadedCount = mergeSessionPages(agent.sessions, items).length;
        setExtraSessions((previous) => ({
          ...previous,
          [key]: mergeSessionPages(previous[key] ?? [], items),
        }));
        setAgentPaging((previous) => ({
          ...previous,
          [key]: {
            loading: false,
            // 空页或没有新增会话时停止请求，避免游标不再前进时反复拉取。
            exhausted:
              items.length === 0 || loadedCount === agent.sessions.length,
          },
        }));
      } catch (err: unknown) {
        setAgentPaging((previous) => ({
          ...previous,
          [key]: {
            loading: false,
            error:
              err instanceof Error
                ? err.message
                : intl.formatMessage({
                    id: 'pages.runtime.sessions.terminalDetail.loadMoreFailed',
                    defaultMessage: '加载更多会话失败',
                  }),
          },
        }));
      } finally {
        inFlightAgents.current.delete(key);
      }
    },
    [agentPaging, intl],
  );

  const sessionGroups = useMemo(() => {
    const query = search.trim().toLowerCase();
    return (terminal?.users ?? [])
      .map((user) => ({
        user,
        agents: user.agents
          .map((agent) => ({
            agent,
            sessions: [...agent.sessions]
              .filter(
                (session) =>
                  (status === 'all' || session.status === status) &&
                  [
                    session.id,
                    session.title,
                    agent.product,
                    agent.instanceId,
                    user.osUserId,
                  ]
                    .join(' ')
                    .toLowerCase()
                    .includes(query),
              )
              .sort((left, right) => {
                const leftActive =
                  left.status === 'active' || left.status === 'resumed' ? 1 : 0;
                const rightActive =
                  right.status === 'active' || right.status === 'resumed'
                    ? 1
                    : 0;
                if (leftActive !== rightActive) return rightActive - leftActive;
                const leftAt = Date.parse(
                  left.last_event_at ?? left.started_at,
                );
                const rightAt = Date.parse(
                  right.last_event_at ?? right.started_at,
                );
                return (
                  (Number.isFinite(rightAt) ? rightAt : 0) -
                  (Number.isFinite(leftAt) ? leftAt : 0)
                );
              }),
          }))
          .filter((entry) => entry.sessions.length > 0),
      }))
      .filter((entry) => entry.agents.length > 0);
  }, [terminal, search, status]);

  const visibleSessionCount = sessionGroups.reduce(
    (total, group) =>
      total +
      group.agents.reduce(
        (agentTotal, entry) => agentTotal + entry.sessions.length,
        0,
      ),
    0,
  );
  const terminalSubtitle = endpoint
    ? [
        [endpoint.os, endpoint.architecture].filter(Boolean).join(' · '),
        `Axivow Agent ${agentVersionLabel(endpoint.agent_version)}`,
        endpointOwnerText(endpoint.owner)
          ? intl.formatMessage(
              {
                id: 'component.endpointIdentity.owner',
                defaultMessage: '归属：{owner}',
              },
              { owner: endpointOwnerText(endpoint.owner) },
            )
          : intl.formatMessage({
              id: 'component.endpointIdentity.unregistered',
              defaultMessage: '归属：未登记',
            }),
      ]
        .filter(Boolean)
        .join(' · ')
    : undefined;

  if (loading) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error && !apiTree) {
    // 已经有数据时保留上次结果，只提示错误，不渲染成“终端不存在”。
    return <Alert type="error" showIcon title={error} />;
  }
  if (!terminal) {
    return (
      <Flex vertical gap="middle">
        <Button onClick={() => history.push('/runtime/sessions')}>
          {intl.formatMessage({
            id: 'pages.runtime.sessions.terminalDetail.backToList',
            defaultMessage: '返回终端列表',
          })}
        </Button>
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.terminalDetail.terminalMissing',
            defaultMessage: '终端不存在或无权访问',
          })}
        />
      </Flex>
    );
  }

  return (
    <Flex vertical gap="middle" className="agent-workspace">
      <PageHeading
        icon={<DesktopOutlined />}
        title={terminal.hostname}
        subtitle={terminalSubtitle}
        meta={
          <>
            <Tag color={terminal.status === 'online' ? 'green' : 'default'}>
              {terminal.status === 'online'
                ? intl.formatMessage({
                    id: 'pages.runtime.sessions.terminalDetail.status.online',
                    defaultMessage: '在线',
                  })
                : terminal.status === 'offline'
                  ? intl.formatMessage({
                      id: 'pages.runtime.sessions.terminalDetail.status.offline',
                      defaultMessage: '离线',
                    })
                  : intl.formatMessage({
                      id: 'pages.runtime.sessions.terminalDetail.status.abnormal',
                      defaultMessage: '异常',
                    })}
            </Tag>
            <Typography.Text code title={endpointId}>
              {shortId(endpointId ?? '')}
            </Typography.Text>
          </>
        }
        actions={
          <>
            <Button
              size="small"
              onClick={() => history.push('/runtime/sessions')}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.backToList',
                defaultMessage: '返回终端列表',
              })}
            </Button>
            <Button size="small" onClick={refresh}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          </>
        }
      />
      {error ? <Alert type="warning" showIcon title={error} /> : null}

      <Card
        size="small"
        title={
          <Space wrap>
            <Typography.Text strong>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.overview',
                defaultMessage: '终端概况',
              })}
            </Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.terminalDetail.agentSessionCount',
                  defaultMessage: '{agents} 个 Agent 实例 · {sessions} 个会话',
                },
                {
                  agents: terminal.users.reduce(
                    (count, user) => count + user.agents.length,
                    0,
                  ),
                  sessions: terminal.sessionCount,
                },
              )}
            </Typography.Text>
            <Tag color="processing">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.terminalDetail.activeCount',
                  defaultMessage: '{count} 进行中',
                },
                { count: terminal.activeCount },
              )}
            </Tag>
            {terminal.riskCount > 0 && (
              <Tag color="warning">
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.terminalDetail.riskCount',
                    defaultMessage: '{count} 个风险',
                  },
                  { count: terminal.riskCount },
                )}
              </Tag>
            )}
          </Space>
        }
        styles={{ body: { paddingTop: 12 } }}
      >
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2, xl: 4 }}
          items={[
            {
              key: 'os',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.os',
                defaultMessage: '系统',
              }),
              children: endpoint
                ? `${endpoint.os} · ${endpoint.architecture}`
                : '—',
            },
            {
              key: 'agent',
              label: 'Axivow Agent',
              children: agentVersionLabel(endpoint?.agent_version),
            },
            {
              key: 'seen',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.lastSeen',
                defaultMessage: '最近在线',
              }),
              children: timeLabel(
                endpoint?.last_seen_at ?? endpoint?.last_heartbeat_at,
              ),
            },
            {
              key: 'sessions',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.sessions',
                defaultMessage: '会话',
              }),
              children: intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.terminalDetail.sessionsWithActive',
                  defaultMessage: '{sessions}（{active} 进行中）',
                },
                {
                  sessions: terminal.sessionCount,
                  active: terminal.activeCount,
                },
              ),
            },
            {
              key: 'risk',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.runtimeRisk',
                defaultMessage: '运行时风险',
              }),
              children: (
                <Space size={4}>
                  <Tag color={terminal.riskCount > 0 ? 'orange' : 'default'}>
                    {terminal.riskCount}
                  </Tag>
                  {terminal.blockedCount > 0 ? (
                    <Tag color="red">
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.sessions.terminalDetail.blockedCount',
                          defaultMessage: '阻断 {count}',
                        },
                        { count: terminal.blockedCount },
                      )}
                    </Tag>
                  ) : null}
                </Space>
              ),
            },
            {
              key: 'gap',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.coverageGap',
                defaultMessage: '采集缺口',
              }),
              children: (
                <Tag color={terminal.coverageGapCount > 0 ? 'gold' : 'default'}>
                  {terminal.coverageGapCount}
                </Tag>
              ),
            },
          ]}
        />
      </Card>

      <div className="session-layout">
        <Card
          className="session-sidebar"
          size="small"
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.terminalDetail.agentsAndSessions',
            defaultMessage: 'Agent 与会话',
          })}
          extra={
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.terminalDetail.sessionCount',
                  defaultMessage: '{visible} / {total} 会话',
                },
                { visible: visibleSessionCount, total: sessions.length },
              )}
            </Typography.Text>
          }
          styles={{ body: { padding: 12 } }}
        >
          <Flex vertical gap={12}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.currentTerminal',
                defaultMessage: '当前终端',
              })}
            </Typography.Text>
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.switchTerminal',
                defaultMessage: '切换终端',
              })}
              showSearch={{ optionFilterProp: 'label' }}
              value={endpointId}
              onChange={(id) =>
                history.push(`/runtime/sessions/terminals/${id}`)
              }
              options={tree?.terminals.map((item) => ({
                value: item.endpointId,
                label: intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.terminalDetail.terminalOption',
                    defaultMessage: '{hostname} · {count} 会话 · {id}',
                  },
                  {
                    hostname: item.hostname,
                    count: item.sessionCount,
                    id: shortId(item.endpointId),
                  },
                ),
              }))}
            />
            <Input
              aria-label={intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.searchSessions',
                defaultMessage: '搜索会话',
              })}
              placeholder={intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.searchPlaceholder',
                defaultMessage: '搜索产品、实例、用户或会话',
              })}
              allowClear
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              disabled={!sessions.length}
            />
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.runtime.sessions.terminalDetail.sessionStatus',
                defaultMessage: '会话状态',
              })}
              value={status}
              onChange={setStatus}
              disabled={!sessions.length}
              options={[
                {
                  value: 'all',
                  label: intl.formatMessage({
                    id: 'pages.runtime.sessions.terminalDetail.status.all',
                    defaultMessage: '全部状态',
                  }),
                },
                {
                  value: 'active',
                  label: intl.formatMessage({
                    id: 'pages.runtime.sessions.terminalDetail.status.active',
                    defaultMessage: '进行中',
                  }),
                },
                {
                  value: 'resumed',
                  label: intl.formatMessage({
                    id: 'pages.runtime.sessions.terminalDetail.status.resumed',
                    defaultMessage: '已恢复（未观测到结束）',
                  }),
                },
                {
                  value: 'ended',
                  label: intl.formatMessage({
                    id: 'pages.runtime.sessions.terminalDetail.status.ended',
                    defaultMessage: '已结束',
                  }),
                },
              ]}
            />
            {!sessions.length ? (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={
                  <>
                    <Typography.Text strong>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.terminalDetail.emptyTitle',
                        defaultMessage: '该终端尚未观察到 Agent 会话',
                      })}
                    </Typography.Text>
                    <p style={{ margin: '6px 0 0' }}>
                      {intl.formatMessage({
                        id: 'pages.runtime.sessions.terminalDetail.emptyDescription',
                        defaultMessage:
                          '终端在线只代表探针心跳正常；产生会话事件后才可查看执行链路。',
                      })}
                    </p>
                  </>
                }
              />
            ) : sessionGroups.length ? (
              <div className="session-list">
                {sessionGroups.map(({ user, agents }) => (
                  <section key={user.osUserId} className="session-list__user">
                    {sessionGroups.length > 1 ? (
                      <header className="session-list__user-head">
                        <span>
                          {intl.formatMessage(
                            {
                              id: 'pages.runtime.sessions.terminalDetail.userLabel',
                              defaultMessage: '用户 {id}',
                            },
                            { id: user.osUserId },
                          )}
                        </span>
                        <span>
                          {intl.formatMessage(
                            {
                              id: 'pages.runtime.sessions.terminalDetail.sessionCountShort',
                              defaultMessage: '{count} 会话',
                            },
                            { count: user.sessionCount },
                          )}
                        </span>
                      </header>
                    ) : null}
                    {agents.map(({ agent, sessions: agentSessions }) => {
                      const expanded = expandedAgents.has(agent.key);
                      const visibleSessions = expanded
                        ? agentSessions
                        : agentSessions.slice(0, 8);
                      const loadKey = agentSessionKey(
                        terminal.endpointId,
                        user.osUserId,
                        agent.product,
                        agent.instanceId,
                      );
                      const paging = agentPaging[loadKey];
                      const loadedCount = agent.sessions.length;
                      const showLoadMore = canLoadMoreSessions(
                        loadedCount,
                        agent.sessionCount,
                        paging?.exhausted,
                      );
                      return (
                        <div key={agent.key} className="session-list__agent">
                          <div className="session-list__agent-head">
                            <ProductTag product={agent.product} />
                            <span title={agent.instanceId}>
                              {agent.surface ||
                                intl.formatMessage({
                                  id: 'pages.runtime.sessions.terminalDetail.unknownSurface',
                                  defaultMessage: '未知入口',
                                })}
                            </span>
                            {agentSessions.length > 8 ? (
                              <button
                                type="button"
                                className="session-list__toggle"
                                aria-expanded={expanded}
                                onClick={() =>
                                  setExpandedAgents((previous) => {
                                    const next = new Set(previous);
                                    if (expanded) next.delete(agent.key);
                                    else next.add(agent.key);
                                    return next;
                                  })
                                }
                              >
                                {expanded
                                  ? intl.formatMessage({
                                      id: 'pages.runtime.sessions.terminalDetail.collapse',
                                      defaultMessage: '收起',
                                    })
                                  : intl.formatMessage(
                                      {
                                        id: 'pages.runtime.sessions.terminalDetail.sessionCountShort',
                                        defaultMessage: '{count} 会话',
                                      },
                                      { count: agentSessions.length },
                                    )}
                              </button>
                            ) : (
                              <span className="session-list__agent-count">
                                {intl.formatMessage(
                                  {
                                    id: 'pages.runtime.sessions.terminalDetail.sessionCountShort',
                                    defaultMessage: '{count} 会话',
                                  },
                                  { count: agentSessions.length },
                                )}
                              </span>
                            )}
                          </div>
                          <div className="session-list__items">
                            {visibleSessions.map((session) => {
                              const active =
                                session.status === 'active' ||
                                session.status === 'resumed';
                              const title = sessionTitle(session);
                              const lastActivity =
                                session.last_event_at ?? session.started_at;
                              return (
                                <button
                                  key={session.id}
                                  type="button"
                                  className={`session-list__item${
                                    selected?.id === session.id
                                      ? ' is-selected'
                                      : ''
                                  }`}
                                  aria-pressed={selected?.id === session.id}
                                  title={`${title ? `${title}\n` : ''}${
                                    session.status === 'resumed'
                                      ? intl.formatMessage({
                                          id: 'pages.runtime.sessions.terminalDetail.tooltip.resumed',
                                          defaultMessage:
                                            '已恢复 · 未观测到结束',
                                        })
                                      : active
                                        ? intl.formatMessage({
                                            id: 'pages.runtime.sessions.terminalDetail.tooltip.active',
                                            defaultMessage:
                                              '进行中 · 未观测到结束',
                                          })
                                        : intl.formatMessage({
                                            id: 'pages.runtime.sessions.terminalDetail.tooltip.ended',
                                            defaultMessage: '已结束',
                                          })
                                  } · ${session.id}\n${timeLabel(lastActivity)}`}
                                  onClick={() => selectSession(session.id)}
                                >
                                  <span
                                    className={`session-list__dot${
                                      active ? ' is-active' : ''
                                    }`}
                                  />
                                  {title ? (
                                    <span className="session-list__body">
                                      <span
                                        className="session-list__title"
                                        title={title}
                                      >
                                        {title}
                                      </span>
                                      <span className="session-list__meta">
                                        {compactTime(lastActivity)} ·{' '}
                                        {shortId(session.id)}
                                      </span>
                                    </span>
                                  ) : (
                                    <>
                                      <span className="session-list__time">
                                        {compactTime(lastActivity)}
                                      </span>
                                      <span className="session-list__id">
                                        {shortId(session.id)}
                                      </span>
                                    </>
                                  )}
                                </button>
                              );
                            })}
                          </div>
                          {showLoadMore || paging?.error ? (
                            <Flex
                              align="center"
                              gap={8}
                              wrap
                              style={{ padding: '2px 6px' }}
                            >
                              {showLoadMore ? (
                                <Button
                                  size="small"
                                  type="dashed"
                                  loading={paging?.loading}
                                  onClick={() =>
                                    void loadMoreSessions(
                                      terminal.endpointId,
                                      user,
                                      agent,
                                    )
                                  }
                                >
                                  {intl.formatMessage({
                                    id: 'pages.runtime.sessions.terminalDetail.loadMore',
                                    defaultMessage: '加载更多会话',
                                  })}
                                </Button>
                              ) : null}
                              {loadedCount < agent.sessionCount ? (
                                <Typography.Text
                                  type="secondary"
                                  style={{ fontSize: 12 }}
                                >
                                  {intl.formatMessage(
                                    {
                                      id: 'pages.runtime.sessions.terminalDetail.loadedProgress',
                                      defaultMessage:
                                        '已加载 {loaded} / {total}',
                                    },
                                    {
                                      loaded: loadedCount,
                                      total: agent.sessionCount,
                                    },
                                  )}
                                </Typography.Text>
                              ) : null}
                              {paging?.error ? (
                                <Typography.Text
                                  type="danger"
                                  style={{ fontSize: 12 }}
                                >
                                  {paging.error}
                                </Typography.Text>
                              ) : null}
                            </Flex>
                          ) : null}
                        </div>
                      );
                    })}
                  </section>
                ))}
              </div>
            ) : (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={intl.formatMessage({
                  id: 'pages.runtime.sessions.terminalDetail.noMatchingSessions',
                  defaultMessage: '没有匹配的会话',
                })}
              />
            )}
          </Flex>
        </Card>
        <section className="session-detail">
          {selected ? (
            <SessionObservability key={selected.id} sessionId={selected.id} />
          ) : (
            <Card size="small">
              <Empty
                description={
                  sessions.length
                    ? intl.formatMessage({
                        id: 'pages.runtime.sessions.terminalDetail.selectSession',
                        defaultMessage: '选择左侧会话后查看执行链路',
                      })
                    : intl.formatMessage({
                        id: 'pages.runtime.sessions.terminalDetail.noObservableSessions',
                        defaultMessage:
                          '暂无会话可观测；该终端已在线，但尚未采集到 Agent 会话事件。',
                      })
                }
              />
            </Card>
          )}
        </section>
      </div>
    </Flex>
  );
}
