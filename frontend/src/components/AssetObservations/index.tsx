import { SearchOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { AddressClassTag, ProductTag } from '@/components/AIInventory';
import { scopeLabel } from '@/components/AIInventory/model';
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { versionName } from '@/pages/skills/detail/presentation';
import type { AssetObservation } from '@/services/axivow/assets';
import { listAssetObservations } from '@/services/axivow/assets';
import { formatShortDate } from '@/utils/format';

const PAGE_SIZE_OPTIONS = [20, 50, 100];

export type ObservationVersionRef = {
  id: string;
  version: string;
  content_hash: string;
};

/**
 * Server-paged observation list for one asset. Ordered by last seen time on
 * the server; the client only renders the current page and the total, so a
 * widely installed asset never renders every endpoint at once.
 */
export default function AssetObservationTable({
  assetId,
  showProduct = false,
  showAddressClass = false,
  versions,
}: {
  assetId: string;
  showProduct?: boolean;
  showAddressClass?: boolean;
  /** When provided, shows the content version each terminal observed. */
  versions?: ObservationVersionRef[];
}) {
  const intl = useIntl();
  const [query, setQuery] = useState('');
  const [search, setSearch] = useState('');
  const [state, setState] = useState<'observed' | 'removed'>();
  const [pageSize, setPageSize] = useState(20);

  useEffect(() => {
    const timer = setTimeout(() => setSearch(query.trim()), 300);
    return () => clearTimeout(timer);
  }, [query]);

  const list = usePagedList<AssetObservation>({
    key: `${assetId}|${search}|${state ?? ''}|${pageSize}`,
    fetcher: (cursor) =>
      listAssetObservations(assetId, {
        cursor,
        limit: pageSize,
        q: search || undefined,
        state,
      }),
  });

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space wrap>
        <Input
          aria-label={intl.formatMessage({
            id: 'component.assetObservations.searchAria',
            defaultMessage: '搜索终端或路径',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'component.assetObservations.searchPlaceholder',
            defaultMessage: '搜索终端名或来源路径',
          })}
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 260 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'component.assetObservations.stateAria',
            defaultMessage: '观测状态',
          })}
          placeholder={intl.formatMessage({
            id: 'component.assetObservations.allStates',
            defaultMessage: '全部状态',
          })}
          allowClear
          value={state}
          onChange={setState}
          options={[
            {
              value: 'observed',
              label: intl.formatMessage({
                id: 'pages.mcp.observed',
                defaultMessage: '观察中',
              }),
            },
            {
              value: 'removed',
              label: intl.formatMessage({
                id: 'pages.mcp.removed',
                defaultMessage: '已移除',
              }),
            },
          ]}
          style={{ width: 140 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'component.assetObservations.pageSizeAria',
            defaultMessage: '每页条数',
          })}
          value={pageSize}
          onChange={setPageSize}
          options={PAGE_SIZE_OPTIONS.map((value) => ({
            value,
            label: intl.formatMessage(
              {
                id: 'component.assetObservations.pageSizeOption',
                defaultMessage: '{count} 条 / 页',
              },
              { count: value },
            ),
          }))}
          style={{ width: 130 }}
        />
        <Typography.Text type="secondary">
          {list.total === undefined
            ? '—'
            : intl.formatMessage(
                {
                  id: 'component.assetObservations.total',
                  defaultMessage: '共 {total} 条观测',
                },
                { total: list.total },
              )}
          {versions
            ? intl.formatMessage({
                id: 'component.assetObservations.multiRowNote',
                defaultMessage: '；同一终端可能因采集来源不同出现多行',
              })
            : ''}
        </Typography.Text>
      </Space>
      {list.error && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'component.assetObservations.loadFailed',
            defaultMessage: '观测列表加载失败',
          })}
          description={`${pagedFailureNote(list.error, list.lastSuccessAt)}${intl.formatMessage(
            {
              id: 'component.assetObservations.incompleteNote',
              defaultMessage:
                '当前列表不完整，不代表资产只在这些终端上出现。',
            },
          )}`}
          action={
            <Button size="small" onClick={list.reload}>
              {intl.formatMessage({
                id: 'component.assetObservations.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      <Table<AssetObservation>
        size="small"
        rowKey={(row) =>
          `${row.endpoint_id}:${row.source_scope}:${row.source_key}`
        }
        loading={list.loading}
        dataSource={list.items}
        pagination={false}
        scroll={{ x: showProduct || showAddressClass ? 900 : 760 }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'component.assetObservations.empty',
            defaultMessage: '没有符合条件的终端观测',
          }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'component.assetObservations.col.endpoint',
              defaultMessage: '终端',
            }),
            width: 220,
            render: (_, row) => (
              <span className="inventory-asset-name">
                <span
                  className="inventory-mono"
                  title={row.endpoint_hostname || row.endpoint_id}
                >
                  {row.endpoint_hostname || row.endpoint_id.slice(0, 8)}
                </span>
                <span className="inventory-mono inventory-muted">
                  {row.endpoint_id.slice(0, 8)}
                </span>
              </span>
            ),
          },
          ...(showProduct
            ? [
                {
                  title: intl.formatMessage({
                    id: 'component.assetObservations.col.product',
                    defaultMessage: 'AI Agent 产品',
                  }),
                  width: 150,
                  render: (_: unknown, row: AssetObservation) =>
                    row.agent_product ? (
                      <ProductTag product={row.agent_product} />
                    ) : (
                      <span className="inventory-muted">
                        {intl.formatMessage({
                          id: 'pages.mcp.unattributed',
                          defaultMessage: '未归属',
                        })}
                      </span>
                    ),
                },
              ]
            : []),
          ...(showAddressClass
            ? [
                {
                  title: intl.formatMessage({
                    id: 'component.assetObservations.col.addressClass',
                    defaultMessage: '地址类型',
                  }),
                  width: 130,
                  render: (_: unknown, row: AssetObservation) => (
                    <AddressClassTag value={row.address_class} />
                  ),
                },
              ]
            : []),
          {
            title: intl.formatMessage({
              id: 'component.assetObservations.col.source',
              defaultMessage: '来源',
            }),
            width: 130,
            render: (_, row) => scopeLabel(row.source_scope),
          },
          {
            title: intl.formatMessage({
              id: 'component.assetObservations.col.path',
              defaultMessage: '路径',
            }),
            ellipsis: true,
            render: (_, row) => (
              <span className="inventory-mono" title={row.source_path}>
                {row.source_path || '—'}
              </span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.assetObservations.col.state',
              defaultMessage: '状态',
            }),
            width: 90,
            render: (_, row) =>
              row.state === 'removed' ? (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.mcp.removed',
                    defaultMessage: '已移除',
                  })}
                </Tag>
              ) : (
                <span className="inventory-signal is-ok">
                  <i />
                  {intl.formatMessage({
                    id: 'pages.mcp.observed',
                    defaultMessage: '观察中',
                  })}
                </span>
              ),
          },
          ...(versions
            ? [
                {
                  title: intl.formatMessage({
                    id: 'component.assetObservations.col.version',
                    defaultMessage: '观测版本',
                  }),
                  width: 150,
                  render: (_: unknown, row: AssetObservation) => {
                    const version = versions.find(
                      (item) => item.id === row.asset_version_id,
                    );
                    if (!version)
                      return (
                        <Typography.Text
                          type="secondary"
                          title={intl.formatMessage({
                            id: 'component.assetObservations.noVersion',
                            defaultMessage: '该终端未上报内容版本',
                          })}
                        >
                          —
                        </Typography.Text>
                      );
                    return (
                      <span
                        className="inventory-mono"
                        title={version.content_hash}
                      >
                        {versionName(version)}
                      </span>
                    );
                  },
                },
              ]
            : []),
          {
            title: intl.formatMessage({
              id: 'component.assetObservations.col.lastSeen',
              defaultMessage: '最近观测',
            }),
            width: 180,
            render: (_, row) =>
              row.last_seen_at ? (
                <span className="inventory-time" title={row.last_seen_at}>
                  {formatShortDate(row.last_seen_at)}
                </span>
              ) : (
                '—'
              ),
          },
        ]}
      />
      <PagedFooter list={list} pageSize={pageSize} />
    </Space>
  );
}
