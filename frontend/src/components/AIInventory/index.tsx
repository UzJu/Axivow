import {
  ApiOutlined,
  AppstoreOutlined,
  CloudServerOutlined,
  DeploymentUnitOutlined,
  DisconnectOutlined,
  FileTextOutlined,
  FolderOutlined,
  LinkOutlined,
  QuestionCircleOutlined,
  RobotOutlined,
  SearchOutlined,
  SwapOutlined,
  WifiOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Avatar,
  Card,
  Input,
  Select,
  Space,
  Statistic,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import { type ReactNode, useState } from 'react';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import type {
  EndpointAsset,
  EndpointInventory,
  ProbeEvent,
} from '@/pages/endpoints/service';
import {
  addressClassLabel,
  addressClassTone,
  type ModelAddressStatus,
  modelAddressClassRows,
  modelAddressStatus,
} from './address-class';
import { DiscoveryScopeTable } from './discovery-scopes';
import { agentIcons } from './icons';
import type { AgentGroup, CompositionSegment } from './model';
import {
  assetDisplayName,
  assetSubtitle,
  assetVersionLabel,
  composition,
  compositionFromCounts,
  counts,
  endpointProvider,
  groupAgents,
  groupComponentCount,
  groupCoverageCount,
  groupInstallationSurfaces,
  groupInstallState,
  groupVersionError,
  kindNames,
  metadataLabel,
  permissionLabel,
  productGroups,
  productLabel,
  productName,
  productOf,
  scopeLabel,
  typeColors,
  UNATTRIBUTED_LABEL,
  unattributedGroup,
} from './model';
import { EndpointProductVersions } from './product-versions';
import { SkillPreviewDrawer } from './skill-preview';

export { AssetVersionPanel } from './asset-version';
export { DiscoveryScopeTable } from './discovery-scopes';

import './style.less';

function productClass(product?: string) {
  return product
    ? `is-${product.replace(/[^a-z0-9-]/gi, '-')}`
    : 'is-unattributed';
}

/** Address class chip for model endpoints; renders nothing for other assets. */
export function AddressClassTag({
  value,
  title,
}: {
  value?: string;
  title?: string;
}) {
  if (!value) return null;
  return (
    <Tag
      color={addressClassTone({ address_class: value })}
      title={title}
      style={{ marginInlineEnd: 0 }}
    >
      {addressClassLabel(value)}
    </Tag>
  );
}

export function AgentIdentity({
  product,
  label,
}: {
  product: string;
  label?: string;
}) {
  const icon = agentIcons[product];
  return (
    <span
      className="inventory-identity"
      title={icon?.license?.attribution ?? undefined}
    >
      <Avatar
        key={icon?.url ?? product}
        shape="square"
        alt={label ?? productName(product)}
        style={{
          background: 'var(--ant-color-white, #fff)',
          color: 'var(--ant-color-text, #141414)',
        }}
        size={32}
        src={icon?.url}
        icon={<RobotOutlined />}
      />
      <Typography.Text strong>{label ?? productName(product)}</Typography.Text>
    </span>
  );
}

export function ProductTag({ product }: { product?: string }) {
  const icon = product ? agentIcons[product] : undefined;
  return (
    <span className={`inventory-product-tag ${productClass(product)}`}>
      {icon ? (
        <Avatar
          size={14}
          shape="square"
          src={icon.url}
          alt=""
          style={{ background: '#fff', borderRadius: 3, flex: 'none' }}
        />
      ) : (
        <RobotOutlined className="inventory-product-icon" />
      )}
      <span className="inventory-product-label">{productLabel(product)}</span>
    </span>
  );
}

const typeMeta: Record<
  string,
  { label: string; color: string; bg: string; icon: ReactNode }
> = {
  agent: {
    label: 'AI Agent',
    color: '#4b5560',
    bg: '#f1f3f5',
    icon: <RobotOutlined />,
  },
  skill: {
    label: 'Skill',
    color: '#a94f2c',
    bg: '#fbeee8',
    icon: <FileTextOutlined />,
  },
  mcp_server: {
    label: 'MCP',
    color: '#27635e',
    bg: '#e9f4f2',
    icon: <ApiOutlined />,
  },
  plugin: {
    label: '插件',
    color: '#5b4bc4',
    bg: '#efedfb',
    icon: <AppstoreOutlined />,
  },
  prompt: {
    label: '指令',
    color: '#7a5e30',
    bg: '#f7f1e5',
    icon: <FileTextOutlined />,
  },
  model_endpoint: {
    label: '模型端点',
    color: '#2a47b8',
    bg: '#ecf0fc',
    icon: <CloudServerOutlined />,
  },
  hook: {
    label: 'Hook',
    color: '#933a60',
    bg: '#f8eaf0',
    icon: <LinkOutlined />,
  },
  workspace: {
    label: '工作区',
    color: '#4b5560',
    bg: '#f1f3f5',
    icon: <FolderOutlined />,
  },
};

/** Icon + tinted pill for an asset type; colors match the composition bar. */
export function AssetTypeBadge({ type }: { type: string }) {
  const meta = typeMeta[type] ?? {
    label: kindNames[type] ?? type,
    color: '#4b5560',
    bg: '#f1f3f5',
    icon: <FolderOutlined />,
  };
  return (
    <span
      className="inventory-type-badge"
      style={{ color: meta.color, background: meta.bg }}
    >
      <span className="inventory-type-icon">{meta.icon}</span>
      {meta.label}
    </span>
  );
}

export function AssetCounts({ assets }: { assets: EndpointAsset[] }) {
  const n = counts(assets);
  return (
    <Space size={12} wrap className="inventory-inline-counts">
      <span>
        <i style={{ background: typeColors.skill }} />
        <b>{n.skill}</b> Skill
      </span>
      <span>
        <i style={{ background: typeColors.mcp_server }} />
        <b>{n.mcp}</b> MCP
      </span>
      <span>
        <i style={{ background: typeColors.plugin }} />
        <b>{n.plugin}</b> 插件
      </span>
    </Space>
  );
}

/** Stacked component mix. This is the page's signature: it encodes what a product is made of. */
export function CompositionBar({
  assets = [],
  segments: segmentsProp,
  legend = false,
}: {
  assets?: EndpointAsset[];
  /** Precomputed segments (e.g. from server counts); skips asset scanning. */
  segments?: CompositionSegment[];
  legend?: boolean;
}) {
  const segments = segmentsProp ?? composition(assets);
  const total = segments.reduce((sum, segment) => sum + segment.count, 0);
  const summary = segments
    .map((segment) => `${segment.label} ${segment.count}`)
    .join('，');
  return (
    <span className="inventory-composition">
      <span
        className="inventory-composition-track"
        role="img"
        aria-label={total ? `组件构成：${summary}` : '尚无组件上报'}
      >
        {total === 0 ? (
          <span className="inventory-composition-empty" />
        ) : (
          segments.map((segment) => (
            <span
              key={segment.type}
              className="inventory-composition-seg"
              style={{ flexGrow: segment.count, background: segment.color }}
              title={`${segment.label} · ${segment.count}`}
            />
          ))
        )}
      </span>
      {legend && total > 0 && (
        <span className="inventory-composition-legend">
          {segments.map((segment) => (
            <span key={segment.type}>
              <i style={{ background: segment.color }} />
              {segment.label}
              <b>{segment.count}</b>
            </span>
          ))}
        </span>
      )}
    </span>
  );
}

export function CoveragePill({ count }: { count: number }) {
  return count > 0 ? (
    <span className="inventory-signal is-gap">
      <i />
      {count} 个覆盖缺口
    </span>
  ) : (
    <span
      className="inventory-signal is-neutral"
      title="没有上报覆盖缺口；不代表该范围的资产已确认完整"
    >
      <i />
      无缺口上报
    </span>
  );
}

/** Shared product plate used by the AI inventory and endpoint detail drawers. */
export function AgentGroupCard({
  group,
  selected,
  onSelect,
}: {
  group: AgentGroup;
  selected?: boolean;
  onSelect?: () => void;
}) {
  const isProduct = group.kind === 'product';
  const className = `inventory-plate ${selected ? 'is-selected' : ''} ${productClass(
    isProduct ? group.id : undefined,
  )}`;
  const surfaces = groupInstallationSurfaces(group);
  const installState = groupInstallState(group);
  const versionText =
    installState === 'config-only'
      ? '—'
      : group.versions.length
        ? `v${group.versions.join(' / v')}`
        : '版本未知';
  const versionError = groupVersionError(group);
  const versionHint =
    installState === 'config-only'
      ? '未检测到安装，无法获取产品版本'
      : installState === 'install-unreadable'
        ? '安装证据不可读，无法确认产品版本'
        : versionError ||
          (installState === 'version-unknown'
            ? '已检测到安装，但未上报产品版本'
            : undefined);
  const modelStatus = modelAddressStatus(group.assets);
  const surfaceText = surfaces.length
    ? `${group.installations.length} 个安装位置 · ${surfaces
        .map((surface) => `${surface.label} ${surface.count}`)
        .join(' · ')}`
    : installState === 'install-unreadable'
      ? '安装证据不可读'
      : '未检测到安装 · 仅有接入/配置文件';
  const body = (
    <>
      <span className="inventory-plate-rail" aria-hidden />
      <span className="inventory-plate-head">
        <AgentIdentity
          product={group.id}
          label={isProduct ? undefined : UNATTRIBUTED_LABEL}
        />
        {isProduct && (
          <span
            className="inventory-plate-version"
            title={versionHint ? `版本：${versionHint}` : undefined}
          >
            {group.versions.length ? `安装 ${versionText}` : versionText}
          </span>
        )}
      </span>
      <span className="inventory-plate-meta">
        {isProduct ? surfaceText : '未上报 agent_product'}
      </span>
      <CompositionBar assets={group.assets} />
      {modelStatus.total > 0 && (
        <span className="inventory-plate-meta">
          模型端点 {modelStatus.total}
          {modelStatus.relay > 0 && (
            <>
              {' · '}
              <span className="inventory-signal is-gap">
                <i />
                第三方中转 {modelStatus.relay}
              </span>
            </>
          )}
        </span>
      )}
      <span className="inventory-plate-foot">
        <span className="inventory-plate-count">
          <b>{groupComponentCount(group)}</b> 个组件
        </span>
        <CoveragePill count={groupCoverageCount(group)} />
      </span>
      {onSelect && (
        <span className="inventory-plate-action">
          {selected ? '当前查看' : '查看组件'}
          <span aria-hidden>→</span>
        </span>
      )}
    </>
  );
  if (!onSelect)
    return (
      <div className={className} data-product={group.id}>
        {body}
      </div>
    );
  return (
    <button
      type="button"
      className={className}
      data-product={group.id}
      aria-pressed={selected}
      onClick={onSelect}
    >
      {body}
    </button>
  );
}

export function StatTile({
  icon,
  color,
  label,
  value,
  unit,
  extra,
  foot,
}: {
  icon: ReactNode;
  color: string;
  label: string;
  value: number | string;
  unit?: string;
  extra?: ReactNode;
  foot?: ReactNode;
}) {
  return (
    <Card
      className="inventory-stat-card"
      variant="outlined"
      styles={{ body: { padding: 18 } }}
    >
      <div className="inventory-stat-head">
        <span
          className="inventory-stat-icon"
          style={{ color, background: `${color}14` }}
        >
          {icon}
        </span>
        <span className="inventory-stat-label">{label}</span>
        {extra}
      </div>
      <div className="inventory-stat-value">
        <Statistic
          value={value}
          styles={{
            content: { fontSize: 30, fontWeight: 600, lineHeight: 1.1 },
          }}
        />
        {unit ? <span className="inventory-stat-unit">{unit}</span> : null}
      </div>
      {foot ? <div className="inventory-stat-foot">{foot}</div> : null}
    </Card>
  );
}

export function InventoryStats({
  endpoints,
  agents,
  assets = [],
  unattributed,
  online,
  problem,
  components,
  modelStatus: modelStatusProp,
}: {
  endpoints: number;
  agents: number;
  assets?: EndpointAsset[];
  unattributed?: number;
  online?: number;
  problem?: number;
  /** Server-computed component counts; preferred over scanning `assets`. */
  components?: Record<string, number> | Map<string, number>;
  /** Server-computed model summary; preferred over scanning `assets`. */
  modelStatus?: ModelAddressStatus;
}) {
  const { token } = theme.useToken();
  const segments = components
    ? compositionFromCounts(components)
    : composition(assets);
  const total = segments.reduce((sum, segment) => sum + segment.count, 0);
  const modelStatus = modelStatusProp ?? modelAddressStatus(assets);
  const modelClasses = modelAddressClassRows(modelStatus);
  const unattributedCount = unattributed ?? 0;
  const modelClassColor: Record<string, string> = {
    official: token.colorSuccess,
    aggregator: token.colorWarning,
    self_hosted: token.colorTextTertiary,
    relay: token.colorError,
    mixed: token.colorWarning,
    unknown: token.colorTextQuaternary,
  };
  return (
    <div className="inventory-summary">
      <StatTile
        icon={<CloudServerOutlined />}
        color={token.colorPrimary}
        label="终端"
        value={endpoints}
        unit="台"
        foot={
          typeof online === 'number' ? (
            <>
              <span className="inventory-foot-item">
                <WifiOutlined style={{ color: token.colorSuccess }} />
                在线 <b>{online}</b> / {endpoints}
              </span>
              <span className="inventory-foot-item">
                <DisconnectOutlined style={{ color: token.colorError }} />
                异常 <b>{problem ?? 0}</b>
              </span>
            </>
          ) : undefined
        }
      />
      <StatTile
        icon={<AppstoreOutlined />}
        color="#3155d9"
        label="AI 产品"
        value={agents}
        unit="个"
        foot={
          unattributedCount > 0 ? (
            <span className="inventory-foot-item">
              <QuestionCircleOutlined />
              未归属组件 <b>{unattributedCount}</b>
            </span>
          ) : (
            <span className="inventory-foot-muted">全部资产已归属</span>
          )
        }
      />
      <StatTile
        icon={<DeploymentUnitOutlined />}
        color="#722ed1"
        label="组件"
        value={total}
        unit="项"
        extra={
          <Tooltip title="按 asset_id 去重；同一组件在多台终端只计一次。">
            <span className="inventory-help" role="img" aria-label="计数口径">
              ?
            </span>
          </Tooltip>
        }
        foot={
          segments.length ? (
            segments.map((segment) => (
              <span key={segment.type} className="inventory-mix-item">
                <i style={{ background: segment.color }} />
                {segment.label}
                <b>{segment.count}</b>
              </span>
            ))
          ) : (
            <span className="inventory-foot-muted">尚无组件上报</span>
          )
        }
      />
      {modelStatus.total > 0 && (
        <StatTile
          icon={<ApiOutlined />}
          color="#13a8a8"
          label="模型端点"
          value={modelStatus.total}
          unit="个"
          foot={modelClasses.map((row) => (
            <span key={row.class} className="inventory-mix-item">
              <i
                style={{
                  background:
                    modelClassColor[row.class] ?? token.colorTextQuaternary,
                }}
              />
              {row.label}
              <b>{row.count}</b>
            </span>
          ))}
        />
      )}
      {modelStatus.relay > 0 && (
        <StatTile
          icon={<SwapOutlined />}
          color={token.colorError}
          label="第三方中转"
          value={modelStatus.relay}
          unit="个"
          foot={
            <span className="inventory-foot-item inventory-foot-warn">
              存在第三方中转模型，建议核查
            </span>
          }
        />
      )}
    </div>
  );
}

function coverageReason(asset: EndpointAsset) {
  const metadata = asset.metadata ?? {};
  for (const key of ['reason', 'version_error', 'error']) {
    const value = metadata[key];
    if (typeof value === 'string' && value.trim()) return value;
  }
  if (asset.state && asset.state !== 'observed')
    return asset.state === 'removed' ? '当前快照未再观测到该资产' : asset.state;
  return '—';
}

/** Coverage gaps. Kept separate from identified assets so gaps never inflate counts. */
export function CoverageTable({ assets }: { assets: EndpointAsset[] }) {
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300).trim().toLowerCase();
  const rows = search
    ? assets.filter((asset) =>
        [
          productLabel(productOf(asset)),
          asset.asset_type,
          asset.name,
          asset.source_scope,
          asset.source_path,
          coverageReason(asset),
          permissionLabel(asset.permission_state),
        ]
          .join(' ')
          .toLowerCase()
          .includes(search),
      )
    : assets;
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space wrap>
        <Input
          aria-label="搜索覆盖缺口"
          prefix={<SearchOutlined />}
          placeholder="搜索名称、路径或原因"
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 260 }}
        />
        <Typography.Text type="secondary">
          {rows.length} / {assets.length} 条
        </Typography.Text>
      </Space>
      <Table<EndpointAsset>
        size="small"
        rowKey={(a) => `${a.asset_id}:${a.source_scope}:${a.source_key}`}
        dataSource={rows}
        pagination={{ pageSize: 10, showSizeChanger: true }}
        scroll={{ x: 1180 }}
        locale={{ emptyText: '无覆盖缺口' }}
      columns={[
        {
          title: 'AI 产品',
          width: 176,
          render: (_, a) => <ProductTag product={productOf(a)} />,
        },
        {
          title: '类型',
          dataIndex: 'asset_type',
          width: 110,
          render: (value) => <AssetTypeBadge type={value} />,
        },
        {
          title: '名称',
          dataIndex: 'name',
          width: 200,
          ellipsis: true,
          render: (_, a) => <AssetName asset={a} />,
        },
        {
          title: '状态',
          width: 110,
          render: (_, a) => (
            <span className="inventory-signal is-gap">
              <i />
              {permissionLabel(a.permission_state)}
            </span>
          ),
        },
        {
          title: '来源',
          dataIndex: 'source_scope',
          width: 120,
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
          width: 240,
          ellipsis: true,
          render: (_, a) => {
            const reason = coverageReason(a);
            return (
              <span className="inventory-ellipsis" title={reason}>
                {reason}
              </span>
            );
          },
        },
      ]}
      />
    </Space>
  );
}

