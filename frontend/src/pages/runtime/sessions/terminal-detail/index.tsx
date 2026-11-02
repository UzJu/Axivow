import { history, useParams, useSearchParams } from '@umijs/max';
import {
  Alert,
  Breadcrumb,
  Button,
  Card,
  Collapse,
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
import { useCallback, useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import SessionObservability from '@/components/SessionTrace/SessionObservability';
import {
  getSessionTree,
  listRuntimeEndpoints,
  type RuntimeEndpoint,
  type SessionTreeResponse,
} from '@/services/axivow/runtime';
import { fromApiSessionTree } from '../model';
import { useSessionRefresh } from '../use-session-refresh';
import '../workspace.less';

function shortId(id: string) {
  return id.length > 10 ? `${id.slice(0, 8)}…` : id;
}

function timeLabel(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString();
}

function compactTime(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString('zh-CN', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function agentVersionLabel(value?: string) {
  const version = value?.trim();
  if (!version || version === 'dev' || version === 'unknown') return '未上报';
  return version;
}

export default function TerminalSessionsPage() {
  const { endpointId } = useParams<{ endpointId: string }>();
  const [searchParams] = useSearchParams();
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [expandedAgents, setExpandedAgents] = useState<Set<string>>(new Set());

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
    () => (apiTree ? fromApiSessionTree(apiTree, endpoints) : null),
    [apiTree, endpoints],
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
                  [session.id, agent.product, agent.instanceId, user.osUserId]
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
          返回终端列表
        </Button>
        <Alert type="warning" showIcon title="终端不存在或无权访问" />
      </Flex>
    );
  }

  return (
    <Flex vertical gap="middle" className="agent-workspace">
      <Breadcrumb
        items={[
          { title: <a href="/runtime/sessions">Agent 会话</a> },
          { title: terminal.hostname },
        ]}
      />
      <Space size={12} wrap>
        <Button size="small" onClick={() => history.push('/runtime/sessions')}>
          返回终端列表
        </Button>
        <Button size="small" onClick={refresh}>
          刷新
        </Button>
        {error ? (
          <Typography.Text type="danger">{error}</Typography.Text>
        ) : null}
        <Typography.Title level={4} style={{ margin: 0 }}>
          {terminal.hostname}
        </Typography.Title>
        <Tag color={terminal.status === 'online' ? 'green' : 'default'}>
          {terminal.status === 'online'
            ? '在线'
            : terminal.status === 'offline'
              ? '离线'
              : '异常'}
        </Tag>
        <Typography.Text code title={endpointId}>
          {shortId(endpointId ?? '')}
        </Typography.Text>
      </Space>

      <Collapse
        items={[
          {
            key: 'terminal',
            label: (
              <Space wrap>
                <Typography.Text strong>终端概况</Typography.Text>
                <Typography.Text type="secondary">
                  {terminal.users.reduce(
                    (count, user) => count + user.agents.length,
                    0,
                  )}{' '}
                  个 Agent 实例 · {terminal.sessionCount} 个会话
                </Typography.Text>
                <Tag color="processing">{terminal.activeCount} 进行中</Tag>
                {terminal.riskCount > 0 && (
                  <Tag color="warning">{terminal.riskCount} 个风险</Tag>
                )}
              </Space>
            ),
            children: (
              <Descriptions
                size="small"
                column={{ xs: 1, sm: 2, xl: 4 }}
                items={[
                  {
                    key: 'os',
                    label: '系统',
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
                    label: '最近在线',
                    children: timeLabel(
                      endpoint?.last_seen_at ?? endpoint?.last_heartbeat_at,
                    ),
                  },
                  {
                    key: 'sessions',
                    label: '会话',
                    children: `${terminal.sessionCount}（${terminal.activeCount} 进行中）`,
                  },
                  {
                    key: 'risk',
                    label: '运行时风险',
                    children: (
                      <Space size={4}>
                        <Tag
                          color={terminal.riskCount > 0 ? 'orange' : 'default'}
                        >
                          {terminal.riskCount}
                        </Tag>
                        {terminal.blockedCount > 0 ? (
                          <Tag color="red">阻断 {terminal.blockedCount}</Tag>
                        ) : null}
                      </Space>
                    ),
                  },
                  {
                    key: 'gap',
                    label: '采集缺口',
                    children: (
                      <Tag
                        color={
                          terminal.coverageGapCount > 0 ? 'gold' : 'default'
                        }
                      >
                        {terminal.coverageGapCount}
                      </Tag>
                    ),
                  },
                ]}
              />
            ),
          },
        ]}
      />

      <div className="session-layout">
        <Card
          size="small"
          title="Agent 与会话"
          extra={
            <Typography.Text type="secondary">
              {visibleSessionCount} / {sessions.length} 会话
            </Typography.Text>
          }
          styles={{ body: { padding: 12 } }}
        >
          <Flex vertical gap={12}>
            <Typography.Text type="secondary">当前终端</Typography.Text>
            <Select
              aria-label="切换终端"
              showSearch={{ optionFilterProp: 'label' }}
              value={endpointId}
              onChange={(id) =>
                history.push(`/runtime/sessions/terminals/${id}`)
              }
              options={tree?.terminals.map((item) => ({
                value: item.endpointId,
                label: `${item.hostname} · ${item.sessionCount} 会话 · ${shortId(
                  item.endpointId,
                )}`,
              }))}
            />
            <Input
              aria-label="搜索会话"
              placeholder="搜索产品、实例、用户或会话"
              allowClear
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              disabled={!sessions.length}
            />
            <Select
              aria-label="会话状态"
              value={status}
              onChange={setStatus}
              disabled={!sessions.length}
              options={[
                { value: 'all', label: '全部状态' },
                { value: 'active', label: '进行中' },
                { value: 'resumed', label: '已恢复（未观测到结束）' },
                { value: 'ended', label: '已结束' },
              ]}
            />
            {!sessions.length ? (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={
                  <>
                    <Typography.Text strong>
                      该终端尚未观察到 Agent 会话
                    </Typography.Text>
                    <p style={{ margin: '6px 0 0' }}>
                      终端在线只代表探针心跳正常；产生会话事件后才可查看执行链路。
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
                        <span>用户 {user.osUserId}</span>
                        <span>{user.sessionCount} 会话</span>
                      </header>
                    ) : null}
                    {agents.map(({ agent, sessions: agentSessions }) => {
                      const expanded = expandedAgents.has(agent.key);
                      const visibleSessions = expanded
                        ? agentSessions
                        : agentSessions.slice(0, 8);
                      return (
                        <div key={agent.key} className="session-list__agent">
                          <div className="session-list__agent-head">
                            <ProductTag product={agent.product} />
                            <span title={agent.instanceId}>
                              {agent.surface || '未知入口'}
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
                                  ? '收起'
                                  : `${agentSessions.length} 会话`}
                              </button>
                            ) : (
                              <span className="session-list__agent-count">
                                {agentSessions.length} 会话
                              </span>
                            )}
                          </div>
                          <div className="session-list__items">
                            {visibleSessions.map((session) => {
                              const active =
                                session.status === 'active' ||
                                session.status === 'resumed';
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
                                  title={`${
                                    session.status === 'resumed'
                                      ? '已恢复 · 未观测到结束'
                                      : active
                                        ? '进行中 · 未观测到结束'
                                        : '已结束'
                                  } · ${session.id}\n${timeLabel(
                                    session.last_event_at ?? session.started_at,
                                  )}`}
                                  onClick={() => selectSession(session.id)}
                                >
                                  <span
                                    className={`session-list__dot${
                                      active ? ' is-active' : ''
                                    }`}
                                  />
                                  <span className="session-list__time">
                                    {compactTime(
                                      session.last_event_at ??
                                        session.started_at,
                                    )}
                                  </span>
                                  <span className="session-list__id">
                                    {shortId(session.id)}
                                  </span>
                                </button>
                              );
                            })}
                          </div>
                        </div>
                      );
                    })}
                  </section>
                ))}
              </div>
            ) : (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description="没有匹配的会话"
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
                    ? '选择左侧会话后查看执行链路'
                    : '暂无会话可观测；该终端已在线，但尚未采集到 Agent 会话事件。'
                }
              />
            </Card>
          )}
        </section>
      </div>
    </Flex>
  );
}
