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
  Tree,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import SessionObservability from '@/components/SessionTrace/SessionObservability';
import {
  getSessionTree,
  listRuntimeEndpoints,
  type RuntimeEndpoint,
  type SessionTreeResponse,
} from '@/services/axivow/runtime';
import { fromApiSessionTree } from '../model';
import '../workspace.less';

function shortId(id: string) {
  return id.length > 10 ? `${id.slice(0, 8)}…` : id;
}

function timeLabel(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString();
}

function agentVersionLabel(value?: string) {
  const version = value?.trim();
  if (!version || version === 'dev' || version === 'unknown') return '未上报';
  return version;
}

export default function TerminalSessionsPage() {
  const { endpointId } = useParams<{ endpointId: string }>();
  const [searchParams] = useSearchParams();
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const [apiTree, setApiTree] = useState<SessionTreeResponse | null>(null);
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    Promise.all([listRuntimeEndpoints(), getSessionTree()])
      .then(([endpointPage, treePage]) => {
        if (cancelled) return;
        setEndpoints(endpointPage.items ?? []);
        setApiTree(treePage);
        setError(null);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setError(err instanceof Error ? err.message : '加载终端失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);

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

  const navigation = useMemo(
    () =>
      terminal?.users.flatMap((user) => {
        const children = user.agents.flatMap((agent) => {
          const matching = agent.sessions.filter(
            (session) =>
              (status === 'all' || session.status === status) &&
              [session.id, agent.product, agent.instanceId, user.osUserId]
                .join(' ')
                .toLowerCase()
                .includes(search.trim().toLowerCase()),
          );
          return matching.length
            ? [
                {
                  key: `agent:${user.osUserId}:${agent.key}`,
                  selectable: false,
                  title: (
                    <Space size={4} wrap>
                      <ProductTag product={agent.product} />
                      <Typography.Text type="secondary">
                        {matching.length} 会话
                      </Typography.Text>
                      <Typography.Text
                        type="secondary"
                        title={agent.instanceId}
                      >
                        {agent.surface || '未知入口'} ·{' '}
                        {shortId(agent.instanceId || '未知实例')}
                      </Typography.Text>
                    </Space>
                  ),
                  children: matching.map((session) => ({
                    key: session.id,
                    isLeaf: true,
                    title: (
                      <Flex vertical gap={2} style={{ padding: '6px 0' }}>
                        <Space>
                          <Typography.Text code>
                            {shortId(session.id)}
                          </Typography.Text>
                          <Tag
                            color={
                              session.status === 'active'
                                ? 'success'
                                : 'default'
                            }
                          >
                            {session.status === 'active'
                              ? '进行中'
                              : session.status === 'ended'
                                ? '已结束'
                                : session.status}
                          </Tag>
                        </Space>
                        <Typography.Text
                          type="secondary"
                          style={{ fontSize: 12 }}
                        >
                          {timeLabel(
                            session.last_event_at ?? session.started_at,
                          )}
                        </Typography.Text>
                      </Flex>
                    ),
                  })),
                },
              ]
            : [];
        });
        return children.length
          ? [
              {
                key: `user:${user.osUserId}`,
                title: `用户 ${user.osUserId}`,
                selectable: false,
                children,
              },
            ]
          : [];
      }) ?? [],
    [terminal, search, status],
  );

  if (loading) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error) {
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
          extra={<Tag>{sessions.length}</Tag>}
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
                label: `${item.hostname} · ${item.sessionCount} 会话`,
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
            ) : navigation.length ? (
              <Tree
                key={`${endpointId}:${search}:${status}`}
                blockNode
                showLine
                defaultExpandAll
                selectedKeys={selected ? [selected.id] : []}
                treeData={navigation}
                height={420}
                onSelect={(keys) => {
                  if (keys.length) selectSession(String(keys[0]));
                }}
              />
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
