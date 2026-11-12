import {
  AppleFilled,
  DesktopOutlined,
  LinuxOutlined,
  WindowsFilled,
} from '@ant-design/icons';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import { ModalForm, ProFormText, ProTable } from '@ant-design/pro-components';
import { Link, useAccess, useSearchParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Input,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import {
  AddressClassTag,
  AgentGroupCard,
  AssetCounts,
  AssetTypeBadge,
  InventoryStats,
  ProductTag,
} from '@/components/AIInventory';
import {
  addressClassTone,
  modelAddressClassRows,
  modelAddressStatus,
} from '@/components/AIInventory/address-class';
import type { CatalogEndpoint } from '@/components/AIInventory/model';
import {
  assetDisplayName,
  assetRisksOf,
  assetSubtitle,
  assetVersionLabel,
  componentCount,
  countingNote,
  endpointCoverageOverview,
  endpointCoverageState,
  groupAgents,
  isProblemEndpointStatus,
  kindNames,
  matchesAssets,
  permissionLabel,
  productGroups,
  productName,
  productOf,
  scopeLabel,
  UNATTRIBUTED_LABEL,
  unattributedGroup,
} from '@/components/AIInventory/model';
import { loadCatalog } from '@/components/AIInventory/service';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import {
  aggregateAssetRisks,
  assetHasRiskSource,
  riskApplicableIDs,
} from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PageHeading } from '@/components/SecurityPage';
import type { Endpoint } from '@/services/ant-design-pro/api';
import {
  createScanJob,
  createUninstallJob,
  createUpgradeJob,
  revokeEndpoint,
} from '@/services/ant-design-pro/api';
import InstallAgentDrawer from './install-drawer';
import RiskPanel from './risk-panel';
import type { EndpointAsset, EndpointInventory, ProbeEvent } from './service';
import { getEndpointInventory } from './service';
import './style.less';

