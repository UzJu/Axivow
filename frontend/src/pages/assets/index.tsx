import {
  ClusterOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Drawer,
  Input,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { getIntl, useIntl, useModel } from '@umijs/max';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AgentIdentity,
  AssetTypeBadge,
  AssetVersionPanel,
  ComponentTable,
  CompositionBar,
  CoveragePill,
  EndpointInventoryView,
  InventoryStats,
} from '@/components/AIInventory';
import {
  addressClassTone,
  modelAddressClassRows,
} from '@/components/AIInventory/address-class';
import {
  compositionFromCounts,
  installationSurfaceLabel,
  isProblemEndpointStatus,
  UNATTRIBUTED_LABEL,
} from '@/components/AIInventory/model';
import AssetObservationTable from '@/components/AssetObservations';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import AssetRiskPanel from '@/components/AssetRisk/AssetRiskPanel';
import { aggregateAssetRisks } from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type {
  EndpointAsset,
  EndpointInventory,
} from '@/pages/endpoints/service';
import { getEndpointInventory } from '@/pages/endpoints/service';
import { approveAsset } from '@/services/ant-design-pro/api';
import type { Endpoint } from '@/services/ant-design-pro/api';
import type { CatalogAssetDetail } from '@/services/axivow/assets';
import { getAssetDetail } from '@/services/axivow/assets';
import type {
  EndpointInventorySummary,
  InventoryStats as InventoryStatsData,
  ProductSummary,
} from '@/services/axivow/inventory';
import {
  getInventoryStats,
  listEndpointInventorySummaries,
  listEndpointsPage,
  listProductsPage,
  listUnattributedAssetsPage,
} from '@/services/axivow/inventory';

const PRODUCT_PAGE_SIZE = 20;
const ENDPOINT_PAGE_SIZE = 10;

/** Searchable governance list replacing the per-asset button wall. */
function GovernanceTable({
  assets,
  onInspect,
}: {
  assets: EndpointAsset[];
  onInspect: (assetId: string) => void;
}) {
  const intl = useIntl();
  const [query, setQuery] = useState('');
  const unique = [
    ...new Map(assets.map((asset) => [asset.asset_id, asset])).values(),
  ];
  const search = query.trim().toLowerCase();
  const rows = search
    ? unique.filter((asset) =>
        [asset.name, asset.asset_type, asset.source_path, asset.source_scope]
          .join(' ')
          .toLowerCase()
          .includes(search),
      )
    : unique;
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space wrap>
        <Input
          aria-label={intl.formatMessage({
            id: 'pages.assets.governance.searchAria',
            defaultMessage: '搜索资产',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.assets.governance.searchPlaceholder',
            defaultMessage: '搜索资产名称、类型或路径',
          })}
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 280 }}
        />
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.assets.governance.count',
              defaultMessage: '{shown} / {total} 个资产',
            },
            { shown: rows.length, total: unique.length },
          )}
        </Typography.Text>
      </Space>
      <Table<EndpointAsset>
        size="small"
        rowKey="asset_id"
        dataSource={rows}
        pagination={{ pageSize: 8, showSizeChanger: true }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.assets.governance.empty',
            defaultMessage: '该终端没有可治理的资产',
          }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.assets.governance.columnAsset',
              defaultMessage: '资产',
            }),
            render: (_, asset) => (
              <Space size={6} wrap>
                <span>{asset.name}</span>
                <Tag>{asset.asset_type}</Tag>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.governance.columnSource',
              defaultMessage: '来源',
            }),
            width: 140,
            render: (_, asset) => asset.source_scope,
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.governance.columnPath',
              defaultMessage: '路径',
            }),
            ellipsis: true,
            render: (_, asset) => (
              <span className="inventory-mono" title={asset.source_path}>
                {asset.source_path || '—'}
              </span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.governance.columnActions',
              defaultMessage: '操作',
            }),
            width: 130,
            render: (_, asset) => (
              <Button size="small" onClick={() => onInspect(asset.asset_id)}>
                {intl.formatMessage({
                  id: 'pages.assets.governance.versionApproval',
                  defaultMessage: '版本与审批',
                })}
              </Button>
            ),
          },
        ]}
      />
    </Space>
  );
}

