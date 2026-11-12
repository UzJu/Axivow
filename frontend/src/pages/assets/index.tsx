import {
  ClusterOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Drawer,
  Input,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AddressClassTag,
  AgentIdentity,
  AssetCounts,
  AssetTypeBadge,
  AssetVersionPanel,
  ComponentTable,
  CompositionBar,
  CoveragePill,
  EndpointInventoryView,
  InventoryStats,
  ProductTag,
} from '@/components/AIInventory';
import {
  modelAddressStatus,
  modelAddressSummaryText,
} from '@/components/AIInventory/address-class';
import type {
  CatalogAgent,
  CatalogEndpoint,
} from '@/components/AIInventory/model';
import {
  assetDisplayName,
  assetRisksOf,
  catalogAgents,
  componentCount,
  countingNote,
  counts,
  groupInstallationSurfaces,
  groupInstallState,
  isProblemEndpointStatus,
  matchesAssets,
  productGroups,
  productName,
  UNATTRIBUTED_LABEL,
  unattributedGroup,
} from '@/components/AIInventory/model';
import { loadCatalog } from '@/components/AIInventory/service';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import AssetRiskPanel from '@/components/AssetRisk/AssetRiskPanel';
import {
  aggregateAssetRisks,
  assetHasRiskSource,
  riskApplicableIDs,
} from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PageHeading } from '@/components/SecurityPage';
import type { EndpointInventory } from '@/pages/endpoints/service';
import { getEndpointInventory } from '@/pages/endpoints/service';
import type { AssetDetail } from '@/services/ant-design-pro/api';
import { approveAsset, getAsset } from '@/services/ant-design-pro/api';

type AssetObservation = AssetDetail['observations'][number] & {
  // The backend observation carries the scrubbed adapter envelope; the
  // generated client type does not expose it yet.
  agent_product?: string;
  metadata?: Record<string, unknown>;
  address_class?: string;
};

function observationProduct(observation: AssetObservation): string {
  const top = observation.agent_product;
  if (typeof top === 'string' && top.trim()) return top.trim();
  const nested = observation.metadata?.agent_product;
  return typeof nested === 'string' ? nested.trim() : '';
}

