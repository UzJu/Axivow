import { useQuery } from '@tanstack/react-query';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Space,
  Table,
  type TableProps,
  Tag,
  Typography,
} from 'antd';
import { useMemo } from 'react';
import { ProductTag } from '@/components/AIInventory';
import EndpointIdentity from '@/components/EndpointIdentity';
import type { EndpointOwner } from '@/services/ant-design-pro/api';
import {
  getSessionTree,
  listRuntimeEndpoints,
  type RuntimeEndpoint,
  type SessionTreeEndpoint,
} from '@/services/axivow/runtime';
import { formatRelativeTime, shortId } from './browser-model';

type Props = {
  onSelectEndpoint: (endpointId: string) => void;
};

type TerminalRow = {
  endpointId: string;
  hostname: string;
  owner?: EndpointOwner | null;
  status: string;
  os: string;
  architecture: string;
  products: string[];
  sessionCount: number | null;
  activeCount: number | null;
  riskCount: number | null;
  gapCount: number | null;
  lastSeenAt?: string;
};

function uniqueProducts(
  endpoint?: RuntimeEndpoint,
  tree?: SessionTreeEndpoint,
) {
  const products = new Set<string>();
  for (const user of tree?.users ?? []) {
    for (const agent of user.agents) {
      if (agent.agent_product) products.add(agent.agent_product);
    }
  }
  for (const capability of endpoint?.capabilities ?? []) {
    if (capability.agent_product) products.add(capability.agent_product);
  }
  return [...products];
}

function toRows(
  endpoints: RuntimeEndpoint[],
  treeEndpoints: SessionTreeEndpoint[],
  aggregateAvailable: boolean,
): TerminalRow[] {
  const endpointById = new Map(endpoints.map((item) => [item.id, item]));
  const treeById = new Map(
    treeEndpoints.map((item) => [item.endpoint_id, item]),
  );
  const ids = new Set([...endpointById.keys(), ...treeById.keys()]);

  return [...ids]
    .map((id) => {
      const endpoint = endpointById.get(id);
      const tree = treeById.get(id);
      return {
        endpointId: id,
        hostname:
          endpoint?.hostname ||
          tree?.hostname ||
          getIntl().formatMessage(
            {
              id: 'pages.runtime.sessions.terminals.fallbackName',
              defaultMessage: '终端 {id}',
            },
            { id: shortId(id) },
          ),
        status: endpoint?.status || tree?.status || 'unknown',
        owner: endpoint?.owner ?? tree?.endpoint_owner ?? null,
        os: endpoint?.os || '—',
        architecture: endpoint?.architecture || '',
        products: uniqueProducts(endpoint, tree),
        sessionCount: aggregateAvailable ? (tree?.session_count ?? 0) : null,
        activeCount: aggregateAvailable ? (tree?.active_count ?? 0) : null,
        riskCount: aggregateAvailable ? (tree?.risk_count ?? 0) : null,
        gapCount: aggregateAvailable ? (tree?.coverage_gap_count ?? 0) : null,
        lastSeenAt: endpoint?.last_seen_at ?? endpoint?.last_heartbeat_at,
      } satisfies TerminalRow;
    })
    .sort((left, right) => {
      const leftOnline = left.status === 'online' ? 0 : 1;
      const rightOnline = right.status === 'online' ? 0 : 1;
      return (
        leftOnline - rightOnline ||
        (right.sessionCount ?? -1) - (left.sessionCount ?? -1) ||
        left.hostname.localeCompare(right.hostname)
      );
    });
}

function statusTag(status: string) {
  const intl = getIntl();
  if (status === 'online') {
    return (
      <Tag color="green">
        {intl.formatMessage({
          id: 'pages.runtime.sessions.terminals.status.online',
          defaultMessage: '在线',
        })}
      </Tag>
    );
  }
  if (status === 'offline') {
    return (
      <Tag>
        {intl.formatMessage({
          id: 'pages.runtime.sessions.terminals.status.offline',
          defaultMessage: '离线',
        })}
      </Tag>
    );
  }
  if (status === 'degraded') {
    return (
      <Tag color="orange">
        {intl.formatMessage({
          id: 'pages.runtime.sessions.terminals.status.degraded',
          defaultMessage: '异常',
        })}
      </Tag>
    );
  }
  return (
    <Tag>
      {status ||
        intl.formatMessage({
          id: 'pages.runtime.sessions.terminals.status.unknown',
          defaultMessage: '未知',
        })}
    </Tag>
  );
}

