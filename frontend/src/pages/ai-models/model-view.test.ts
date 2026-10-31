import { describe, expect, it } from 'vitest';
import {
  distributionLabel,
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
