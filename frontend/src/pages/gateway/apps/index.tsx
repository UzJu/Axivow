import {
  ApartmentOutlined,
  BarChartOutlined,
  DownOutlined,
  EllipsisOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  SearchOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import {
  getIntl,
  getLocale,
  request,
  useIntl,
  useModel,
  useNavigate,
} from '@umijs/max';
import type { TableColumnsType } from 'antd';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Dropdown,
  Empty,
  Flex,
  Input,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  disableKey,
  type GatewayKey,
  type GatewayKeyListParams,
  type GatewayProvider,
  type GatewayRoute,
  listKeys,
} from '@/services/axivow/gateway';
import { PageHeader, useGatewayStyles } from '../shared';
import {
  AccessExampleDrawer,
  type AccessTarget,
} from './access-example-drawer';
import { CreateKeyModal } from './create-key-modal';
import { errorText, mutationErrorText } from './errors';
import { type KeyStatus, keyStatus } from './status';

type RouteItem = GatewayRoute;

/** 与服务端默认页大小一致；页码/筛选均由后端执行。 */
const KEY_PAGE_SIZE = 20;
const KEY_SEARCH_DEBOUNCE_MS = 300;

function formatExpiry(value?: string) {
  if (!value)
    return getIntl().formatMessage({
      id: 'pages.gateway.apps.neverExpires',
      defaultMessage: '永不过期',
    });
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getFullYear() <= 1)
    return getIntl().formatMessage({
      id: 'pages.gateway.apps.neverExpires',
      defaultMessage: '永不过期',
    });
  return d.toLocaleString(getLocale(), { hour12: false });
}