/** 终端视图：按终端聚合会话与风险，点击行下钻到该终端的会话列表。 */
export default function TerminalView({ onSelectEndpoint }: Props) {
  const intl = useIntl();
  const endpointsQuery = useQuery({
    queryKey: ['runtime', 'session-browser', 'endpoints'],
    queryFn: () => listRuntimeEndpoints(),
  });
  const treeQuery = useQuery({
    queryKey: ['runtime', 'session-browser', 'tree'],
    queryFn: () => getSessionTree(200),
  });

  const aggregateAvailable = treeQuery.isSuccess;
  const rows = useMemo(
    () =>
      toRows(
        endpointsQuery.data?.items ?? [],
        treeQuery.data?.endpoints ?? [],
        aggregateAvailable,
      ),
    [aggregateAvailable, endpointsQuery.data, treeQuery.data],
  );

  const columns: TableProps<TerminalRow>['columns'] = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.endpoint',
        defaultMessage: '终端',
      }),
      key: 'endpoint',
      render: (_, record) => (
        <Space orientation="vertical" size={0}>
          <EndpointIdentity
            hostname={record.hostname}
            endpointId={record.endpointId}
            owner={record.owner}
          />
          <Typography.Text code type="secondary">
            {shortId(record.endpointId)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      key: 'status',
      render: (value: string) => statusTag(value),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.os',
        defaultMessage: '系统',
      }),
      key: 'os',
      render: (_, record) =>
        record.architecture
          ? `${record.os} · ${record.architecture}`
          : record.os,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.products',
        defaultMessage: 'Agent 产品',
      }),
      key: 'products',
      render: (_, record) =>
        record.products.length ? (
          <Space size={4} wrap>
            {record.products.map((product) => (
              <ProductTag key={product} product={product} />
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">
            {aggregateAvailable
              ? intl.formatMessage({
                  id: 'pages.runtime.sessions.terminals.noSessions',
                  defaultMessage: '无会话',
                })
              : '—'}
          </Typography.Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.sessions',
        defaultMessage: '会话数',
      }),
      key: 'sessions',
      render: (_, record) =>
        record.sessionCount == null ? (
          <Typography.Text type="secondary">—</Typography.Text>
        ) : (
          intl.formatMessage(
            {
              id: 'pages.runtime.sessions.terminals.sessionCount',
              defaultMessage: '{active} 进行中 / {total} 总计',
            },
            {
              active: record.activeCount ?? 0,
              total: record.sessionCount,
            },
          )
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.risk',
        defaultMessage: '风险 / 缺口',
      }),
      key: 'risk',
      render: (_, record) => {
        if (record.riskCount == null || record.gapCount == null) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        const tags = [
          record.riskCount > 0 ? (
            <Tag key="risk" color="orange">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.terminals.riskCount',
                  defaultMessage: '风险 {count}',
                },
                { count: record.riskCount },
              )}
            </Tag>
          ) : null,
          record.gapCount > 0 ? (
            <Tag key="gap" color="gold">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.terminals.gapCount',
                  defaultMessage: '缺口 {count}',
                },
                { count: record.gapCount },
              )}
            </Tag>
          ) : null,
        ].filter(Boolean);
        return tags.length ? (
          <Space size={4} wrap>
            {tags}
          </Space>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.sessions.terminals.none',
              defaultMessage: '无',
            })}
          </Typography.Text>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.lastSeen',
        defaultMessage: '最近活动',
      }),
      dataIndex: 'lastSeenAt',
      key: 'lastSeenAt',
      render: (value?: string) => formatRelativeTime(value),
    },
  ];

  const failed = endpointsQuery.error && treeQuery.error;

  return (
    <section
      aria-label={intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.viewLabel',
        defaultMessage: '终端视图',
      })}
      className="session-browser-terminals"
    >
      {failed ? (
        <Alert
          action={
            <Button
              size="small"
              onClick={() => {
                void endpointsQuery.refetch();
                void treeQuery.refetch();
              }}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.terminals.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          description={intl.formatMessage({
            id: 'pages.runtime.sessions.terminals.loadFailedDescription',
            defaultMessage: '无法读取终端元信息或会话聚合，请稍后重试。',
          })}
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.terminals.loadFailed',
            defaultMessage: '终端数据加载失败',
          })}
          type="error"
        />
      ) : null}
      {treeQuery.isError && !endpointsQuery.isError ? (
        <Alert
          action={
            <Button size="small" onClick={() => void treeQuery.refetch()}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.terminals.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          description={intl.formatMessage({
            id: 'pages.runtime.sessions.terminals.aggregateUnavailableDescription',
            defaultMessage:
              '终端元信息仍可浏览；会话数与风险/缺口显示为“—”，不代表 0。',
          })}
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.terminals.aggregateUnavailable',
            defaultMessage: '会话聚合暂不可用',
          })}
          type="warning"
        />
      ) : null}
      <Table<TerminalRow>
        columns={columns}
        dataSource={rows}
        loading={endpointsQuery.isPending || treeQuery.isPending}
        pagination={{
          pageSize: 15,
          pageSizeOptions: [20, 50, 100],
          showSizeChanger: true,
          showTotal: (total) =>
            intl.formatMessage(
              {
                id: 'pages.runtime.sessions.terminals.total',
                defaultMessage: '共 {total} 台终端',
              },
              { total },
            ),
        }}
        rowKey="endpointId"
        scroll={{ x: 960 }}
        size="small"
        onRow={(record) => ({
          onClick: () => onSelectEndpoint(record.endpointId),
          onKeyDown: (event) => {
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              onSelectEndpoint(record.endpointId);
            }
          },
          style: { cursor: 'pointer' },
          tabIndex: 0,
        })}
      />
    </section>
  );
}