function adapterVersionOf(asset: EndpointAsset) {
  const value = asset.adapter_version ?? asset.metadata?.adapter_version;
  return typeof value === 'string' ? value : '';
}

function metaText(asset: EndpointAsset, key: string) {
  const value = asset.metadata?.[key];
  return typeof value === 'string' ? value.trim() : '';
}

/**
 * Evidence panel: the same facts a reviewer needs, laid out as a spec sheet.
 * Raw JSON is never the primary surface; every metadata key gets a label.
 */
function Evidence({ asset }: { asset: EndpointAsset }) {
  const meta = asset.metadata ?? {};
  const rows: { label: string; value: ReactNode }[] = [];
  const shown = new Set<string>();
  const add = (label: string, value: ReactNode, keys: string[] = []) => {
    rows.push({ label, value });
    for (const key of keys) shown.add(key);
  };

  if (asset.asset_type === 'model_endpoint') {
    const provider = endpointProvider(asset);
    if (provider)
      add('提供方', <span className="inventory-provider">{provider}</span>, [
        'name',
        'provider',
      ]);
    const model = metaText(asset, 'model');
    if (model)
      add('模型', <span className="inventory-mono">{model}</span>, ['model']);
    const url = metaText(asset, 'endpoint') || metaText(asset, 'base_url');
    if (url)
      add(
        '端点地址',
        <a
          className="inventory-mono inventory-link"
          href={url}
          target="_blank"
          rel="noreferrer"
        >
          {url}
        </a>,
        ['endpoint', 'base_url'],
      );
    if (asset.address_class)
      add(
        '地址类型',
        <Space size={6} wrap>
          <AddressClassTag value={asset.address_class} />
          <span className="inventory-muted">按域名归属分类</span>
        </Space>,
      );
    const env = metaText(asset, 'env_var') || metaText(asset, 'env_key');
    if (env)
      add('环境变量', <span className="inventory-mono">{env}</span>, [
        'env_var',
        'env_key',
      ]);
    add(
      '配置文件',
      <span className="inventory-mono">{asset.source_path || '—'}</span>,
    );
    add('采集来源', scopeLabel(asset.source_scope), ['source']);
    add('适配器版本', adapterVersionOf(asset) || '—', ['adapter_version']);
  } else {
    add('来源标识', <span className="inventory-mono">{asset.source_key}</span>);
    if (asset.source_path)
      add('路径', <span className="inventory-mono">{asset.source_path}</span>);
    if (asset.content_hash)
      add(
        '内容哈希',
        <span className="inventory-mono">{asset.content_hash}</span>,
      );
    add('采集来源', scopeLabel(asset.source_scope));
    add('适配器版本', adapterVersionOf(asset) || '—', [
      'adapter_version',
      'source',
    ]);
  }

  for (const [key, value] of Object.entries(meta)) {
    if (shown.has(key) || key === 'agent_product') continue;
    if (value === null || value === undefined || value === '') continue;
    const text =
      typeof value === 'object' ? JSON.stringify(value) : String(value);
    add(
      metadataLabel(key),
      <span
        className={typeof value === 'object' ? 'inventory-mono' : undefined}
      >
        {text}
      </span>,
    );
  }

  const reason = coverageReason(asset);
  if (reason !== '—') add('说明', reason);

  return (
    <div className="inventory-evidence">
      <dl className="inventory-spec">
        {rows.map((row) => (
          <div key={row.label}>
            <dt>{row.label}</dt>
            <dd>{row.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

function AssetName({
  asset,
  onOpenSkill,
}: {
  asset: EndpointAsset;
  onOpenSkill?: (asset: EndpointAsset) => void;
}) {
  const title = assetDisplayName(asset);
  const subtitle = assetSubtitle(asset);
  return (
    <span className="inventory-asset-name">
      <span
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 6,
          flexWrap: 'wrap',
          minWidth: 0,
        }}
      >
        {asset.asset_type === 'skill' && onOpenSkill ? (
          <button
            type="button"
            className="inventory-skill-link"
            onClick={() => onOpenSkill(asset)}
          >
            {title}
          </button>
        ) : (
          <strong>{title}</strong>
        )}
        {asset.asset_type === 'model_endpoint' && (
          <AddressClassTag value={asset.address_class} />
        )}
      </span>
      {subtitle && (
        <span className="inventory-mono inventory-asset-sub" title={subtitle}>
          {subtitle}
        </span>
      )}
    </span>
  );
}

export function ComponentTable({
  assets,
  showProduct = false,
  paginate = true,
}: {
  assets: EndpointAsset[];
  showProduct?: boolean;
  /** Disable the inner pager when the caller already pages the data. */
  paginate?: boolean;
}) {
  const [query, setQuery] = useState('');
  const [kind, setKind] = useState<string>();
  const [previewSkill, setPreviewSkill] = useState<EndpointAsset | null>(null);
  const filtered = assets.filter(
    (a) =>
      (!kind || a.asset_type === kind) &&
      [
        a.name,
        assetDisplayName(a),
        assetSubtitle(a),
        a.source_path,
        a.source_scope,
        a.source_key,
        productLabel(productOf(a)),
      ]
        .join(' ')
        .toLowerCase()
        .includes(query.toLowerCase()),
  );
  const uniqueCount = counts(filtered).total;
  return (
    <>
      <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
        <Space wrap className="inventory-table-tools">
          <Input
            aria-label="搜索组件"
            prefix={<SearchOutlined />}
            placeholder="搜索名称、路径或来源"
            allowClear
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            style={{ width: 280 }}
          />
          <Select
            aria-label="组件类型"
            placeholder="全部类型"
            allowClear
            value={kind}
            onChange={setKind}
            style={{ width: 148 }}
            options={[...new Set(assets.map((a) => a.asset_type))].map(
              (value) => ({ value, label: kindNames[value] ?? value }),
            )}
          />
          <Typography.Text type="secondary" className="inventory-caption">
            {filtered.length} 条观测 · {uniqueCount} 个资产
          </Typography.Text>
        </Space>
        <Table<EndpointAsset>
          size="small"
          rowKey={(a) => `${a.asset_id}:${a.source_scope}:${a.source_key}`}
          dataSource={filtered}
          pagination={
            paginate ? { pageSize: 8, showSizeChanger: true } : false
          }
          scroll={{ x: 1120 }}
          columns={[
            ...(showProduct
              ? [
                  {
                    title: '产品',
                    width: 176,
                    render: (_: unknown, a: EndpointAsset) => (
                      <ProductTag product={productOf(a)} />
                    ),
                  },
                ]
              : []),
            {
              title: '资产',
              dataIndex: 'name',
              width: 240,
              ellipsis: true,
              render: (_, a) => (
                <AssetName asset={a} onOpenSkill={setPreviewSkill} />
              ),
            },
            {
              title: '类型',
              dataIndex: 'asset_type',
              width: 92,
              render: (value) => <AssetTypeBadge type={value} />,
            },
            {
              title: '版本',
              width: 110,
              render: (_, a) => {
                const version = assetVersionLabel(a);
                return (
                  <span
                    className="inventory-mono inventory-version"
                    title={version.title}
                  >
                    {version.text}
                  </span>
                );
              },
            },
            {
              title: '证据',
              dataIndex: 'permission_state',
              width: 96,
              render: (value) => (
                <span
                  className={`inventory-signal ${
                    value === 'observed' || !value ? 'is-ok' : 'is-gap'
                  }`}
                >
                  <i />
                  {permissionLabel(value)}
                </span>
              ),
            },
            {
              title: '来源',
              dataIndex: 'source_scope',
              width: 120,
              render: (value) => (
                <span className="inventory-scope" title={value}>
                  {scopeLabel(value)}
                </span>
              ),
            },
            {
              title: '路径',
              dataIndex: 'source_path',
              ellipsis: true,
              render: (value) => (
                <span className="inventory-mono" title={value}>
                  {value || '—'}
                </span>
              ),
            },
          ]}
          expandable={{
            expandedRowRender: (a) => <Evidence asset={a} />,
          }}
        />
      </Space>
      <SkillPreviewDrawer
        assetId={previewSkill?.asset_id}
        name={previewSkill ? assetDisplayName(previewSkill) : ''}
        open={previewSkill !== null}
        onClose={() => setPreviewSkill(null)}
      />
    </>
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
  const search = useDebouncedValue(query, 300).trim().toLowerCase();
  const keys =
    kind === 'process'
      ? ['pid', 'name', 'executable']
      : ['pid', 'protocol', 'local_addr', 'remote_addr', 'state'];
  const evidence = probes.filter((p) => p.normalized_fields?.kind === kind);
  const rows = search
    ? evidence.filter((p) =>
        keys.some((key) =>
          String(p.normalized_fields?.[key] ?? '')
            .toLowerCase()
            .includes(search),
        ),
      )
    : evidence;
  const field = (p: ProbeEvent, key: string) =>
    String(p.normalized_fields?.[key] ?? '—');
  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      <Input
        aria-label={kind === 'process' ? '搜索进程' : '搜索网络连接'}
        prefix={<SearchOutlined />}
        allowClear
        placeholder={
          kind === 'process'
            ? '搜索 PID、进程名、可执行路径'
            : '搜索 PID、协议、本地或远程地址'
        }
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        style={{ maxWidth: 320 }}
      />
      <Table<ProbeEvent>
        size="small"
        rowKey="event_id"
        dataSource={rows}
        pagination={{ pageSize: 10 }}
        scroll={{ x: 760 }}
        columns={[
          {
            title: 'PID',
            width: 90,
            render: (_, p) => (
              <span className="inventory-mono">{field(p, 'pid')}</span>
            ),
          },
          ...(kind === 'process'
            ? [
                {
                  title: '进程名',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'name'),
                },
                {
                  title: '可执行路径',
                  render: (_: unknown, p: ProbeEvent) => (
                    <span className="inventory-mono">
                      {field(p, 'executable')}
                    </span>
                  ),
                },
              ]
            : [
                {
                  title: '协议',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'protocol'),
                },
                {
                  title: '本地地址',
                  render: (_: unknown, p: ProbeEvent) => (
                    <span className="inventory-mono">
                      {field(p, 'local_addr')}
                    </span>
                  ),
                },
                {
                  title: '远程地址',
                  render: (_: unknown, p: ProbeEvent) => (
                    <span className="inventory-mono">
                      {field(p, 'remote_addr')}
                    </span>
                  ),
                },
                {
                  title: '状态',
                  render: (_: unknown, p: ProbeEvent) => field(p, 'state'),
                },
              ]),
          {
            title: '观测时间',
            dataIndex: 'observed_at',
            width: 170,
            render: (value) => (
              <span className="inventory-mono inventory-time">{value}</span>
            ),
          },
        ]}
      />
    </Space>
  );
}

function OtherEvidence({ probes }: { probes: ProbeEvent[] }) {
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300).trim().toLowerCase();
  const rows = probes
    .filter(
      (p) => !['process', 'socket'].includes(String(p.normalized_fields?.kind)),
    )
    .filter((p) =>
      search
        ? `${p.native_event_name} ${JSON.stringify(p.normalized_fields)}`
            .toLowerCase()
            .includes(search)
        : true,
    );
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Input
        aria-label="搜索其他探针证据"
        prefix={<SearchOutlined />}
        placeholder="搜索事件名或字段内容"
        allowClear
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        style={{ maxWidth: 320 }}
      />
      <Table<ProbeEvent>
        size="small"
        rowKey="event_id"
        dataSource={rows}
        pagination={{ pageSize: 10, showSizeChanger: true }}
        locale={{ emptyText: '暂无其他探针证据' }}
      columns={[
        { title: '时间', dataIndex: 'observed_at', width: 180 },
        { title: '事件', dataIndex: 'native_event_name', width: 220 },
        {
          title: '详情',
          render: (_, p) => (
            <span className="inventory-mono inventory-wrap">
              {JSON.stringify(p.normalized_fields)}
            </span>
          ),
        },
      ]}
      />
    </Space>
  );
}

