import { describe, expect, it } from 'vitest';
import {
  addressClassBreakdown,
  addressClassFilterOptions,
  addressClassLabel,
  addressClassTone,
  approvalTone,
  distributionLabel,
  kindTone,
  sortedProducts,
  usageAddress,
  usageApproval,
  usageTitle,
} from './model-view';
import type { ModelUsageItem } from './service';

function item(overrides: Partial<ModelUsageItem> = {}): ModelUsageItem {
  return {
    key: 'k',
    name: 'codex:model',
    kind: 'model',
    metadata: { model: 'deepseek-chat', model_provider: 'deepseek' },
    asset_count: 12,
    endpoint_count: 830,
    approved_count: 12,
    coverage_count: 0,
    address_class: 'unknown',
    address_classes: [],
    products: [
      { agent_product: 'codex', endpoint_count: 800, asset_count: 10 },
      { agent_product: 'claude-code', endpoint_count: 30, asset_count: 2 },
    ],
    ...overrides,
  };
}

describe('usageTitle', () => {
  it('names a declared model by provider and model id', () => {
    expect(usageTitle(item())).toBe('DeepSeek · deepseek-chat');
  });

  it('names an address-only endpoint by its provider', () => {
    expect(
      usageTitle(
        item({
          name: 'ANTHROPIC_BASE_URL',
          metadata: { endpoint: 'https://api.anthropic.com' },
        }),
      ),
    ).toBe('Anthropic');
    expect(
      usageAddress(
        item({
          name: 'ANTHROPIC_BASE_URL',
          metadata: { endpoint: 'https://api.anthropic.com' },
        }),
      ),
    ).toBe('https://api.anthropic.com');
  });

  it('falls back to the raw asset name when no evidence is known', () => {
    expect(usageTitle(item({ name: 'ANTHROPIC_BASE_URL', metadata: {} }))).toBe(
      'ANTHROPIC_BASE_URL',
    );
  });

  it('names a self-hosted endpoint by its host instead of a provider', () => {
    const selfHosted = item({
      key: 'url:http://192.168.1.253:9998',
      name: 'ANTHROPIC_BASE_URL',
      kind: 'endpoint',
      metadata: {
        env_var: 'ANTHROPIC_BASE_URL',
        endpoint: 'http://192.168.1.253:9998',
      },
      address_class: 'self_hosted',
    });
    expect(usageTitle(selfHosted)).toBe('192.168.1.253:9998');
    expect(usageAddress(selfHosted)).toBe('http://192.168.1.253:9998');
  });
});

describe('approvalTone', () => {
  it('is green only when every asset is approved', () => {
    expect(approvalTone(item({ approved_count: 12, asset_count: 12 }))).toBe(
      'success',
    );
    expect(approvalTone(item({ approved_count: 3, asset_count: 12 }))).toBe(
      'processing',
    );
    expect(approvalTone(item({ approved_count: 0, asset_count: 12 }))).toBe(
      'warning',
    );
    expect(approvalTone(item({ approved_count: 0, asset_count: 0 }))).toBe(
      'default',
    );
  });
});

describe('kindTone', () => {
  it('marks declared models, provider configs and bare endpoints apart', () => {
    expect(kindTone('model')).toBe('blue');
    expect(kindTone('provider')).toBe('gold');
    expect(kindTone('endpoint')).toBe('default');
  });
});

describe('usageApproval', () => {
  it('summarizes approval across configuration assets', () => {
    expect(usageApproval(item({ approved_count: 12, asset_count: 12 }))).toBe(
      '已批准',
    );
    expect(usageApproval(item({ approved_count: 3, asset_count: 12 }))).toBe(
      '3/12 已批准',
    );
    expect(usageApproval(item({ approved_count: 0, asset_count: 12 }))).toBe(
      '未批准',
    );
    expect(usageApproval(item({ approved_count: 0, asset_count: 0 }))).toBe(
      '无资产记录',
    );
  });
});

describe('address class', () => {
  it('labels each address class in plain language', () => {
    expect(addressClassLabel('official')).toBe('官方直连');
    expect(addressClassLabel('aggregator')).toBe('聚合平台');
    expect(addressClassLabel('self_hosted')).toBe('自建内网模型');
    expect(addressClassLabel('relay')).toBe('第三方中转');
    expect(addressClassLabel('unknown')).toBe('未知');
    expect(addressClassLabel('mixed')).toBe('混合');
  });

  it('warns when any observed address is a third-party relay', () => {
    expect(
      addressClassTone(
        item({
          address_class: 'mixed',
          address_classes: [
            { class: 'relay', count: 1 },
            { class: 'official', count: 2 },
          ],
        }),
      ),
    ).toBe('error');
    expect(
      addressClassTone(
        item({
          address_class: 'mixed',
          address_classes: [
            { class: 'official', count: 1 },
            { class: 'self_hosted', count: 1 },
          ],
        }),
      ),
    ).toBe('default');
  });

  it('summarizes the address breakdown', () => {
    expect(
      addressClassBreakdown(
        item({
          address_classes: [
            { class: 'relay', count: 2 },
            { class: 'official', count: 3 },
          ],
        }),
      ),
    ).toBe('第三方中转 2 · 官方直连 3');
  });

  it('offers every address class in the filter', () => {
    const options = addressClassFilterOptions();
    expect(options.map((option) => option.value)).toEqual([
      'official',
      'aggregator',
      'self_hosted',
      'relay',
      'mixed',
      'unknown',
    ]);
    expect(options.find((option) => option.value === 'relay')?.label).toBe(
      '第三方中转',
    );
  });
});

describe('product distribution', () => {
  it('orders AI Agent products by endpoint share', () => {
    expect(sortedProducts(item().products).map((p) => p.agent_product)).toEqual(
      ['codex', 'claude-code'],
    );
    expect(
      sortedProducts([
        ...item().products,
        { agent_product: 'cursor', endpoint_count: 0, asset_count: 0 },
      ]).map((p) => p.agent_product),
    ).toEqual(['codex', 'claude-code']);
  });

  it('labels each product share in plain language', () => {
    const label = (id: string) =>
      id === 'codex' ? 'Codex' : id === 'claude-code' ? 'Claude Code' : id;
    expect(distributionLabel(item(), label)).toBe(
      'Codex 800 台，Claude Code 30 台',
    );
  });
});
