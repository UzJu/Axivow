import { SearchOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Input, Space, Table, Tag } from 'antd';
import { useState } from 'react';
import type { DiscoveryScope } from '@/pages/endpoints/service';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { productLabel, scopeOutcomeState } from './model';

function productClass(product?: string) {
  return product
    ? `is-${product.replace(/[^a-z0-9-]/gi, '-')}`
    : 'is-unattributed';
}

function ScopeProduct({ product }: { product: string }) {
  const intl = useIntl();
  if (!product)
    return (
      <span className="inventory-muted">
        {intl.formatMessage({
          id: 'component.aiInventory.scopeProduct.unattributed',
          defaultMessage: '未归属',
        })}
      </span>
    );
  return (
    <span className={`inventory-product-tag ${productClass(product)}`}>
      <span className="inventory-product-label">{productLabel(product)}</span>
    </span>
  );
}

function ScopeStatus({ scope }: { scope: DiscoveryScope }) {
  const intl = useIntl();
  const state = scopeOutcomeState(scope);
  const label =
    state === 'complete'
      ? { id: 'component.aiInventory.scopeStatus.complete', defaultMessage: '完整' }
      : state === 'unsupported'
        ? { id: 'component.aiInventory.scopeStatus.unsupported', defaultMessage: '平台不支持' }
        : state === 'not_applicable'
          ? { id: 'component.aiInventory.scopeStatus.notApplicable', defaultMessage: '不适用' }
          : { id: 'component.aiInventory.scopeStatus.partial', defaultMessage: '部分' };
  const className =
    state === 'complete' || state === 'not_applicable'
      ? 'inventory-signal is-ok'
      : state === 'unsupported'
        ? 'inventory-signal is-neutral'
        : 'inventory-signal is-gap';
  return (
    <span className={className}>
      <i />
      {intl.formatMessage(label)}
    </span>
  );
}

/**
 * Discovery matrix: which roots the Agent actually scanned, including project
 * roots that produced no assets. This distinguishes "checked and empty" from
 * "not checked", which a list of coverage gaps cannot show.
 */
export function DiscoveryScopeTable({ scopes }: { scopes: DiscoveryScope[] }) {
  const intl = useIntl();
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300).trim().toLowerCase();
  const projectLabel = intl.formatMessage({
    id: 'component.aiInventory.scopeKind.project',
    defaultMessage: '项目',
  });
  const homeLabel = intl.formatMessage({
    id: 'component.aiInventory.scopeKind.home',
    defaultMessage: '用户目录',
  });
  const rows = search
    ? scopes.filter((scope) =>
        [
          scope.kind === 'project' ? projectLabel : homeLabel,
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
  const completeCount = rows.filter((scope) => scopeOutcomeState(scope) === 'complete').length;
  const gapCount = rows.filter((scope) => scopeOutcomeState(scope) === 'partial').length;
  const limitedCount = rows.filter((scope) => scopeOutcomeState(scope) === 'unsupported').length;
  return (
    <div className="inventory-scope-panel">
      <Space wrap style={{ marginBottom: 8 }}>
        <Input
          aria-label={intl.formatMessage({
            id: 'component.aiInventory.scope.searchAria',
            defaultMessage: '搜索发现范围',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'component.aiInventory.scope.searchPlaceholder',
            defaultMessage: '搜索路径、产品或说明',
          })}
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 280 }}
        />
      </Space>
      <div className="inventory-scope-summary">
        <span>
          <b>{rows.length}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.total',
            defaultMessage: '个范围',
          })}
        </span>
        <span>
          <b>{projectCount}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.projectDirs',
            defaultMessage: '个项目目录',
          })}
        </span>
        <span>
          <b>{completeCount}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.complete',
            defaultMessage: '个完整',
          })}
        </span>
        <span>
          <b>{gapCount}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.gap',
            defaultMessage: '个未完成',
          })}
        </span>
        <span>
          <b>{limitedCount}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.limited',
            defaultMessage: '项限制',
          })}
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
          emptyText: intl.formatMessage({
            id: 'component.aiInventory.scope.empty',
            defaultMessage:
              '尚无发现范围记录；Agent 上报后会显示用户目录与项目目录的扫描结果',
          }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.scope.col.scope',
              defaultMessage: '范围',
            }),
            width: 420,
            ellipsis: true,
            render: (_, scope) => (
              <span className="inventory-scope-cell">
                <Tag color={scope.kind === 'project' ? 'blue' : 'default'}>
                  {scope.kind === 'project' ? projectLabel : homeLabel}
                </Tag>
                <span className="inventory-mono" title={scope.path}>
                  {scope.path}
                </span>
              </span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.table.product',
              defaultMessage: 'AI 产品',
            }),
            width: 160,
            render: (_, scope) => (
              <ScopeProduct product={scope.agent_product} />
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.table.status',
              defaultMessage: '状态',
            }),
            width: 100,
            render: (_, scope) => <ScopeStatus scope={scope} />,
          },
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.scope.col.assetCount',
              defaultMessage: '资产数',
            }),
            width: 90,
            render: (_, scope) => (
              <span className="inventory-mono">{scope.asset_count}</span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.scope.col.lastScan',
              defaultMessage: '最近扫描',
            }),
            width: 180,
            render: (_, scope) => (
              <span className="inventory-mono inventory-time">
                {scope.observed_at}
              </span>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.aiInventory.evidence.reason',
              defaultMessage: '说明',
            }),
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