function installSummary(product: ProductSummary) {
  const intl = getIntl();
  const surfaces = Object.entries(product.install_surfaces ?? {}).filter(
    ([, count]) => count > 0,
  );
  if (surfaces.length === 0) {
    return product.install_unreadable > 0
      ? intl.formatMessage({
          id: 'pages.assets.install.unreadable',
          defaultMessage: '安装证据不可读',
        })
      : intl.formatMessage({
          id: 'pages.assets.install.none',
          defaultMessage: '未检测到安装 · 仅有接入/配置文件',
        });
  }
  const total = surfaces.reduce((sum, [, count]) => sum + count, 0);
  return `${intl.formatMessage(
    {
      id: 'pages.assets.install.positions',
      defaultMessage: '{total} 个安装位置',
    },
    { total },
  )} · ${surfaces
    .map(([surface, count]) => `${installationSurfaceLabel(surface)} ${count}`)
    .join(' · ')}`;
}

function ProductModelCell({ product }: { product: ProductSummary }) {
  const intl = useIntl();
  if (!product.model_total) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  const status = {
    total: product.model_total,
    relay: product.model_relay,
    classes: product.model_classes as Record<string, number>,
  };
  return (
    <Space size={[4, 4]} wrap>
      <span className="endpoint-model-total">
        {intl.formatMessage(
          { id: 'pages.endpoints.model.total', defaultMessage: '{count} 个' },
          { count: status.total },
        )}
      </span>
      {modelAddressClassRows(status).map((row) => (
        <Tag
          key={row.class}
          color={addressClassTone({ address_class: row.class })}
          style={{ marginInlineEnd: 0 }}
        >
          {row.label} {row.count}
        </Tag>
      ))}
      {status.relay > 0 && (
        <span className="inventory-signal is-gap">
          <i />
          {intl.formatMessage({
            id: 'pages.endpoints.model.attention',
            defaultMessage: '需关注',
          })}
        </span>
      )}
    </Space>
  );
}

