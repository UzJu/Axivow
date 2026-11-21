import { ThunderboltOutlined } from '@ant-design/icons';
import { history, Link } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Empty,
  Flex,
  Input,
  Row,
  Select,
  Space,
  Spin,
  Statistic,
  Table,
  Tag,
  Typography,
  theme,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import './workspace.less';
import { ProductTag } from '@/components/AIInventory';
import { PageHeading } from '@/components/SecurityPage';
import {
  getSessionTree,
  listRuntimeEndpoints,
  listRuntimeSessions,
  type RuntimeEndpoint,
  type SessionTreeResponse,
} from '@/services/axivow/runtime';
import {
  buildSessionTree,
  fromApiSessionTree,
  type SessionTree,
} from './model';
import { useSessionRefresh } from './use-session-refresh';

type TerminalRow = {
  endpointId: string;
  hostname: string;
  status: string;
  os: string;
  architecture: string;
  agentVersion?: string;
  lastSeenAt?: string;
  lastEventAt?: string;
  products: string[];
  sessionCount: number;
  activeCount: number;
  riskCount: number;
  blockedCount: number;
  coverageGapCount: number;
};

function timeLabel(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString();
}

/** Local development builds report "dev"; it says nothing about the
 *  installed release, so don't surface it as a version. */
function displayVersion(value?: string) {
  const version = value?.trim();
  if (!version || version === 'dev' || version === 'unknown') return '';
  return version;
}

function shortId(value: string) {
  return value.length > 8 ? value.slice(0, 8) : value;
}

function toRows(
  tree: SessionTree,
  endpoints: RuntimeEndpoint[],
): TerminalRow[] {
  const byId = new Map(endpoints.map((endpoint) => [endpoint.id, endpoint]));
  return tree.terminals.map((terminal) => {
    const endpoint = byId.get(terminal.endpointId);
    const products = [
      ...new Set(
        terminal.users.flatMap((user) =>
          user.agents.map((agent) => agent.product),
        ),
      ),
    ];
    return {
      endpointId: terminal.endpointId,
      hostname: terminal.hostname,
      status: terminal.status,
      os: endpoint?.os ?? '—',
      architecture: endpoint?.architecture ?? '',
      agentVersion: displayVersion(endpoint?.agent_version),
      lastSeenAt: endpoint?.last_seen_at ?? endpoint?.last_heartbeat_at,
      lastEventAt: terminal.lastEventAt,
      products,
      sessionCount: terminal.sessionCount,
      activeCount: terminal.activeCount,
      riskCount: terminal.riskCount,
      blockedCount: terminal.blockedCount,
      coverageGapCount: terminal.coverageGapCount,
    };
  });
}

