import {
  ApiOutlined,
  AppstoreOutlined,
  CloudServerOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Empty,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  EndpointInventoryView,
  ProductTag,
  StatTile,
} from '@/components/AIInventory';
import {
  productLabel,
  productName,
  productNames,
  scopeLabel,
} from '@/components/AIInventory/model';
import { PageHeading } from '@/components/SecurityPage';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import type { EndpointInventory } from '@/pages/endpoints/service';
import { getEndpointInventory } from '@/pages/endpoints/service';
import {
  addressClassBreakdown,
  addressClassFilterOptions,
  addressClassLabel,
  addressClassTone,
  approvalTone,
  distributionLabel,
  formatTime,
  kindLabel,
  kindTone,
  productColor,
  sortedProducts,
  usageAddress,
  usageApproval,
  usageEnvKey,
  usageModel,
  usageProvider,
  usageTitle,
} from './model-view';
import type {
  EndpointAddressClass,
  ModelUsageItem,
  ModelUsageObservation,
  ModelUsageSummary,
} from './service';
import { listModelUsage, listModelUsageObservations } from './service';
import EgressStatusTag from './egress-status';
import './style.less';

const emptySummary: ModelUsageSummary = {
  model_count: 0,
  endpoint_count: 0,
  product_count: 0,
  pending_assets: 0,
  coverage_count: 0,
};

function useDebouncedValue<T>(value: T, delay: number) {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delay);
    return () => window.clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

function evidenceOf(observation: ModelUsageObservation) {
  const meta = observation.metadata ?? {};
  const env = [meta.env_var, meta.env_key].find(
    (value): value is string =>
      typeof value === 'string' && Boolean(value.trim()),
  );
  return observation.source_path || env || observation.source_key;
}

/** Share-of-usage bar; counts stay readable when a model has many products. */
function ProductDistribution({ item }: { item: ModelUsageItem }) {
  const intl = useIntl();
  const products = sortedProducts(item.products);
  const total = products.reduce(
    (sum, product) => sum + product.endpoint_count,
    0,
  );
  if (!products.length) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.models.distribution.noEndpointObservation',
          defaultMessage: '无终端观测',
        })}
      </Typography.Text>
    );
  }
  const label = (product: (typeof products)[number]) =>
    intl.formatMessage(
      {
        id: 'pages.models.distribution.segmentLabel',
        defaultMessage: '{label} · {count} 台终端',
      },
      {
        label: productLabel(product.agent_product),
        count: product.endpoint_count,
      },
    );
  return (
    <div className="model-dist">
      <span
        className="model-dist-track"
        role="img"
        aria-label={intl.formatMessage(
          {
            id: 'pages.models.distribution.aria',
            defaultMessage: 'AI Agent 分布：{summary}',
          },
          { summary: distributionLabel(item, productName) },
        )}
      >
        {products.map((product) => (
          <Tooltip
            key={product.agent_product || 'unattributed'}
            title={label(product)}
          >
            <span
              className="model-dist-seg"
              style={{
                width: `${(product.endpoint_count / total) * 100}%`,
                background: productColor(product.agent_product),
              }}
            />
          </Tooltip>
        ))}
      </span>
      <span className="model-dist-legend">
        {products.map((product) => (
          <span
            key={product.agent_product || 'unattributed'}
            className="model-dist-item"
          >
            <i style={{ background: productColor(product.agent_product) }} />
            {productLabel(product.agent_product)}
            <b>{product.endpoint_count.toLocaleString(intl.locale)}</b>
          </span>
        ))}
      </span>
    </div>
  );
}

