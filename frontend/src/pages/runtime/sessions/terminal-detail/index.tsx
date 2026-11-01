import { history, useParams, useSearchParams } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Empty,
  Flex,
  Row,
  Space,
  Spin,
  Tag,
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

function shortId(id: string) {
  return id.length > 10 ? `${id.slice(0, 8)}…` : id;
}

function timeLabel(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString();
}

export default function TerminalSessionsPage() {
  const { endpointId } = useParams<{ endpointId: string }>();
  const [searchParams] = useSearchParams();
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const [apiTree, setApiTree] = useState<SessionTreeResponse | null>(null);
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
    return (
      sessions.find((item) => item.session.id === querySession)?.session ??
      sessions.find((item) => item.session.status === 'active')?.session ??
      sessions[0].session
    );
  }, [sessions, querySession]);

  const selectSession = (sessionId: string) => {
    history.replace(
      `/runtime/sessions/terminals/${endpointId}?session=${sessionId}`,
    );
  };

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
    <Flex vertical gap="middle">
      <Space size={12} wrap>
        <Button size="small" onClick={() => history.push('/runtime/sessions')}>
          返回终端列表
        </Button>
        <Typography.Title level={4} style={{ margin: 0 }}>
          {terminal.hostname}
        </Typography.Title>
        <Tag color={terminal.status === 'online' ? 'green' : 'default'}>
          {terminal.status}
        </Tag>
      </Space>

      <Card size="small">
        <Descriptions
          size="small"
          column={4}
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
              children: endpoint?.agent_version || '—',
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
                  <Tag color={terminal.riskCount > 0 ? 'orange' : 'default'}>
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
                <Tag color={terminal.coverageGapCount > 0 ? 'gold' : 'default'}>
                  {terminal.coverageGapCount}
                </Tag>
              ),
            },
          ]}
        />
      </Card>

      <Row gutter={16}>
        <Col flex="320px">
          <Card size="small" title="选择会话">
            {sessions.length ? (
              <Flex vertical gap={12}>
                {terminal.users.map((user) => (
                  <div key={user.osUserId}>
                    <Typography.Text type="secondary">
                      用户 · {user.osUserId}（{user.sessionCount}）
                    </Typography.Text>
                    <Flex vertical gap={8} style={{ marginTop: 6 }}>
                      {user.agents.map((agent) => (
                        <div key={agent.key}>
                          <Space size={6} wrap>
                            <ProductTag product={agent.product} />
                            <Typography.Text
                              type="secondary"
                              style={{ fontSize: 12 }}
                            >
                              {agent.version ?? '版本未知'}
                              {agent.surface ? ` · ${agent.surface}` : ''}
                            </Typography.Text>
                            {agent.riskCount > 0 ? (
                              <Tag color="orange">风险 {agent.riskCount}</Tag>
                            ) : null}
                          </Space>
                          <Flex vertical gap={4} style={{ marginTop: 6 }}>
                            {agent.sessions.map((session) => (
                              <Button
                                key={session.id}
                                type={
                                  selected?.id === session.id
                                    ? 'primary'
                                    : 'text'
                                }
                                size="small"
                                block
                                style={{
                                  justifyContent: 'space-between',
                                  display: 'flex',
                                }}
                                onClick={() => selectSession(session.id)}
                              >
                                <span>{shortId(session.id)}</span>
                                <span>
                                  <Tag
                                    color={
                                      session.status === 'active'
                                        ? 'green'
                                        : 'default'
                                    }
                                    style={{ marginInlineEnd: 6 }}
                                  >
                                    {session.status}
                                  </Tag>
                                  {timeLabel(
                                    session.last_event_at ?? session.started_at,
                                  )}
                                </span>
                              </Button>
                            ))}
                          </Flex>
                        </div>
                      ))}
                    </Flex>
                  </div>
                ))}
              </Flex>
            ) : (
              <Empty description="该终端还没有 Agent 会话" />
            )}
          </Card>
        </Col>
        <Col flex="auto">
          {selected ? (
            <SessionObservability key={selected.id} sessionId={selected.id} />
          ) : (
            <Card size="small">
              <Empty description="选择左侧会话后查看执行链路" />
            </Card>
          )}
        </Col>
      </Row>
    </Flex>
  );
}
