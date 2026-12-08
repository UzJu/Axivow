import { getIntl } from '@umijs/max';
import {
  addressClassBreakdown,
  addressClassFilterOptions,
  addressClassLabel,
  addressClassTone,
} from '@/components/AIInventory/address-class';
import {
  assetDisplayName,
  assetSubtitle,
  endpointProvider,
} from '@/components/AIInventory/model';
import type { EndpointAsset } from '@/pages/endpoints/service';
import type { ModelUsageItem, ModelUsageProduct } from './service';

export {
  addressClassBreakdown,
  addressClassFilterOptions,
  addressClassLabel,
  addressClassTone,
};

/** Product accents used by the inventory surfaces; unknown products stay gray. */
const productColors: Record<string, string> = {
  'claude-code': '#c4633e',
  codex: '#3155d9',
  cursor: '#4b5560',
  'gemini-cli': '#2f6f6a',
  antigravity: '#2563eb',
  openclaw: '#6b5bd2',
  'deepseek-harness': '#1f6feb',
  hermes: '#8a6d3b',
};

export function productColor(product: string) {
  return productColors[product] ?? '#9aa3ad';
}

/**
 * The API returns a sample observation's metadata, which is the evidence the
 * existing inventory helpers expect. Build the same shape rather than
 * duplicating provider/model naming rules.
 */
export function usageAsset(item: ModelUsageItem): EndpointAsset {
  return {
    asset_id: item.key,
    asset_type: 'model_endpoint',
    name: item.name,
    source_scope: '',
    source_key: item.name,
    source_path: '',
    permission_state: 'observed',
    state: 'observed',
    metadata: item.metadata,
  };
}

export function kindLabel(kind: ModelUsageItem['kind']) {
  const intl = getIntl();
  if (kind === 'provider')
    return intl.formatMessage({
      id: 'pages.models.kind.provider',
      defaultMessage: '提供方配置',
    });
  if (kind === 'endpoint')
    return intl.formatMessage({
      id: 'pages.models.kind.endpoint',
      defaultMessage: '端点配置',
    });
  return intl.formatMessage({
    id: 'pages.models.kind.model',
    defaultMessage: '模型',
  });
}

/** Tag color for the evidence kind; declared models are the only full rows. */
export function kindTone(kind: ModelUsageItem['kind']) {
  if (kind === 'provider') return 'gold';
  if (kind === 'endpoint') return 'default';
  return 'blue';
}

function endpointHost(address: string) {
  if (!address) return '';
  try {
    return new URL(address).host;
  } catch {
    return '';
  }
}

export function usageTitle(item: ModelUsageItem) {
  const title = assetDisplayName(usageAsset(item));
  if (item.kind !== 'model') {
    // Bare endpoint evidence has no model identity; name it by where it
    // points so a self-hosted address does not borrow the environment
    // variable family as a provider name.
    const host = endpointHost(usageAddress(item));
    if (host && (!title || title === item.name)) return host;
  }
  return (
    title ||
    item.name ||
    getIntl().formatMessage({
      id: 'pages.models.unnamedModel',
      defaultMessage: '未命名模型',
    })
  );
}

export function usageAddress(item: ModelUsageItem) {
  return assetSubtitle(usageAsset(item));
}

export function usageProvider(item: ModelUsageItem) {
  return endpointProvider(usageAsset(item));
}

export function usageModel(item: ModelUsageItem) {
  const model = item.metadata?.model;
  return typeof model === 'string' ? model.trim() : '';
}

export function usageEnvKey(item: ModelUsageItem) {
  const value = item.metadata?.env_var ?? item.metadata?.env_key;
  return typeof value === 'string' ? value.trim() : '';
}

export function usageApproval(item: ModelUsageItem) {
  const intl = getIntl();
  if (!item.asset_count)
    return intl.formatMessage({
      id: 'pages.models.approval.noAssets',
      defaultMessage: '无资产记录',
    });
  if (item.approved_count === item.asset_count)
    return intl.formatMessage({
      id: 'pages.models.approval.approved',
      defaultMessage: '已批准',
    });
  if (item.approved_count > 0)
    return intl.formatMessage(
      {
        id: 'pages.models.approval.partial',
        defaultMessage: '{approved}/{total} 已批准',
      },
      { approved: item.approved_count, total: item.asset_count },
    );
  return intl.formatMessage({
    id: 'pages.models.approval.notApproved',
    defaultMessage: '未批准',
  });
}

/** Status tone for the approval tag: green only when every asset is approved. */
export function approvalTone(item: ModelUsageItem) {
  if (!item.asset_count) return 'default' as const;
  if (item.approved_count === item.asset_count) return 'success' as const;
  if (item.approved_count > 0) return 'processing' as const;
  return 'warning' as const;
}

/** Products with the largest share first; ties keep a stable product order. */
export function sortedProducts(products: ModelUsageProduct[] = []) {
  return [...products]
    .filter((product) => product.endpoint_count > 0)
    .sort(
      (a, b) =>
        b.endpoint_count - a.endpoint_count ||
        a.agent_product.localeCompare(b.agent_product),
    );
}

export function distributionLabel(
  item: ModelUsageItem,
  labelOf: (id: string) => string,
) {
  const intl = getIntl();
  const products = sortedProducts(item.products);
  if (!products.length)
    return intl.formatMessage({
      id: 'pages.models.distribution.noObservation',
      defaultMessage: '没有可用的终端观测',
    });
  return products
    .map(
      (product) =>
        intl.formatMessage(
          {
            id: 'pages.models.distribution.item',
            defaultMessage: '{label} {count} 台',
          },
          {
            label: labelOf(product.agent_product),
            count: product.endpoint_count,
          },
        ),
    )
    .join(
      intl.formatMessage({
        id: 'pages.models.distribution.separator',
        defaultMessage: '，',
      }),
    );
}

export function formatTime(value?: string) {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(
    date.getDate(),
  )} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}
