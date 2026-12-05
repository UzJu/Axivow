import { getIntl, useIntl } from '@umijs/max';
import { Space, Table, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';

export type AssetVersionRow = {
  id: string;
  version: string;
  content_hash: string;
  source_hash?: string | null;
  content_state: string;
  content_available?: boolean;
  byte_size?: number;
  created_at?: string;
};

const stateMessages: Record<string, { id: string; defaultMessage: string }> = {
  pending_upload: {
    id: 'component.aiInventory.versionState.pendingUpload',
    defaultMessage: '待上传',
  },
  uploaded: {
    id: 'component.aiInventory.versionState.uploaded',
    defaultMessage: '已上传',
  },
  scanning: {
    id: 'component.aiInventory.versionState.scanning',
    defaultMessage: '扫描中',
  },
  scanned: {
    id: 'component.aiInventory.versionState.scanned',
    defaultMessage: '已扫描',
  },
  failed: {
    id: 'component.aiInventory.versionState.failed',
    defaultMessage: '失败',
  },
  too_large: {
    id: 'component.aiInventory.versionState.tooLarge',
    defaultMessage: '超过大小上限',
  },
  not_applicable: {
    id: 'component.aiInventory.versionState.notApplicable',
    defaultMessage: '不适用',
  },
};

function stateLabel(state: string) {
  const message = stateMessages[state];
  return message ? getIntl().formatMessage(message) : state;
}

function shortHash(value?: string | null) {
  if (!value) return '—';
  return value.length > 12 ? `${value.slice(0, 12)}…` : value;
}

function formatBytes(bytes?: number) {
  if (!bytes) return '—';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

function hasIdentity(row: AssetVersionRow) {
  return Boolean(row.version || row.content_hash || row.source_hash);
}

/**
 * Version semantics differ by asset type. Skills have uploaded content
 * versions; config-derived assets (MCP, model endpoints, hooks, prompts) are
 * versioned by their source artifact; plain installs have only a product
 * version. Rendering one table for all three produced blank rows.
 */
export function AssetVersionPanel({
  assetType,
  versions,
  productVersion,
  loading,
  error,
}: {
  assetType: string;
  versions: AssetVersionRow[];
  productVersion?: string;
  loading?: boolean;
  error?: string;
}) {
  const intl = useIntl();
  const rows = (versions ?? []).filter(hasIdentity);
  const isContent = assetType === 'skill';

  if (error) {
    return (
      <Typography.Text type="danger">
        {intl.formatMessage(
          {
            id: 'component.aiInventory.versionLoadFailed',
            defaultMessage: '版本加载失败：{error}',
          },
          { error },
        )}
      </Typography.Text>
    );
  }
  if (assetType === 'agent') {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'component.aiInventory.installNoContentVersion',
          defaultMessage: '安装资产不产生内容版本',
        })}
        {productVersion
          ? intl.formatMessage(
              {
                id: 'component.aiInventory.productVersionValue',
                defaultMessage: '；产品版本 {version}',
              },
              { version: productVersion },
            )
          : intl.formatMessage({
              id: 'component.aiInventory.productVersionMissing',
              defaultMessage: '；产品版本未上报',
            })}
      </Typography.Text>
    );
  }
  if (!rows.length) {
    return (
      <Typography.Text type="secondary">
        {isContent
          ? intl.formatMessage({
              id: 'component.aiInventory.noContentVersionYet',
              defaultMessage: '尚未上报内容版本；等待 Agent 上传 Skill 内容',
            })
          : intl.formatMessage({
              id: 'component.aiInventory.noContentVersionType',
              defaultMessage:
                '该类型不产生内容版本；配置变化会在来源哈希中体现',
            })}
      </Typography.Text>
    );
  }

  const hasContent = rows.some((row) => row.content_hash);
  const hasSource = rows.some((row) => row.source_hash);
  const hasBytes = rows.some((row) => Boolean(row.byte_size));

  const columns: {
    title: string;
    render: (row: AssetVersionRow) => ReactNode;
    width?: number;
  }[] = [
    {
      title: isContent
        ? intl.formatMessage({
            id: 'component.aiInventory.version.contentVersion',
            defaultMessage: '内容版本',
          })
        : intl.formatMessage({
            id: 'component.aiInventory.version.configVersionShort',
            defaultMessage: '配置版本',
          }),
      width: 140,
      render: (row) => (
        <span
          className="inventory-mono"
          title={row.version || row.content_hash}
        >
          {row.version || shortHash(row.content_hash || row.source_hash)}
        </span>
      ),
    },
    ...(hasContent
      ? [
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.evidence.contentHash',
              defaultMessage: '内容哈希',
            }),
            width: 160,
            render: (row: AssetVersionRow) => (
              <span className="inventory-mono" title={row.content_hash}>
                {shortHash(row.content_hash)}
              </span>
            ),
          },
        ]
      : []),
    ...(hasSource
      ? [
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.version.sourceHash',
              defaultMessage: '来源哈希',
            }),
            width: 160,
            render: (row: AssetVersionRow) => (
              <span className="inventory-mono" title={row.source_hash ?? ''}>
                {shortHash(row.source_hash)}
              </span>
            ),
          },
        ]
      : []),
    {
      title: intl.formatMessage({
        id: 'component.aiInventory.table.status',
        defaultMessage: '状态',
      }),
      width: 110,
      render: (row) =>
        row.content_state === 'not_applicable' || !row.content_state ? (
          <span className="inventory-muted">
            {intl.formatMessage({
              id: 'component.aiInventory.versionState.notApplicable',
              defaultMessage: '不适用',
            })}
          </span>
        ) : row.content_state === 'uploaded' ? (
          <span className="inventory-signal is-ok">
            <i />
            {intl.formatMessage({
              id: 'component.aiInventory.versionState.uploaded',
              defaultMessage: '已上传',
            })}
          </span>
        ) : (
          <Tag color={row.content_state === 'too_large' ? 'red' : 'default'}>
            {stateLabel(row.content_state)}
          </Tag>
        ),
    },
    ...(hasBytes
      ? [
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.version.bytes',
              defaultMessage: '字节',
            }),
            width: 100,
            render: (row: AssetVersionRow) => formatBytes(row.byte_size),
          },
        ]
      : []),
    ...(rows.some((row) => row.created_at)
      ? [
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.other.time',
              defaultMessage: '时间',
            }),
            width: 180,
            render: (row: AssetVersionRow) => row.created_at ?? '—',
          },
        ]
      : []),
  ];

  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      <Table<AssetVersionRow>
        size="small"
        rowKey="id"
        loading={loading}
        dataSource={rows}
        pagination={{ pageSize: 8, showSizeChanger: true }}
        scroll={{ x: 640 }}
        columns={columns}
      />
    </Space>
  );
}
