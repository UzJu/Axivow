import { DashboardOutlined, ReloadOutlined } from '@ant-design/icons';
import { getLocale, Link, useIntl } from '@umijs/max';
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
  const intl = useIntl();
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
      setError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.runtime.observability.loadFailed',
              defaultMessage: '可观测性数据加载失败',
            }),
      );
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
        title={intl.formatMessage({
          id: 'pages.runtime.observability.title',
          defaultMessage: '可观测性',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.runtime.observability.subtitle',
          defaultMessage:
            '会话、风险和覆盖计数来自 Agent 上报的 Session Tree 与终端心跳；未上报的字段显示为未知，不能据此判定安全。',
        })}
        actions={
          <>
            <Button icon={<ReloadOutlined />} onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.runtime.observability.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
            <Link to="/runtime/sessions">
              {intl.formatMessage({
                id: 'pages.runtime.observability.viewSessions',
                defaultMessage: '查看 Agent 会话',
              })}
            </Link>
            <Link to="/inventory/endpoints">
              {intl.formatMessage({
                id: 'pages.runtime.observability.viewEndpoints',
                defaultMessage: '查看终端',
              })}
            </Link>
          </>
        }
      />
      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.observability.loadErrorTitle',
            defaultMessage: '无法加载可观测性数据',
          })}
          description={error}
          action={
            <Button onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.runtime.observability.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}
      <Row gutter={[12, 12]}>
        {[
          [
            intl.formatMessage({
              id: 'pages.runtime.observability.stats.endpoints',
              defaultMessage: '终端',
            }),
            rows.length,
          ],
          [
            intl.formatMessage({
              id: 'pages.runtime.observability.stats.sessions',
              defaultMessage: '会话总数',
            }),
            tree?.total_sessions ?? 0,
          ],
          [
            intl.formatMessage({
              id: 'pages.runtime.observability.stats.activeSessions',
              defaultMessage: '活跃会话',
            }),
            tree?.active_sessions ?? 0,
          ],
          [
            intl.formatMessage({
              id: 'pages.runtime.observability.stats.riskSessions',
              defaultMessage: '风险会话',
            }),
            riskSessions,
          ],
          [
            intl.formatMessage({
              id: 'pages.runtime.observability.stats.coverageGaps',
              defaultMessage: '覆盖缺口',
            }),
            coverageGaps,
          ],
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
          emptyText: intl.formatMessage({
            id: 'pages.runtime.observability.empty',
            defaultMessage:
              '尚未收到 Session Tree 数据。没有数据不代表没有 Agent 活动，请检查终端接入与心跳。',
          }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.runtime.observability.column.endpoint',
              defaultMessage: '终端',
            }),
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
            title: intl.formatMessage({
              id: 'pages.runtime.observability.column.status',
              defaultMessage: '状态',
            }),
            dataIndex: 'status',
            width: 90,
            render: (value: string) => (
              <Tag color={value === 'online' ? 'green' : 'default'}>
                {value === 'online'
                  ? intl.formatMessage({
                      id: 'pages.runtime.observability.status.online',
                      defaultMessage: '在线',
                    })
                  : value === 'offline'
                    ? intl.formatMessage({
                        id: 'pages.runtime.observability.status.offline',
                        defaultMessage: '离线',
                      })
                    : value ||
                      intl.formatMessage({
                        id: 'pages.runtime.observability.status.unknown',
                        defaultMessage: '未知',
                      })}
              </Tag>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.observability.column.aiAgent',
              defaultMessage: 'AI Agent',
            }),
            key: 'products',
            render: (_, row) =>
              row.products.length
                ? row.products.map((product) => (
                    <ProductTag key={product} product={product} />
                  ))
                : intl.formatMessage({
                    id: 'pages.runtime.observability.notReported',
                    defaultMessage: '未上报',
                  }),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.observability.column.sessions',
              defaultMessage: '会话 / 活跃',
            }),
            key: 'sessions',
            width: 120,
            render: (_, row) => `${row.session_count} / ${row.active_count}`,
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.observability.column.risk',
              defaultMessage: '风险 / 阻断',
            }),
            key: 'risk',
            width: 130,
            render: (_, row) => (
              <Space size={4}>
                <Tag color={(row.risk_count ?? 0) > 0 ? 'red' : 'default'}>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.observability.riskTag',
                      defaultMessage: '风险 {count}',
                    },
                    {
                      count:
                        row.risk_count ??
                        intl.formatMessage({
                          id: 'pages.runtime.observability.unknown',
                          defaultMessage: '未知',
                        }),
                    },
                  )}
                </Tag>
                <Tag
                  color={(row.blocked_count ?? 0) > 0 ? 'orange' : 'default'}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.observability.blockTag',
                      defaultMessage: '阻断 {count}',
                    },
                    {
                      count:
                        row.blocked_count ??
                        intl.formatMessage({
                          id: 'pages.runtime.observability.unknown',
                          defaultMessage: '未知',
                        }),
                    },
                  )}
                </Tag>
              </Space>
            ),
          },
          {
            title: (
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.runtime.observability.coverageGapTooltip',
                  defaultMessage:
                    '覆盖缺口是 Agent 明确上报的未观测项，例如权限不足或产品未支持的事件；它表示可观测性不完整，不等于已确认风险。',
                })}
              >
                <span>
                  {intl.formatMessage({
                    id: 'pages.runtime.observability.column.coverageGap',
                    defaultMessage: '覆盖缺口',
                  })}
                </span>
              </Tooltip>
            ),
            dataIndex: 'coverage_gap_count',
            width: 100,
            render: (value?: number) =>
              value === undefined
                ? intl.formatMessage({
                    id: 'pages.runtime.observability.notReported',
                    defaultMessage: '未上报',
                  })
                : value,
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.observability.column.lastHeartbeat',
              defaultMessage: '最近心跳',
            }),
            dataIndex: 'lastSeenAt',
            width: 180,
            render: (value?: string) =>
              value
                ? new Date(value).toLocaleString(getLocale(), {
                    hour12: false,
                  })
                : '—',
          },
        ]}
      />
    </Space>
  );
}
