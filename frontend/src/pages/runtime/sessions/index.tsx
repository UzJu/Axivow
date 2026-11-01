import { history } from '@umijs/max';
import {
  Alert,
  Card,
  Col,
  Empty,
  Input,
  Row,
  Space,
  Spin,
  Table,
  Tag,
  Tree,
  Typography,
} from 'antd';
import type { DataNode } from 'antd/es/tree';
import { useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import {
  getSessionTree,
  listRuntimeEndpoints,
  listRuntimeSessions,
  type RuntimeEndpoint,
  type RuntimeSession,
  type SessionTreeResponse,
} from '@/services/axivow/runtime';
import {
  buildSessionTree,
  filterSessionTree,
  fromApiSessionTree,
  type SessionTree,
} from './model';

type Selection = {
  level: 'all' | 'terminal' | 'user' | 'agent' | 'session';
  endpointId?: string;
  osUser?: string;
  agentKey?: string;
  sessionId?: string;
};

function shortId(id: string) {
  return id.length > 10 ? `${id.slice(0, 8)}…` : id;
}

function timeLabel(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString();
}

function sessionsForSelection(tree: SessionTree, selection: Selection) {
  if (selection.level === 'all') {
    return tree.terminals.flatMap((terminal) =>
      terminal.users.flatMap((user) =>
        user.agents.flatMap((agent) => agent.sessions),
      ),
    );
  }
  const terminal = tree.terminals.find(
    (item) => item.endpointId === selection.endpointId,
  );
  if (!terminal) return [];
  if (selection.level === 'terminal') {
    return terminal.users.flatMap((user) =>
      user.agents.flatMap((agent) => agent.sessions),
    );
  }
  const user = terminal.users.find(
    (item) => item.osUserId === selection.osUser,
  );
  if (!user) return [];
  if (selection.level === 'user') {
    return user.agents.flatMap((agent) => agent.sessions);
  }
  const agent = user.agents.find((item) => item.key === selection.agentKey);
  return agent?.sessions ?? [];
}

export default function RuntimeSessionsPage() {
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const [sessions, setSessions] = useState<RuntimeSession[]>([]);
  const [apiTree, setApiTree] = useState<SessionTreeResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState('');
  const [selection, setSelection] = useState<Selection>({ level: 'all' });

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    (async () => {
      try {
        const [endpointPage, treePage] = await Promise.all([
          listRuntimeEndpoints(),
          getSessionTree(),
        ]);
        if (cancelled) return;
        setEndpoints(endpointPage.items ?? []);
        setApiTree(treePage);
        setSessions([]);
        setError(null);
      } catch {
        // Older backends may not expose the tree endpoint yet. Fall back to
        // grouping the first session page on the client.
        try {
          const [endpointPage, sessionPage] = await Promise.all([
            listRuntimeEndpoints(),
            listRuntimeSessions({ limit: 200 }),
          ]);
          if (cancelled) return;
          setEndpoints(endpointPage.items ?? []);
          setSessions(sessionPage.items ?? []);
          setApiTree(null);
          setError(null);
        } catch (err: unknown) {
          if (cancelled) return;
          setError(err instanceof Error ? err.message : '加载会话失败');
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const tree = useMemo(
    () =>
      apiTree
        ? fromApiSessionTree(apiTree, endpoints)
        : buildSessionTree(endpoints, sessions),
    [apiTree, endpoints, sessions],
  );
  const filtered = useMemo(
    () => filterSessionTree(tree, search),
    [tree, search],
  );

  const keyMeta = useMemo(() => {
    const meta = new Map<string, Selection>();
    meta.set('all', { level: 'all' });
    for (const terminal of filtered.terminals) {
      meta.set(`ep:${terminal.endpointId}`, {
        level: 'terminal',
        endpointId: terminal.endpointId,
      });
      for (const user of terminal.users) {
        meta.set(`user:${terminal.endpointId}:${user.osUserId}`, {
          level: 'user',
          endpointId: terminal.endpointId,
          osUser: user.osUserId,
        });
        for (const agent of user.agents) {
          meta.set(
            `agent:${terminal.endpointId}:${user.osUserId}:${agent.key}`,
            {
              level: 'agent',
              endpointId: terminal.endpointId,
              osUser: user.osUserId,
              agentKey: agent.key,
            },
          );
          for (const session of agent.sessions) {
            meta.set(`session:${session.id}`, {
              level: 'session',
              sessionId: session.id,
            });
          }
        }
      }
    }
    return meta;
  }, [filtered]);

  const treeData = useMemo<DataNode[]>(() => {
    const nodes: DataNode[] = [
      {
        key: 'all',
        title: (
          <Space size={8}>
            <span>全部会话</span>
            <Typography.Text type="secondary">
              {tree.totalSessions}（{tree.activeSessions} 进行中）
            </Typography.Text>
          </Space>
        ),
      },
    ];
    for (const terminal of filtered.terminals) {
      const children: DataNode[] = [];
      for (const user of terminal.users) {
        const agentNodes: DataNode[] = user.agents.map((agent) => ({
          key: `agent:${terminal.endpointId}:${user.osUserId}:${agent.key}`,
          title: (
            <Space size={6} wrap>
              <ProductTag product={agent.product} />
              {agent.version ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {agent.version}
                </Typography.Text>
              ) : null}
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {agent.sessionCount}
              </Typography.Text>
            </Space>
          ),
          children: agent.sessions.map((session) => ({
            key: `session:${session.id}`,
            title: (
              <Space size={6}>
                <span>{shortId(session.id)}</span>
                <Tag
                  color={session.status === 'active' ? 'green' : 'default'}
                  style={{ marginInlineEnd: 0 }}
                >
                  {session.status}
                </Tag>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {timeLabel(session.last_event_at ?? session.started_at)}
                </Typography.Text>
              </Space>
            ),
          })),
        }));
        children.push({
          key: `user:${terminal.endpointId}:${user.osUserId}`,
          title: (
            <Space size={8}>
              <span>{user.osUserId || '未知用户'}</span>
              <Typography.Text type="secondary">
                {user.sessionCount}
              </Typography.Text>
            </Space>
          ),
          children: agentNodes,
        });
      }
      nodes.push({
        key: `ep:${terminal.endpointId}`,
        title: (
          <Space size={6} wrap>
            <Tag
              color={
                terminal.status === 'online'
                  ? 'green'
                  : terminal.status === 'offline'
                    ? 'default'
                    : 'orange'
              }
              style={{ marginInlineEnd: 0 }}
            >
              {terminal.status}
            </Tag>
            <span>{terminal.hostname}</span>
            <Typography.Text type="secondary">
              {terminal.sessionCount}
            </Typography.Text>
          </Space>
        ),
        children,
      });
    }
    return nodes;
  }, [filtered, tree.activeSessions, tree.totalSessions]);

  const rows = useMemo(
    () => sessionsForSelection(tree, selection),
    [tree, selection],
  );

  const selectedKey = useMemo(() => {
    switch (selection.level) {
      case 'session':
        return `session:${selection.sessionId}`;
      case 'agent':
        return `agent:${selection.endpointId}:${selection.osUser}:${selection.agentKey}`;
      case 'user':
        return `user:${selection.endpointId}:${selection.osUser}`;
      case 'terminal':
        return `ep:${selection.endpointId}`;
      default:
        return 'all';
    }
  }, [selection]);

  if (loading) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error) {
    return <Alert type="error" showIcon title={error} />;
  }

  return (
    <Row gutter={16}>
      <Col flex="280px">
        <Card size="small" title="终端" styles={{ body: { padding: 12 } }}>
          <Input.Search
            allowClear
            placeholder="搜索终端 / 用户 / 产品 / 会话"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            style={{ marginBottom: 8 }}
          />
          {tree.totalSessions === 0 ? (
            <Empty
              description="尚未收到任何 Agent 会话"
              image={Empty.PRESENTED_IMAGE_SIMPLE}
            />
          ) : (
            <Tree
              treeData={treeData}
              defaultExpandAll={false}
              defaultExpandedKeys={['all']}
              selectedKeys={[selectedKey]}
              onSelect={(keys) => {
                const key = String(keys[0] ?? '');
                const meta = keyMeta.get(key);
                if (!meta) return;
                if (meta.level === 'session' && meta.sessionId) {
                  history.push(`/runtime/sessions/${meta.sessionId}`);
                  return;
                }
                setSelection(meta);
              }}
            />
          )}
        </Card>
      </Col>
      <Col flex="auto">
        <Card
          size="small"
          title={
            <Space size={8}>
              <span>会话</span>
              <Typography.Text type="secondary">{rows.length}</Typography.Text>
            </Space>
          }
        >
          <Table<RuntimeSession>
            size="small"
            rowKey="id"
            dataSource={rows}
            pagination={false}
            columns={[
              {
                title: '会话',
                dataIndex: 'id',
                render: (value: string) => (
                  <a onClick={() => history.push(`/runtime/sessions/${value}`)}>
                    {shortId(value)}
                  </a>
                ),
              },
              {
                title: 'Agent',
                dataIndex: 'agent_product',
                render: (value: string) => <ProductTag product={value} />,
              },
              { title: 'OS 用户', dataIndex: 'os_user_id' },
              {
                title: '实例',
                dataIndex: 'agent_instance_id',
                render: (value: string) => (
                  <Typography.Text code style={{ fontSize: 11 }}>
                    {shortId(value)}
                  </Typography.Text>
                ),
              },
              {
                title: '工作区',
                dataIndex: 'cwd',
                ellipsis: true,
                render: (value?: string) => value || '—',
              },
              {
                title: '状态',
                dataIndex: 'status',
                render: (value: string) => (
                  <Tag color={value === 'active' ? 'green' : 'default'}>
                    {value}
                  </Tag>
                ),
              },
              {
                title: '最近活动',
                dataIndex: 'last_event_at',
                render: (value?: string, record?: RuntimeSession) =>
                  timeLabel(value ?? record?.started_at),
              },
            ]}
          />
        </Card>
      </Col>
    </Row>
  );
}