export default function RuntimeSessionsPage() {
  const { token } = theme.useToken();
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState('all');
  const [riskFilter, setRiskFilter] = useState('all');

  // 端点元信息只加载一次，不随会话刷新重复请求。
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const endpointsRef = useRef<RuntimeEndpoint[]>([]);
  useEffect(() => {
    let active = true;
    listRuntimeEndpoints()
      .then((page) => {
        if (!active) return;
        endpointsRef.current = page.items ?? [];
        setEndpoints(page.items ?? []);
      })
      .catch(() => {
        // 元信息失败不影响会话读取；表格会显示“—”而不是零会话。
      });
    return () => {
      active = false;
    };
  }, []);

  // 列表与终端页共用一个刷新调度器：页面可见时每 10 秒重新读取，新入库
  // 的会话无需手动刷新即可出现。
  const load = useCallback(async () => {
    try {
      const treePage = await getSessionTree(200);
      return { apiTree: treePage, tree: null as SessionTree | null };
    } catch {
      // Older backends may not expose the tree endpoint yet.
      const sessionPage = await listRuntimeSessions({ limit: 200 });
      return {
        apiTree: null as SessionTreeResponse | null,
        tree: buildSessionTree(endpointsRef.current, sessionPage.items ?? []),
      };
    }
  }, []);
  const { data, error, loading, refresh } = useSessionRefresh(
    'runtime-sessions',
    load,
  );
  const apiTree = data?.apiTree ?? null;
  const tree = data?.tree ?? null;

  const mergedTree = useMemo(
    () => (apiTree ? fromApiSessionTree(apiTree, endpoints) : tree),
    [apiTree, endpoints, tree],
  );

  const rows = useMemo(() => {
    if (!mergedTree) return [];
    const q = search.trim().toLowerCase();
    return toRows(mergedTree, endpoints)
      .filter((row) => {
        if (statusFilter !== 'all' && row.status !== statusFilter) return false;
        if (
          riskFilter === 'risk' &&
          row.riskCount + row.coverageGapCount === 0
        ) {
          return false;
        }
        if (
          riskFilter === 'clean' &&
          row.riskCount + row.coverageGapCount > 0
        ) {
          return false;
        }
        if (!q) return true;
        return (
          row.hostname.toLowerCase().includes(q) ||
          row.os.toLowerCase().includes(q) ||
          row.products.some((product) => product.toLowerCase().includes(q)) ||
          (row.agentVersion ?? '').toLowerCase().includes(q)
        );
      })
      .sort((left, right) => {
        const leftOnline = left.status === 'online' ? 0 : 1;
        const rightOnline = right.status === 'online' ? 0 : 1;
        if (leftOnline !== rightOnline) return leftOnline - rightOnline;
        return right.sessionCount - left.sessionCount;
      });
  }, [mergedTree, endpoints, search, statusFilter, riskFilter]);

  if (loading) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (!mergedTree) {
    // 失败时显示错误，而不是渲染成“零会话”。
    return error ? (
      <Alert type="error" showIcon title={error} />
    ) : (
      <Empty description="尚未收到任何终端数据" />
    );
  }

  const agentColumns = [
    {
      title: 'Agent 产品 / 实例',
      key: 'agent',
      render: (_: unknown, agent: import('./model').AgentNode) => (
        <Space orientation="vertical" size={4}>
          <ProductTag product={agent.product} />
          <Typography.Text type="secondary">
            {agent.surface || '未知入口'} ·{' '}
            {displayVersion(agent.version) || '版本未上报'}
          </Typography.Text>
          <Typography.Text code copyable>
            {agent.instanceId || '未上报实例 ID'}
          </Typography.Text>
        </Space>
      ),
    },
    { title: 'OS 用户', dataIndex: 'osUserId', key: 'user' },
    {
      title: '会话',
      key: 'count',
      render: (_: unknown, agent: import('./model').AgentNode) => (
        <Space>
          <Tag color={agent.activeCount ? 'processing' : 'default'}>
            {agent.activeCount} 进行中
          </Tag>
          <Typography.Text>{agent.sessionCount} 总计</Typography.Text>
        </Space>
      ),
    },
    {
      title: '操作',
      key: 'open',
      render: (_: unknown, agent: import('./model').AgentNode) => {
        const session =
          agent.sessions.find((item) => item.status === 'active') ??
          agent.sessions[0];
        return session ? (
          <Link
            to={`/runtime/sessions/terminals/${session.endpoint_id}?session=${session.id}`}
          >
            查看会话 →
          </Link>
        ) : (
          '暂无会话'
        );
      },
    },
  ];

  const online = mergedTree.terminals.filter(
    (terminal) => terminal.status === 'online',
  ).length;
  const risky = mergedTree.terminals.filter(
    (terminal) => terminal.riskCount + terminal.coverageGapCount > 0,
  ).length;

  return (
    <Flex vertical gap="middle" className="agent-workspace">
      <PageHeading
        icon={<ThunderboltOutlined />}
        title="Agent 会话"
        subtitle="从终端进入，追踪 Agent 活动、执行链路与安全覆盖。"
        meta={`${mergedTree.totalSessions} 个会话`}
        actions={
          <Button size="small" onClick={refresh}>
            刷新
          </Button>
        }
      />
      {error ? (
        <Alert
          type="warning"
          showIcon
          banner
          title={`刷新失败，显示的是上一次数据：${error}`}
        />
      ) : null}
      <Row gutter={[16, 16]}>
        <Col xs={12} lg={6}>
          <Card size="small">
            <Statistic title="终端" value={mergedTree.terminals.length} />
          </Card>
        </Col>
        <Col xs={12} lg={6}>
          <Card size="small">
            <Statistic
              title="在线"
              value={online}
              suffix={`/ ${mergedTree.terminals.length}`}
            />
          </Card>
        </Col>
        <Col xs={12} lg={6}>
          <Card size="small">
            <Statistic
              title="存在风险或缺口"
              value={risky}
              styles={{
                content: { color: risky ? token.colorWarning : undefined },
              }}
            />
          </Card>
        </Col>
        <Col xs={12} lg={6}>
          <Card size="small">
            <Statistic
              title="进行中会话"
              value={mergedTree.activeSessions}
              suffix={`/ ${mergedTree.totalSessions}`}
            />
          </Card>
        </Col>
      </Row>

      <Card
        size="small"
        title="终端工作台"
        extra={
          <Typography.Text type="secondary">
            {rows.length} 台终端
          </Typography.Text>
        }
      >
        <Space size={12} wrap style={{ marginBottom: 12 }}>
          <Input.Search
            allowClear
            aria-label="搜索终端"
            placeholder="搜索终端 / 系统 / Agent 产品"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            style={{ width: 320 }}
          />
          <Select
            value={statusFilter}
            onChange={setStatusFilter}
            style={{ width: 140 }}
            options={[
              { value: 'all', label: '全部状态' },
              { value: 'online', label: '在线' },
              { value: 'offline', label: '离线' },
              { value: 'degraded', label: '异常' },
            ]}
          />
          <Select
            value={riskFilter}
            onChange={setRiskFilter}
            style={{ width: 160 }}
            options={[
              { value: 'all', label: '全部风险' },
              { value: 'risk', label: '有风险/缺口' },
              { value: 'clean', label: '无风险/缺口' },
            ]}
          />
        </Space>
        <Table<TerminalRow>
          size="small"
          rowKey="endpointId"
          dataSource={rows}
          pagination={{ defaultPageSize: 15, showSizeChanger: true }}
          tableLayout="auto"
          expandable={{
            rowExpandable: (record) =>
              !!mergedTree.terminals
                .find((item) => item.endpointId === record.endpointId)
                ?.users.some((user) => user.agents.length),
            expandedRowRender: (record) => (
              <Table
                size="small"
                pagination={false}
                rowKey="navigationKey"
                columns={agentColumns}
                dataSource={mergedTree.terminals
                  .find((item) => item.endpointId === record.endpointId)
                  ?.users.flatMap((user) =>
                    user.agents.map((agent) => ({
                      ...agent,
                      osUserId: user.osUserId,
                      navigationKey: `${user.osUserId}:${agent.key}`,
                    })),
                  )}
              />
            ),
          }}
          onRow={(record) => ({
            onClick: () =>
              history.push(`/runtime/sessions/terminals/${record.endpointId}`),
            style: { cursor: 'pointer' },
          })}
          columns={[
            {
              title: '终端',
              dataIndex: 'hostname',
              render: (value: string, record) => (
                <Space size={8}>
                  <Link
                    to={`/runtime/sessions/terminals/${record.endpointId}`}
                    onClick={(event) => event.stopPropagation()}
                  >
                    {value}
                  </Link>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {record.agentVersion ? `Agent ${record.agentVersion}` : ''}
                  </Typography.Text>
                  <Typography.Text
                    code
                    style={{ fontSize: 11 }}
                    title={record.endpointId}
                  >
                    {shortId(record.endpointId)}
                  </Typography.Text>
                </Space>
              ),
            },
            {
              title: '状态',
              dataIndex: 'status',
              render: (value: string) => (
                <Tag
                  color={
                    value === 'online'
                      ? 'green'
                      : value === 'offline'
                        ? 'default'
                        : 'orange'
                  }
                >
                  {value === 'online'
                    ? '在线'
                    : value === 'offline'
                      ? '离线'
                      : '异常'}
                </Tag>
              ),
            },
            {
              title: '系统',
              dataIndex: 'os',
              render: (value: string, record) =>
                record.architecture
                  ? `${value} · ${record.architecture}`
                  : value,
            },
            {
              title: 'Agent 产品',
              dataIndex: 'products',
              render: (products: string[]) =>
                products.length ? (
                  <Space size={4} wrap>
                    {products.map((product) => (
                      <ProductTag key={product} product={product} />
                    ))}
                  </Space>
                ) : (
                  <Typography.Text type="secondary">无会话</Typography.Text>
                ),
            },
            {
              title: '会话',
              dataIndex: 'sessionCount',
              render: (value: number, record) =>
                `${record.activeCount} 进行中 / ${value} 总计`,
            },
            {
              title: '风险 / 覆盖',
              dataIndex: 'riskCount',
              render: (value: number, record) => (
                <Space size={4} wrap>
                  {value > 0 ? <Tag color="orange">{value} 风险</Tag> : null}
                  {record.blockedCount > 0 ? (
                    <Tag color="red">阻断 {record.blockedCount}</Tag>
                  ) : null}
                  {record.coverageGapCount > 0 ? (
                    <Tag color="gold">缺口 {record.coverageGapCount}</Tag>
                  ) : null}
                  {value + record.blockedCount + record.coverageGapCount ===
                  0 ? (
                    <Typography.Text type="secondary">无</Typography.Text>
                  ) : null}
                </Space>
              ),
            },
            {
              title: '最近活动',
              dataIndex: 'lastSeenAt',
              render: (_: string, record) =>
                timeLabel(record.lastSeenAt ?? record.lastEventAt),
            },
          ]}
        />
      </Card>
    </Flex>
  );
}