function ProductDetailDrawer({
  product,
  onClose,
  onOpenHost,
  onInspect,
}: {
  product: ProductSummary | null;
  onClose: () => void;
  onOpenHost: (endpointId: string) => void;
  onInspect: (assetId: string) => void;
}) {
  const intl = useIntl();
  const open = product !== null;
  const endpoints = usePagedList<Endpoint>({
    key: product?.agent_product ?? 'none',
    enabled: open,
    fetcher: (cursor) =>
      listEndpointsPage({
        cursor,
        limit: ENDPOINT_PAGE_SIZE,
        agent_product: product?.agent_product,
      }),
  });
  const [summaries, setSummaries] = useState<
    Map<string, EndpointInventorySummary>
  >(new Map());
  const [summaryError, setSummaryError] = useState('');
  const [selectedEndpoint, setSelectedEndpoint] = useState<string>();
  const pageIds = endpoints.items.map((endpoint) => endpoint.id).join(',');

  useEffect(() => {
    const ids = pageIds ? pageIds.split(',') : [];
    if (!ids.length) {
      setSummaries(new Map());
      return;
    }
    let active = true;
    listEndpointInventorySummaries(ids)
      .then((items) => {
        if (!active) return;
        setSummaries(new Map(items.map((item) => [item.endpoint_id, item])));
        setSummaryError('');
      })
      .catch(() => {
        if (!active) return;
        setSummaries(new Map());
        setSummaryError(
          intl.formatMessage({
            id: 'pages.assets.detail.summaryError',
            defaultMessage: '终端资产明细加载失败，当前页的资产列可能为空。',
          }),
        );
      });
    return () => {
      active = false;
    };
  }, [pageIds]);

  useEffect(() => {
    setSelectedEndpoint(endpoints.items[0]?.id);
  }, [pageIds]);

  const host =
    summaries.get(selectedEndpoint ?? '') ??
    summaries.get(endpoints.items[0]?.id ?? '');

  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={
        product ? (
          <AgentIdentity product={product.agent_product} />
        ) : (
          intl.formatMessage({
            id: 'pages.assets.detail.agentTitle',
            defaultMessage: 'Agent 详情',
          })
        )
      }
      size="large"
      styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
    >
      {product && (
        <Space orientation="vertical" size="large" style={{ width: '100%' }}>
          <Descriptions
            items={[
              {
                key: 'hosts',
                label: intl.formatMessage({
                  id: 'pages.assets.detail.coveredEndpoints',
                  defaultMessage: '覆盖终端',
                }),
                children: intl.formatMessage(
                  {
                    id: 'pages.rollouts.count.endpoints',
                    defaultMessage: '{count} 台',
                  },
                  { count: product.endpoint_count },
                ),
              },
              {
                key: 'install',
                label: intl.formatMessage({
                  id: 'pages.assets.detail.installPositions',
                  defaultMessage: '安装位置',
                }),
                children: installSummary(product),
              },
              {
                key: 'counts',
                label: intl.formatMessage({
                  id: 'pages.assets.detail.componentAssets',
                  defaultMessage: '组件资产',
                }),
                children: intl.formatMessage(
                  {
                    id: 'pages.assets.detail.componentCount',
                    defaultMessage: '{count} 个',
                  },
                  {
                    count: Object.values(product.components).reduce(
                      (sum, count) => sum + count,
                      0,
                    ),
                  },
                ),
              },
              {
                key: 'versions',
                label: intl.formatMessage({
                  id: 'pages.assets.detail.versions',
                  defaultMessage: '版本',
                }),
                children: product.versions.length
                  ? product.versions.map((version) => `v${version}`).join(' / ')
                  : intl.formatMessage({
                      id: 'pages.assets.versionUnknown',
                      defaultMessage: '版本未知',
                    }),
              },
            ]}
          />
          <div>
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.assets.detail.observedEndpoints',
                defaultMessage: '观测终端',
              })}
            </Typography.Title>
            {summaryError && (
              <Alert type="warning" showIcon title={summaryError} />
            )}
            <Table<Endpoint>
              size="small"
              rowKey="id"
              loading={endpoints.loading}
              dataSource={endpoints.items}
              pagination={false}
              scroll={{ x: 720 }}
              onRow={(record) => ({
                onClick: () => setSelectedEndpoint(record.id),
                style: {
                  cursor: 'pointer',
                  background:
                    record.id === (selectedEndpoint ?? endpoints.items[0]?.id)
                      ? 'var(--ant-color-fill-quaternary, #fafbfc)'
                      : undefined,
                },
              })}
              columns={[
                {
                  title: intl.formatMessage({
                    id: 'pages.assets.detail.columnEndpoint',
                    defaultMessage: '终端',
                  }),
                  render: (_, endpoint) => endpoint.hostname,
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.assets.detail.columnOs',
                    defaultMessage: '系统',
                  }),
                  width: 150,
                  render: (_, endpoint) => endpoint.os,
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.assets.detail.columnAssets',
                    defaultMessage: '资产',
                  }),
                  width: 100,
                  render: (_, endpoint) => {
                    const summary = summaries.get(endpoint.id);
                    return summary
                      ? intl.formatMessage(
                          {
                            id: 'pages.assets.detail.assetCount',
                            defaultMessage: '{count} 个',
                          },
                          {
                            count: new Set(
                              summary.assets.map((asset) => asset.asset_id),
                            ).size,
                          },
                        )
                      : '—';
                  },
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.assets.detail.columnCoverage',
                    defaultMessage: '覆盖缺口',
                  }),
                  width: 140,
                  render: (_, endpoint) => {
                    const summary = summaries.get(endpoint.id);
                    return <CoveragePill count={summary?.coverage.length ?? 0} />;
                  },
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.assets.detail.columnActions',
                    defaultMessage: '操作',
                  }),
                  width: 110,
                  render: (_, endpoint) => (
                    <Button
                      size="small"
                      onClick={(event) => {
                        event.stopPropagation();
                        onOpenHost(endpoint.id);
                      }}
                    >
                      {intl.formatMessage({
                        id: 'pages.assets.detail.viewEndpoint',
                        defaultMessage: '查看终端',
                      })}
                    </Button>
                  ),
                },
              ]}
            />
            <PagedFooter
              list={endpoints}
              pageSize={ENDPOINT_PAGE_SIZE}
              totalUnit={intl.formatMessage({
                id: 'pages.assets.footer.unitEndpoints',
                defaultMessage: '台',
              })}
              style={{ marginTop: 8 }}
            />
          </div>
          {host && (
            <Space orientation="vertical" size="large" style={{ width: '100%' }}>
              <ComponentTable assets={host.assets} />
              <Typography.Title level={5}>
                {intl.formatMessage({
                  id: 'pages.assets.detail.governance',
                  defaultMessage: '资产治理',
                })}
              </Typography.Title>
              <GovernanceTable assets={host.assets} onInspect={onInspect} />
            </Space>
          )}
        </Space>
      )}
    </Drawer>
  );
}