export default function ModelsPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const [items, setItems] = useState<ModelUsageItem[]>([]);
  const [summary, setSummary] = useState<ModelUsageSummary>(emptySummary);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const debouncedQuery = useDebouncedValue(query, 300);
  const [product, setProduct] = useState<string>();
  const [addressClass, setAddressClass] = useState<EndpointAddressClass>();
  const requestId = useRef(0);
  const lastFilter = useRef('');

  const [detail, setDetail] = useState<ModelUsageItem | null>(null);
  const [observations, setObservations] = useState<ModelUsageObservation[]>([]);
  const [obsTotal, setObsTotal] = useState(0);
  const [obsPage, setObsPage] = useState(1);
  const [obsPageSize, setObsPageSize] = useState(20);
  const [obsLoading, setObsLoading] = useState(false);
  const [obsQuery, setObsQuery] = useState('');
  const debouncedObsQuery = useDebouncedValue(obsQuery, 300);
  const [obsProduct, setObsProduct] = useState<string>();
  const obsRequest = useRef(0);
  const lastObsFilter = useRef('');

  const [hostInventory, setHostInventory] = useState<EndpointInventory | null>(
    null,
  );
  const [hostLoading, setHostLoading] = useState(false);
  const hostRequest = useRef(0);
  const [modelParam, setModelParam] = useDrawerParam('model');
  const openedParam = useRef<string | undefined>(undefined);

  const load = useCallback(
    async (targetPage: number, targetSize: number) => {
      const request = ++requestId.current;
      setLoading(true);
      setError('');
      try {
        const data = await listModelUsage({
          query: debouncedQuery || undefined,
          agent_product: product,
          address_class: addressClass,
          page: targetPage,
          limit: targetSize,
        });
        if (request !== requestId.current) return;
        setItems(data.items ?? []);
        setSummary(data.summary);
      } catch (e) {
        if (request === requestId.current)
          setError(
            e instanceof Error
              ? e.message
              : getIntl().formatMessage({
                  id: 'pages.models.loadFailed',
                  defaultMessage: '加载失败',
                }),
          );
      } finally {
        if (request === requestId.current) setLoading(false);
      }
    },
    [debouncedQuery, product, addressClass],
  );

  // Filters always start at page 1; changing pages reuses the same filters.
  useEffect(() => {
    const filterKey = `${debouncedQuery}\u0000${product ?? ''}\u0000${
      addressClass ?? ''
    }`;
    if (lastFilter.current !== filterKey) {
      lastFilter.current = filterKey;
      if (page !== 1) {
        setPage(1);
        return;
      }
    }
    void load(page, pageSize);
  }, [debouncedQuery, product, addressClass, page, pageSize, load]);

  const loadObservations = useCallback(
    async (key: string, targetPage: number, targetSize: number) => {
      const request = ++obsRequest.current;
      setObsLoading(true);
      try {
        const data = await listModelUsageObservations(key, {
          query: debouncedObsQuery || undefined,
          agent_product: obsProduct,
          page: targetPage,
          limit: targetSize,
        });
        if (request !== obsRequest.current) return;
        setObservations(data.items ?? []);
        setObsTotal(data.total);
      } catch {
        if (request === obsRequest.current)
          message.error(
            getIntl().formatMessage({
              id: 'pages.models.loadObservationsFailed',
              defaultMessage: '加载终端明细失败',
            }),
          );
      } finally {
        if (request === obsRequest.current) setObsLoading(false);
      }
    },
    [debouncedObsQuery, obsProduct, message],
  );

  useEffect(() => {
    if (!detail) return;
    const filterKey = `${debouncedObsQuery}\u0000${obsProduct ?? ''}\u0000${detail.key}`;
    if (lastObsFilter.current !== filterKey) {
      lastObsFilter.current = filterKey;
      if (obsPage !== 1) {
        setObsPage(1);
        return;
      }
    }
    void loadObservations(detail.key, obsPage, obsPageSize);
  }, [
    detail,
    debouncedObsQuery,
    obsProduct,
    obsPage,
    obsPageSize,
    loadObservations,
  ]);

  const openDetail = (item: ModelUsageItem, syncUrl = true) => {
    if (syncUrl) setModelParam(item.key);
    lastObsFilter.current = '';
    setDetail(item);
    setObsQuery('');
    setObsProduct(undefined);
    setObsPage(1);
    setObservations([]);
    setObsTotal(0);
  };

  // ?model=<key> 深链到某个模型身份的详情。
  useEffect(() => {
    if (!modelParam || openedParam.current === modelParam) return;
    openedParam.current = modelParam;
    listModelUsage({ key: modelParam, limit: 20 })
      .then((page) => {
        const match = page.items?.find((item) => item.key === modelParam);
        if (match) {
          setDetail(match);
          setObsQuery('');
          setObsProduct(undefined);
          setObsPage(1);
          setObservations([]);
          setObsTotal(0);
        }
      })
      .catch(() => undefined);
  }, [modelParam]);

  const closeDetail = () => {
    obsRequest.current += 1;
    setDetail(null);
    setObservations([]);
    setObsTotal(0);
    setObsLoading(false);
    setModelParam(undefined);
  };

  const openHost = async (endpointId: string) => {
    const request = ++hostRequest.current;
    setHostInventory(null);
    setHostLoading(true);
    try {
      const result = await getEndpointInventory(endpointId);
      if (request === hostRequest.current) setHostInventory(result);
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.models.loadEndpointFailed',
          defaultMessage: '加载终端详情失败',
        }),
      );
    } finally {
      if (request === hostRequest.current) setHostLoading(false);
    }
  };

  const productOptions = useMemo(() => {
    const seen = new Set<string>();
    for (const id of Object.keys(productNames)) seen.add(id);
    for (const item of items)
      for (const entry of item.products) seen.add(entry.agent_product);
    return [...seen]
      .filter(Boolean)
      .map((id) => ({ value: id, label: productLabel(id) }))
      .sort((a, b) => a.label.localeCompare(b.label, 'zh-Hans-CN'));
  }, [items]);

  const detailProductOptions = useMemo(
    () =>
      sortedProducts(detail?.products).map((entry) => ({
        value: entry.agent_product,
        label: productLabel(entry.agent_product),
      })),
    [detail],
  );

  const approval = detail ? usageApproval(detail) : '';
  const detailProducts = sortedProducts(detail?.products);

  return (
    <div className="model-view">
      <PageHeading
        icon={<CloudServerOutlined />}
        title={intl.formatMessage({
          id: 'pages.models.title',
          defaultMessage: 'AI 模型',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.models.subtitle',
          defaultMessage:
            '从模型视角汇总：使用它的终端数量、AI Agent 分布与配置审批状态。',
        })}
      />
      <div className="inventory-summary model-summary">
        <StatTile
          icon={<ApiOutlined />}
          color={token.cyan}
          label={intl.formatMessage({
            id: 'pages.models.stat.modelEndpoints',
            defaultMessage: '模型端点',
          })}
          value={summary.model_count}
          unit={intl.formatMessage({
            id: 'pages.models.unit.count',
            defaultMessage: '个',
          })}
        />
        <StatTile
          icon={<CloudServerOutlined />}
          color={token.colorPrimary}
          label={intl.formatMessage({
            id: 'pages.models.stat.endpoints',
            defaultMessage: '使用终端',
          })}
          value={summary.endpoint_count}
          unit={intl.formatMessage({
            id: 'pages.models.unit.endpoints',
            defaultMessage: '台',
          })}
        />
        <StatTile
          icon={<AppstoreOutlined />}
          color={token.blue}
          label="AI Agent"
          value={summary.product_count}
          unit={intl.formatMessage({
            id: 'pages.models.unit.count',
            defaultMessage: '个',
          })}
        />
        <StatTile
          icon={<SafetyCertificateOutlined />}
          color={token.colorWarning}
          label={intl.formatMessage({
            id: 'pages.models.stat.pendingAssets',
            defaultMessage: '待审批资产',
          })}
          value={summary.pending_assets}
          unit={intl.formatMessage({
            id: 'pages.models.unit.items',
            defaultMessage: '项',
          })}
        />
        <StatTile
          icon={<WarningOutlined />}
          color={
            summary.coverage_count > 0
              ? token.colorError
              : token.colorTextTertiary
          }
          label={intl.formatMessage({
            id: 'pages.models.stat.coverageGaps',
            defaultMessage: '覆盖缺口',
          })}
          value={summary.coverage_count}
          unit={intl.formatMessage({
            id: 'pages.models.unit.items',
            defaultMessage: '项',
          })}
        />
      </div>
      <Space wrap className="inventory-filters">
        <Input
          aria-label={intl.formatMessage({
            id: 'pages.models.searchModelAria',
            defaultMessage: '搜索模型',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.models.searchModelPlaceholder',
            defaultMessage: '搜索模型、提供方或地址',
          })}
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 320 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.models.productAria',
            defaultMessage: 'AI Agent 产品',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.models.allAgents',
            defaultMessage: '全部 AI Agent',
          })}
          allowClear
          value={product}
          onChange={setProduct}
          options={productOptions}
          style={{ width: 180 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.models.addressClassAria',
            defaultMessage: '地址类型',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.models.allAddressClasses',
            defaultMessage: '全部地址类型',
          })}
          allowClear
          value={addressClass}
          onChange={setAddressClass}
          options={addressClassFilterOptions()}
          style={{ width: 160 }}
        />
        <Button
          icon={<ReloadOutlined />}
          onClick={() => void load(page, pageSize)}
          loading={loading}
        >
          {intl.formatMessage({
            id: 'pages.models.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      </Space>
      {error && (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.models.loadFailedTitle',
            defaultMessage: '模型数据加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.models.loadFailedDescription',
              defaultMessage: '{error}。请刷新重试；当前统计可能未更新。',
            },
            { error },
          )}
          action={
            <Button size="small" onClick={() => void load(page, pageSize)}>
              {intl.formatMessage({
                id: 'pages.models.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      <Table<ModelUsageItem>
        size="middle"
        loading={loading}
        rowKey="key"
        dataSource={items}
        onRow={(item) => ({
          onClick: () => openDetail(item),
          style: { cursor: 'pointer' },
        })}
        pagination={{
          current: page,
          pageSize,
          total: summary.model_count,
          showSizeChanger: true,
          pageSizeOptions: ['20', '50', '100'],
          showTotal: (total) =>
            intl.formatMessage(
              {
                id: 'pages.models.totalEndpoints',
                defaultMessage: '共 {total} 个模型端点',
              },
              { total },
            ),
          locale: {
            items_per_page: intl.formatMessage({
              id: 'pages.models.itemsPerPage',
              defaultMessage: '条 / 页',
            }),
          },
          onChange: (nextPage, nextSize) => {
            if (nextSize !== pageSize) setPageSize(nextSize);
            setPage(nextPage);
          },
        }}
        scroll={{ x: 1036 }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                <span className="model-empty">
                  <span>
                    {intl.formatMessage({
                      id: 'pages.models.emptyTitle',
                      defaultMessage: '还没有可汇总的模型端点。',
                    })}
                  </span>
                  <br />
                  <Typography.Text type="secondary">
                    {intl.formatMessage({
                      id: 'pages.models.emptyDescription',
                      defaultMessage:
                        '终端上的 Agent 上报模型配置后，这里会按模型汇总使用它的终端与 AI Agent。',
                    })}
                  </Typography.Text>
                </span>
              }
            />
          ),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.models.stat.modelEndpoints',
              defaultMessage: '模型端点',
            }),
            width: 260,
            render: (_, item) => {
              const title = usageTitle(item);
              const address = usageAddress(item);
              const model = usageModel(item);
              return (
                <div className="model-cell">
                  <span className="model-cell-title">
                    <Typography.Text
                      strong
                      ellipsis={{ tooltip: title }}
                      style={{ minWidth: 0 }}
                    >
                      {title}
                    </Typography.Text>
                    {item.kind !== 'model' && (
                      <Tag color={kindTone(item.kind)} variant="filled">
                        {kindLabel(item.kind)}
                      </Tag>
                    )}
                  </span>
                  {address && (
                    <Typography.Text
                      type="secondary"
                      className="model-cell-address"
                      ellipsis={{ tooltip: address }}
                    >
                      {address}
                    </Typography.Text>
                  )}
                  {item.name &&
                    item.name !== title &&
                    item.name !== address &&
                    item.name !== model && (
                      <span className="model-cell-keys">
                        <span className="model-key" title={item.name}>
                          {item.kind === 'model'
                            ? intl.formatMessage(
                                {
                                  id: 'pages.models.reportedName',
                                  defaultMessage: '上报名称：{name}',
                                },
                                { name: item.name },
                              )
                            : item.name}
                        </span>
                      </span>
                    )}
                </div>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.models.col.addressClass',
              defaultMessage: '地址类型',
            }),
            width: 100,
            render: (_, item) => {
              const label = addressClassLabel(item.address_class);
              const breakdown = addressClassBreakdown(item);
              if (!label) return <span className="inventory-muted">—</span>;
              return (
                <Tooltip title={breakdown || label}>
                  <Tag
                    color={addressClassTone(item)}
                    style={{ marginInlineEnd: 0 }}
                  >
                    {label}
                  </Tag>
                </Tooltip>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.models.col.agentDistribution',
              defaultMessage: 'AI Agent 分布',
            }),
            width: 240,
            render: (_, item) => <ProductDistribution item={item} />,
          },
          {
            title: intl.formatMessage({
              id: 'pages.models.col.endpoints',
              defaultMessage: '终端',
            }),
            width: 80,
            render: (_, item) => (
              <span className="model-count">
                <strong>{item.endpoint_count.toLocaleString(intl.locale)}</strong>
                <span>
                  {intl.formatMessage({
                    id: 'pages.models.unit.endpoints',
                    defaultMessage: '台',
                  })}
                </span>
              </span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.models.col.approval',
              defaultMessage: '审批',
            }),
            width: 96,
            render: (_, item) => (
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.models.approvalTooltip',
                  defaultMessage:
                    '资产审批状态来自 AI Agent 资产页；未批准不代表已被阻止。',
                })}
              >
                <Tag color={approvalTone(item)} style={{ marginInlineEnd: 0 }}>
                  {usageApproval(item)}
                </Tag>
              </Tooltip>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.models.col.coverage',
              defaultMessage: '覆盖',
            }),
            width: 84,
            render: (_, item) =>
              item.coverage_count > 0 ? (
                <Tag color="warning" style={{ marginInlineEnd: 0 }}>
                  {intl.formatMessage(
                    {
                      id: 'pages.models.unreadItems',
                      defaultMessage: '{count} 项未读取',
                    },
                    { count: item.coverage_count },
                  )}
                </Tag>
              ) : (
                <span className="inventory-muted">—</span>
              ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.models.col.lastSeen',
              defaultMessage: '最近观测',
            }),
            width: 120,
            render: (_, item) => (
              <span className="inventory-time">
                {formatTime(item.last_seen_at)}
              </span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.gateway.apps.col.action',
              defaultMessage: '操作',
            }),
            width: 56,
            render: (_, item) => (
              <Typography.Link
                onClick={(event) => {
                  event.stopPropagation();
                  openDetail(item);
                }}
              >
                {intl.formatMessage({
                  id: 'pages.models.detail',
                  defaultMessage: '详情',
                })}
              </Typography.Link>
            ),
          },
        ]}
      />
      <Drawer
        open={Boolean(detail)}
        onClose={closeDetail}
        title={
          detail
            ? usageTitle(detail)
            : intl.formatMessage({
                id: 'pages.models.detailTitle',
                defaultMessage: '模型详情',
              })
        }
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {detail && (
          <Space orientation="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions
              bordered
              size="small"
              column={{ xs: 1, sm: 1, md: 2 }}
              items={[
                {
                  key: 'kind',
                  label: intl.formatMessage({
                    id: 'pages.models.detail.kind',
                    defaultMessage: '类型',
                  }),
                  children: (
                    <Tag color={kindTone(detail.kind)} variant="filled">
                      {kindLabel(detail.kind)}
                    </Tag>
                  ),
                },
                {
                  key: 'provider',
                  label: intl.formatMessage({
                    id: 'pages.models.detail.provider',
                    defaultMessage: '提供方',
                  }),
                  children: usageProvider(detail) || '—',
                },
                {
                  key: 'model',
                  label: intl.formatMessage({
                    id: 'pages.models.kind.model',
                    defaultMessage: '模型',
                  }),
                  children: usageModel(detail) ? (
                    <Typography.Text code>{usageModel(detail)}</Typography.Text>
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'address',
                  label: intl.formatMessage({
                    id: 'pages.models.detail.endpointAddress',
                    defaultMessage: '端点地址',
                  }),
                  children: usageAddress(detail) ? (
                    /^https?:\/\//.test(usageAddress(detail)) ? (
                      <Typography.Text
                        className="inventory-mono"
                        copyable={{ text: usageAddress(detail) }}
                      >
                        <a
                          className="inventory-link"
                          href={usageAddress(detail)}
                          target="_blank"
                          rel="noreferrer"
                        >
                          {usageAddress(detail)}
                        </a>
                      </Typography.Text>
                    ) : (
                      <Typography.Text
                        className="inventory-mono"
                        copyable={{ text: usageAddress(detail) }}
                      >
                        {usageAddress(detail)}
                      </Typography.Text>
                    )
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'address_class',
                  label: intl.formatMessage({
                    id: 'pages.models.col.addressClass',
                    defaultMessage: '地址类型',
                  }),
                  children: (
                    <Space size={6} wrap>
                      <Tag color={addressClassTone(detail)}>
                        {addressClassLabel(detail.address_class) ||
                          intl.formatMessage({
                            id: 'pages.mcp.risk.unknown',
                            defaultMessage: '未知',
                          })}
                      </Tag>
                      {addressClassBreakdown(detail) && (
                        <span className="inventory-muted">
                          {addressClassBreakdown(detail)}
                        </span>
                      )}
                    </Space>
                  ),
                },
                {
                  key: 'env',
                  label: intl.formatMessage({
                    id: 'pages.models.detail.envVar',
                    defaultMessage: '环境变量',
                  }),
                  children: usageEnvKey(detail) ? (
                    <Typography.Text code>
                      {usageEnvKey(detail)}
                    </Typography.Text>
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'products',
                  label: 'AI Agent',
                  children: detailProducts.length ? (
                    <Space size={4} wrap>
                      {detailProducts.map((entry) => (
                        <ProductTag
                          key={entry.agent_product || 'unattributed'}
                          product={entry.agent_product || undefined}
                        />
                      ))}
                    </Space>
                  ) : (
                    intl.formatMessage({
                      id: 'pages.models.detail.notReported',
                      defaultMessage: '未上报',
                    })
                  ),
                },
                {
                  key: 'usage',
                  label: intl.formatMessage({
                    id: 'pages.models.detail.usage',
                    defaultMessage: '使用情况',
                  }),
                  children: intl.formatMessage(
                    {
                      id: 'pages.models.detail.usageValue',
                      defaultMessage: '{endpoints} 台终端 · {configs} 个配置',
                    },
                    {
                      endpoints: detail.endpoint_count.toLocaleString(
                        intl.locale,
                      ),
                      configs: detail.asset_count.toLocaleString(intl.locale),
                    },
                  ),
                },
                {
                  key: 'approval',
                  label: intl.formatMessage({
                    id: 'pages.models.col.approval',
                    defaultMessage: '审批',
                  }),
                  children: (
                    <Tag
                      color={approvalTone(detail)}
                      style={{ marginInlineEnd: 0 }}
                    >
                      {approval}
                    </Tag>
                  ),
                },
                {
                  key: 'last',
                  label: intl.formatMessage({
                    id: 'pages.models.col.lastSeen',
                    defaultMessage: '最近观测',
                  }),
                  children: formatTime(detail.last_seen_at),
                },
              ]}
            />
            {detail.kind !== 'model' && (
              <Alert
                type="info"
                showIcon
                title={
                  detail.kind === 'provider'
                    ? intl.formatMessage({
                        id: 'pages.models.providerConfigAlert',
                        defaultMessage:
                          '这是一条提供方配置，没有关联到任何模型声明；它按端点配置展示，不作为已声明的模型。',
                      })
                    : intl.formatMessage({
                        id: 'pages.models.endpointConfigAlert',
                        defaultMessage:
                          '终端只上报了端点地址或环境变量，未声明模型 ID；该行按端点配置展示。',
                      })
                }
              />
            )}
            {detail.coverage_count > 0 && (
              <Alert
                type="warning"
                showIcon
                title={intl.formatMessage(
                  {
                    id: 'pages.models.coverageAlert',
                    defaultMessage:
                      '{count} 项模型配置无法读取，未计入使用终端数量；原因见「AI 资产」中的覆盖缺口。',
                  },
                  { count: detail.coverage_count },
                )}
              />
            )}
            {(detail.address_class === 'relay' ||
              detail.address_classes?.some(
                (entry) => entry.class === 'relay',
              )) && (
              <Alert
                type="warning"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.models.relayAlert',
                  defaultMessage:
                    '第三方中转指既不属于模型官方（含 Azure、Bedrock、百炼等官方云平台），也不属于已知聚合平台的公网地址；分类只依据域名归属，未联网校验服务身份，请结合审批与终端来源核实。',
                })}
              />
            )}
            <div>
              <Space wrap className="inventory-section-head">
                <Typography.Title level={5}>
                  {intl.formatMessage({
                    id: 'pages.models.stat.endpoints',
                    defaultMessage: '使用终端',
                  })}
                </Typography.Title>
              </Space>
              <Space wrap className="inventory-filters">
                <Input
                  aria-label={intl.formatMessage({
                    id: 'pages.models.searchEndpointAria',
                    defaultMessage: '搜索终端',
                  })}
                  prefix={<SearchOutlined />}
                  placeholder={intl.formatMessage({
                    id: 'pages.models.searchEndpointPlaceholder',
                    defaultMessage: '按终端名称搜索',
                  })}
                  allowClear
                  value={obsQuery}
                  onChange={(event) => setObsQuery(event.target.value)}
                  style={{ width: 240 }}
                />
                <Select
                  aria-label={intl.formatMessage({
                    id: 'pages.models.productAria',
                    defaultMessage: 'AI Agent 产品',
                  })}
                  placeholder={intl.formatMessage({
                    id: 'pages.models.allAgents',
                    defaultMessage: '全部 AI Agent',
                  })}
                  allowClear
                  value={obsProduct}
                  onChange={setObsProduct}
                  options={detailProductOptions}
                  style={{ width: 180 }}
                />
              </Space>
              <Table<ModelUsageObservation>
                size="small"
                loading={obsLoading}
                rowKey={(observation) =>
                  `${observation.endpoint_id}:${observation.agent_product}:${observation.source_scope}:${observation.source_key}`
                }
                dataSource={observations}
                pagination={{
                  current: obsPage,
                  pageSize: obsPageSize,
                  total: obsTotal,
                  showSizeChanger: true,
                  pageSizeOptions: ['20', '50', '100'],
                  showTotal: (total) =>
                    intl.formatMessage(
                      {
                        id: 'pages.models.totalEndpointRows',
                        defaultMessage: '共 {total} 条终端',
                      },
                      { total },
                    ),
                  locale: {
                    items_per_page: intl.formatMessage({
                      id: 'pages.models.itemsPerPage',
                      defaultMessage: '条 / 页',
                    }),
                  },
                  onChange: (nextPage, nextSize) => {
                    if (nextSize !== obsPageSize) setObsPageSize(nextSize);
                    setObsPage(nextPage);
                  },
                }}
                scroll={{ x: 950 }}
                locale={{
                  emptyText: intl.formatMessage({
                    id: 'pages.models.emptyObservations',
                    defaultMessage: '没有符合条件的终端观测',
                  }),
                }}
                columns={[
                  {
                    title: intl.formatMessage({
                      id: 'pages.mcp.col.endpoint',
                      defaultMessage: '终端',
                    }),
                    width: 210,
                    render: (_, observation) => (
                      <Typography.Link
                        onClick={() => void openHost(observation.endpoint_id)}
                      >
                        <span className="model-host-link-inner">
                          <i
                            className={`inventory-status-dot ${
                              observation.endpoint_status === 'online'
                                ? 'is-ok'
                                : ''
                            }`}
                            aria-hidden
                          />
                          <span className="model-host-name">
                            {observation.endpoint_hostname}
                          </span>
                          <span className="inventory-muted">
                            {observation.endpoint_os}
                          </span>
                        </span>
                      </Typography.Link>
                    ),
                  },
                  {
                    title: 'AI Agent',
                    width: 150,
                    render: (_, observation) => (
                      <ProductTag
                        product={observation.agent_product || undefined}
                      />
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.mcp.col.source',
                      defaultMessage: '来源',
                    }),
                    width: 130,
                    render: (_, observation) => (
                      <span title={observation.source_scope}>
                        {scopeLabel(observation.source_scope)}
                      </span>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.models.col.addressClass',
                      defaultMessage: '地址类型',
                    }),
                    width: 130,
                    render: (_, observation) => (
                      <Tag color={addressClassTone(observation)}>
                        {addressClassLabel(observation.address_class) ||
                          intl.formatMessage({
                            id: 'pages.mcp.risk.unknown',
                            defaultMessage: '未知',
                          })}
                      </Tag>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.models.col.accessControl',
                      defaultMessage: '访问控制',
                    }),
                    width: 120,
                    render: (_, observation) => (
                      <EgressStatusTag egress={observation.egress} />
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.mcp.col.evidence',
                      defaultMessage: '证据',
                    }),
                    ellipsis: true,
                    render: (_, observation) => (
                      <span
                        className="inventory-mono"
                        title={evidenceOf(observation)}
                      >
                        {evidenceOf(observation) || '—'}
                      </span>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.models.col.lastSeen',
                      defaultMessage: '最近观测',
                    }),
                    width: 150,
                    render: (_, observation) => (
                      <span className="inventory-time">
                        {formatTime(observation.last_seen_at)}
                      </span>
                    ),
                  },
                ]}
              />
            </div>
          </Space>
        )}
      </Drawer>
      <Drawer
        open={hostLoading || Boolean(hostInventory)}
        onClose={() => {
          ++hostRequest.current;
          setHostInventory(null);
          setHostLoading(false);
        }}
        loading={hostLoading}
        title={
          hostInventory?.endpoint.hostname ??
          intl.formatMessage({
            id: 'pages.mcp.endpointDetail',
            defaultMessage: '终端详情',
          })
        }
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {hostInventory && (
          <EndpointInventoryView
            key={hostInventory.endpoint.id}
            inventory={hostInventory}
          />
        )}
      </Drawer>
    </div>
  );
}