export default function GatewayAppsPage() {
  const intl = useIntl();
  const { message, modal } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canWrite = permissions.includes('gateway:write');
  const { token } = theme.useToken();
  const { styles } = useGatewayStyles();
  const navigate = useNavigate();

  const [items, setItems] = useState<GatewayKey[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [refsLoading, setRefsLoading] = useState(true);
  const [error, setError] = useState('');
  const [routes, setRoutes] = useState<RouteItem[]>([]);
  const [routesLoaded, setRoutesLoaded] = useState(false);
  const [routesError, setRoutesError] = useState('');
  const [providers, setProviders] = useState<GatewayProvider[]>([]);
  const [providersLoaded, setProvidersLoaded] = useState(false);
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [groupFilter, setGroupFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState<KeyStatus | ''>('');
  const [page, setPage] = useState(1);
  // 分组选项来自已加载页；跨页累加，避免服务端筛选后已选项消失。
  const [knownGroups, setKnownGroups] = useState<string[]>([]);
  const [activeMode, setActiveMode] = useState<'virtual' | 'passthrough'>(
    'virtual',
  );
  const [createOpen, setCreateOpen] = useState(false);
  const [accessTarget, setAccessTarget] = useState<AccessTarget | null>(null);
  const keysRequestSeq = useRef(0);

  const loadRefs = useCallback(async () => {
    const t = getIntl();
    setRefsLoading(true);
    try {
      const [routesResult, providersResult] = await Promise.allSettled([
        request<{ items: RouteItem[] }>('/api/v1/gateway/routes'),
        request<{ items: GatewayProvider[] }>('/api/v1/gateway/providers'),
      ]);

      if (routesResult.status === 'fulfilled') {
        setRoutes(routesResult.value.items ?? []);
        setRoutesLoaded(true);
        setRoutesError('');
      } else {
        setRoutes([]);
        setRoutesLoaded(false);
        setRoutesError(
          errorText(
            routesResult.reason,
            t.formatMessage({
              id: 'pages.gateway.apps.loadRoutesFailed',
              defaultMessage: '加载路由失败',
            }),
          ),
        );
      }

      if (providersResult.status === 'fulfilled') {
        setProviders(providersResult.value.items ?? []);
        setProvidersLoaded(true);
      } else {
        setProviders([]);
        setProvidersLoaded(false);
      }
    } finally {
      setRefsLoading(false);
    }
  }, []);

  const loadKeys = useCallback(async () => {
    const t = getIntl();
    // 快速切换筛选时只有最后一次请求可以写回状态。
    const seq = ++keysRequestSeq.current;
    setLoading(true);
    try {
      const params: GatewayKeyListParams = {
        page,
        page_size: KEY_PAGE_SIZE,
      };
      if (debouncedQuery) params.q = debouncedQuery;
      if (groupFilter) params.group = groupFilter;
      if (statusFilter) params.status = statusFilter;
      const result = await listKeys(params);
      if (seq !== keysRequestSeq.current) return;
      const nextItems = result.items ?? [];
      const nextTotal = result.total ?? nextItems.length;
      setItems(nextItems);
      setTotal(nextTotal);
      setKnownGroups((prev) => {
        const merged = new Set(prev);
        for (const item of nextItems) {
          if (item.group) merged.add(item.group);
        }
        return merged.size === prev.length ? prev : [...merged];
      });
      setError('');
      const maxPage = Math.max(1, Math.ceil(nextTotal / KEY_PAGE_SIZE));
      if (page > maxPage) setPage(maxPage);
    } catch (err) {
      if (seq !== keysRequestSeq.current) return;
      setError(
        errorText(
          err,
          t.formatMessage({
            id: 'pages.gateway.apps.loadKeysFailed',
            defaultMessage: '加载虚拟 Key 失败',
          }),
        ),
      );
    } finally {
      if (seq === keysRequestSeq.current) setLoading(false);
    }
  }, [page, debouncedQuery, groupFilter, statusFilter]);

  useEffect(() => {
    void loadRefs();
  }, [loadRefs]);

  useEffect(() => {
    void loadKeys();
  }, [loadKeys]);

  // 搜索防抖：输入稳定后回到第 1 页再请求。
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(query.trim());
      setPage(1);
    }, KEY_SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [query]);

  const reload = () => {
    void loadRefs();
    void loadKeys();
  };

  const groups = knownGroups;
  const providerByID = useMemo(
    () => new Map(providers.map((provider) => [provider.id, provider])),
    [providers],
  );
  const passthroughRoutes = useMemo(
    () => routes.filter((route) => route.auth_mode === 'passthrough'),
    [routes],
  );

  const hasFilters =
    debouncedQuery !== '' || groupFilter !== '' || statusFilter !== '';
  const countLabel = hasFilters
    ? intl.formatMessage(
        {
          id: 'pages.gateway.apps.keyCountFilteredCount',
          defaultMessage: '筛选后 {count} 个 Key',
        },
        { count: total },
      )
    : intl.formatMessage(
        {
          id: 'pages.gateway.apps.keyCount',
          defaultMessage: '共 {count} 个 Key',
        },
        { count: total },
      );

  const disable = async (keyID: string) => {
    try {
      const res = await disableKey(keyID);
      message.success(
        res?.published === false
          ? intl.formatMessage({
              id: 'pages.gateway.apps.disabledNotPublished',
              defaultMessage: '已禁用，但尚未发布到网关',
            })
          : intl.formatMessage({
              id: 'pages.gateway.apps.disabledAndPublished',
              defaultMessage: '已禁用并发布',
            }),
      );
      await loadKeys();
    } catch (err) {
      message.error(
        mutationErrorText(
          err,
          intl.formatMessage({
            id: 'pages.gateway.apps.actionDisable',
            defaultMessage: '禁用',
          }),
        ),
      );
    }
  };

  const confirmDisable = (key: GatewayKey) => {
    const name = key.name || key.key_id;
    modal.confirm({
      title: intl.formatMessage(
        {
          id: 'pages.gateway.apps.disableKeyTitle',
          defaultMessage: '禁用 Key「{name}」？',
        },
        { name },
      ),
      content: intl.formatMessage({
        id: 'pages.gateway.apps.disableKeyImpact',
        defaultMessage:
          '禁用后，网关会拒绝该 Key 的后续请求（HTTP 401 invalid_api_key），已产生的请求记录不受影响。列表状态只表示凭证可用性，接入结果以请求记录为准。',
      }),
      okText: intl.formatMessage({
        id: 'pages.gateway.apps.actionDisable',
        defaultMessage: '禁用',
      }),
      cancelText: intl.formatMessage({
        id: 'pages.gateway.apps.cancel',
        defaultMessage: '取消',
      }),
      okButtonProps: { danger: true },
      onOk: () => disable(key.key_id),
    });
  };

  const viewRequests = (value: string, scope: 'key' | 'app') => {
    const params = new URLSearchParams({ q: value, scope });
    navigate(`/gateway/requests?${params.toString()}`);
  };

  const renderModels = (models?: string[]) => {
    if (!models?.length) {
      return (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.gateway.apps.all',
            defaultMessage: '全部',
          })}
        </Typography.Text>
      );
    }
    const shown = models.slice(0, 2);
    const rest = models.slice(2);
    return (
      <Space size={[4, 4]} wrap>
        {shown.map((model) => (
          <Tag key={model}>{model}</Tag>
        ))}
        {rest.length > 0 ? (
          <Tooltip title={models.join(', ')}>
            <Tag>+{rest.length}</Tag>
          </Tooltip>
        ) : null}
      </Space>
    );
  };

  const keyColumns: TableColumnsType<GatewayKey> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.nameId',
        defaultMessage: 'Key 名称 / ID',
      }),
      key: 'name',
      width: 230,
      render: (_, row) => (
        <div>
          <Typography.Text strong>{row.name || row.key_id}</Typography.Text>
          {row.name ? (
            <div
              className={styles.muted}
              style={{ fontFamily: token.fontFamilyCode }}
            >
              {row.key_id}
            </div>
          ) : null}
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.app',
        defaultMessage: '应用标识',
      }),
      dataIndex: 'app_id',
      width: 140,
      render: (value?: string) => value || '—',
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.group',
        defaultMessage: '分组',
      }),
      dataIndex: 'group',
      width: 120,
      render: (value?: string) => (value ? <Tag>{value}</Tag> : '—'),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.allowedModels',
        defaultMessage: '允许模型',
      }),
      dataIndex: 'allowed_models',
      width: 190,
      render: (value?: string[]) => renderModels(value),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.expiresAt',
        defaultMessage: '有效期',
      }),
      dataIndex: 'expires_at',
      width: 170,
      render: (value?: string) => formatExpiry(value),
    },
    {
      title: (
        <Space size={4}>
          {intl.formatMessage({
            id: 'pages.gateway.apps.col.status',
            defaultMessage: '状态',
          })}
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.gateway.apps.statusHelp',
              defaultMessage:
                '已启用表示凭证可用，不代表请求已成功；接入结果以请求记录为准。',
            })}
          >
            <QuestionCircleOutlined
              style={{ color: token.colorTextTertiary }}
            />
          </Tooltip>
        </Space>
      ),
      key: 'status',
      width: 110,
      render: (_, row) => {
        const status = keyStatus(row);
        if (status === 'disabled') {
          return (
            <Tag>
              {intl.formatMessage({
                id: 'pages.gateway.apps.disabled',
                defaultMessage: '已禁用',
              })}
            </Tag>
          );
        }
        if (status === 'expired') {
          return (
            <Tag color="red">
              {intl.formatMessage({
                id: 'pages.gateway.apps.expired',
                defaultMessage: '已过期',
              })}
            </Tag>
          );
        }
        return (
          <Tag color="green">
            {intl.formatMessage({
              id: 'pages.gateway.apps.enabled',
              defaultMessage: '已启用',
            })}
          </Tag>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.action',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 250,
      render: (_, row) => {
        const enabled = keyStatus(row) === 'enabled';
        return (
          <Space size={0} wrap>
            <Button
              type="link"
              size="small"
              onClick={() => setAccessTarget({ kind: 'key', key: row })}
            >
              {intl.formatMessage({
                id: 'pages.gateway.apps.accessExample',
                defaultMessage: '接入示例',
              })}
            </Button>
            <Button
              type="link"
              size="small"
              onClick={() => viewRequests(row.key_id, 'key')}
            >
              {intl.formatMessage({
                id: 'pages.gateway.apps.viewRequests',
                defaultMessage: '查看请求',
              })}
            </Button>
            {row.app_id ? (
              <Dropdown
                trigger={['click']}
                menu={{
                  items: [
                    {
                      key: 'app',
                      label: intl.formatMessage(
                        {
                          id: 'pages.gateway.apps.viewAppRequests',
                          defaultMessage: '应用 {app} 的请求',
                        },
                        { app: row.app_id },
                      ),
                      onClick: () => viewRequests(row.app_id ?? '', 'app'),
                    },
                  ],
                }}
              >
                <Button
                  type="link"
                  size="small"
                  icon={<DownOutlined style={{ fontSize: 10 }} />}
                  aria-label={intl.formatMessage({
                    id: 'pages.gateway.apps.moreRequestScopes',
                    defaultMessage: '更多请求查询入口',
                  })}
                />
              </Dropdown>
            ) : null}
            {canWrite && enabled ? (
              <Dropdown
                trigger={['click']}
                menu={{
                  items: [
                    {
                      key: 'disable',
                      danger: true,
                      icon: <StopOutlined />,
                      label: intl.formatMessage({
                        id: 'pages.gateway.apps.actionDisable',
                        defaultMessage: '禁用',
                      }),
                      onClick: () => confirmDisable(row),
                    },
                  ],
                }}
              >
                <Button
                  type="link"
                  size="small"
                  icon={<EllipsisOutlined />}
                  aria-label={intl.formatMessage({
                    id: 'pages.gateway.apps.moreActions',
                    defaultMessage: '更多操作',
                  })}
                />
              </Dropdown>
            ) : null}
          </Space>
        );
      },
    },
  ];

  const routeColumns: TableColumnsType<RouteItem> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.routeName',
        defaultMessage: '路由名称',
      }),
      key: 'name',
      width: 190,
      render: (_, route) => (
        <div>
          <Typography.Text strong>{route.provider}</Typography.Text>
          <div className={styles.muted}>
            {route.protocol || 'openai'} ·{' '}
            {route.streaming_profile || 'experience'}
          </div>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.accessPath',
        defaultMessage: '接入路径',
      }),
      key: 'path',
      render: (_, route) => (
        <div>
          <div style={{ fontFamily: token.fontFamilyCode, fontSize: 12 }}>
            {route.hosts.join(', ')}
          </div>
          <div
            className={styles.muted}
            style={{ fontFamily: token.fontFamilyCode }}
          >
            {route.paths.join(', ')}
          </div>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.upstream',
        defaultMessage: '上游目标',
      }),
      key: 'upstream',
      render: (_, route) => {
        const provider = providerByID.get(route.provider);
        if (provider?.base_url) {
          return <Typography.Text code>{provider.base_url}</Typography.Text>;
        }
        return (
          <Typography.Text type={providersLoaded ? 'danger' : 'secondary'}>
            {providersLoaded
              ? intl.formatMessage({
                  id: 'pages.gateway.apps.providerNotConfigured',
                  defaultMessage: 'Provider 未配置',
                })
              : '—'}
          </Typography.Text>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.availability',
        defaultMessage: '可用状态',
      }),
      key: 'availability',
      width: 110,
      render: (_, route) => {
        if (!providersLoaded) return <Tag>—</Tag>;
        return providerByID.has(route.provider) ? (
          <Tag color="green">
            {intl.formatMessage({
              id: 'pages.gateway.apps.available',
              defaultMessage: '可用',
            })}
          </Tag>
        ) : (
          <Tag color="red">
            {intl.formatMessage({
              id: 'pages.gateway.apps.providerMissing',
              defaultMessage: '上游缺失',
            })}
          </Tag>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.apps.col.action',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 170,
      render: (_, route) => (
        <Space size={0} wrap>
          <Button
            type="link"
            size="small"
            onClick={() => setAccessTarget({ kind: 'route', route })}
          >
            {intl.formatMessage({
              id: 'pages.gateway.apps.accessExample',
              defaultMessage: '接入示例',
            })}
          </Button>
          <Button
            type="link"
            size="small"
            onClick={() => {
              if (!route.id) {
                navigate('/gateway/requests');
                return;
              }
              const params = new URLSearchParams({
                route_id: route.id,
                route_label: route.provider,
              });
              navigate(`/gateway/requests?${params.toString()}`);
            }}
          >
            {intl.formatMessage({
              id: 'pages.gateway.apps.viewRequests',
              defaultMessage: '查看请求',
            })}
          </Button>
        </Space>
      ),
    },
  ];

  const routeDetails = (route: RouteItem) => {
    const provider = providerByID.get(route.provider);
    return (
      <Descriptions
        size="small"
        column={1}
        items={[
          {
            key: 'auth',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.routeAuthHeaders',
              defaultMessage: '客户端认证头',
            }),
            children: intl.formatMessage({
              id: 'pages.gateway.apps.routeAuthHeadersValue',
              defaultMessage:
                'Authorization / x-api-key / api-key，透传时原样保留',
            }),
          },
          {
            key: 'inject',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.routeCredentialInjection',
              defaultMessage: '上游凭证注入',
            }),
            children: intl.formatMessage({
              id: 'pages.gateway.apps.routeCredentialInjectionValue',
              defaultMessage: '不注入；上游需接受客户端提供的凭证',
            }),
          },
          {
            key: 'upstream',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.col.upstream',
              defaultMessage: '上游目标',
            }),
            children: provider?.base_url || '—',
          },
          {
            key: 'protocol',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.col.protocol',
              defaultMessage: '协议与路径',
            }),
            children: `${route.protocol || 'openai'} · ${
              route.paths[0] ?? '—'
            }`,
          },
        ]}
      />
    );
  };

  const headerActions =
    activeMode === 'virtual' ? (
      canWrite ? (
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => setCreateOpen(true)}
        >
          {intl.formatMessage({
            id: 'pages.gateway.apps.createKey',
            defaultMessage: '创建虚拟 Key',
          })}
        </Button>
      ) : undefined
    ) : (
      <Button
        icon={<ApartmentOutlined />}
        onClick={() => navigate('/gateway/routes?auth_mode=passthrough')}
      >
        {intl.formatMessage({
          id: 'pages.gateway.apps.managePassthroughRoutes',
          defaultMessage: '管理透传路由',
        })}
      </Button>
    );

  return (
    <div className={styles.page}>
      <PageHeader
        title={intl.formatMessage({
          id: 'pages.gateway.apps.title',
          defaultMessage: '应用与接入',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.apps.description',
          defaultMessage:
            '为应用签发虚拟 Key，或把已有网关流量透传到 Axivow。模型与上游在「模型与路由」维护。',
        })}
        actions={headerActions}
      />

      <Tabs
        activeKey={activeMode}
        onChange={(key) => setActiveMode(key as 'virtual' | 'passthrough')}
        items={[
          {
            key: 'virtual',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.tab.virtual',
              defaultMessage: '虚拟 Key',
            }),
          },
          {
            key: 'passthrough',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.tab.passthrough',
              defaultMessage: '透传接入',
            }),
          },
        ]}
      />

      {activeMode === 'virtual' ? (
        <>
          <Flex className={styles.toolbar} wrap gap="small" align="center">
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder={intl.formatMessage({
                id: 'pages.gateway.apps.searchPlaceholder',
                defaultMessage: '搜索名称 / Key ID / 应用标识',
              })}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              style={{ width: 260 }}
            />
            <Select
              allowClear
              placeholder={intl.formatMessage({
                id: 'pages.gateway.apps.allGroups',
                defaultMessage: '全部分组',
              })}
              value={groupFilter || undefined}
              onChange={(value) => {
                setGroupFilter(value ?? '');
                setPage(1);
              }}
              style={{ width: 160 }}
              options={groups.map((group) => ({ value: group, label: group }))}
            />
            <Select
              allowClear
              placeholder={intl.formatMessage({
                id: 'pages.gateway.apps.statusFilter.all',
                defaultMessage: '全部状态',
              })}
              value={statusFilter || undefined}
              onChange={(value) => {
                setStatusFilter((value as KeyStatus | undefined) ?? '');
                setPage(1);
              }}
              style={{ width: 140 }}
              options={[
                {
                  value: 'enabled',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.statusFilter.enabled',
                    defaultMessage: '启用',
                  }),
                },
                {
                  value: 'disabled',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.statusFilter.disabled',
                    defaultMessage: '已禁用',
                  }),
                },
                {
                  value: 'expired',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.statusFilter.expired',
                    defaultMessage: '已过期',
                  }),
                },
              ]}
            />
            <span className={styles.spacer} />
            <Typography.Text type="secondary">
              {loading ? '—' : countLabel}
            </Typography.Text>
            <Button
              type="link"
              icon={<BarChartOutlined />}
              onClick={() => navigate('/gateway/usage')}
            >
              {intl.formatMessage({
                id: 'pages.gateway.apps.usageLink',
                defaultMessage: '用量与健康',
              })}
            </Button>
          </Flex>

          {!refsLoading && routesLoaded && routes.length === 0 ? (
            <Flex align="center" gap="small" wrap>
              <WarningOutlined style={{ color: token.colorWarning }} />
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.gateway.apps.routeNotConfigured',
                  defaultMessage: '转发路由未配置',
                })}
              </Typography.Text>
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.gateway.apps.routeNotConfiguredHint',
                  defaultMessage:
                    'Key 创建后仍需在「模型与路由」配置上游和路由才能转发。',
                })}
              </Typography.Text>
              <Button
                type="link"
                size="small"
                style={{ padding: 0 }}
                onClick={() => navigate('/gateway/routes?action=add')}
              >
                {intl.formatMessage({
                  id: 'pages.gateway.apps.goToRoutes',
                  defaultMessage: '前往模型与路由',
                })}
              </Button>
            </Flex>
          ) : null}

          {error ? (
            <Alert
              type="error"
              showIcon
              title={intl.formatMessage({
                id: 'pages.gateway.apps.loadKeysFailed',
                defaultMessage: '加载虚拟 Key 失败',
              })}
              description={error}
              action={
                <Button size="small" loading={loading} onClick={reload}>
                  {intl.formatMessage({
                    id: 'pages.gateway.apps.retry',
                    defaultMessage: '重试',
                  })}
                </Button>
              }
            />
          ) : (
            <Table<GatewayKey>
              rowKey="key_id"
              loading={loading}
              size="medium"
              dataSource={items}
              pagination={{
                current: page,
                pageSize: KEY_PAGE_SIZE,
                total,
                showSizeChanger: false,
                onChange: (next) => setPage(next),
                showTotal: (count) =>
                  intl.formatMessage(
                    {
                      id: 'pages.gateway.apps.totalItems',
                      defaultMessage: '共 {total} 条',
                    },
                    { total: count },
                  ),
              }}
              locale={{
                emptyText:
                  total === 0 && !hasFilters ? (
                    <Empty
                      image={Empty.PRESENTED_IMAGE_SIMPLE}
                      description={intl.formatMessage({
                        id: 'pages.gateway.apps.emptyKeysDescription',
                        defaultMessage:
                          '创建后在此管理 Key；Secret 只在创建时显示一次。',
                      })}
                    >
                      {canWrite ? (
                        <Button
                          type="primary"
                          icon={<PlusOutlined />}
                          onClick={() => setCreateOpen(true)}
                        >
                          {intl.formatMessage({
                            id: 'pages.gateway.apps.createKey',
                            defaultMessage: '创建虚拟 Key',
                          })}
                        </Button>
                      ) : null}
                    </Empty>
                  ) : (
                    <Empty
                      image={Empty.PRESENTED_IMAGE_SIMPLE}
                      description={intl.formatMessage({
                        id: 'pages.gateway.apps.noMatchingKey',
                        defaultMessage: '没有匹配的 Key',
                      })}
                    />
                  ),
              }}
              columns={keyColumns}
            />
          )}
        </>
      ) : (
        <>
          <Flex className={styles.toolbar} wrap gap="small" align="center">
            <Typography.Text type="secondary">
              {refsLoading
                ? '—'
                : intl.formatMessage(
                    {
                      id: 'pages.gateway.apps.passthroughCount',
                      defaultMessage: '共 {count} 条透传路由',
                    },
                    { count: passthroughRoutes.length },
                  )}
            </Typography.Text>
          </Flex>

          {routesError ? (
            <Alert
              type="error"
              showIcon
              title={intl.formatMessage({
                id: 'pages.gateway.apps.loadRoutesFailed',
                defaultMessage: '加载路由失败',
              })}
              description={routesError}
              action={
                <Button size="small" loading={refsLoading} onClick={reload}>
                  {intl.formatMessage({
                    id: 'pages.gateway.apps.retry',
                    defaultMessage: '重试',
                  })}
                </Button>
              }
            />
          ) : passthroughRoutes.length === 0 && !refsLoading ? (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                <Space orientation="vertical" size={2}>
                  <Typography.Text>
                    {intl.formatMessage({
                      id: 'pages.gateway.apps.emptyPassthroughTitle',
                      defaultMessage: '还没有透传路由',
                    })}
                  </Typography.Text>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.gateway.apps.emptyPassthroughDescription',
                      defaultMessage:
                        '在「模型与路由」新增路由时选择「透传」，保留客户端原始 Header。',
                    })}
                  </Typography.Text>
                </Space>
              }
            >
              <Button
                type="primary"
                icon={<ApartmentOutlined />}
                onClick={() =>
                  navigate('/gateway/routes?auth_mode=passthrough')
                }
              >
                {intl.formatMessage({
                  id: 'pages.gateway.apps.managePassthroughRoutes',
                  defaultMessage: '管理透传路由',
                })}
              </Button>
            </Empty>
          ) : (
            <Table<RouteItem>
              rowKey={(route) =>
                `${route.hosts.join(',')}|${route.paths.join(',')}|${
                  route.provider
                }|${route.protocol ?? ''}`
              }
              loading={loading}
              size="medium"
              dataSource={passthroughRoutes}
              pagination={false}
              expandable={{
                expandedRowRender: routeDetails,
              }}
              columns={routeColumns}
            />
          )}
        </>
      )}

      <CreateKeyModal
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onCreated={() => void loadKeys()}
      />

      <AccessExampleDrawer
        target={accessTarget}
        providers={providers}
        routes={routes}
        onClose={() => setAccessTarget(null)}
      />
    </div>
  );
}