export function EndpointInventoryView({
  inventory,
  riskTab,
}: {
  inventory: EndpointInventory;
  /** Optional risk tab supplied by the page that owns the risk read model. */
  riskTab?: ReactNode;
}) {
  const coverage = inventory.coverage ?? [];
  const groups = groupAgents(inventory.assets, coverage, inventory.products);
  const products = productGroups(groups);
  const unattributed = unattributedGroup(groups);
  const [product, setProduct] = useState<string>();
  const [tabParam, setTabParam] = useDrawerParam('tab');
  const activeTab = tabParam ?? 'assets';
  const selected =
    groups.find((g) => g.id === product) ?? products[0] ?? unattributed;
  const discoveryScopes = inventory.discovery_scopes ?? [];
  const hasFullDiskAccessGap = coverage.some((asset) =>
    coverageReason(asset).includes('完全磁盘访问'),
  );
  const host = inventory.endpoint;
  const totalComponents = counts(inventory.assets).total;
  const modelStatus = modelAddressStatus(inventory.assets);
  const processCount = inventory.probes.filter(
    (p) => p.normalized_fields?.kind === 'process',
  ).length;
  const socketCount = inventory.probes.filter(
    (p) => p.normalized_fields?.kind === 'socket',
  ).length;
  const otherCount = inventory.probes.length - processCount - socketCount;
  return (
    <div className="inventory-view">
      <div className="inventory-host">
        <div className="inventory-host-main">
          <span
            className={`inventory-status-dot ${
              host.status === 'online' ? 'is-ok' : 'is-idle'
            }`}
            role="img"
            aria-label={host.status === 'online' ? '在线' : '离线'}
          />
          <strong>{host.hostname}</strong>
          <span className="inventory-host-meta">
            {host.os} · {host.architecture}
          </span>
        </div>
        <div className="inventory-host-metrics">
          <span>
            <b>{products.length}</b> 个 AI 产品
          </span>
          <span>
            <b>{totalComponents}</b> 个资产
          </span>
          {modelStatus.total > 0 && (
            <span>
              <b>{modelStatus.total}</b> 个模型端点
            </span>
          )}
          {modelStatus.relay > 0 && (
            <span className="inventory-signal is-gap">
              <i />
              第三方中转 {modelStatus.relay}
            </span>
          )}
          <span>
            <b>{discoveryScopes.length}</b> 个发现范围
          </span>
          <CoveragePill count={coverage.length} />
        </div>
      </div>
      {hasFullDiskAccessGap && (
        <Alert
          type="warning"
          showIcon
          className="inventory-fda-alert"
          title="macOS 未授予 Axivow Agent 完全磁盘访问权限"
          description="Desktop、Documents、Downloads 下的项目文件无法读取。请在系统设置 → 隐私与安全性 → 完全磁盘访问权限中为 /opt/axivow/axivow-agent 授权，然后重启 Agent 服务。"
        />
      )}
      <Tabs
        className="inventory-tabs-sticky"
        activeKey={activeTab}
        onChange={(key) => setTabParam(key === 'assets' ? undefined : key)}
        items={[
          ...(riskTab
            ? [{ key: 'risk', label: '风险', children: riskTab }]
            : []),
          {
            key: 'agent-versions',
            label: 'Agent 版本',
            children: activeTab === 'agent-versions' && (
              <EndpointProductVersions key={host.id} inventory={inventory} />
            ),
          },
          {
            key: 'assets',
            label: `资产 · ${products.length} 个产品`,
            children: (
              <Space
                orientation="vertical"
                size="large"
                style={{ width: '100%' }}
              >
                {products.length > 0 && (
                  <div className="inventory-agent-grid">
                    {products.map((group) => (
                      <AgentGroupCard
                        key={group.id}
                        group={group}
                        selected={selected?.id === group.id}
                        onSelect={() => setProduct(group.id)}
                      />
                    ))}
                  </div>
                )}
                {unattributed && (
                  <div className="inventory-unattributed">
                    <Typography.Title level={5} style={{ marginBottom: 4 }}>
                      {UNATTRIBUTED_LABEL}
                    </Typography.Title>
                    <Typography.Paragraph type="secondary">
                      这些组件没有上报 agent_product，无法归属到任何 AI
                      产品；单独列出，不计入产品统计。
                    </Typography.Paragraph>
                    <div className="inventory-agent-grid inventory-unattributed-grid">
                      <AgentGroupCard
                        group={unattributed}
                        selected={selected?.id === unattributed.id}
                        onSelect={() => setProduct(unattributed.id)}
                      />
                    </div>
                  </div>
                )}
                {selected && (
                  <div className="inventory-section">
                    <div className="inventory-section-head">
                      <Typography.Title level={5}>
                        {selected.kind === 'product'
                          ? productName(selected.id)
                          : UNATTRIBUTED_LABEL}
                      </Typography.Title>
                      {selected.kind === 'product' && (
                        <ProductTag product={selected.id} />
                      )}
                    </div>
                    <ComponentTable
                      key={selected.id}
                      assets={selected.assets}
                    />
                  </div>
                )}
                {!selected && (
                  <div className="inventory-empty">
                    <Typography.Text strong>尚无 AI 资产上报</Typography.Text>
                    <Typography.Text type="secondary">
                      终端在线后，Agent 会按产品分别上报安装与组件清单。
                    </Typography.Text>
                  </div>
                )}
              </Space>
            ),
          },
          {
            key: 'all',
            label: `全部组件 · ${totalComponents}`,
            children: (
              <Space
                orientation="vertical"
                size="small"
                style={{ width: '100%' }}
              >
                <ComponentTable assets={inventory.assets} showProduct />
              </Space>
            ),
          },
          {
            key: 'scopes',
            label: `发现范围 · ${discoveryScopes.length}`,
            children: <DiscoveryScopeTable scopes={discoveryScopes} />,
          },
          {
            key: 'coverage',
            label: `当前缺口 · ${coverage.length}`,
            children: <CoverageTable assets={coverage} />,
          },
          {
            key: 'process',
            label: `进程 · ${processCount}`,
            children: <ProbeTable probes={inventory.probes} kind="process" />,
          },
          {
            key: 'network',
            label: `网络 · ${socketCount}`,
            children: <ProbeTable probes={inventory.probes} kind="socket" />,
          },
          ...(otherCount > 0
            ? [
                {
                  key: 'other',
                  label: `其他证据 · ${otherCount}`,
                  children: <OtherEvidence probes={inventory.probes} />,
                },
              ]
            : []),
        ]}
      />
    </div>
  );
}
