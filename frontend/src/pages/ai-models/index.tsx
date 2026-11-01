import {
  ApiOutlined,
  AppstoreOutlined,
  CloudServerOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import {
  App,
  Button,
  Descriptions,
  Drawer,
  Input,
  Select,
  Space,
  Table,
  Tag,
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
import type { EndpointInventory } from '@/pages/endpoints/service';
import { getEndpointInventory } from '@/pages/endpoints/service';
import {
  addressClassBreakdown,
  addressClassFilterOptions,
  addressClassLabel,
  addressClassTone,
  distributionLabel,
  formatTime,
  kindLabel,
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
  const products = sortedProducts(item.products);
  return (
    <div className="model-dist">
      <span
        className="model-dist-track"
        role="img"
        aria-label={`AI Agent 分布：${distributionLabel(item, productName)}`}
      >
        {products.length ? (
          products.map((product) => (
            <span
              key={product.agent_product || 'unattributed'}
              className="model-dist-seg"
              style={{
                flexGrow: product.endpoint_count,
                background: productColor(product.agent_product),
              }}
              title={`${productLabel(product.agent_product)} · ${product.endpoint_count} 台终端`}
            />
          ))
        ) : (
          <span className="model-dist-empty" />
        )}
      </span>
      <span className="model-dist-legend">
        {products.length ? (
          products.map((product) => (
            <span
              key={product.agent_product || 'unattributed'}
              className="model-dist-item"
            >
              <i style={{ background: productColor(product.agent_product) }} />
              {productLabel(product.agent_product)}
              <b>{product.endpoint_count.toLocaleString('zh-CN')}</b>
            </span>
          ))
        ) : (
          <span className="inventory-muted">无可用终端观测</span>
        )}
      </span>
    </div>
  );
}

export default function ModelsPage() {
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
          setError(e instanceof Error ? e.message : '加载失败');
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
        if (request === obsRequest.current) message.error('加载终端明细失败');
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

  const openDetail = (item: ModelUsageItem) => {
    lastObsFilter.current = '';
    setDetail(item);
    setObsQuery('');
    setObsProduct(undefined);
    setObsPage(1);
    setObservations([]);
    setObsTotal(0);
  };

  const closeDetail = () => {
    obsRequest.current += 1;
    setDetail(null);
    setObservations([]);
    setObsTotal(0);
    setObsLoading(false);
  };

  const openHost = async (endpointId: string) => {
    const request = ++hostRequest.current;
    setHostInventory(null);
    setHostLoading(true);
    try {
      const result = await getEndpointInventory(endpointId);
      if (request === hostRequest.current) setHostInventory(result);
    } catch {
      message.error('加载终端详情失败');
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
      <div className="inventory-heading">
        <Typography.Title level={3}>AI 模型</Typography.Title>
        <Typography.Text type="secondary">
          从模型视角汇总：使用它的终端数量、AI Agent 分布与配置审批状态。
        </Typography.Text>
      </div>
      <div className="inventory-summary">
        <StatTile
          icon={<ApiOutlined />}
          color="#13a8a8"
          label="模型端点"
          value={summary.model_count}
          unit="个"
        />
        <StatTile
          icon={<CloudServerOutlined />}
          color={token.colorPrimary}
          label="使用终端"
          value={summary.endpoint_count}
          unit="台"
        />
        <StatTile
          icon={<AppstoreOutlined />}
          color="#3155d9"
          label="AI Agent"
          value={summary.product_count}
          unit="个"
        />
        <StatTile
          icon={<SafetyCertificateOutlined />}
          color={token.colorWarning}
          label="待审批资产"
          value={summary.pending_assets}
          unit="项"
        />
        <StatTile
          icon={<WarningOutlined />}
          color={
            summary.coverage_count > 0
              ? token.colorError
              : token.colorTextTertiary
          }
          label="覆盖缺口"
          value={summary.coverage_count}
          unit="项"
        />
      </div>
      <Space wrap className="inventory-filters">
        <Input
          aria-label="搜索模型"
          prefix={<SearchOutlined />}
          placeholder="搜索模型、提供方或地址"
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 320 }}
        />
        <Select
          aria-label="AI Agent 产品"
          placeholder="全部 AI Agent"
          allowClear
          value={product}
          onChange={setProduct}
          options={productOptions}
          style={{ width: 180 }}
        />
        <Select
          aria-label="地址类型"
          placeholder="全部地址类型"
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
          刷新
        </Button>
      </Space>
      {error && (
        <Typography.Paragraph type="danger">
          模型数据加载失败：{error}。请刷新重试；当前统计可能未更新。
        </Typography.Paragraph>
      )}
      <Table<ModelUsageItem>
        loading={loading}
        rowKey="key"
        dataSource={items}
        pagination={{
          current: page,
          pageSize,
          total: summary.model_count,
          showSizeChanger: true,
          pageSizeOptions: ['20', '50', '100'],
          showTotal: (total) => `共 ${total} 个模型端点`,
          locale: { items_per_page: '条 / 页' },
          onChange: (nextPage, nextSize) => {
            if (nextSize !== pageSize) setPageSize(nextSize);
            setPage(nextPage);
          },
        }}
        scroll={{ x: 1238 }}
        locale={{
          emptyText: (
            <div className="model-empty">
              <CloudServerOutlined />
              <p>还没有可汇总的模型端点。</p>
              <p className="inventory-muted">
                终端上的 Agent 上报模型配置后，这里会按模型汇总使用它的终端与 AI
                Agent。
              </p>
            </div>
          ),
        }}
        columns={[
          {
            title: '模型端点',
            width: 300,
            render: (_, item) => {
              const title = usageTitle(item);
              const address = usageAddress(item);
              return (
                <div className="model-cell">
                  <span className="model-cell-title">
                    <Typography.Text strong>{title}</Typography.Text>
                    {item.kind !== 'model' && (
                      <span className={`model-kind is-${item.kind}`}>
                        {kindLabel(item.kind)}
                      </span>
                    )}
                  </span>
                  {address && (
                    <span className="model-cell-address" title={address}>
                      {address}
                    </span>
                  )}
                  {item.name && item.name !== title && (
                    <span className="model-cell-keys" title={item.name}>
                      <span className="model-key">{item.name}</span>
                    </span>
                  )}
                </div>
              );
            },
          },
          {
            title: '地址类型',
            width: 150,
            render: (_, item) => {
              const label = addressClassLabel(item.address_class);
              const breakdown = addressClassBreakdown(item);
              if (!label) return <span className="inventory-muted">—</span>;
              return (
                <Tag
                  color={addressClassTone(item)}
                  title={breakdown || undefined}
                >
                  {label}
                </Tag>
              );
            },
          },
          {
            title: 'AI Agent 分布',
            render: (_, item) => <ProductDistribution item={item} />,
          },
          {
            title: '终端',
            width: 120,
            render: (_, item) => (
              <div className="model-count">
                <strong>{item.endpoint_count.toLocaleString('zh-CN')}</strong>
                <span>台终端</span>
              </div>
            ),
          },
          {
            title: '审批',
            width: 140,
            render: (_, item) => {
              const label = usageApproval(item);
              return (
                <Tag color={label === '已批准' ? 'green' : 'default'}>
                  {label}
                </Tag>
              );
            },
          },
          {
            title: '覆盖',
            width: 112,
            render: (_, item) =>
              item.coverage_count > 0 ? (
                <span className="inventory-signal is-gap">
                  <i />
                  {item.coverage_count} 项未读取
                </span>
              ) : (
                <span className="inventory-muted">—</span>
              ),
          },
          {
            title: '最近观测',
            width: 140,
            render: (_, item) => (
              <span className="inventory-time">
                {formatTime(item.last_seen_at)}
              </span>
            ),
          },
          {
            title: '操作',
            width: 76,
            render: (_, item) => (
              <Button size="small" onClick={() => openDetail(item)}>
                详情
              </Button>
            ),
          },
        ]}
      />
      <Drawer
        open={Boolean(detail)}
        onClose={closeDetail}
        title={detail ? usageTitle(detail) : '模型详情'}
        size="large"
        styles={{ wrapper: { width: 'min(1000px, 100vw)' } }}
      >
        {detail && (
          <Space orientation="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions
              column={2}
              items={[
                {
                  key: 'kind',
                  label: '类型',
                  children: (
                    <span className={`model-kind is-${detail.kind}`}>
                      {kindLabel(detail.kind)}
                    </span>
                  ),
                },
                {
                  key: 'provider',
                  label: '提供方',
                  children: usageProvider(detail) || '—',
                },
                {
                  key: 'model',
                  label: '模型',
                  children: usageModel(detail) ? (
                    <span className="inventory-mono">{usageModel(detail)}</span>
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'address',
                  label: '端点地址',
                  children: usageAddress(detail) ? (
                    /^https?:\/\//.test(usageAddress(detail)) ? (
                      <a
                        className="inventory-mono inventory-link"
                        href={usageAddress(detail)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {usageAddress(detail)}
                      </a>
                    ) : (
                      <span className="inventory-mono">
                        {usageAddress(detail)}
                      </span>
                    )
                  ) : (
                    '—'
                  ),
                },
                {
                  key: 'address_class',
                  label: '地址类型',
                  children: (
                    <Space size={6} wrap>
                      <Tag color={addressClassTone(detail)}>
                        {addressClassLabel(detail.address_class) || '未知'}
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
                  label: '环境变量',
                  children: usageEnvKey(detail) ? (
                    <span className="inventory-mono">
                      {usageEnvKey(detail)}
                    </span>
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
                    '未上报'
                  ),
                },
                {
                  key: 'usage',
                  label: '使用情况',
                  children: `${detail.endpoint_count.toLocaleString('zh-CN')} 台终端 · ${detail.asset_count.toLocaleString('zh-CN')} 个配置`,
                },
                {
                  key: 'approval',
                  label: '审批',
                  children: approval,
                },
                {
                  key: 'last',
                  label: '最近观测',
                  children: formatTime(detail.last_seen_at),
                },
              ]}
            />
            {detail.kind !== 'model' && (
              <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
                {detail.kind === 'provider'
                  ? '这是一条提供方配置，没有关联到任何模型声明；它按端点配置展示，不作为已声明的模型。'
                  : '终端只上报了端点地址或环境变量，未声明模型 ID；该行按端点配置展示。'}
              </Typography.Paragraph>
            )}
            {detail.coverage_count > 0 && (
              <Typography.Paragraph type="warning" style={{ margin: 0 }}>
                {detail.coverage_count}{' '}
                项模型配置无法读取，未计入使用终端数量；原因见「AI
                资产」中的覆盖缺口。
              </Typography.Paragraph>
            )}
            {(detail.address_class === 'relay' ||
              detail.address_classes?.some(
                (entry) => entry.class === 'relay',
              )) && (
              <Typography.Paragraph type="warning" style={{ margin: 0 }}>
                第三方中转指既不属于模型官方（含
                Azure、Bedrock、百炼等官方云平台），也不属于已知聚合平台的公网地址；分类只依据域名归属，未联网校验服务身份，请结合审批与终端来源核实。
              </Typography.Paragraph>
            )}
            <div>
              <Space wrap className="inventory-section-head">
                <Typography.Title level={5}>使用终端</Typography.Title>
              </Space>
              <Space wrap className="inventory-filters">
                <Input
                  aria-label="搜索终端"
                  prefix={<SearchOutlined />}
                  placeholder="按终端名称搜索"
                  allowClear
                  value={obsQuery}
                  onChange={(event) => setObsQuery(event.target.value)}
                  style={{ width: 240 }}
                />
                <Select
                  aria-label="AI Agent 产品"
                  placeholder="全部 AI Agent"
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
                  showTotal: (total) => `共 ${total} 条终端`,
                  locale: { items_per_page: '条 / 页' },
                  onChange: (nextPage, nextSize) => {
                    if (nextSize !== obsPageSize) setObsPageSize(nextSize);
                    setObsPage(nextPage);
                  },
                }}
                scroll={{ x: 950 }}
                locale={{ emptyText: '没有符合条件的终端观测' }}
                columns={[
                  {
                    title: '终端',
                    width: 210,
                    render: (_, observation) => (
                      <button
                        type="button"
                        className="model-host-link"
                        onClick={() => void openHost(observation.endpoint_id)}
                      >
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
                      </button>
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
                    title: '来源',
                    width: 130,
                    render: (_, observation) => (
                      <span title={observation.source_scope}>
                        {scopeLabel(observation.source_scope)}
                      </span>
                    ),
                  },
                  {
                    title: '地址类型',
                    width: 130,
                    render: (_, observation) => (
                      <Tag color={addressClassTone(observation)}>
                        {addressClassLabel(observation.address_class) || '未知'}
                      </Tag>
                    ),
                  },
                  {
                    title: '证据',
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
                    title: '最近观测',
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
        title={hostInventory?.endpoint.hostname ?? '终端详情'}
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
