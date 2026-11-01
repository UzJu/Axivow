import { describe, expect, it } from 'vitest';
import type { EndpointAsset } from '@/pages/endpoints/service';
import { modelAddressStatus, modelAddressSummaryText } from './address-class';

function asset(overrides: Partial<EndpointAsset> = {}): EndpointAsset {
  return {
    asset_id: 'a1',
    asset_type: 'model_endpoint',
    name: 'model',
    source_scope: 'user-settings',
    source_key: 'model:1',
    source_path: '/home/.config/model',
    permission_state: 'observed',
    state: 'observed',
    address_class: 'official',
    ...overrides,
  };
}

describe('modelAddressStatus', () => {
  it('counts distinct model endpoints by address class', () => {
    const status = modelAddressStatus([
      asset({ asset_id: 'a1', address_class: 'official' }),
      asset({
        asset_id: 'a1',
        address_class: 'official',
        source_scope: 'project-settings',
      }),
      asset({ asset_id: 'a2', address_class: 'relay' }),
      asset({ asset_id: 'a3', asset_type: 'skill' }),
      asset({ asset_id: 'a4', address_class: undefined }),
    ]);
    expect(status.total).toBe(2);
    expect(status.relay).toBe(1);
    expect(status.classes).toEqual({ official: 1, relay: 1 });
    expect(modelAddressSummaryText(status)).toBe('官方直连 1 · 第三方中转 1');
  });

  it('counts a declaration and its provider configuration once', () => {
    const status = modelAddressStatus([
      asset({
        asset_id: 'decl',
        model_identity: 'model:custom:deepseek-flash',
        address_class: 'official',
      }),
      asset({
        asset_id: 'prov',
        model_identity: 'model:custom:deepseek-flash',
        address_class: 'official',
      }),
    ]);
    expect(status.total).toBe(1);
    expect(status.classes).toEqual({ official: 1 });
    expect(modelAddressSummaryText(status)).toBe('官方直连 1');
  });

  it('returns an empty summary when no model endpoint has evidence', () => {
    const status = modelAddressStatus([asset({ address_class: undefined })]);
    expect(status.total).toBe(0);
    expect(status.relay).toBe(0);
    expect(modelAddressSummaryText(status)).toBe('');
  });
});
