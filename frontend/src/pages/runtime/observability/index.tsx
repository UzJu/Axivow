import { DashboardOutlined, ReloadOutlined } from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Col,
  Row,
  Space,
  Statistic,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import { PageHeading } from '@/components/SecurityPage';
import {
  getSessionTree,
  listRuntimeEndpoints,
  type RuntimeEndpoint,
  type SessionTreeEndpoint,
  type SessionTreeResponse,
} from '@/services/axivow/runtime';

type ObservabilityRow = SessionTreeEndpoint & {
  os: string;
  agentVersion: string;
  lastSeenAt?: string;
  products: string[];
};

function productsOf(endpoint: SessionTreeEndpoint) {
  return [
    ...new Set(
      endpoint.users.flatMap((user) =>
        user.agents.map((agent) => agent.agent_product),
      ),
    ),
  ];
}

function displayVersion(value?: string) {
  const version = value?.trim();
  return !version || version === 'dev' || version === 'unknown' ? '' : version;
}

/**
 * 可观测性总览只使用现有 Session Tree 与终端心跳数据：会话数、活跃数、
 * 风险/阻断计数和 Agent 上报的覆盖缺口。没有数据的项显示为未知，不推断安全。
 */
export default function ObservabilityPage() {
  const [tree, setTree] = useState<SessionTreeResponse | null>(null);
  const [endpoints, setEndpoints] = useState<RuntimeEndpoint[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const load = async () => {
    setLoading(true);
    setError('');
    try {
      const [treePage, endpointPage] = await Promise.all([
        getSessionTree(200),
        listRuntimeEndpoints(),
      ]);
      setTree(treePage);
      setEndpoints(endpointPage.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : '可观测性数据加载失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const endpointMap = useMemo(
    () => new Map(endpoints.map((endpoint) => [endpoint.id, endpoint])),
    [endpoints],
  );
  const rows: ObservabilityRow[] = useMemo(
    () =>
      (tree?.endpoints ?? []).map((item) => {
        const endpoint = endpointMap.get(item.endpoint_id);
        return {
          ...item,
          os: endpoint?.os ?? '—',
          agentVersion: displayVersion(endpoint?.agent_version),
          lastSeenAt: endpoint?.last_seen_at ?? endpoint?.last_heartbeat_at,
          products: productsOf(item),
        };
      }),
    [tree, endpointMap],
  );
  const coverageGaps = rows.reduce(
    (sum, row) => sum + (row.coverage_gap_count ?? 0),
    0,
  );
  const riskSessions = rows.reduce(
    (sum, row) => sum + (row.risk_count ?? 0),
    0,
  );

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <PageHeading
        icon={<DashboardOutlined />}
        title="可观测性"
        subtitle="会话、风险和覆盖计数来自 Agent 上报的 Session Tree 与终端心跳；未上报的字段显示为未知，不能据此判定安全。"
        actions={
          <>
            <Button icon={<ReloadOutlined />} onClick={() => void load()}>
              刷新
            </Button>
            <Link to="/runtime/sessions">查看 Agent 会话</Link>
            <Link to="/inventory/endpoints">查看终端</Link>
          </>
        }
      />
      {error ? (
        <Alert
          type="error"
          showIcon
          title="无法加载可观测性数据"
          description={error}
          action={<Button onClick={() => void load()}>重试</Button>}
        />
      ) : null}
      <Row gutter={[12, 12]}>
        {[
          ['终端', rows.length],
          ['会话总数', tree?.total_sessions ?? 0],
          ['活跃会话', tree?.active_sessions ?? 0],
          ['风险会话', riskSessions],
          ['覆盖缺口', coverageGaps],
        ].map(([label, value]) => (
          <Col xs={12} md={8} xl={4} key={String(label)}>
            <Card size="small">
              <Statistic title={label} value={value} loading={loading} />
            </Card>
          </Col>
        ))}
      </Row>
      <Table<ObservabilityRow>
        rowKey="endpoint_id"
        size="small"
        loading={loading}
        dataSource={rows}
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        scroll={{ x: 900 }}
        locale={{
          emptyText:
            '尚未收到 Session Tree 数据。没有数据不代表没有 Agent 活动，请检查终端接入与心跳。',
        }}
        columns={[
          {
            title: '终端',
            key: 'hostname',
            render: (_, row) => (
              <Space orientation="vertical" size={0}>
                <Link
                  to={`/inventory/endpoints?endpoint=${encodeURIComponent(
                    row.endpoint_id,
                  )}`}
                >
                  {row.hostname || row.endpoint_id}
                </Link>
                <Typography.Text type="secondary">
                  {row.os}
                  {row.agentVersion ? ` · v${row.agentVersion}` : ''}
                </Typography.Text>
              </Space>
            ),
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 90,
            render: (value: string) => (
              <Tag color={value === 'online' ? 'green' : 'default'}>
                {value === 'online'
                  ? '在线'
                  : value === 'offline'
                    ? '离线'
                    : value || '未知'}
              </Tag>
            ),
          },
          {
            title: 'AI Agent',
            key: 'products',
            render: (_, row) =>
              row.products.length
                ? row.products.map((product) => (
                    <ProductTag key={product} product={product} />
                  ))
                : '未上报',
          },
          {
            title: '会话 / 活跃',
            key: 'sessions',
            width: 120,
            render: (_, row) => `${row.session_count} / ${row.active_count}`,
          },
          {
            title: '风险 / 阻断',
            key: 'risk',
            width: 130,
            render: (_, row) => (
              <Space size={4}>
                <Tag color={(row.risk_count ?? 0) > 0 ? 'red' : 'default'}>
                  风险 {row.risk_count ?? '未知'}
                </Tag>
                <Tag
                  color={(row.blocked_count ?? 0) > 0 ? 'orange' : 'default'}
                >
                  阻断 {row.blocked_count ?? '未知'}
                </Tag>
              </Space>
            ),
          },
          {
            title: (
              <Tooltip title="覆盖缺口是 Agent 明确上报的未观测项，例如权限不足或产品未支持的事件；它表示可观测性不完整，不等于已确认风险。">
                <span>覆盖缺口</span>
              </Tooltip>
            ),
            dataIndex: 'coverage_gap_count',
            width: 100,
            render: (value?: number) =>
              value === undefined ? '未上报' : value,
          },
          {
            title: '最近心跳',
            dataIndex: 'lastSeenAt',
            width: 180,
            render: (value?: string) =>
              value
                ? new Date(value).toLocaleString('zh-CN', { hour12: false })
                : '—',
          },
        ]}
      />
    </Space>
  );
}
