import { describe, expect, it } from 'vitest';
import type { EndpointAsset } from '@/pages/endpoints/service';
import {
  endpointCoverageState,
  groupAgents,
  groupComponentCount,
  groupInstallationSurfaces,
  groupInstallState,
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

describe('install evidence state', () => {
  it('reports an installed product with a version', () => {
    const product = groupAgents([
      asset({ metadata: { surface: 'cli', product_version: '2.1.0' } }),
    ]).find((group) => group.id !== 'unattributed');
    expect(product ? groupInstallState(product) : '').toBe('installed');
  });

  it('reports an installed product whose version was not observed', () => {
    const product = groupAgents([asset({ metadata: { surface: 'cli' } })]).find(
      (group) => group.id !== 'unattributed',
    );
    expect(product ? groupInstallState(product) : '').toBe('version-unknown');
  });

  it('does not treat configuration or usage assets as an installation', () => {
    const product = groupAgents([
      asset({ asset_id: 'h1', asset_type: 'hook', metadata: { kind: 'hook' } }),
      asset({
        asset_id: 'a1',
        source_key: 'cline:activity',
        metadata: { evidence: 'usage', install_evidence: false },
      }),
    ]).find((group) => group.id !== 'unattributed');
    expect(product ? groupInstallState(product) : '').toBe('config-only');
  });

  it('reports unreadable evidence when only coverage gaps exist', () => {
    const product = groupAgents(
      [],
      [asset({ asset_id: 'c1', permission_state: 'permission_denied' })],
    ).find((group) => group.id === 'claude-code');
    expect(product ? groupInstallState(product) : '').toBe(
      'install-unreadable',
    );
  });
});

describe('endpoint coverage state', () => {
  it('is unknown when the agent reported no scopes', () => {
    expect(endpointCoverageState(undefined)).toBe('unknown');
    expect(endpointCoverageState([])).toBe('unknown');
  });

  it('is partial when any scope is incomplete', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'claude-code',
          scope_key: 'home:/Users/a',
          kind: 'home',
          path: '/Users/a',
          complete: true,
          asset_count: 3,
          reason: '',
          observed_at: '',
        },
        {
          agent_product: 'claude-code',
          scope_key: 'project:/repo',
          kind: 'project',
          path: '/repo',
          complete: false,
          asset_count: 0,
          reason: '不可读来源：permission_denied /repo/AGENTS.md',
          observed_at: '',
        },
      ]),
    ).toBe('partial');
  });

  it('is complete when every scope is complete', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'claude-code',
          scope_key: 'home:/Users/a',
          kind: 'home',
          path: '/Users/a',
          complete: true,
          asset_count: 0,
          reason: '',
          observed_at: '',
        },
      ]),
    ).toBe('complete');
  });
});