function UnattributedPanel({ count }: { count: number }) {
  const intl = useIntl();
  const list = usePagedList<EndpointAsset>({
    key: 'unattributed',
    enabled: count > 0,
    fetcher: (cursor) =>
      listUnattributedAssetsPage({ cursor, limit: 20 }),
  });
  if (count <= 0) return null;
  return (
    <Card size="small" style={{ marginTop: 24 }}>
      <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
        <Space wrap>
          <Typography.Title level={5} style={{ margin: 0 }}>
            {UNATTRIBUTED_LABEL}
          </Typography.Title>
          <Tag>
            {intl.formatMessage(
              {
                id: 'pages.assets.unattributed.componentCount',
                defaultMessage: '{count} 个组件',
              },
              { count },
            )}
          </Tag>
        </Space>
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.assets.unattributed.desc',
            defaultMessage:
              '这些组件未上报 agent_product，无法归属到任何 AI Agent 产品；仅在此单独列出，不计入 AI Agent 产品统计。',
          })}
        </Typography.Text>
        {list.error && (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'pages.assets.unattributed.loadFailed',
              defaultMessage: '未归属组件加载失败',
            })}
            description={intl.formatMessage(
              {
                id: 'pages.assets.unattributed.loadFailedDesc',
                defaultMessage:
                  '{note}列表不完整，不代表只有这些组件。',
              },
              { note: pagedFailureNote(list.error, list.lastSuccessAt) },
            )}
            action={
              <Button size="small" onClick={list.reload}>
                {intl.formatMessage({
                  id: 'common.action.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
          />
        )}
        <ComponentTable assets={list.items} paginate={false} />
        <PagedFooter list={list} pageSize={20} />
      </Space>
    </Card>
  );
}

