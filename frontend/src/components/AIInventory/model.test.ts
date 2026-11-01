import { describe, expect, it } from 'vitest';
import type { EndpointAsset } from '@/pages/endpoints/service';
import {
  groupAgents,
  groupComponentCount,
  groupInstallationSurfaces,
  groupVersionError,
  installationSurfaceLabel,
  isInstallationSurface,
} from './model';

function asset(overrides: Partial<EndpointAsset>): EndpointAsset {
  return {
    asset_id: 'asset-1',
    asset_type: 'agent',
    name: 'Agent',
    source_scope: 'install:/Users/kye',
    source_key: 'install',
    source_path: '/Users/kye/.local/bin/agent',
    permission_state: 'observed',
    state: 'observed',
    agent_product: 'claude-code',
    ...overrides,
  };
}

describe('installation surfaces', () => {
  it('counts observed agent assets without usage-only evidence', () => {
    const assets = [
      asset({
        asset_id: 'a1',
        metadata: { surface: 'cli', product_version: '1.2.3' },
      }),
      asset({
        asset_id: 'a2',
        metadata: { surface: 'desktop', install_evidence: false },
      }),
      asset({ asset_id: 'a3', permission_state: 'permission_denied' }),
      asset({ asset_id: 's1', asset_type: 'skill', name: 'skill' }),
    ];
    const product = groupAgents(assets).find(
      (group) => group.id !== 'unattributed',
    );
    expect(product?.installations.map((item) => item.asset_id)).toEqual(['a1']);
    expect(product?.versions).toEqual(['1.2.3']);
    expect(groupInstallationSurfaces(product!)).toEqual([
      { key: 'cli', label: 'CLI', count: 1 },
    ]);
  });

  it('treats an empty permission_state as observed for compatibility', () => {
    expect(
      isInstallationSurface(
        asset({ permission_state: '', metadata: { surface: 'cli' } }),
      ),
    ).toBe(true);
  });

  it('surfaces the version error from an installation asset', () => {
    const product = groupAgents([
      asset({ metadata: { surface: 'cli', version_error: '不在 PATH' } }),
    ]).find((group) => group.id !== 'unattributed');
    expect(groupVersionError(product!)).toBe('不在 PATH');
  });

  it('labels known and unknown surfaces', () => {
    expect(installationSurfaceLabel('vs-code')).toBe('VS Code');
    expect(installationSurfaceLabel('custom')).toBe('custom');
    expect(installationSurfaceLabel('')).toBe('未知表面');
  });

  it('subtracts all agent assets from the component count', () => {
    const product = groupAgents(
      [
        asset({ asset_id: 'a1', metadata: { surface: 'desktop' } }),
        asset({ asset_id: 'a2', metadata: { install_evidence: false } }),
        asset({ asset_id: 's1', asset_type: 'skill', name: 'skill' }),
      ],
      [],
      [
        {
          agent_product: 'claude-code',
          asset_count: 3,
          coverage_count: 0,
        },
      ],
    ).find((group) => group.id === 'claude-code');
    expect(product ? groupComponentCount(product) : -1).toBe(1);
  });
});
