import { SearchOutlined } from '@ant-design/icons';
import { Alert, Button, Input, Select, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import {
  AddressClassTag,
  ProductTag,
} from '@/components/AIInventory';
import { scopeLabel } from '@/components/AIInventory/model';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { AssetObservation } from '@/services/axivow/assets';
import { listAssetObservations } from '@/services/axivow/assets';

const PAGE_SIZE_OPTIONS = [20, 50, 100];

/**
 * Server-paged observation list for one asset. Ordered by last seen time on
 * the server; the client only renders the current page and the total, so a
 * widely installed asset never renders every endpoint at once.
 */
export default function AssetObservationTable({
  assetId,
  showProduct = false,
  showAddressClass = false,
}: {
  assetId: string;
  showProduct?: boolean;
  showAddressClass?: boolean;
}) {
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
          aria-label="搜索终端或路径"
          prefix={<SearchOutlined />}
          placeholder="搜索终端名或来源路径"
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 260 }}
        />
        <Select
          aria-label="观测状态"
          placeholder="全部状态"
          allowClear
          value={state}
          onChange={setState}
          options={[
            { value: 'observed', label: '观察中' },
            { value: 'removed', label: '已移除' },
          ]}
          style={{ width: 140 }}
        />
        <Select
          aria-label="每页条数"
          value={pageSize}
          onChange={setPageSize}
          options={PAGE_SIZE_OPTIONS.map((value) => ({
            value,
            label: `${value} 条 / 页`,
          }))}
          style={{ width: 130 }}
        />
        <Typography.Text type="secondary">
          {list.total === undefined ? '—' : `共 ${list.total} 台终端`}
        </Typography.Text>
      </Space>
      {list.error && (
        <Alert
          type="warning"
          showIcon
          title="观测列表加载失败"
          description={`${pagedFailureNote(list.error, list.lastSuccessAt)}当前列表不完整，不代表资产只在这些终端上出现。`}
          action={
            <Button size="small" onClick={list.reload}>
              重试
            </Button>
          }
        />
      )}
      <Table<AssetObservation>
        size="small"
        rowKey={(row) => `${row.endpoint_id}:${row.source_scope}:${row.source_key}`}
        loading={list.loading}
        dataSource={list.items}
        pagination={false}
        scroll={{ x: showProduct || showAddressClass ? 900 : 760 }}
        locale={{ emptyText: '没有符合条件的终端观测' }}
        columns={[
          {
            title: '终端',
            width: 200,
            render: (_, row) => (
              <span
                className="inventory-mono"
                title={row.endpoint_hostname || row.endpoint_id}
              >
                {row.endpoint_hostname || row.endpoint_id.slice(0, 8)}
              </span>
            ),
          },
          ...(showProduct
            ? [
                {
                  title: 'AI Agent 产品',
                  width: 150,
                  render: (_: unknown, row: AssetObservation) =>
                    row.agent_product ? (
                      <ProductTag product={row.agent_product} />
                    ) : (
                      <span className="inventory-muted">未归属</span>
                    ),
                },
              ]
            : []),
          ...(showAddressClass
            ? [
                {
                  title: '地址类型',
                  width: 130,
                  render: (_: unknown, row: AssetObservation) => (
                    <AddressClassTag value={row.address_class} />
                  ),
                },
              ]
            : []),
          {
            title: '来源',
            width: 130,
            render: (_, row) => scopeLabel(row.source_scope),
          },
          {
            title: '路径',
            ellipsis: true,
            render: (_, row) => (
              <span className="inventory-mono" title={row.source_path}>
                {row.source_path || '—'}
              </span>
            ),
          },
          {
            title: '状态',
            width: 90,
            render: (_, row) =>
              row.state === 'removed' ? (
                <Tag>已移除</Tag>
              ) : (
                <span className="inventory-signal is-ok">
                  <i />
                  观察中
                </span>
              ),
          },
          {
            title: '最近观测',
            width: 180,
            render: (_, row) => row.last_seen_at || '—',
          },
        ]}
      />
      <Space>
        <Button size="small" disabled={!list.hasPrev} onClick={list.prev}>
          上一页
        </Button>
        <Button size="small" disabled={!list.hasNext} onClick={list.next}>
          下一页
        </Button>
        <Typography.Text type="secondary">
          第 {list.page} 页
        </Typography.Text>
      </Space>
    </Space>
  );
}
