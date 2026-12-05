import { DownOutlined, PlusOutlined, SearchOutlined } from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Dropdown,
  Empty,
  Input,
  Select,
  Space,
  Typography,
  theme,
} from 'antd';
import { useMemo, useState } from 'react';
import type { GatewayProvider, GatewayRoute } from '@/services/axivow/gateway';
import { type CredentialState, CredentialTag } from './credential-tag';
import { useRoutesStyles } from './styles';

type ProviderRow = {
  provider: GatewayProvider;
  routeCount: number;
  credentialState: CredentialState;
};

export type ProviderSectionProps = {
  providers: GatewayProvider[];
  statuses: Record<string, CredentialState>;
  routes: GatewayRoute[];
  loading: boolean;
  error: string;
  canWrite: boolean;
  onRefresh: () => void;
  onAdd: () => void;
  onEdit: (provider: GatewayProvider) => void;
  onDelete: (provider: GatewayProvider, routeCount: number) => void;
  onViewRoutes: (providerID: string) => void;
};

export function ProviderSection(props: ProviderSectionProps) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const { styles } = useRoutesStyles();
  const [query, setQuery] = useState('');
  const [credentialFilter, setCredentialFilter] = useState<
    CredentialState | undefined
  >();

  const rows: ProviderRow[] = useMemo(() => {
    const routeCounts = new Map<string, number>();
    for (const route of props.routes) {
      routeCounts.set(
        route.provider,
        (routeCounts.get(route.provider) ?? 0) + 1,
      );
    }
    const q = query.trim().toLowerCase();
    return props.providers
      .map((provider) => ({
        provider,
        routeCount: routeCounts.get(provider.id) ?? 0,
        credentialState: props.statuses[provider.id] ?? 'unknown',
      }))
      .filter((row) => {
        if (q) {
          const haystack = [
            row.provider.id,
            row.provider.base_url,
            row.provider.auth_header ?? '',
          ]
            .join(' ')
            .toLowerCase();
          if (!haystack.includes(q)) return false;
        }
        if (credentialFilter && row.credentialState !== credentialFilter) {
          return false;
        }
        return true;
      });
  }, [props.providers, props.routes, props.statuses, query, credentialFilter]);

  const columns: ProColumns<ProviderRow>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.provider.col.name',
        defaultMessage: '名称',
      }),
      key: 'name',
      width: 200,
      render: (_, row) => (
        <div className={styles.providerNameCell}>
          <Typography.Text strong>{row.provider.id}</Typography.Text>
          <Typography.Text type="secondary" className={styles.cellHint}>
            {row.provider.auth_header
              ? intl.formatMessage(
                  {
                    id: 'pages.gateway.routes.provider.authHeaderValue',
                    defaultMessage: '认证头：{header}',
                  },
                  { header: row.provider.auth_header },
                )
              : intl.formatMessage({
                  id: 'pages.gateway.routes.provider.authHeaderDefault',
                  defaultMessage: '认证头：Authorization（默认）',
                })}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.provider.col.apiUrl',
        defaultMessage: 'API 地址',
      }),
      key: 'apiUrl',
      render: (_, row) => (
        <Typography.Text code className={styles.breakAll}>
          {row.provider.base_url}
        </Typography.Text>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.provider.col.credential',
        defaultMessage: '凭据状态',
      }),
      key: 'credential',
      width: 130,
      render: (_, row) => (
        <Space size={4}>
          <CredentialTag state={row.credentialState} />
          {row.provider.credential_ref ? (
            <Typography.Text type="secondary" className={styles.cellHint}>
              {row.provider.credential_ref}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.provider.col.routes',
        defaultMessage: '关联路由',
      }),
      key: 'routes',
      width: 120,
      render: (_, row) =>
        row.routeCount > 0 ? (
          <Button
            type="link"
            size="small"
            style={{ padding: 0 }}
            onClick={() => props.onViewRoutes(row.provider.id)}
          >
            {intl.formatMessage(
              {
                id: 'pages.gateway.routes.provider.routeCount',
                defaultMessage: '{count} 条',
              },
              { count: row.routeCount },
            )}
          </Button>
        ) : (
          <Typography.Text type="secondary">0</Typography.Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.action',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 130,
      render: (_, row) =>
        props.canWrite ? (
          <Space size={0}>
            <Button
              type="link"
              size="small"
              onClick={() => props.onEdit(row.provider)}
            >
              {intl.formatMessage({
                id: 'pages.gateway.routes.edit',
                defaultMessage: '编辑',
              })}
            </Button>
            <Dropdown
              trigger={['click']}
              menu={{
                items: [
                  {
                    key: 'delete',
                    danger: true,
                    disabled: row.routeCount > 0,
                    label:
                      row.routeCount > 0
                        ? intl.formatMessage(
                            {
                              id: 'pages.gateway.routes.provider.deleteBlocked',
                              defaultMessage: '删除（有 {count} 条路由引用）',
                            },
                            { count: row.routeCount },
                          )
                        : intl.formatMessage({
                            id: 'pages.gateway.routes.delete',
                            defaultMessage: '删除',
                          }),
                    onClick: () => props.onDelete(row.provider, row.routeCount),
                  },
                ],
              }}
            >
              <Button type="link" size="small">
                {intl.formatMessage({
                  id: 'pages.gateway.routes.more',
                  defaultMessage: '更多',
                })}
                <DownOutlined style={{ fontSize: 10 }} />
              </Button>
            </Dropdown>
          </Space>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        ),
    },
  ];

  return (
    <div className={styles.tabBody}>
      {props.error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.gateway.routes.loadProvidersFailed',
            defaultMessage: '加载上游服务失败',
          })}
          description={props.error}
          action={
            <Button size="small" onClick={props.onRefresh}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}
      <div className={styles.toolbar}>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: token.colorTextTertiary }} />}
          placeholder={intl.formatMessage({
            id: 'pages.gateway.routes.provider.searchPlaceholder',
            defaultMessage: '搜索名称、API 地址或认证头',
          })}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 260 }}
        />
        <Select
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.gateway.routes.provider.credentialAll',
            defaultMessage: '全部凭据状态',
          })}
          value={credentialFilter}
          onChange={(value) => setCredentialFilter(value ?? undefined)}
          options={[
            {
              value: 'configured',
              label: intl.formatMessage({
                id: 'pages.gateway.routes.credential.configured',
                defaultMessage: '已配置',
              }),
            },
            {
              value: 'missing',
              label: intl.formatMessage({
                id: 'pages.gateway.routes.credential.missing',
                defaultMessage: '未配置',
              }),
            },
            {
              value: 'unknown',
              label: intl.formatMessage({
                id: 'pages.gateway.routes.credential.unknown',
                defaultMessage: '未知',
              }),
            },
          ]}
          style={{ width: 160 }}
        />
      </div>
      <ProTable<ProviderRow>
        rowKey={(row) => row.provider.id}
        className={styles.table}
        dataSource={rows}
        columns={columns}
        loading={props.loading}
        search={false}
        options={false}
        pagination={false}
        cardBordered={false}
        locale={{
          emptyText:
            props.providers.length > 0 ? (
              <Empty
                description={intl.formatMessage({
                  id: 'pages.gateway.routes.provider.noMatch',
                  defaultMessage: '没有匹配的上游服务',
                })}
              />
            ) : (
              <Empty
                description={
                  <Space orientation="vertical" size={2}>
                    <Typography.Text strong>
                      {intl.formatMessage({
                        id: 'pages.gateway.routes.provider.emptyTitle',
                        defaultMessage: '还没有上游服务',
                      })}
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      {intl.formatMessage({
                        id: 'pages.gateway.routes.provider.emptyDescription',
                        defaultMessage:
                          '添加真实模型 API 地址与凭证后，路由才能选择转发目标。',
                      })}
                    </Typography.Text>
                  </Space>
                }
              >
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  onClick={props.onAdd}
                >
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.addProvider',
                    defaultMessage: '添加上游服务',
                  })}
                </Button>
              </Empty>
            ),
        }}
      />
      <Typography.Text type="secondary" className={styles.tableNote}>
        {intl.formatMessage({
          id: 'pages.gateway.routes.provider.note',
          defaultMessage:
            '凭据状态来自控制台凭证存储；它不代表上游连接测试结果。上游服务保存为草稿，发布后网关才会拉取。',
        })}
      </Typography.Text>
    </div>
  );
}
