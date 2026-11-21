import { SearchOutlined } from '@ant-design/icons';
import { Input, Space, Table, Tag } from 'antd';
import { useState } from 'react';
import type { DiscoveryScope } from '@/pages/endpoints/service';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { productLabel } from './model';

function productClass(product?: string) {
  return product
    ? `is-${product.replace(/[^a-z0-9-]/gi, '-')}`
    : 'is-unattributed';
}

function ScopeProduct({ product }: { product: string }) {
  if (!product) return <span className="inventory-muted">未归属</span>;
  return (
    <span className={`inventory-product-tag ${productClass(product)}`}>
      <span className="inventory-product-label">{productLabel(product)}</span>
    </span>
  );
}

function ScopeStatus({ complete }: { complete: boolean }) {
  return complete ? (
    <span className="inventory-signal is-ok">
      <i />
      完整
    </span>
  ) : (
    <span className="inventory-signal is-gap">
      <i />
      部分
    </span>
  );
}

/**
 * Discovery matrix: which roots the Agent actually scanned, including project
 * roots that produced no assets. This distinguishes "checked and empty" from
 * "not checked", which a list of coverage gaps cannot show.
 */
export function DiscoveryScopeTable({ scopes }: { scopes: DiscoveryScope[] }) {
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300).trim().toLowerCase();
  const rows = search
    ? scopes.filter((scope) =>
        [
          scope.kind === 'project' ? '项目' : '用户目录',
          scope.path,
          productLabel(scope.agent_product),
          scope.reason,
        ]
          .join(' ')
          .toLowerCase()
          .includes(search),
      )
    : scopes;
  const projectCount = rows.filter(
    (scope) => scope.kind === 'project',
  ).length;
  const completeCount = rows.filter((scope) => scope.complete).length;
  return (
    <div className="inventory-scope-panel">
      <Space wrap style={{ marginBottom: 8 }}>
        <Input
          aria-label="搜索发现范围"
          prefix={<SearchOutlined />}
          placeholder="搜索路径、产品或说明"
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 280 }}
        />
      </Space>
      <div className="inventory-scope-summary">
        <span>
          <b>{rows.length}</b> 个范围
        </span>
        <span>
          <b>{projectCount}</b> 个项目目录
        </span>
        <span>
          <b>{completeCount}</b> 个完整
        </span>
      </div>
      <Table<DiscoveryScope>
        size="small"
        rowKey={(scope) => `${scope.agent_product}:${scope.scope_key}`}
        dataSource={rows}
        pagination={{ pageSize: 12, showSizeChanger: true }}
        scroll={{ x: 1180 }}
        tableLayout="fixed"
        locale={{
          emptyText:
            '尚无发现范围记录；Agent 上报后会显示用户目录与项目目录的扫描结果',
        }}
        columns={[
          {
            title: '范围',
            width: 420,
            ellipsis: true,
            render: (_, scope) => (
              <span className="inventory-scope-cell">
                <Tag color={scope.kind === 'project' ? 'blue' : 'default'}>
                  {scope.kind === 'project' ? '项目' : '用户目录'}
                </Tag>
                <span className="inventory-mono" title={scope.path}>
                  {scope.path}
                </span>
              </span>
            ),
          },
          {
            title: 'AI 产品',
            width: 160,
            render: (_, scope) => (
              <ScopeProduct product={scope.agent_product} />
            ),
          },
          {
            title: '状态',
            width: 100,
            render: (_, scope) => <ScopeStatus complete={scope.complete} />,
          },
          {
            title: '资产数',
            width: 90,
            render: (_, scope) => (
              <span className="inventory-mono">{scope.asset_count}</span>
            ),
          },
          {
            title: '最近扫描',
            width: 180,
            render: (_, scope) => (
              <span className="inventory-mono inventory-time">
                {scope.observed_at}
              </span>
            ),
          },
          {
            title: '说明',
            width: 220,
            ellipsis: true,
            render: (_, scope) =>
              scope.reason ? (
                <span className="inventory-ellipsis" title={scope.reason}>
                  {scope.reason}
                </span>
              ) : (
                <span className="inventory-muted">—</span>
              ),
          },
        ]}
      />
    </div>
  );
}