export default function AssetsPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 按钮可见性只是 UX；审批授权由 Backend 每个请求重新校验。
  const canApprove = permissions.includes('assets:approve');
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300);
  const [endpointFilter, setEndpointFilter] = useState<string>();
  const [endpointQuery, setEndpointQuery] = useState('');
  const endpointSearch = useDebouncedValue(endpointQuery, 300);
  const [endpointOptions, setEndpointOptions] = useState<
    { value: string; label: string }[]
  >([]);
  const [endpointOptionsLoading, setEndpointOptionsLoading] =
    useState(false);
  const [stats, setStats] = useState<InventoryStatsData | null>(null);
  const [statsError, setStatsError] = useState('');
  const [selected, setSelected] = useState<ProductSummary | null>(null);
  const [detail, setDetail] = useState<CatalogAssetDetail | null>(null);
  const [detailOpen, setDetailOpen] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const [hostDetail, setHostDetail] = useState<EndpointInventory | null>(null);
  const [hostOpen, setHostOpen] = useState(false);
  const [hostLoading, setHostLoading] = useState(false);
  const [productParam, setProductParam] = useDrawerParam('product');
  const [endpointParam, setEndpointParam] = useDrawerParam('endpoint');
  const [assetParam, setAssetParam] = useDrawerParam('asset');
  const hostRequest = useRef(0);
  const assetRequest = useRef(0);
  const urlOpened = useRef({ product: '', endpoint: '', asset: '' });

  const list = usePagedList<ProductSummary>({
    key: `${search}|${endpointFilter ?? ''}`,
    fetcher: (cursor) =>
      listProductsPage({
        cursor,
        limit: PRODUCT_PAGE_SIZE,
        q: search || undefined,
        endpoint_id: endpointFilter,
      }),
  });

  const loadStats = async () => {
    try {
      setStats(await getInventoryStats());
      setStatsError('');
    } catch (error) {
      setStatsError(
        error instanceof Error
          ? error.message
          : intl.formatMessage({
              id: 'pages.assets.error.statsLoad',
              defaultMessage: '资产统计加载失败',
            }),
      );
    }
  };

  const loadEndpointOptions = async (query?: string) => {
    setEndpointOptionsLoading(true);
    try {
      const page = await listEndpointsPage({
        limit: 100,
        q: query || undefined,
      });
      setEndpointOptions(
        page.items.map((endpoint) => ({
          value: endpoint.id,
          label: endpoint.hostname,
        })),
      );
    } catch {
      setEndpointOptions([]);
    } finally {
      setEndpointOptionsLoading(false);
    }
  };

  useEffect(() => {
    void loadStats();
  }, []);

  useEffect(() => {
    void loadEndpointOptions(endpointSearch);
  }, [endpointSearch]);

  const riskIds = useMemo(
    () => [
      ...new Set(list.items.flatMap((product) => product.risk_asset_ids)),
    ],
    [list.items],
  );
  const {
    summaries: riskSummaries,
    loading: riskLoading,
    error: riskError,
    reload: reloadRisks,
  } = useAssetRiskSummaries(riskIds);
  const riskIndex = useMemo(
    () => new Map(riskSummaries.map((item) => [item.asset_id, item])),
    [riskSummaries],
  );

  const openHost = async (id: string, syncUrl = true) => {
    const request = ++hostRequest.current;
    if (syncUrl) setEndpointParam(id);
    setHostDetail(null);
    setHostOpen(true);
    setHostLoading(true);
    try {
      const result = await getEndpointInventory(id);
      if (request === hostRequest.current) setHostDetail(result);
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.assets.error.hostLoad',
          defaultMessage: '加载终端详情失败',
        }),
      );
    } finally {
      if (request === hostRequest.current) setHostLoading(false);
    }
  };

  const openProduct = (product: ProductSummary, syncUrl = true) => {
    if (syncUrl) setProductParam(product.agent_product);
    setSelected(product);
  };

  const inspectAsset = async (id: string, syncUrl = true) => {
    const request = ++assetRequest.current;
    if (syncUrl) setAssetParam(id);
    setDetail(null);
    setDetailOpen(true);
    setDetailLoading(true);
    try {
      const result = await getAssetDetail(id);
      if (request === assetRequest.current) setDetail(result);
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.assets.error.assetLoad',
          defaultMessage: '加载资产详情失败',
        }),
      );
    } finally {
      if (request === assetRequest.current) setDetailLoading(false);
    }
  };

  useEffect(() => {
    if (!endpointParam || urlOpened.current.endpoint === endpointParam) return;
    urlOpened.current.endpoint = endpointParam;
    void openHost(endpointParam, false);
  }, [endpointParam]);

  useEffect(() => {
    if (!assetParam || urlOpened.current.asset === assetParam) return;
    urlOpened.current.asset = assetParam;
    void inspectAsset(assetParam, false);
  }, [assetParam]);

  useEffect(() => {
    if (!productParam || urlOpened.current.product === productParam) return;
    urlOpened.current.product = productParam;
    listProductsPage({ q: productParam, limit: 20 })
      .then((page) => {
        const match = page.items.find(
          (item) => item.agent_product === productParam,
        );
        if (match) setSelected(match);
      })
      .catch(() => undefined);
  }, [productParam]);

  const primaryObservation = detail?.observations[0];
  const detailProductVersion =
    typeof primaryObservation?.metadata?.product_version === 'string'
      ? primaryObservation.metadata.product_version
      : undefined;

  const refresh = () => {
    list.reload();
    void loadStats();
    void loadEndpointOptions(endpointSearch);
  };

  return (
    <>
      <PageHeading
        icon={<ClusterOutlined />}
        title={intl.formatMessage({
          id: 'pages.assets.title',
          defaultMessage: 'AI Agent 资产',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.assets.subtitle',
          defaultMessage: '以 Agent 为中心，查看终端分布、组件清单与安装证据',
        })}
      />
      <InventoryStats
        endpoints={stats?.endpoints ?? 0}
        agents={stats?.agent_products.length ?? 0}
        components={stats?.components}
        unattributed={stats?.unattributed}
        online={stats?.status_counts.online ?? 0}
        problem={
          stats
            ? Object.entries(stats.status_counts).reduce(
                (sum, [status, count]) =>
                  isProblemEndpointStatus(status) ? sum + count : sum,
                0,
              )
            : 0
        }
        modelStatus={
          stats
            ? {
                total: stats.model_total,
                relay: stats.model_relay,
                classes: stats.model_classes,
              }
            : undefined
        }
      />
      <Space wrap className="inventory-filters">
        <Input
          aria-label={intl.formatMessage({
            id: 'pages.assets.filter.searchAria',
            defaultMessage: '搜索 AI 资产',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.assets.filter.searchPlaceholder',
            defaultMessage: '搜索 AI 产品、Agent 或组件',
          })}
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 300 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.assets.filter.endpointAria',
            defaultMessage: '所在终端',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.assets.filter.endpointPlaceholder',
            defaultMessage: '全部终端（可搜索）',
          })}
          allowClear
          showSearch={{
            optionFilterProp: 'label',
            filterOption: false,
            onSearch: setEndpointQuery,
          }}
          loading={endpointOptionsLoading}
          value={endpointFilter}
          onChange={setEndpointFilter}
          options={endpointOptions}
          style={{ width: 220 }}
        />
        <Button icon={<ReloadOutlined />} onClick={refresh} loading={list.loading}>
          {intl.formatMessage({
            id: 'common.action.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      </Space>
      {statsError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.assets.alert.statsTitle',
            defaultMessage: '资产统计加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.assets.alert.statsDesc',
              defaultMessage: '{error}。顶部统计可能不完整，列表不受影响。',
            },
            { error: statsError },
          )}
          action={
            <Button size="small" onClick={() => void loadStats()}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {list.error && (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.assets.alert.listTitle',
            defaultMessage: 'AI 产品列表加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.assets.alert.listDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多产品。',
            },
            { note: pagedFailureNote(list.error, list.lastSuccessAt) },
          )}
          action={
            <Button size="small" onClick={list.reload}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.assets.alert.riskTitle',
            defaultMessage: '风险摘要加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.assets.alert.riskDesc',
              defaultMessage:
                '{error}。风险列显示“风险未加载”，不代表资产无风险。',
            },
            { error: riskError },
          )}
          action={
            <Button size="small" onClick={reloadRisks}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      <Table<ProductSummary>
        loading={list.loading}
        rowKey="agent_product"
        dataSource={list.items}
        pagination={false}
        scroll={{ x: 1180 }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.assets.empty.products',
            defaultMessage: '暂无 AI Agent 产品；终端上报后会出现在这里',
          }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.product',
              defaultMessage: 'AI 产品',
            }),
            width: 280,
            render: (_, product) => (
              <Space orientation="vertical" size={4}>
                <AgentIdentity product={product.agent_product} />
                <span className="inventory-plate-meta">
                  {product.versions.length
                    ? product.versions.map((version) => `v${version}`).join(' / ')
                    : intl.formatMessage({
                        id: 'pages.assets.versionUnknown',
                        defaultMessage: '版本未知',
                      })}
                  {' · '}
                  {installSummary(product)}
                </span>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.endpoints',
              defaultMessage: '终端',
            }),
            width: 150,
            render: (_, product) => (
              <Space orientation="vertical" size={4}>
                <Typography.Text strong>
                  {intl.formatMessage(
                    {
                      id: 'pages.rollouts.count.endpoints',
                      defaultMessage: '{count} 台',
                    },
                    { count: product.endpoint_count },
                  )}
                </Typography.Text>
                <Button
                  size="small"
                  type="link"
                  style={{ padding: 0 }}
                  onClick={() => openProduct(product)}
                >
                  {intl.formatMessage({
                    id: 'pages.assets.column.viewEndpointsComponents',
                    defaultMessage: '查看终端与组件',
                  })}
                </Button>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.composition',
              defaultMessage: '组件构成',
            }),
            width: 260,
            render: (_, product) => {
              const total = Object.values(product.components).reduce(
                (sum, count) => sum + count,
                0,
              );
              return (
                <div className="inventory-cell-mix">
                  <CompositionBar
                    segments={compositionFromCounts(product.components)}
                    legend
                  />
                  <span className="inventory-caption inventory-muted">
                    {intl.formatMessage(
                      {
                        id: 'pages.assets.column.componentCount',
                        defaultMessage: '{count} 个组件',
                      },
                      { count: total },
                    )}
                  </span>
                </div>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.modelAddress',
              defaultMessage: '模型地址',
            }),
            width: 220,
            render: (_, product) => <ProductModelCell product={product} />,
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.coverage',
              defaultMessage: '覆盖',
            }),
            width: 140,
            render: (_, product) => (
              <CoveragePill count={product.coverage_count} />
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.risk',
              defaultMessage: '风险',
            }),
            width: 230,
            render: (_, product) => {
              const found = product.risk_asset_ids
                .map((id) => riskIndex.get(id))
                .filter((item) => item !== undefined);
              return (
                <Space orientation="vertical" size={2}>
                  <AssetRiskBadge
                    aggregate={
                      found.length ? aggregateAssetRisks(found) : undefined
                    }
                    loading={riskLoading}
                    error={riskError}
                    applicable={product.risk_asset_ids.length > 0}
                  />
                  {product.risk_ids_truncated && (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {intl.formatMessage({
                        id: 'pages.assets.column.riskTruncated',
                        defaultMessage: '仅按前 200 个组件汇总风险',
                      })}
                    </Typography.Text>
                  )}
                </Space>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.assets.column.actions',
              defaultMessage: '操作',
            }),
            width: 100,
            render: (_, product) => (
              <Button size="small" onClick={() => setSelected(product)}>
                {intl.formatMessage({
                  id: 'common.action.detail',
                  defaultMessage: '详情',
                })}
              </Button>
            ),
          },
        ]}
      />
      <PagedFooter
        list={list}
        pageSize={PRODUCT_PAGE_SIZE}
        totalUnit={intl.formatMessage({
          id: 'pages.assets.footer.unitProducts',
          defaultMessage: '个产品',
        })}
        style={{ marginTop: 12 }}
      />
      <UnattributedPanel count={stats?.unattributed ?? 0} />
      <ProductDetailDrawer
        product={selected}
        onClose={() => {
          setSelected(null);
          setProductParam(undefined);
        }}
        onOpenHost={(endpointId) => void openHost(endpointId)}
        onInspect={(assetId) => void inspectAsset(assetId)}
      />
      <Drawer
        open={hostOpen}
        onClose={() => {
          ++hostRequest.current;
          setHostOpen(false);
          setEndpointParam(undefined);
        }}
        loading={hostLoading}
        title={
          hostDetail?.endpoint.hostname ??
          intl.formatMessage({
            id: 'pages.assets.drawer.endpointTitle',
            defaultMessage: '终端详情',
          })
        }
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {hostDetail && (
          <EndpointInventoryView
            key={hostDetail.endpoint.id}
            inventory={hostDetail}
          />
        )}
      </Drawer>
      <Drawer
        open={detailOpen}
        onClose={() => {
          ++assetRequest.current;
          setDetailOpen(false);
          setAssetParam(undefined);
        }}
        loading={detailLoading}
        title={
          detail?.name ||
          intl.formatMessage({
            id: 'pages.assets.drawer.governanceTitle',
            defaultMessage: '资产治理',
          })
        }
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {detail && (
          <Space orientation="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions
              column={1}
              items={[
                {
                  key: 'type',
                  label: intl.formatMessage({
                    id: 'pages.assets.drawer.type',
                    defaultMessage: '类型',
                  }),
                  children: <AssetTypeBadge type={detail.asset_type} />,
                },
                {
                  key: 'approval',
                  label: intl.formatMessage({
                    id: 'pages.assets.drawer.approval',
                    defaultMessage: '审批',
                  }),
                  children: detail.approved
                    ? intl.formatMessage({
                        id: 'pages.assets.drawer.approved',
                        defaultMessage: '已批准',
                      })
                    : intl.formatMessage({
                        id: 'pages.assets.drawer.notApproved',
                        defaultMessage: '未批准',
                      }),
                },
                {
                  key: 'created',
                  label: intl.formatMessage({
                    id: 'pages.assets.drawer.createdAt',
                    defaultMessage: '创建时间',
                  }),
                  children: detail.created_at,
                },
              ]}
            />
            <AssetRiskPanel
              assetId={detail.id}
              initialSummary={riskIndex.get(detail.id)}
            />
            {canApprove ? (
              <Popconfirm
                title={
                  detail.approved
                    ? intl.formatMessage({
                        id: 'pages.assets.approval.revokeTitle',
                        defaultMessage: '撤销该资产的审批？',
                      })
                    : intl.formatMessage({
                        id: 'pages.assets.approval.approveTitle',
                        defaultMessage: '批准该资产？',
                      })
                }
                description={
                  detail.approved
                    ? intl.formatMessage({
                        id: 'pages.assets.approval.revokeDesc',
                        defaultMessage: '撤销后该资产回到未批准状态。',
                      })
                    : intl.formatMessage({
                        id: 'pages.assets.approval.approveDesc',
                        defaultMessage:
                          '批准代表人工确认该资产可接受，请先核对风险。',
                      })
                }
                okText={
                  detail.approved
                    ? intl.formatMessage({
                        id: 'pages.assets.approval.revokeOk',
                        defaultMessage: '撤销审批',
                      })
                    : intl.formatMessage({
                        id: 'pages.assets.approval.approveOk',
                        defaultMessage: '批准',
                      })
                }
                okButtonProps={{ danger: detail.approved }}
                onConfirm={async () => {
                  try {
                    await approveAsset(detail.id, !detail.approved);
                    setDetail(await getAssetDetail(detail.id));
                    message.success(
                      intl.formatMessage({
                        id: 'pages.assets.approval.updated',
                        defaultMessage: '审批状态已更新',
                      }),
                    );
                  } catch {
                    message.error(
                      intl.formatMessage({
                        id: 'pages.assets.approval.updateFailed',
                        defaultMessage: '更新审批失败',
                      }),
                    );
                  }
                }}
              >
                <Button>
                  {detail.approved
                    ? intl.formatMessage({
                        id: 'pages.assets.approval.revokeOk',
                        defaultMessage: '撤销审批',
                      })
                    : intl.formatMessage({
                        id: 'pages.assets.approval.approveAsset',
                        defaultMessage: '批准资产',
                      })}
                </Button>
              </Popconfirm>
            ) : null}
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.assets.detail.versions',
                defaultMessage: '版本',
              })}
            </Typography.Title>
            <AssetVersionPanel
              assetType={detail.asset_type}
              versions={detail.versions}
              productVersion={detailProductVersion}
            />
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.assets.detail.observations',
                defaultMessage: '终端观测（含历史）',
              })}
            </Typography.Title>
            <AssetObservationTable
              assetId={detail.id}
              showProduct
              showAddressClass={detail.asset_type === 'model_endpoint'}
            />
          </Space>
        )}
      </Drawer>
    </>
  );
}
