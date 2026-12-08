import { Space, Table, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type {
  ChannelVersion,
  EndpointInventory,
  InstallVersion,
  RuntimeVersion,
} from '@/pages/endpoints/service';
import { getEndpointInventory } from '@/pages/endpoints/service';
import {
  assetProductVersion,
  installationSurfaceLabel,
  installationSurfaceOf,
  isInstallationSurface,
  productName,
  productOf,
} from './model';

const sourceLabels: Record<string, string> = {
  'codex-session-meta': '新会话启动元数据',
  'cursor-hook': 'Cursor Hook',
  'cline-hook': 'Cline Hook',
  'claude-hook-tool-transcript': 'Claude Hook 与当次工具记录',
  'claude-npm-manifest': 'Claude npm 包清单',
  'claude-vscode-manifest': 'Claude VS Code 扩展清单',
  'claude-linux-proc-exe': 'Linux 进程映像与 Anthropic 签名发行清单',
  'claude-macos-proc-image': 'macOS 进程映像与 Anthropic 签名发行清单',
  'claude-windows-mapped-image': 'Windows 启动映像与 Anthropic 签名',
  'claude-signed-release-manifest': 'Anthropic 签名发行清单与文件摘要',
  'unverified-claude-native-layout': 'Claude 安装目录，身份未验证',
  'claude-signed-pe': 'Anthropic 签名的 Claude 可执行文件',
  'adapter-install-discovery': '适配器安装发现',
  'agy-version': 'Antigravity CLI 版本命令',
  'desktop-version-file': '桌面端版本文件',
  'cli-version': 'CLI 版本号查询',
  'npm-manifest': 'npm 包清单',
  'user-helper': '用户态 Helper 采集',
  'info-plist': 'macOS Info.plist',
  'uninstall-registry': 'Windows 卸载注册表',
  'package.json': 'package.json 清单',
};

const channelStatus: Record<ChannelVersion['status'], string> = {
  confirmed: '已查询',
  cached: '缓存，上游查询失败',
  unknown: '暂无公开版本源',
};

function versionTime(value?: string) {
  return value ? new Date(value).toISOString() : '—';
}

export function EndpointProductVersions({
  inventory,
}: {
  inventory: EndpointInventory;
}) {
  const id = inventory.endpoint.id;
  const [request, setRequest] = useState<{ number: number; until?: string }>({ number: 1 });
  const [versions, setVersions] = useState<EndpointInventory>();
  const [failed, setFailed] = useState(false);
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    let active = true;
    setFailed(false);
    setLoading(true);
    getEndpointInventory(id, true, request).then(
      (result) => {
        if (active) {
          setVersions(result);
          setLoading(false);
        }
      },
      () => {
        if (active) {
          setFailed(true);
          setLoading(false);
        }
      },
    );
    return () => {
      active = false;
    };
  }, [id, request]);
  if (failed)
    return <Typography.Text type="danger">版本加载失败</Typography.Text>;
  if (!versions || versions.endpoint.id !== id)
    return <Typography.Text role="status">正在加载版本</Typography.Text>;
  return (
    <ProductVersions
      inventory={versions}
      loading={loading}
      onPage={(number) => setRequest({ number, until: versions.runtime_versions_page?.until })}
    />
  );
}

