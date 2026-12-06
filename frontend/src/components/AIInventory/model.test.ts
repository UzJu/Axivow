import { describe, expect, it } from 'vitest';
import type { EndpointAsset } from '@/pages/endpoints/service';
import {
  endpointCoverageLimitations,
  endpointCoverageOverview,
  endpointCoverageState,
  groupAgents,
  groupComponentCount,
  groupInstallationSurfaces,
  groupInstallState,
  groupVersionError,
  installationSurfaceLabel,
  isInstallationSurface,
  isProblemEndpointStatus,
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

  it('does not treat an agent not_found coverage gap as unreadable', () => {
    const product = groupAgents(
      [],
      [asset({ asset_id: 'c1', permission_state: 'not_found' })],
    ).find((group) => group.id === 'claude-code');
    expect(product ? groupInstallState(product) : '').toBe('config-only');
  });

  it('does not treat non-agent coverage gaps as install evidence', () => {
    const product = groupAgents(
      [],
      [
        asset({
          asset_id: 'c1',
          asset_type: 'prompt',
          permission_state: 'permission_denied',
          source_key: 'prompt:AGENTS.md',
        }),
      ],
    ).find((group) => group.id === 'claude-code');
    expect(product ? groupInstallState(product) : '').toBe('config-only');
  });
});

describe('problem endpoint states', () => {
  it('counts upgrade_failed as a problem but not the transient rollback state', () => {
    expect(isProblemEndpointStatus('upgrade_failed')).toBe(true);
    expect(isProblemEndpointStatus('offline')).toBe(true);
    // rollback 是 Agent 正在回退的瞬时过程状态，与 upgrading 一样不计入异常。
    expect(isProblemEndpointStatus('rollback')).toBe(false);
    expect(isProblemEndpointStatus('upgrading')).toBe(false);
    expect(isProblemEndpointStatus(undefined)).toBe(false);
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

  it('explains how many scopes are incomplete and why', () => {
    const scopes = [
      {
        agent_product: 'cline',
        scope_key: 'home:C:\\Users\\a',
        kind: 'home',
        path: 'C:\\Users\\a',
        complete: false,
        asset_count: 0,
        reason: '不可读来源：permission_denied AppData/Roaming/Code',
        observed_at: '',
      },
      {
        agent_product: 'cline',
        scope_key: 'project:C:\\repo',
        kind: 'project',
        path: 'C:\\repo',
        complete: true,
        asset_count: 2,
        reason: '',
        observed_at: '',
      },
      {
        agent_product: 'cline',
        scope_key: 'project:D:\\other',
        kind: 'project',
        path: 'D:\\other',
        complete: false,
        asset_count: 0,
        reason: '',
        observed_at: '',
      },
    ];
    expect(endpointCoverageOverview(scopes)).toEqual({
      incomplete: 2,
      total: 3,
      firstReason: '不可读来源：permission_denied AppData/Roaming/Code',
    });
    expect(endpointCoverageOverview(undefined)).toEqual({
      incomplete: 0,
      total: 0,
      firstReason: '未报告原因',
    });
  });

  it('is limited when only unsupported scopes remain', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
          path: '', complete: false, asset_count: 0, reason: 'platform',
          observed_at: '', outcome: 'unsupported',
        },
        {
          agent_product: 'claude-code', scope_key: 'home:/a', kind: 'home',
          path: '/a', complete: true, asset_count: 2, reason: '',
          observed_at: '', outcome: 'complete',
        },
      ]),
    ).toBe('limited');
  });

  it('ignores not_applicable scopes', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
          path: '', complete: false, asset_count: 0, reason: 'not installed',
          observed_at: '', outcome: 'not_applicable',
        },
      ]),
    ).toBe('complete');
  });

  it('prefers a real gap over limitations', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
          path: '', complete: false, asset_count: 0, reason: 'platform',
          observed_at: '', outcome: 'unsupported',
        },
        {
          agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
          path: '', complete: false, asset_count: 0, reason: 'documents unknown',
          observed_at: '', outcome: 'partial',
        },
      ]),
    ).toBe('partial');
  });

  it('treats outcome=complete with complete=false as a gap', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'x', scope_key: 'home:/a', kind: 'home',
          path: '/a', complete: false, asset_count: 0, reason: '',
          observed_at: '', outcome: 'complete',
        },
      ]),
    ).toBe('partial');
  });

  it('counts only unsupported scopes as limitations', () => {
    const result = endpointCoverageLimitations([
      {
        agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
        path: '', complete: false, asset_count: 0, reason: 'platform',
        observed_at: '', outcome: 'unsupported',
      },
      {
        agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
        path: '', complete: false, asset_count: 0, reason: 'not installed',
        observed_at: '', outcome: 'not_applicable',
      },
    ]);
    expect(result.count).toBe(1);
    expect(result.firstReason).toBe('platform');
  });
});
