import { getIntl } from '@umijs/max';
import type { EndpointAsset } from '@/pages/endpoints/service';

/** How the endpoint address behind a model identity is operated. */
export const endpointAddressClasses = [
  'official',
  'aggregator',
  'self_hosted',
  'relay',
  'mixed',
  'unknown',
] as const;

export type EndpointAddressClass = (typeof endpointAddressClasses)[number];

export type EndpointClassCount = {
  class: EndpointAddressClass;
  count: number;
};

const addressClassLabels: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  official: {
    id: 'component.aiInventory.addressClass.official',
    defaultMessage: '官方直连',
  },
  aggregator: {
    id: 'component.aiInventory.addressClass.aggregator',
    defaultMessage: '聚合平台',
  },
  self_hosted: {
    id: 'component.aiInventory.addressClass.selfHosted',
    defaultMessage: '自建内网模型',
  },
  relay: {
    id: 'component.aiInventory.addressClass.relay',
    defaultMessage: '第三方中转',
  },
  unknown: {
    id: 'component.aiInventory.addressClass.unknown',
    defaultMessage: '未知',
  },
  mixed: {
    id: 'component.aiInventory.addressClass.mixed',
    defaultMessage: '混合',
  },
};

export function addressClassLabel(value?: string) {
  if (!value) return '';
  const message = addressClassLabels[value];
  return message ? getIntl().formatMessage(message) : value;
}

export function isEndpointAddressClass(
  value: string,
): value is EndpointAddressClass {
  return (endpointAddressClasses as readonly string[]).includes(value);
}

export function addressClassFilterOptions() {
  return endpointAddressClasses.map((value) => ({
    value,
    label: addressClassLabel(value),
  }));
}

export type AddressClassTone =
  | 'success'
  | 'processing'
  | 'warning'
  | 'error'
  | 'default';

/**
 * Color for an address class tag. Any third-party relay in the breakdown takes
 * precedence so it cannot hide behind an official-looking sample; known
 * aggregators are warnings, first-party classes are neutral or success.
 */
export function addressClassTone(entry: {
  address_class?: string;
  address_classes?: { class: string; count: number }[];
}): AddressClassTone {
  const classes = entry.address_classes ?? [];
  if (classes.some((item) => item.class === 'relay')) return 'error';
  if (classes.some((item) => item.class === 'aggregator')) return 'warning';
  switch (entry.address_class) {
    case 'official':
      return 'success';
    case 'relay':
      return 'error';
    case 'aggregator':
      return 'warning';
    case 'mixed':
      return 'default';
    default:
      return 'default';
  }
}

export function addressClassBreakdown(entry: {
  address_classes?: { class: string; count: number }[];
}) {
  return (entry.address_classes ?? [])
    .map((item) => `${addressClassLabel(item.class)} ${item.count}`)
    .join(' · ');
}

/** Display order from the most expected to the most concerning class. */
const modelAddressClassOrder: EndpointAddressClass[] = [
  'official',
  'aggregator',
  'self_hosted',
  'relay',
  'mixed',
  'unknown',
];

export type ModelAddressStatus = {
  total: number;
  relay: number;
  classes: Partial<Record<EndpointAddressClass, number>>;
};

/**
 * Summarize the model endpoints in one asset list. Assets are grouped by the
 * backend-provided model identity so a declaration and its provider
 * configuration count once; assets without an identity fall back to asset_id.
 */
export function modelAddressStatus(
  assets: EndpointAsset[],
): ModelAddressStatus {
  const byIdentity = new Map<string, EndpointAddressClass>();
  for (const asset of assets) {
    if (asset.asset_type !== 'model_endpoint') continue;
    const value = asset.address_class;
    if (!value || !isEndpointAddressClass(value)) continue;
    const key = asset.model_identity || asset.asset_id;
    const existing = byIdentity.get(key);
    if (!existing || existing === 'unknown') byIdentity.set(key, value);
  }
  const status: ModelAddressStatus = {
    total: 0,
    relay: 0,
    classes: {},
  };
  for (const value of byIdentity.values()) {
    status.total += 1;
    status.classes[value] = (status.classes[value] ?? 0) + 1;
    if (value === 'relay') status.relay += 1;
  }
  return status;
}

export function addressClassRows(classes: EndpointClassCount[] = []) {
  const counts = new Map<string, number>();
  for (const entry of classes) counts.set(entry.class, entry.count);
  return modelAddressClassOrder
    .filter((value) => (counts.get(value) ?? 0) > 0)
    .map((value) => ({
      class: value,
      label: addressClassLabel(value),
      count: counts.get(value) ?? 0,
    }));
}

export function modelAddressClassRows(status: ModelAddressStatus) {
  return addressClassRows(
    Object.entries(status.classes).map(([value, count]) => ({
      class: value as EndpointAddressClass,
      count: count ?? 0,
    })),
  );
}

export function modelAddressSummaryText(status: ModelAddressStatus) {
  if (!status.total) return '';
  return modelAddressClassRows(status)
    .map((row) => `${row.label} ${row.count}`)
    .join(' · ');
}