const osNames: Record<string, string> = {
  darwin: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

const statusColor: Record<string, string> = {
  online: 'green',
  offline: 'default',
  revoked: 'red',
  uninstalling: 'orange',
  upgrading: 'blue',
};

const statusLabels: Record<string, string> = {
  online: '在线',
  offline: '离线',
  revoked: '已撤销',
  uninstalling: '卸载中',
  upgrading: '升级中',
};

const osIcons: Record<string, ReactNode> = {
  darwin: <AppleFilled />,
  windows: <WindowsFilled />,
  linux: <LinuxOutlined />,
};

/** Platform identity: vendor icon, readable OS name, and the arch it runs. */
function OSBadge({ os, architecture }: { os: string; architecture?: string }) {
  return (
    <span className="endpoint-os">
      <span className="endpoint-os-icon" aria-hidden>
        {osIcons[os] ?? <DesktopOutlined />}
      </span>
      <span>{osNames[os] ?? os}</span>
      {architecture ? (
        <span className="endpoint-arch">{architecture}</span>
      ) : null}
    </span>
  );
}

/** Filled dot + localised label; the dot carries the state colour. */
function StatusBadge({ status }: { status: string }) {
  return (
    <span className={`endpoint-status is-${status}`}>
      <i aria-hidden />
      {statusLabels[status] ?? status}
    </span>
  );
}

/** Version is evidence, not prose: monospace, with a v-prefix only when numeric. */
function AgentVersion({ version }: { version?: string }) {
  if (!version) return <Typography.Text type="secondary">—</Typography.Text>;
  return (
    <span className="endpoint-version">
      {/^\d/.test(version) ? `v${version}` : version}
    </span>
  );
}

const assetStatTypes = [
  'skill',
  'mcp_server',
  'plugin',
  'hook',
  'prompt',
  'model_endpoint',
  'agent',
];

function assetTypeLabel(type: string) {
  return kindNames[type] ?? type;
}

function assetRowKey(asset: EndpointAsset) {
  return `${asset.asset_id}:${asset.source_scope}:${asset.source_key}`;
}

function coverageReason(asset: EndpointAsset) {
  const metadata = asset.metadata ?? {};
  for (const key of ['reason', 'version_error', 'error']) {
    const value = metadata[key];
    if (typeof value === 'string' && value.trim()) return value;
  }
  if (asset.state && asset.state !== 'observed') {
    return asset.state === 'removed' ? '当前快照未再观测到该资产' : asset.state;
  }
  return '—';
}

function PermissionTag({ asset }: { asset: EndpointAsset }) {
  if (asset.state && asset.state !== 'observed') {
    return (
      <span className="inventory-signal is-gap">
        <i />
        已移除
      </span>
    );
  }
  const observed =
    !asset.permission_state || asset.permission_state === 'observed';
  return (
    <span className={`inventory-signal ${observed ? 'is-ok' : 'is-gap'}`}>
      <i />
      {permissionLabel(asset.permission_state)}
    </span>
  );
}

function assetCounts(assets: EndpointAsset[]) {
  const seen = new Set<string>();
  const totals = new Map<string, number>();
  for (const asset of assets) {
    const key = `${asset.asset_type}:${asset.asset_id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    totals.set(asset.asset_type, (totals.get(asset.asset_type) ?? 0) + 1);
  }
  return assetStatTypes.map((type) => ({
    type,
    label: assetTypeLabel(type),
    count: totals.get(type) ?? 0,
  }));
}

function groupsForHost(host?: CatalogEndpoint) {
  return groupAgents(host?.assets ?? [], host?.coverage ?? [], host?.products);
}

function versionText(asset: EndpointAsset) {
  return assetVersionLabel(asset);
}

function AssetTable({ assets }: { assets: EndpointAsset[] }) {
  const [kind, setKind] = useState<string>();
  const filtered = kind
    ? assets.filter((asset) => asset.asset_type === kind)
    : assets;
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space wrap>
        <Select
          aria-label="资产类型"
          placeholder="全部类型"
          allowClear
          value={kind}
          onChange={setKind}
          style={{ width: 160 }}
          options={[...new Set(assets.map((asset) => asset.asset_type))].map(
            (value) => ({ value, label: assetTypeLabel(value) }),
          )}
        />
        <Typography.Text type="secondary">
          {filtered.length} 条观测记录
        </Typography.Text>
      </Space>
      <Table<EndpointAsset>
        size="small"
        rowKey={assetRowKey}
        dataSource={filtered}
        pagination={{ pageSize: 10, showSizeChanger: true }}
        scroll={{ x: 1120 }}
        locale={{ emptyText: '该主机暂无可展示资产' }}
        columns={[
          {
            title: 'AI Agent 产品',
            width: 150,
            render: (_, asset) => <ProductTag product={productOf(asset)} />,
          },
          {
            title: '类型',
            dataIndex: 'asset_type',
            width: 100,
            render: (value) => <AssetTypeBadge type={String(value)} />,
          },
          {
            title: '名称',
            width: 240,
            render: (_, asset) => {
              const title = assetDisplayName(asset);
              const subtitle = assetSubtitle(asset);
              if (asset.asset_type === 'skill') {
                return <Link to={`/skills/${asset.asset_id}`}>{title}</Link>;
              }
              return (
                <span className="inventory-asset-name">
                  <span
                    style={{
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: 6,
                      flexWrap: 'wrap',
                    }}
                  >
                    <strong>{title}</strong>
                    {asset.asset_type === 'model_endpoint' && (
                      <AddressClassTag value={asset.address_class} />
                    )}
                  </span>
                  {subtitle && (
                    <span
                      className="inventory-mono inventory-asset-sub"
                      title={subtitle}
                    >
                      {subtitle}
                    </span>
                  )}
                </span>
              );
            },
          },
          {
            title: '版本',
            width: 120,
            render: (_, asset) => {
              const version = versionText(asset);
              return (
                <span className="inventory-mono" title={version.title}>
                  {version.text}
                </span>
              );
            },
          },
          {
            title: '来源',
            dataIndex: 'source_scope',
            width: 140,
            render: (value) => <span title={value}>{scopeLabel(value)}</span>,
          },
          {
            title: '路径',
            dataIndex: 'source_path',
            width: 220,
            ellipsis: true,
            render: (value) => (
              <span className="inventory-mono" title={value}>
                {value || '—'}
              </span>
            ),
          },
          {
            title: '权限',
            dataIndex: 'permission_state',
            width: 100,
            render: (_, asset) => <PermissionTag asset={asset} />,
          },
        ]}
      />
    </Space>
  );
}

function CoverageTable({ assets }: { assets: EndpointAsset[] }) {
  return (
    <Table<EndpointAsset>
      size="small"
      rowKey={assetRowKey}
      dataSource={assets}
      pagination={{ pageSize: 10, showSizeChanger: true }}
      scroll={{ x: 1240 }}
      locale={{ emptyText: '无覆盖缺口' }}
      columns={[
        {
          title: 'AI Agent 产品',
          width: 150,
          render: (_, asset) => <ProductTag product={productOf(asset)} />,
        },
        {
          title: '类型',
          dataIndex: 'asset_type',
          width: 100,
          render: (value) => <AssetTypeBadge type={String(value)} />,
        },
        { title: '名称', dataIndex: 'name', width: 200, ellipsis: true },
        {
          title: '权限状态',
          width: 110,
          render: (_, asset) => <PermissionTag asset={asset} />,
        },
        {
          title: '来源',
          dataIndex: 'source_scope',
          width: 140,
          render: (value) => <span title={value}>{scopeLabel(value)}</span>,
        },
        {
          title: '路径',
          dataIndex: 'source_path',
          width: 200,
          ellipsis: true,
          render: (value) => (
            <span className="inventory-mono" title={value}>
              {value || '—'}
            </span>
          ),
        },
        {
          title: '原因',
          width: 220,
          render: (_, asset) => coverageReason(asset),
        },
      ]}
    />
  );
}

function ProbeTable({
  probes,
  kind,
}: {
  probes: ProbeEvent[];
  kind: 'process' | 'socket';
}) {
  const [query, setQuery] = useState('');
  const evidence = probes.filter((p) => p.normalized_fields?.kind === kind);
  const rows = evidence.filter((p) =>
    JSON.stringify(p.normalized_fields)
      .toLowerCase()
      .includes(query.toLowerCase()),
  );
  const field = (p: ProbeEvent, key: string) =>
    String(p.normalized_fields?.[key] ?? '—');
  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      <Input
        aria-label={kind === 'process' ? '搜索进程' : '搜索网络连接'}
        allowClear
        placeholder={
          kind === 'process'
            ? '搜索 PID、进程名、可执行路径'
            : '搜索 PID、协议、本地或远程地址'
        }
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />
      <Table<ProbeEvent>
        size="small"
        rowKey="event_id"
        dataSource={rows}
        pagination={{ pageSize: 10 }}
        scroll={{ x: 760 }}
        columns={[
          { title: 'PID', render: (_, p) => field(p, 'pid') },
          ...(kind === 'process'
            ? [
                {
                  title: '进程名',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'name'),
                },
                {
                  title: '可执行路径',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'executable'),
                },
              ]
            : [
                {
                  title: '协议',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'protocol'),
                },
                {
                  title: '本地地址',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'local_addr'),
                },
                {
                  title: '远程地址',
                  render: (_: unknown, p: ProbeEvent) =>
                    field(p, 'remote_addr'),
                },
                {
                  title: '状态',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'state'),
                },
              ]),
          { title: '观测时间', dataIndex: 'observed_at' },
        ]}
      />
    </Space>
  );
}

function OtherProbeTable({ probes }: { probes: ProbeEvent[] }) {
  return (
    <Table<ProbeEvent>
      size="small"
      rowKey="event_id"
      dataSource={probes.filter(
        (p) =>
          !['process', 'socket'].includes(String(p.normalized_fields?.kind)),
      )}
      columns={[
        { title: '时间', dataIndex: 'observed_at' },
        { title: '事件', dataIndex: 'native_event_name' },
        {
          title: '详情',
          render: (_, p) => (
            <Typography.Text style={{ overflowWrap: 'anywhere' }}>
              {JSON.stringify(p.normalized_fields)}
            </Typography.Text>
          ),
        },
      ]}
    />
  );
}

function ProbeEvidence({ probes }: { probes: ProbeEvent[] }) {
  return (
    <Tabs
      size="small"
      items={[
        {
          key: 'process',
          label: `进程 · ${probes.filter((p) => p.normalized_fields?.kind === 'process').length}`,
          children: <ProbeTable probes={probes} kind="process" />,
        },
        {
          key: 'network',
          label: `网络 · ${probes.filter((p) => p.normalized_fields?.kind === 'socket').length}`,
          children: <ProbeTable probes={probes} kind="socket" />,
        },
        {
          key: 'other',
          label: '其他探针证据',
          children: <OtherProbeTable probes={probes} />,
        },
      ]}
    />
  );
}

function EndpointDrawerContent({
  inventory,
}: {
  inventory: EndpointInventory;
}) {
  const access = useAccess();
  const showRisk = Boolean(access.canFindings || access.canRuntime);
  const coverage = inventory.coverage ?? [];
  const groups = groupAgents(inventory.assets, coverage, inventory.products);
  const products = productGroups(groups);
  const unattributed = unattributedGroup(groups);
  return (
    <Space orientation="vertical" size="large" style={{ width: '100%' }}>
      <Descriptions
        column={2}
        size="small"
        items={[
          {
            key: 'host',
            label: '主机名',
            children: inventory.endpoint.hostname,
          },
          {
            key: 'os',
            label: 'OS / 架构',
            children: (
              <OSBadge
                os={inventory.endpoint.os}
                architecture={inventory.endpoint.architecture}
              />
            ),
          },
          {
            key: 'status',
            label: '状态',
            children: <StatusBadge status={inventory.endpoint.status} />,
          },
          {
            key: 'version',
            label: 'Agent 版本',
            children: (
              <AgentVersion version={inventory.endpoint.agent_version} />
            ),
          },
          {
            key: 'installation',
            label: '安装 ID',
            children: inventory.endpoint.installation_id || '-',
          },
          {
            key: 'policy',
            label: '策略版本',
            children: inventory.endpoint.policy_version || '-',
          },
          {
            key: 'heartbeat',
            label: '最后心跳',
            children: inventory.endpoint.last_heartbeat_at ?? '-',
          },
          {
            key: 'spool',
            label: '待发送队列（Spool）',
            children: inventory.endpoint.spool_depth,
          },
          {
            key: 'caps',
            label: '能力项',
            children: inventory.endpoint.capabilities.length,
          },
          {
            key: 'asset-stats',
            label: '该主机资产',
            children: (
              <Space size={16} wrap>
                {assetCounts(inventory.assets).map((stat) => (
                  <span key={stat.type}>
                    <Typography.Text strong>{stat.count}</Typography.Text>{' '}
                    <Typography.Text type="secondary">
                      {stat.label}
                    </Typography.Text>
                  </span>
                ))}
              </Space>
            ),
          },
        ]}
      />
      <div>
        <Space wrap>
          <Typography.Title level={5} style={{ margin: 0 }}>
            AI Agent 产品
          </Typography.Title>
          <Typography.Text type="secondary">{countingNote}</Typography.Text>
        </Space>
        {products.length > 0 ? (
          <div className="inventory-agent-grid" style={{ marginTop: 12 }}>
            {products.map((group) => (
              <AgentGroupCard key={group.id} group={group} />
            ))}
          </div>
        ) : (
          <Typography.Text type="secondary">
            未发现已安装的 AI Agent
          </Typography.Text>
        )}
        {unattributed && componentCount(unattributed.assets) > 0 && (
          <div className="inventory-unattributed">
            <Typography.Title level={5}>{UNATTRIBUTED_LABEL}</Typography.Title>
            <Typography.Text type="secondary">
              这些组件未上报 agent_product，无法归属到任何 AI Agent
              产品，不计入产品统计。
            </Typography.Text>
            <div
              className="inventory-agent-grid inventory-unattributed-grid"
              style={{ marginTop: 8 }}
            >
              <AgentGroupCard group={unattributed} />
            </div>
          </div>
        )}
      </div>
      <Tabs
        items={[
          ...(showRisk
            ? [
                {
                  key: 'risk',
                  label: '风险',
                  children: (
                    <RiskPanel
                      endpointId={inventory.endpoint.id}
                      assets={inventory.assets}
                    />
                  ),
                },
              ]
            : []),
          {
            key: 'assets',
            label: `资产 (${inventory.assets.length})`,
            children: <AssetTable assets={inventory.assets} />,
          },
          {
            key: 'coverage',
            label: `发现覆盖 (${coverage.length})`,
            children: <CoverageTable assets={coverage} />,
          },
          {
            key: 'evidence',
            label: '进程/网络证据',
            children: <ProbeEvidence probes={inventory.probes} />,
          },
        ]}
      />
    </Space>
  );
}

export default function EndpointsPage() {
  const actionRef = useRef<ActionType>(undefined);
  const { message } = App.useApp();
  const catalog = useRef<Promise<CatalogEndpoint[]> | null>(null);
  const inventoryRequest = useRef(0);
  const [hosts, setHosts] = useState<CatalogEndpoint[]>([]);
  const [query, setQuery] = useState('');
  const [os, setOS] = useState<string>();
  const [status, setStatus] = useState<string>();
  const [product, setProduct] = useState<string>();
  const [inventoryOpen, setInventoryOpen] = useState(false);
  const [installOpen, setInstallOpen] = useState(false);
  const [inventory, setInventory] = useState<EndpointInventory | null>(null);
  const [inventoryLoading, setInventoryLoading] = useState(false);
  const [searchParams, setSearchParams] = useSearchParams();
  const openedFromQuery = useRef(false);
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

  const openInventory = async (id: string) => {
    const request = ++inventoryRequest.current;
    setInventory(null);
    setInventoryOpen(true);
    setInventoryLoading(true);
    try {
      const result = await getEndpointInventory(id);
      if (request === inventoryRequest.current) setInventory(result);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '加载端点详情失败');
    } finally {
      if (request === inventoryRequest.current) setInventoryLoading(false);
    }
  };

  // Skill / 终端风险页通过 ?endpoint= 深链到该终端；打开后清理参数，避免刷新重复弹出。
  useEffect(() => {
    if (openedFromQuery.current) return;
    const id = searchParams.get('endpoint');
    if (!id) return;
    openedFromQuery.current = true;
    void openInventory(id);
    setSearchParams({}, { replace: true });
  }, [searchParams, setSearchParams]);

  const columns: ProColumns<Endpoint>[] = [
    {
      title: '终端电脑',
      dataIndex: 'hostname',
      width: 150,
      render: (_, r) => (
        <Button
          type="link"
          onClick={(e) => {
            e.stopPropagation();
            void openInventory(r.id);
          }}
        >
          {r.hostname}
        </Button>
      ),
    },
    {
      title: '采集覆盖',
      width: 130,
      render: (_, r) => {
        const host = hosts.find((h) => h.endpoint.id === r.id);
        const state = endpointCoverageState(host?.scopes);
        if (state === 'unknown')
          return <Typography.Text type="secondary">未上报</Typography.Text>;
        if (state === 'partial') {
          const overview = endpointCoverageOverview(host?.scopes);
          return (
            <Tooltip
              title={`${overview.incomplete}/${overview.total} 个范围未完成：${overview.firstReason}`}
            >
              <Typography.Text type="warning">部分</Typography.Text>
            </Tooltip>
          );
        }
        return <Typography.Text>完整</Typography.Text>;
      },
    },
    {
      title: 'AI Agent',
      width: 320,
      render: (_, r) => {
        const products = productGroups(
          groupsForHost(hosts.find((h) => h.endpoint.id === r.id)),
        );
        return products.length ? (
          <Space size={[4, 4]} wrap>
            {products.map((group) => (
              <ProductTag key={group.id} product={group.id} />
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        );
      },
    },
    {
      title: '资产总览',
      width: 190,
      render: (_, r) => (
        <AssetCounts
          assets={hosts.find((h) => h.endpoint.id === r.id)?.assets ?? []}
        />
      ),
    },
    {
      title: (
        <Tooltip title="汇总该终端上已观测资产的风险证据，取最高等级并分来源计数；不代表终端本身被执行了检测。">
          <span>风险</span>
        </Tooltip>
      ),
      width: 240,
      search: false,
      render: (_, r) => {
        const host = hosts.find((h) => h.endpoint.id === r.id);
        const summaries = host ? assetRisksOf(riskIndex, host.assets) : [];
        return (
          <AssetRiskBadge
            aggregate={
              summaries.length ? aggregateAssetRisks(summaries) : undefined
            }
            loading={riskLoading}
            error={riskError}
            applicable={Boolean(
              host?.assets.some((asset) =>
                assetHasRiskSource(asset.asset_type),
              ),
            )}
          />
        );
      },
    },
    {
      title: '模型端点',
      width: 220,
      search: false,
      render: (_, r) => {
        const status = modelAddressStatus(
          hosts.find((h) => h.endpoint.id === r.id)?.assets ?? [],
        );
        if (!status.total) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        return (
          <Space size={[4, 4]} wrap>
            <span className="endpoint-model-total">{status.total} 个</span>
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
                需关注
              </span>
            )}
          </Space>
        );
      },
    },
    {
      title: '系统',
      dataIndex: 'os',
      width: 150,
      render: (_, r) => <OSBadge os={r.os} architecture={r.architecture} />,
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 96,
      render: (_, r) => <StatusBadge status={r.status} />,
    },
    {
      title: 'Agent 版本',
      dataIndex: 'agent_version',
      width: 108,
      search: false,
      render: (_, r) => <AgentVersion version={r.agent_version} />,
    },
    {
      title: '最后心跳',
      dataIndex: 'last_heartbeat_at',
      valueType: 'dateTime',
      width: 168,
      search: false,
    },
    {
      title: (
        <Tooltip title="端点本地尚未成功上报的事件队列长度；持续增长可能表示与 Backend 连接异常。">
          <span>待发送队列</span>
        </Tooltip>
      ),
      dataIndex: 'spool_depth',
      width: 76,
      search: false,
    },
    {
      title: '操作',
      valueType: 'option',
      width: 200,
      render: (_, r) => [
        <a
          key="scan"
          onClick={async (e) => {
            e.stopPropagation();
            await createScanJob(r.id);
            message.success('扫描命令已下发，资产刷新后可见');
            catalog.current = null;
            // Discovery runs asynchronously on the endpoint; refresh once it
            // has had time to finish and upload a new snapshot.
            setTimeout(() => actionRef.current?.reload(), 5000);
          }}
        >
          立即扫描
        </a>,
        <ModalForm
          key="upgrade"
          title="升级端点"
          trigger={<a onClick={(e) => e.stopPropagation()}>升级</a>}
          onFinish={async (values) => {
            await createUpgradeJob(
              r.id,
              (values as { release_version: string }).release_version,
            );
            message.success('升级任务已下发（pending）');
            catalog.current = null;
            actionRef.current?.reload();
            return true;
          }}
        >
          <ProFormText
            name="release_version"
            label="目标版本"
            rules={[{ required: true }]}
          />
        </ModalForm>,
        <a
          key="uninstall"
          onClick={async (e) => {
            e.stopPropagation();
            await createUninstallJob(r.id, '管理员下发卸载');
            message.success('卸载任务已下发（pending）');
            catalog.current = null;
            actionRef.current?.reload();
          }}
        >
          卸载
        </a>,
        <a
          key="revoke"
          style={{ color: '#c0392b' }}
          onClick={async (e) => {
            e.stopPropagation();
            await revokeEndpoint(r.id, '管理员撤销');
            message.success('已撤销设备令牌');
            catalog.current = null;
            actionRef.current?.reload();
          }}
        >
          撤销
        </a>,
      ],
    },
  ];

  const hostProductIds = [
    ...new Set(
      hosts.flatMap((host) =>
        productGroups(groupsForHost(host)).map((g) => g.id),
      ),
    ),
  ];
  const hostUnattributed = hosts.flatMap(
    (host) => unattributedGroup(groupsForHost(host))?.assets ?? [],
  );
  const onlineHosts = hosts.filter(
    (host) => host.endpoint.status === 'online',
  ).length;
  const problemHosts = hosts.filter((host) =>
    isProblemEndpointStatus(host.endpoint.status),
  ).length;

  return (
    <>
      <PageHeading
        icon={<DesktopOutlined />}
        title="终端资产"
        subtitle="从电脑终端追踪 AI Agent、扩展组件与运行证据"
      />
      <InventoryStats
        endpoints={hosts.length}
        agents={hostProductIds.length}
        assets={hosts.flatMap((h) => h.assets)}
        unattributed={componentCount(hostUnattributed)}
        online={onlineHosts}
        problem={problemHosts}
      />
      <Space wrap className="inventory-filters">
        <Input
          aria-label="搜索终端及资产"
          placeholder="搜索电脑、Agent、组件或路径"
          allowClear
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ width: 300 }}
        />
        <Select
          aria-label="操作系统"
          placeholder="全部系统"
          allowClear
          value={os}
          onChange={setOS}
          options={Object.entries(osNames).map(([value, label]) => ({
            value,
            label,
          }))}
          style={{ width: 140 }}
        />
        <Select
          aria-label="终端状态"
          placeholder="全部状态"
          allowClear
          value={status}
          onChange={setStatus}
          options={Object.keys(statusColor).map((value) => ({
            value,
            label: statusLabels[value] ?? value,
          }))}
          style={{ width: 140 }}
        />
        <Select
          aria-label="筛选 AI Agent"
          placeholder="全部 AI Agent"
          allowClear
          value={product}
          onChange={setProduct}
          options={hostProductIds.map((value) => ({
            value,
            label: productName(value),
          }))}
          style={{ width: 180 }}
        />
      </Space>
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title="风险摘要加载失败"
          description={`${riskError}。风险列显示“风险未加载”，不代表终端无风险。`}
          action={
            <Button size="small" onClick={reloadRisks}>
              重试
            </Button>
          }
        />
      )}
      <ProTable<Endpoint>
        headerTitle="端点"
        actionRef={actionRef}
        rowKey="id"
        search={false}
        pagination={{ pageSize: 10, showSizeChanger: true }}
        scroll={{ x: 2090 }}
        params={{ query, os, status, product }}
        columns={columns}
        onRow={(record) => ({
          onClick: () => {
            void openInventory(record.id);
          },
          style: { cursor: 'pointer' },
        })}
        request={async (params) => {
          if (!catalog.current) {
            catalog.current = loadCatalog().catch((error) => {
              catalog.current = null;
              throw error;
            });
          }
          const data = await catalog.current;
          setHosts(data);
          const filtered = data.filter(
            (h) =>
              (!params.os || h.endpoint.os === params.os) &&
              (!params.status || h.endpoint.status === params.status) &&
              (!params.product ||
                productGroups(groupsForHost(h)).some(
                  (g) => g.id === params.product,
                )) &&
              (h.endpoint.hostname
                .toLowerCase()
                .includes((params.query ?? '').toLowerCase()) ||
                matchesAssets(h.assets, params.query ?? '', h.coverage)),
          );
          return {
            data: filtered
              .slice(
                ((params.current ?? 1) - 1) * (params.pageSize ?? 10),
                (params.current ?? 1) * (params.pageSize ?? 10),
              )
              .map((h) => h.endpoint),
            success: true,
            total: filtered.length,
          };
        }}
        toolBarRender={() => [
          <Button
            key="refresh"
            onClick={() => {
              catalog.current = null;
              actionRef.current?.reload();
            }}
          >
            刷新资产
          </Button>,
          <Button
            key="install"
            type="primary"
            onClick={() => setInstallOpen(true)}
          >
            注册并安装 Agent
          </Button>,
        ]}
      />
      <InstallAgentDrawer
        open={installOpen}
        onClose={() => setInstallOpen(false)}
      />
      <Drawer
        open={inventoryOpen}
        onClose={() => {
          ++inventoryRequest.current;
          setInventoryOpen(false);
        }}
        title={inventory?.endpoint.hostname ?? '端点详情'}
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
        loading={inventoryLoading}
      >
        {inventory ? (
          <EndpointDrawerContent
            key={inventory.endpoint.id}
            inventory={inventory}
          />
        ) : null}
      </Drawer>
    </>
  );
}
