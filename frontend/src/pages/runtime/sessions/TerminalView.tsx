import { keepPreviousData, useQuery } from '@tanstack/react-query';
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
import { useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import EndpointIdentity from '@/components/EndpointIdentity';
import type { EndpointOwner } from '@/services/ant-design-pro/api';
import {
  getSessionTreePage,
  type SessionTreeEndpoint,
} from '@/services/axivow/runtime';
import { formatRelativeTime, shortId } from './browser-model';

const PAGE_SIZE_OPTIONS = [10, 20, 50];
const DEFAULT_PAGE_SIZE = 20;

type Props = {
  onSelectEndpoint: (endpointId: string) => void;
};

type TerminalRow = {
  endpointId: string;
  hostname: string;
  owner?: EndpointOwner | null;
  status: string;
  os: string;
  agentVersion?: string;
  products: string[];
  sessionCount: number;
  activeCount: number;
  riskCount: number;
  gapCount: number;
  lastSeenAt?: string;
};

function uniqueProducts(tree?: SessionTreeEndpoint) {
  const products = new Set<string>();
  for (const user of tree?.users ?? []) {
    for (const agent of user.agents) {
      if (agent.agent_product) products.add(agent.agent_product);
    }
  }
  return [...products];
}

function toRows(treeEndpoints: SessionTreeEndpoint[]): TerminalRow[] {
  return treeEndpoints
    .map((tree) => ({
      endpointId: tree.endpoint_id,
      hostname:
        tree.hostname ||
        getIntl().formatMessage(
          {
            id: 'pages.runtime.sessions.terminals.fallbackName',
            defaultMessage: '终端 {id}',
          },
          { id: shortId(tree.endpoint_id) },
        ),
      status: tree.status || 'unknown',
      owner: tree.endpoint_owner ?? null,
      os: tree.os || '—',
      agentVersion: tree.agent_version,
      products: uniqueProducts(tree),
      sessionCount: tree.session_count,
      activeCount: tree.active_count,
      riskCount: tree.risk_count ?? 0,
      gapCount: tree.coverage_gap_count ?? 0,
      lastSeenAt: tree.last_seen_at ?? undefined,
    }))
    .sort((left, right) => {
      const leftOnline = left.status === 'online' ? 0 : 1;
      const rightOnline = right.status === 'online' ? 0 : 1;
      return (
        leftOnline - rightOnline ||
        right.sessionCount - left.sessionCount ||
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

/**
 * 终端视图：按终端聚合会话与风险，点击行下钻到该终端的会话列表。
 * 终端行由 Session Tree 的终端级分页返回，翻页请求服务端，不在本地截断。
 */
export default function TerminalView({ onSelectEndpoint }: Props) {
  const intl = useIntl();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const treeQuery = useQuery({
    queryKey: ['runtime', 'session-browser', 'tree', page, pageSize],
    queryFn: () =>
      getSessionTreePage({
        limit: 100,
        endpoint_limit: pageSize,
        endpoint_offset: (page - 1) * pageSize,
      }),
    placeholderData: keepPreviousData,
  });

  const rows = useMemo(
    () => toRows(treeQuery.data?.endpoints ?? []),
    [treeQuery.data],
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
      render: (_, record) => (
        <Space orientation="vertical" size={0}>
          <span>{record.os}</span>
          {record.agentVersion ? (
            <Typography.Text type="secondary">
              Agent {record.agentVersion}
            </Typography.Text>
          ) : null}
        </Space>
      ),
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
            {intl.formatMessage({
              id: 'pages.runtime.sessions.terminals.noSessions',
              defaultMessage: '无会话',
            })}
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
        intl.formatMessage(
          {
            id: 'pages.runtime.sessions.terminals.sessionCount',
            defaultMessage: '{active} 进行中 / {total} 总计',
          },
          {
            active: record.activeCount,
            total: record.sessionCount,
          },
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.column.risk',
        defaultMessage: '风险 / 缺口',
      }),
      key: 'risk',
      render: (_, record) => {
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

  return (
    <section
      aria-label={intl.formatMessage({
        id: 'pages.runtime.sessions.terminals.viewLabel',
        defaultMessage: '终端视图',
      })}
      className="session-browser-terminals"
    >
      {treeQuery.isError ? (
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
            id: 'pages.runtime.sessions.terminals.loadFailedDescription',
            defaultMessage: '无法读取终端会话聚合，请稍后重试。',
          })}
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.terminals.loadFailed',
            defaultMessage: '终端数据加载失败',
          })}
          type="error"
        />
      ) : null}
      <Table<TerminalRow>
        columns={columns}
        dataSource={rows}
        loading={treeQuery.isFetching}
        pagination={{
          current: page,
          pageSize,
          total: treeQuery.data?.total_endpoints ?? rows.length,
          pageSizeOptions: PAGE_SIZE_OPTIONS,
          showSizeChanger: true,
          showTotal: (total) =>
            intl.formatMessage(
              {
                id: 'pages.runtime.sessions.terminals.total',
                defaultMessage: '共 {total} 台终端',
              },
              { total },
            ),
          onChange: (nextPage, nextSize) => {
            if (nextSize !== pageSize) {
              setPageSize(nextSize);
              setPage(1);
              return;
            }
            setPage(nextPage);
          },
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
