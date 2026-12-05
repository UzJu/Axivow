import {
  DownOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { Link, useIntl } from '@umijs/max';
import {
  Button,
  Dropdown,
  Empty,
  Input,
  Select,
  Space,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import dayjs from 'dayjs';
import { useMemo } from 'react';
import type {
  GatewayPolicyStatus,
  GatewayProvider,
  GatewayRoute,
} from '@/services/axivow/gateway';
import type { CredentialState } from './credential-tag';
import { effectiveAuthMode, protocolDisplay, routeIdentity } from './helpers';
import { useRoutesStyles } from './styles';

export type RouteFilters = {
  host: string;
  path: string;
  provider?: string;
  authMode?: 'virtual' | 'passthrough';
};

type RouteRow = { route: GatewayRoute; index: number };

export type RouteTableProps = {
  routes: GatewayRoute[];
  providers: GatewayProvider[];
  statuses: Record<string, CredentialState>;
  loading: boolean;
  filters: RouteFilters;
  canWrite: boolean;
  policyStatus: GatewayPolicyStatus | null;
  policyStatusError: boolean;
  publishing: boolean;
  onFiltersChange: (filters: RouteFilters) => void;
  onResetFilters: () => void;
  onAddRoute: () => void;
  onAddProvider: () => void;
  onEdit: (route: GatewayRoute, index: number) => void;
  onDelete: (route: GatewayRoute, index: number) => void;
  onViewProvider: (provider: GatewayProvider) => void;
  onPublish: () => void;
};

function providerCredentialState(
  provider: GatewayProvider | undefined,
  statuses: Record<string, CredentialState>,
): CredentialState {
  if (!provider) return 'missing';
  return statuses[provider.id] ?? 'unknown';
}

function ValueList(props: { values?: string[]; label: string }) {
  const { styles } = useRoutesStyles();
  const values = props.values ?? [];
  const shown = values.slice(0, 2);
  const rest = values.slice(2);
  return (
    <span className={styles.matchLine}>
      <span className={styles.matchLabel}>{props.label}</span>
      <Typography.Text code className={styles.matchValue}>
        {shown.length ? shown.join(', ') : '—'}
      </Typography.Text>
      {rest.length > 0 ? (
        <Tooltip
          title={
            <div>
              {values.map((value) => (
                <div key={value}>{value}</div>
              ))}
            </div>
          }
        >
          <Tag style={{ marginInlineStart: 4 }}>+{rest.length}</Tag>
        </Tooltip>
      ) : null}
    </span>
  );
}

function PolicyStatusTag(props: {
  status: GatewayPolicyStatus | null;
  error: boolean;
}) {
  const intl = useIntl();
  if (props.error || !props.status) {
    return (
      <Tooltip
        title={intl.formatMessage({
          id: 'pages.gateway.routes.policyStatusUnknownHint',
          defaultMessage: '无法读取发布状态；发布前请确认登录与网络状态。',
        })}
      >
        <Tag>
          {intl.formatMessage({
            id: 'pages.gateway.routes.policyStatusUnknown',
            defaultMessage: '发布状态未知',
          })}
        </Tag>
      </Tooltip>
    );
  }
  if (props.status.dirty) {
    return (
      <Tooltip
        title={intl.formatMessage({
          id: 'pages.gateway.routes.dirtyHint',
          defaultMessage: '路由或上游已保存为草稿，尚未发布。',
        })}
      >
        <Tag color="orange">
          {intl.formatMessage({
            id: 'pages.gateway.routes.dirtyTag',
            defaultMessage: '有未发布变更',
          })}
        </Tag>
      </Tooltip>
    );
  }
  const publishedAt = props.status.published_at
    ? dayjs(props.status.published_at).format('YYYY-MM-DD HH:mm')
    : '';
  return (
    <Tooltip
      title={intl.formatMessage(
        {
          id: 'pages.gateway.routes.publishedHint',
          defaultMessage:
            '控制台已持久化签名配置版本{time}。网关通过 Bundle ETag 拉取；控制台无法确认网关是否已加载。',
        },
        { time: publishedAt ? `（${publishedAt}）` : '' },
      )}
    >
      <Tag color="green">
        {intl.formatMessage(
          {
            id: 'pages.gateway.routes.publishedVersion',
            defaultMessage: '已发布 · 版本 #{version}',
          },
          { version: props.status.version },
        )}
      </Tag>
    </Tooltip>
  );
}

export function RouteTable(props: RouteTableProps) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const { styles } = useRoutesStyles();

  const providerById = useMemo(
    () =>
      new Map<string, GatewayProvider>(
        props.providers.map((provider) => [provider.id, provider]),
      ),
    [props.providers],
  );

  const rows: RouteRow[] = useMemo(() => {
    const host = props.filters.host.trim().toLowerCase();
    const path = props.filters.path.trim();
    return props.routes
      .map((route, index) => ({ route, index }))
      .filter(({ route }) => {
        if (host) {
          const matches = (route.hosts ?? []).some((value) =>
            value.toLowerCase().includes(host),
          );
          if (!matches) return false;
        }
        if (path) {
          const matches = (route.paths ?? []).some((value) =>
            value.includes(path),
          );
          if (!matches) return false;
        }
        if (
          props.filters.provider &&
          route.provider !== props.filters.provider
        ) {
          return false;
        }
        if (
          props.filters.authMode &&
          effectiveAuthMode(route) !== props.filters.authMode
        ) {
          return false;
        }
        return true;
      });
  }, [props.routes, props.filters]);

  const hasFilters =
    props.filters.host.trim() !== '' ||
    props.filters.path.trim() !== '' ||
    Boolean(props.filters.provider) ||
    Boolean(props.filters.authMode);

  const columns: ProColumns<RouteRow>[] = [
    {
      title: (
        <Space size={4}>
          {intl.formatMessage({
            id: 'pages.gateway.routes.col.entry',
            defaultMessage: '入口匹配',
          })}
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.gateway.routes.entryHint',
              defaultMessage:
                '请求 Host 与 Path 的匹配条件，不是上游地址。是否可作为客户端接入地址，取决于网关部署与网络可达性。',
            })}
          >
            <QuestionCircleOutlined
              style={{ color: token.colorTextTertiary }}
            />
          </Tooltip>
        </Space>
      ),
      key: 'entry',
      width: 320,
      render: (_, row) => (
        <div className={styles.matchCell}>
          <ValueList values={row.route.hosts} label="Host" />
          <ValueList values={row.route.paths} label="Path" />
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.col.upstream',
        defaultMessage: '转发上游',
      }),
      key: 'upstream',
      width: 260,
      render: (_, row) => {
        const provider = providerById.get(row.route.provider);
        return (
          <div className={styles.upstreamCell}>
            {provider ? (
              <Button
                type="link"
                size="small"
                className={styles.upstreamLink}
                onClick={() => props.onViewProvider(provider)}
              >
                {row.route.provider}
              </Button>
            ) : (
              <Typography.Text strong>{row.route.provider}</Typography.Text>
            )}
            <Typography.Text
              type="secondary"
              className={styles.upstreamUrl}
              code
            >
              {provider?.base_url ?? '未找到上游配置'}
            </Typography.Text>
            <Typography.Text type="secondary" className={styles.upstreamHint}>
              {intl.formatMessage({
                id: 'pages.gateway.routes.upstreamApiAddress',
                defaultMessage: '上游 API 地址',
              })}
            </Typography.Text>
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.col.protocol',
        defaultMessage: '协议',
      }),
      key: 'protocol',
      width: 130,
      render: (_, row) => <Tag>{protocolDisplay(row.route.protocol)}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.col.authMode',
        defaultMessage: '接入方式',
      }),
      key: 'auth',
      width: 200,
      render: (_, row) => {
        const provider = providerById.get(row.route.provider);
        const mode = effectiveAuthMode(row.route);
        const hint =
          mode === 'passthrough'
            ? intl.formatMessage({
                id: 'pages.gateway.routes.authHintPassthrough',
                defaultMessage: '调用方自带凭证；网关原样转发',
              })
            : providerCredentialState(provider, props.statuses) === 'configured'
              ? intl.formatMessage({
                  id: 'pages.gateway.routes.authHintVirtualConfigured',
                  defaultMessage: '调用方用 Axivow Key；上游用已配置凭证',
                })
              : intl.formatMessage({
                  id: 'pages.gateway.routes.authHintVirtualMissing',
                  defaultMessage: '调用方用 Axivow Key；上游未配置凭证',
                });
        return (
          <div className={styles.authCell}>
            <Tag color={mode === 'passthrough' ? 'geekblue' : 'blue'}>
              {mode === 'passthrough'
                ? intl.formatMessage({
                    id: 'pages.gateway.routes.authModePassthroughShort',
                    defaultMessage: '透传',
                  })
                : intl.formatMessage({
                    id: 'pages.gateway.routes.authModeVirtualShort',
                    defaultMessage: '虚拟 Key',
                  })}
            </Tag>
            <Typography.Text type="secondary" className={styles.cellHint}>
              {hint}
            </Typography.Text>
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.col.streaming',
        defaultMessage: '流式策略',
      }),
      key: 'streaming',
      width: 130,
      render: (_, row) => {
        const strict = row.route.streaming_profile === 'strict';
        return (
          <Tooltip
            title={
              strict
                ? intl.formatMessage({
                    id: 'pages.gateway.routes.form.streamingStrictHint',
                    defaultMessage:
                      '网关先缓冲完整响应并完成检测再返回。首段输出需要等待整段生成完成；缓冲默认上限 8 MiB，超限请求失败；并发缓冲达到上限（默认 32）时返回 503，不会降级为流式。',
                  })
                : intl.formatMessage({
                    id: 'pages.gateway.routes.form.streamingExperienceHint',
                    defaultMessage:
                      '上游数据边到边转发，检测在流式过程中进行；首段输出不等待整段生成。',
                  })
            }
          >
            <Tag color={strict ? 'orange' : 'blue'}>
              {strict
                ? intl.formatMessage({
                    id: 'pages.gateway.routes.streamingStrictName',
                    defaultMessage: '严格缓冲',
                  })
                : intl.formatMessage({
                    id: 'pages.gateway.routes.streamingExperienceName',
                    defaultMessage: '流畅',
                  })}
            </Tag>
          </Tooltip>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.action',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 120,
      render: (_, row) =>
        props.canWrite ? (
          <Space size={0}>
            <Button
              type="link"
              size="small"
              onClick={() => props.onEdit(row.route, row.index)}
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
                    label: intl.formatMessage({
                      id: 'pages.gateway.routes.delete',
                      defaultMessage: '删除',
                    }),
                    onClick: () => props.onDelete(row.route, row.index),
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

  const emptyText =
    props.routes.length > 0 ? (
      <Empty
        description={intl.formatMessage({
          id: 'pages.gateway.routes.noMatchingRoutes',
          defaultMessage: '没有匹配的路由',
        })}
      >
        {hasFilters ? (
          <Button onClick={props.onResetFilters}>
            {intl.formatMessage({
              id: 'pages.gateway.routes.resetFilters',
              defaultMessage: '清除筛选',
            })}
          </Button>
        ) : null}
      </Empty>
    ) : props.providers.length === 0 ? (
      <Empty
        description={
          <Space orientation="vertical" size={2}>
            <Typography.Text strong>
              {intl.formatMessage({
                id: 'pages.gateway.routes.emptyRoutesTitle',
                defaultMessage: '还没有路由',
              })}
            </Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.gateway.routes.emptyRoutesNoProvider',
                defaultMessage:
                  '先添加上游服务（真实模型 API 地址与凭证），再创建第一条路由。',
              })}
            </Typography.Text>
          </Space>
        }
      >
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={props.onAddProvider}
        >
          {intl.formatMessage({
            id: 'pages.gateway.routes.addProvider',
            defaultMessage: '添加上游服务',
          })}
        </Button>
      </Empty>
    ) : (
      <Empty
        description={
          <Space orientation="vertical" size={2}>
            <Typography.Text strong>
              {intl.formatMessage({
                id: 'pages.gateway.routes.emptyRoutesTitle',
                defaultMessage: '还没有路由',
              })}
            </Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.gateway.routes.emptyRoutesWithProvider',
                defaultMessage:
                  '选择上游服务并配置请求 Host 与 Path 后，网关才会转发请求。',
              })}
            </Typography.Text>
          </Space>
        }
      >
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={props.onAddRoute}
        >
          {intl.formatMessage({
            id: 'pages.gateway.routes.addRoute',
            defaultMessage: '新增路由',
          })}
        </Button>
      </Empty>
    );

  return (
    <div className={styles.tabBody}>
      <div className={styles.toolbar}>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: token.colorTextTertiary }} />}
          placeholder={intl.formatMessage({
            id: 'pages.gateway.routes.filterHost',
            defaultMessage: '筛选请求 Host',
          })}
          value={props.filters.host}
          onChange={(event) =>
            props.onFiltersChange({
              ...props.filters,
              host: event.target.value,
            })
          }
          style={{ width: 180 }}
        />
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: token.colorTextTertiary }} />}
          placeholder={intl.formatMessage({
            id: 'pages.gateway.routes.filterPath',
            defaultMessage: '筛选请求 Path',
          })}
          value={props.filters.path}
          onChange={(event) =>
            props.onFiltersChange({
              ...props.filters,
              path: event.target.value,
            })
          }
          style={{ width: 180 }}
        />
        <Select
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.gateway.routes.filterProviderAll',
            defaultMessage: '全部上游',
          })}
          value={props.filters.provider}
          onChange={(value) =>
            props.onFiltersChange({
              ...props.filters,
              provider: value ?? undefined,
            })
          }
          options={props.providers.map((provider) => ({
            value: provider.id,
            label: provider.id,
          }))}
          style={{ width: 160 }}
        />
        <Select
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.gateway.routes.filterAuthAll',
            defaultMessage: '全部接入方式',
          })}
          value={props.filters.authMode}
          onChange={(value) =>
            props.onFiltersChange({
              ...props.filters,
              authMode: value ?? undefined,
            })
          }
          options={[
            {
              value: 'virtual',
              label: intl.formatMessage({
                id: 'pages.gateway.routes.authModeVirtualShort',
                defaultMessage: '虚拟 Key',
              }),
            },
            {
              value: 'passthrough',
              label: intl.formatMessage({
                id: 'pages.gateway.routes.authModePassthroughShort',
                defaultMessage: '透传',
              }),
            },
          ]}
          style={{ width: 160 }}
        />
        {hasFilters ? (
          <Button type="link" onClick={props.onResetFilters}>
            {intl.formatMessage({
              id: 'pages.gateway.routes.resetFilters',
              defaultMessage: '重置',
            })}
          </Button>
        ) : null}
      </div>
      <ProTable<RouteRow>
        rowKey={(row) => `${row.index}-${routeIdentity(row.route)}`}
        className={styles.table}
        dataSource={rows}
        columns={columns}
        loading={props.loading}
        search={false}
        options={false}
        pagination={false}
        cardBordered={false}
        locale={{ emptyText }}
        toolBarRender={() => [
          <PolicyStatusTag
            key="status"
            status={props.policyStatus}
            error={props.policyStatusError}
          />,
          props.canWrite &&
          (props.policyStatus?.dirty || props.policyStatusError) ? (
            <Button
              key="publish"
              type="primary"
              size="small"
              loading={props.publishing}
              onClick={props.onPublish}
            >
              {intl.formatMessage({
                id: 'pages.gateway.routes.publish.button',
                defaultMessage: '发布',
              })}
            </Button>
          ) : null,
          props.canWrite ? (
            <Link key="rules" to="/governance/policies">
              <Button size="small">
                {intl.formatMessage({
                  id: 'pages.gateway.routes.editRules',
                  defaultMessage: '编辑检测规则',
                })}
              </Button>
            </Link>
          ) : null,
        ]}
      />
      <Typography.Text type="secondary" className={styles.tableNote}>
        {intl.formatMessage({
          id: 'pages.gateway.routes.orderNote',
          defaultMessage:
            '路由按配置顺序判定同长度 Path 的优先级：越靠前越优先。保存与发布前不会影响网关当前使用的版本。',
        })}
      </Typography.Text>
    </div>
  );
}