export function ProductVersions({
  inventory,
  loading,
  onPage,
}: {
  inventory: EndpointInventory;
  loading?: boolean;
  onPage?: (page: number) => void;
}) {
  const page = inventory.runtime_versions_page;
  const fallbackInstallRows: InstallVersion[] = (inventory.assets ?? [])
    .filter(isInstallationSurface)
    .map((asset) => ({
      id: asset.asset_id,
      agent_product: productOf(asset) ?? 'unknown',
      location: asset.source_path,
      canonical: true,
      surface: installationSurfaceOf(asset) || 'unknown',
      identity_source:
        typeof asset.metadata?.identity_source === 'string'
          ? asset.metadata.identity_source
          : 'adapter-install-discovery',
      product_version: assetProductVersion(asset) || undefined,
      version_source:
        typeof asset.metadata?.version_source === 'string'
          ? asset.metadata.version_source
          : undefined,
    }));
  const installRows =
    (inventory.install_versions?.length ?? 0) > 0
      ? (inventory.install_versions ?? [])
      : fallbackInstallRows;
  const channelRows = inventory.channel_versions ?? [];
  const channelProducts = new Set(channelRows.map((row) => row.agent_product));
  const missingChannelProducts = [
    ...new Set(
      installRows
        .map((row) => row.agent_product)
        .filter(
          (product) =>
            product && product !== 'unknown' && !channelProducts.has(product),
        ),
    ),
  ];
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Text>
        Axivow Agent {inventory.endpoint.agent_version || '版本未知'}
      </Typography.Text>
      <Typography.Title level={5}>已安装版本（本机安装面）</Typography.Title>
      <Table<InstallVersion>
        size="small"
        scroll={{ x: 960 }}
        rowKey={(row) => row.id}
        dataSource={installRows}
        pagination={{ pageSize: 10 }}
        locale={{ emptyText: '没有安装版本证据' }}
        columns={[
          { title: '产品', render: (_, row) => productName(row.agent_product) },
          {
            title: '分发方式',
            dataIndex: 'surface',
            render: (value) =>
              value ? installationSurfaceLabel(value) : '未知',
          },
          {
            title: '安装位置',
            render: (_, row) =>
              row.location
                ? `${row.location}${row.canonical ? '' : '（上报路径）'}`
                : '未知',
          },
          {
            title: '产品版本',
            render: (_, row) =>
              row.product_version ||
              (row.conflict ? '未知（证据冲突）' : '未知'),
          },
          {
            title: '身份来源',
            dataIndex: 'identity_source',
            render: (value) => sourceLabels[value] ?? value ?? '未知',
          },
          {
            title: '版本来源',
            dataIndex: 'version_source',
            render: (value) => sourceLabels[value] ?? value ?? '未知',
          },
          {
            title: '采集时间（UTC）',
            render: (_, row) =>
              row.observed_at
                ? `${versionTime(row.observed_at)}${row.time_source === 'backend' ? '（旧记录）' : ''}`
                : '—',
          },
        ]}
      />
      <Typography.Title level={5}>运行时观测版本（会话启动）</Typography.Title>
      <Typography.Text type="secondary">
        最近 7 天保留的会话观测。按实例交替排序，包含版本未知的运行。
        {page && ` 共 ${page.total} 条观测。`}
      </Typography.Text>
      {inventory.runtime_versions?.some((row) => row.truncated) && (
        <Typography.Text type="warning">部分产品的结果已截断</Typography.Text>
      )}
      <Table<RuntimeVersion>
        size="small"
        scroll={{ x: 1020 }}
        rowKey={(row) =>
          [
            row.agent_product,
            row.agent_instance_id,
            row.launch_instance_id,
            row.session_id,
            row.run_id,
            row.surface,
            row.product_version,
            row.protocol_version,
          ].join('|')
        }
        dataSource={inventory.runtime_versions ?? []}
        locale={{
          emptyText:
            inventory.runtime_versions_status === 'observed'
              ? '没有会话版本观测'
              : '运行证据暂不可用',
        }}
        loading={loading}
        pagination={page ? {
          current: page.number,
          pageSize: page.size,
          total: page.total,
          showSizeChanger: false,
          onChange: onPage,
        } : { pageSize: 10 }}
        columns={[
          { title: '产品', render: (_, row) => productName(row.agent_product) },
          {
            title: '运行入口',
            dataIndex: 'surface',
            render: (value) =>
              value ? installationSurfaceLabel(value) : '未知',
          },
          {
            title: '产品版本',
            dataIndex: 'product_version',
            render: (value) => value || '未知',
          },
          {
            title: '协议版本',
            dataIndex: 'protocol_version',
            render: (value) => value || '—',
          },
          {
            title: '来源',
            render: (_, row) =>
              sourceLabels[row.version_source ?? ''] ?? row.version_source ?? '未知',
          },
          {
            title: '会话 / 运行',
            render: (_, row) => (
              <span
                title={[row.session_id, row.run_id, row.launch_instance_id ?? row.agent_instance_id]
                  .filter(Boolean)
                  .join(' / ')}
              >
                {row.session_id.slice(0, 8)}
                {row.run_id ? ` / ${row.run_id.slice(-8)}` : ''}
              </span>
            ),
          },
          {
            title: '启动安装位置',
            render: (_, row) => row.launch_conflict
              ? '未知（路径证据冲突）'
              : row.launch_path || '未知',
          },
          {
            title: '启动映像来源 / UTC 时间',
            render: (_, row) => row.launch_source
              ? `${sourceLabels[row.launch_source] ?? row.launch_source} / ${versionTime(row.launch_observed_at)}`
              : '—',
          },
          { title: '观测时间', dataIndex: 'observed_at', render: versionTime },
        ]}
      />
      <Typography.Title level={5}>官方渠道最新版本</Typography.Title>
      {missingChannelProducts.length > 0 && (
        <Typography.Text type="secondary">
          {missingChannelProducts.map(productName).join('、')}：暂无官方渠道对比
        </Typography.Text>
      )}
      <Table<ChannelVersion>
        size="small"
        scroll={{ x: 960 }}
        rowKey={(row) =>
          [row.agent_product, row.distribution, row.channel].join('|')
        }
        dataSource={channelRows}
        locale={{
          emptyText: '暂无官方渠道对比（当前仅支持部分产品的公开渠道版本查询）',
        }}
        pagination={{ pageSize: 10 }}
        columns={[
          { title: '产品', render: (_, row) => productName(row.agent_product) },
          {
            title: '分发方式',
            dataIndex: 'distribution',
            render: (value) =>
              value ? installationSurfaceLabel(value) : '未知',
          },
          {
            title: '渠道',
            render: (_, row) =>
              row.source_url ? (
                <Typography.Link
                  href={row.source_url}
                  target="_blank"
                  rel="noreferrer"
                >
                  {row.channel}
                </Typography.Link>
              ) : (
                row.channel
              ),
          },
          {
            title: '版本',
            dataIndex: 'version',
            render: (value) => value || '未知',
          },
          {
            title: '结果',
            dataIndex: 'status',
            render: (status: ChannelVersion['status']) => channelStatus[status],
          },
          { title: '最近查询', dataIndex: 'checked_at', render: versionTime },
          { title: '最近确认', dataIndex: 'confirmed_at', render: versionTime },
        ]}
      />
    </Space>
  );
}