export default function AssetsPage() {
  const { message } = App.useApp();
  const [hosts, setHosts] = useState<CatalogEndpoint[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [endpoint, setEndpoint] = useState<string>();
  const [product, setProduct] = useState<string>();
  const [selected, setSelected] = useState<CatalogAgent | null>(null);
  const [detail, setDetail] = useState<AssetDetail | null>(null);
  const [detailOpen, setDetailOpen] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const [hostDetail, setHostDetail] = useState<EndpointInventory | null>(null);
  const [hostOpen, setHostOpen] = useState(false);
  const [hostLoading, setHostLoading] = useState(false);
  const hostRequest = useRef(0);
  const assetRequest = useRef(0);
  const load = async () => {
    setLoading(true);
    setError('');
    try {
      setHosts(await loadCatalog());
    } catch (e) {
      setError(e instanceof Error ? e.message : '加载失败');
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    void load();
  }, []);
  const groups = catalogAgents(hosts);
  const products = productGroups(groups);
  const unattributed = unattributedGroup(groups);
  const {
    summaries: riskSummaries,
    loading: riskLoading,
    error: riskError,
    reload: reloadRisks,
  } = useAssetRiskSummaries(riskApplicableIDs(hosts.flatMap((h) => h.assets)));
  const riskIndex = useMemo(
    () => new Map(riskSummaries.map((item) => [item.asset_id, item])),
    [riskSummaries],
  );
  const onlineHosts = hosts.filter(
    (h) => h.endpoint.status === 'online',
  ).length;
  const problemHosts = hosts.filter((h) =>
    isProblemEndpointStatus(h.endpoint.status),
  ).length;
  const visible = products.filter(
    (p) =>
      (!product || p.id === product) &&
      (!endpoint || p.endpoints.some((h) => h.endpoint.id === endpoint)) &&
      (productName(p.id).toLowerCase().includes(query.toLowerCase()) ||
        p.endpoints.some((h) =>
          h.endpoint.hostname.toLowerCase().includes(query.toLowerCase()),
        ) ||
        matchesAssets(p.assets, query, p.coverage)),
  );
  const openHost = async (id: string) => {
    const request = ++hostRequest.current;
    setHostDetail(null);
    setHostOpen(true);
    setHostLoading(true);
    try {
      const result = await getEndpointInventory(id);
      if (request === hostRequest.current) setHostDetail(result);
    } catch {
      message.error('加载终端详情失败');
    } finally {
      if (request === hostRequest.current) setHostLoading(false);
    }
  };
  const inspectAsset = async (id: string) => {
    const request = ++assetRequest.current;
    setDetail(null);
    setDetailOpen(true);
    setDetailLoading(true);
    try {
      const result = await getAsset(id);
      if (request === assetRequest.current) setDetail(result);
    } catch {
      message.error('加载资产详情失败');
    } finally {
      if (request === assetRequest.current) setDetailLoading(false);
    }
  };
  const observations = (detail?.observations ?? []) as AssetObservation[];
  const hasObservationProduct = observations.some((o) => observationProduct(o));
  const primaryObservation = observations[0];
  const detailTitle = detail
    ? assetDisplayName({
        asset_id: detail.id,
        asset_type: detail.asset_type,
        name: detail.name,
        source_scope: primaryObservation?.source_scope ?? '',
        source_key: primaryObservation?.source_key ?? '',
        source_path: primaryObservation?.source_path ?? '',
        permission_state: 'observed',
        state: 'observed',
        metadata: primaryObservation?.metadata,
      })
    : '';
  const detailProductVersion =
    typeof primaryObservation?.metadata?.product_version === 'string'
      ? primaryObservation.metadata.product_version
      : undefined;
  return (
    <>
      <PageHeading
        icon={<ClusterOutlined />}
        title="AI Agent 资产"
        subtitle="以 Agent 为中心，查看终端分布、组件清单与安装证据"
      />
      <InventoryStats
        endpoints={hosts.length}
        agents={products.length}
        assets={hosts.flatMap((h) => h.assets)}
        unattributed={componentCount(unattributed?.assets ?? [])}
        online={onlineHosts}
        problem={problemHosts}
      />
      <Space wrap className="inventory-filters">
        <Input
          aria-label="搜索 AI 资产"
          prefix={<SearchOutlined />}
          placeholder="搜索 Agent、终端、组件或路径"
          allowClear
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ width: 320 }}
        />
        <Select
          aria-label="AI Agent 产品"
          placeholder="全部 AI Agent"
          allowClear
          value={product}
          onChange={setProduct}
          options={products.map((p) => ({
            value: p.id,
            label: productName(p.id),
          }))}
          style={{ width: 180 }}
        />
        <Select
          aria-label="所在终端"
          placeholder="全部终端"
          allowClear
          showSearch={{ optionFilterProp: 'label' }}
          value={endpoint}
          onChange={setEndpoint}
          options={hosts.map((h) => ({
            value: h.endpoint.id,
            label: h.endpoint.hostname,
          }))}
          style={{ width: 220 }}
        />
        <Button
          icon={<ReloadOutlined />}
          onClick={() => void load()}
          loading={loading}
        >
          刷新
        </Button>
      </Space>
      {error && (
        <Typography.Paragraph type="danger">
          资产加载失败：{error}。请刷新重试，当前统计可能未更新。
        </Typography.Paragraph>
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title="风险摘要加载失败"
          description={`${riskError}。风险列显示“风险未加载”，不代表资产无风险。`}
          action={
            <Button size="small" onClick={reloadRisks}>
              重试
            </Button>
          }
        />
      )}
      <Table<CatalogAgent>
        loading={loading}
        rowKey="id"
        dataSource={visible}
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        columns={[
          {
            title: 'AI 产品',
            width: 240,
            render: (_, p) => (
              <Space orientation="vertical" size={4}>
                <AgentIdentity product={p.id} />
                <span className="inventory-plate-meta">
                  {groupInstallState(p) === 'config-only'
                    ? '—'
                    : p.versions.length
                      ? `v${p.versions.join(' / v')}`
                      : '版本未知'}
                  {' · '}
                  {groupInstallationSurfaces(p).length
                    ? `${p.installations.length} 个安装位置 · ${groupInstallationSurfaces(
                        p,
                      )
                        .map((surface) => `${surface.label} ${surface.count}`)
                        .join(' · ')}`
                    : groupInstallState(p) === 'install-unreadable'
                      ? '安装证据不可读'
                      : '未检测到安装 · 仅有接入/配置文件'}
                </span>
              </Space>
            ),
          },
          {
            title: '终端',
            width: 200,
            render: (_, p) => (
              <Space orientation="vertical" size={4}>
                <Typography.Text strong>
                  {p.endpoints.length} 台电脑
                </Typography.Text>
                <Space wrap size={4}>
                  {p.endpoints.slice(0, 3).map((h) => (
                    <Button
                      key={h.endpoint.id}
                      size="small"
                      type="text"
                      className="inventory-host-link"
                      onClick={() => void openHost(h.endpoint.id)}
                    >
                      {h.endpoint.hostname}
                    </Button>
                  ))}
                  {p.endpoints.length > 3 && (
                    <span className="inventory-muted">
                      +{p.endpoints.length - 3}
                    </span>
                  )}
                </Space>
              </Space>
            ),
          },
          {
            title: '组件构成',
            render: (_, p) => (
              <div className="inventory-cell-mix">
                <CompositionBar assets={p.assets} legend />
                <span className="inventory-caption inventory-muted">
                  {componentCount(p.assets)} 个组件
                </span>
              </div>
            ),
          },
          {
            title: '模型地址',
            width: 170,
            render: (_, p) => {
              const status = modelAddressStatus(p.assets);
              if (!status.total) {
                return <Typography.Text type="secondary">—</Typography.Text>;
              }
              return (
                <Space size={6} wrap>
                  {status.relay > 0 && (
                    <span className="inventory-signal is-gap">
                      <i />
                      需关注
                    </span>
                  )}
                  <span>{modelAddressSummaryText(status)}</span>
                </Space>
              );
            },
          },
          {
            title: '覆盖',
            width: 130,
            render: (_, p) => <CoveragePill count={p.coverage.length} />,
          },
          {
            title: '风险',
            width: 240,
            render: (_, p) => {
              const summaries = assetRisksOf(riskIndex, p.assets);
              return (
                <AssetRiskBadge
                  aggregate={
                    summaries.length
                      ? aggregateAssetRisks(summaries)
                      : undefined
                  }
                  loading={riskLoading}
                  error={riskError}
                  applicable={p.assets.some((asset) =>
                    assetHasRiskSource(asset.asset_type),
                  )}
                />
              );
            },
          },
          {
            title: '操作',
            width: 96,
            render: (_, p) => (
              <Button type="link" size="small" onClick={() => setSelected(p)}>
                查看资产
              </Button>
            ),
          },
        ]}
        expandable={{
          expandedRowRender: (p) => (
            <div className="inventory-host-grid">
              {p.endpoints.map((h) => (
                <button
                  key={h.endpoint.id}
                  type="button"
                  className="inventory-host-card"
                  onClick={() => void openHost(h.endpoint.id)}
                >
                  <span className="inventory-host-card-head">
                    <span
                      className={`inventory-status-dot ${
                        h.endpoint.status === 'online' ? 'is-ok' : ''
                      }`}
                    />
                    <strong>{h.endpoint.hostname}</strong>
                    <span className="inventory-host-meta">{h.endpoint.os}</span>
                  </span>
                  <CompositionBar assets={h.assets} />
                  <span className="inventory-plate-foot">
                    <span>{counts(h.assets).total} 个资产</span>
                    <CoveragePill count={(h.coverage ?? []).length} />
                  </span>
                </button>
              ))}
            </div>
          ),
        }}
      />
      <Typography.Text type="secondary" className="inventory-note">
        {countingNote}
      </Typography.Text>
      {unattributed && componentCount(unattributed.assets) > 0 && (
        <Card size="small" style={{ marginTop: 24 }}>
          <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
            <Space wrap>
              <Typography.Title level={5} style={{ margin: 0 }}>
                {UNATTRIBUTED_LABEL}
              </Typography.Title>
              <Tag>{unattributed.endpoints.length} 台终端</Tag>
              <AssetCounts assets={unattributed.assets} />
            </Space>
            <Typography.Text type="secondary">
              这些组件未上报 agent_product，无法归属到任何 AI Agent
              产品；仅在此单独列出，不计入 AI Agent 产品统计。
            </Typography.Text>
            <ComponentTable assets={unattributed.assets} />
          </Space>
        </Card>
      )}
      <Drawer
        open={selected !== null}
        onClose={() => setSelected(null)}
        title={
          selected ? <AgentIdentity product={selected.id} /> : 'Agent 详情'
        }
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {selected && (
          <Space orientation="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions
              items={[
                {
                  key: 'hosts',
                  label: '覆盖终端',
                  children: `${selected.endpoints.length} 台`,
                },
                {
                  key: 'install',
                  label: '安装位置',
                  children: selected.installations.length
                    ? `${selected.installations.length}（${groupInstallationSurfaces(
                        selected,
                      )
                        .map((surface) => surface.label)
                        .join(' / ')}）`
                    : '未检测到安装',
                },
                {
                  key: 'counts',
                  label: '组件资产',
                  children: <AssetCounts assets={selected.assets} />,
                },
              ]}
            />
            <Tabs
              items={selected.endpoints.map((h) => ({
                key: h.endpoint.id,
                label: h.endpoint.hostname,
                children: (
                  <Space
                    orientation="vertical"
                    size="large"
                    style={{ width: '100%' }}
                  >
                    <Space>
                      <Tag>
                        {h.endpoint.os} / {h.endpoint.architecture}
                      </Tag>
                      <Button onClick={() => void openHost(h.endpoint.id)}>
                        查看终端与进程 / 网络
                      </Button>
                    </Space>
                    <ComponentTable assets={h.assets} />
                    <Typography.Title level={5}>资产治理</Typography.Title>
                    <Space wrap>
                      {[
                        ...new Map(
                          h.assets.map((a) => [a.asset_id, a]),
                        ).values(),
                      ].map((a) => (
                        <Button
                          key={a.asset_id}
                          onClick={() => void inspectAsset(a.asset_id)}
                        >
                          {a.name} · 版本与审批
                        </Button>
                      ))}
                    </Space>
                  </Space>
                ),
              }))}
            />
          </Space>
        )}
      </Drawer>
      <Drawer
        open={hostOpen}
        onClose={() => {
          ++hostRequest.current;
          setHostOpen(false);
        }}
        loading={hostLoading}
        title={hostDetail?.endpoint.hostname ?? '终端详情'}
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
        }}
        loading={detailLoading}
        title={detailTitle || '资产治理'}
        size="large"
      >
        {detail && (
          <Space orientation="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions
              column={1}
              items={[
                {
                  key: 'type',
                  label: '类型',
                  children: <AssetTypeBadge type={detail.asset_type} />,
                },
                {
                  key: 'approval',
                  label: '审批',
                  children: detail.approved ? '已批准' : '未批准',
                },
                {
                  key: 'created',
                  label: '创建时间',
                  children: detail.created_at,
                },
              ]}
            />
            <AssetRiskPanel
              assetId={detail.id}
              initialSummary={riskIndex.get(detail.id)}
            />
            <Button
              onClick={async () => {
                try {
                  await approveAsset(detail.id, !detail.approved);
                  setDetail(await getAsset(detail.id));
                  message.success('审批状态已更新');
                } catch {
                  message.error('更新审批失败');
                }
              }}
            >
              {detail.approved ? '撤销审批' : '批准资产'}
            </Button>
            <Typography.Title level={5}>版本</Typography.Title>
            <AssetVersionPanel
              assetType={detail.asset_type}
              versions={detail.versions}
              productVersion={detailProductVersion}
            />
            <Typography.Title level={5}>终端观测（含历史）</Typography.Title>
            <Table
              rowKey={(o) =>
                `${o.endpoint_id}:${o.source_scope}:${o.source_key}`
              }
              dataSource={observations}
              scroll={{ x: hasObservationProduct ? 890 : 730 }}
              columns={[
                {
                  title: '终端',
                  render: (_, o: AssetObservation) => {
                    const hostname =
                      hosts.find((h) => h.endpoint.id === o.endpoint_id)
                        ?.endpoint.hostname ?? o.endpoint_id;
                    return (
                      <Link
                        to={`/inventory/endpoints?endpoint=${encodeURIComponent(
                          o.endpoint_id,
                        )}`}
                      >
                        {hostname}
                      </Link>
                    );
                  },
                },
                ...(hasObservationProduct
                  ? [
                      {
                        title: 'AI Agent 产品',
                        width: 150,
                        render: (_: unknown, o: AssetObservation) => (
                          <ProductTag product={observationProduct(o)} />
                        ),
                      },
                    ]
                  : []),
                ...(detail.asset_type === 'model_endpoint'
                  ? [
                      {
                        title: '地址类型',
                        width: 130,
                        render: (_: unknown, o: AssetObservation) => (
                          <AddressClassTag value={o.address_class} />
                        ),
                      },
                    ]
                  : []),
                { title: '来源', dataIndex: 'source_scope' },
                { title: '路径', dataIndex: 'source_path' },
                { title: '状态', dataIndex: 'state' },
              ]}
            />
          </Space>
        )}
      </Drawer>
    </>
  );
}
