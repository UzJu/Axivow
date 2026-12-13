import { describe, expect, it } from 'vitest';
import type { EndpointAsset } from '@/pages/endpoints/service';
import { agentIcons } from './icons';
import {
  endpointCoverageOverview,
  endpointCoverageState,
  groupAgents,
  groupComponentCount,
  groupInstallationSurfaces,
  groupInstallState,
  groupSurfaceVersions,
  groupVersionError,
  installationSurfaceLabel,
  isInstallationSurface,
  productName,
  scopeLabel,
  scopeReasonLabel,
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

  it('does not create a product from a not_found agent coverage gap', () => {
    const groups = groupAgents(
      [],
      [asset({ asset_id: 'c1', permission_state: 'not_found' })],
    );
    expect(
      groups.find((group) => group.id === 'claude-code'),
    ).toBeUndefined();
  });

  it('keeps not_found gaps under a product that has observed evidence', () => {
    const groups = groupAgents(
      [asset({ asset_id: 'a1', metadata: { surface: 'cli' } })],
      [asset({ asset_id: 'c1', permission_state: 'not_found' })],
    );
    const product = groups.find((group) => group.id === 'claude-code');
    expect(product?.coverage.map((item) => item.asset_id)).toEqual(['c1']);
  });

  it('does not create a product from a coverage-only summary', () => {
    const groups = groupAgents(
      [],
      [],
      [{ agent_product: 'antigravity', asset_count: 0, coverage_count: 2 }],
    );
    expect(
      groups.find((group) => group.id === 'antigravity'),
    ).toBeUndefined();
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
});

describe('antigravity & multi-surface support', () => {
  it('registers antigravity product, icon, and qoder-cn icon', () => {
    expect(productName('antigravity')).toBe('Antigravity');
    expect(agentIcons.antigravity?.url).toBe('/icons/agents/antigravity.svg');
    expect(agentIcons['qoder-cn']?.url).toBe('/icons/agents/qoder.svg');
  });

  it('maps antigravity and deepseek-harness scope labels', () => {
    expect(scopeLabel('antigravity-install:/opt/agy')).toBe('Antigravity 安装');
    expect(scopeLabel('antigravity-config:~/.gemini/config')).toBe(
      'Antigravity 配置',
    );
    expect(scopeLabel('antigravity-mcp:~/.gemini/config/mcp_config.json')).toBe(
      'Antigravity MCP',
    );
    expect(scopeLabel('antigravity-skills:~/.gemini/config/skills')).toBe(
      'Antigravity Skills',
    );
    expect(scopeLabel('antigravity-plugins:~/.gemini/config/plugins')).toBe(
      'Antigravity 插件',
    );
    expect(scopeLabel('antigravity-hooks:~/.gemini/config/hooks.json')).toBe(
      'Antigravity Hook',
    );
    expect(scopeLabel('antigravity-models:~/.gemini/settings.json')).toBe(
      'Antigravity 模型',
    );
    expect(scopeLabel('antigravity-custom:foo')).toBe('Antigravity');
    expect(scopeLabel('deepseek-harness-install:/usr/bin/dsh')).toBe(
      'DeepSeek Harness 安装',
    );
    expect(scopeLabel('deepseek-harness-skills:~/.dsh/skills')).toBe(
      'DeepSeek Harness Skills',
    );
    expect(scopeLabel('deepseek-harness-other:x')).toBe('DeepSeek Harness');
  });

  it('extracts per-surface versions for multi-surface products', () => {
    const groups = groupAgents(
      [
        asset({
          asset_id: 'agy-cli',
          agent_product: 'antigravity',
          source_path: 'C:/Users/demo/AppData/Local/agy/bin/agy.exe',
          metadata: { surface: 'cli', product_version: '1.5.25' },
        }),
        asset({
          asset_id: 'agy-desktop',
          agent_product: 'antigravity',
          source_path:
            'C:/Users/demo/AppData/Local/Programs/antigravity/Antigravity.exe',
          metadata: { surface: 'desktop', product_version: '44.9.1' },
        }),
      ],
      [],
      [
        {
          agent_product: 'antigravity',
          product_version: '1.5.25',
          asset_count: 2,
          coverage_count: 0,
        },
      ],
    );
    const agy = groups.find((g) => g.id === 'antigravity');
    expect(agy ? groupSurfaceVersions(agy) : []).toEqual([
      {
        surface: 'cli',
        surfaceLabel: 'CLI',
        version: '1.5.25',
        path: 'C:/Users/demo/AppData/Local/agy/bin/agy.exe',
      },
      {
        surface: 'desktop',
        surfaceLabel: '桌面',
        version: '44.9.1',
        path: 'C:/Users/demo/AppData/Local/Programs/antigravity/Antigravity.exe',
      },
    ]);
  });

  it('consumes products[].installations from backend inventory summary', () => {
    const groups = groupAgents(
      [
        asset({
          asset_id: 'agy-skill',
          asset_type: 'skill',
          name: 'pptx',
          agent_product: 'antigravity',
          source_path: 'C:/Users/demo/.gemini/antigravity-cli/skills/pptx/SKILL.md',
          metadata: {},
        }),
      ],
      [],
      [
        {
          agent_product: 'antigravity',
          product_version: '1.5.25',
          asset_count: 3,
          coverage_count: 0,
          installations: [
            {
              surface: 'cli',
              version: '1.5.25',
              install_path: 'C:/Users/demo/AppData/Local/agy/bin/agy.exe',
            },
            {
              surface: 'desktop',
              version: '44.9.1',
              install_path:
                'C:/Users/demo/AppData/Local/Programs/antigravity/Antigravity.exe',
            },
          ],
        },
      ],
    );
    const agy = groups.find((g) => g.id === 'antigravity');
    if (!agy) throw new Error('expected antigravity group');
    expect(groupInstallState(agy)).toBe('installed');
    expect(groupInstallationSurfaces(agy)).toEqual([
      { key: 'cli', label: 'CLI', count: 1 },
      { key: 'desktop', label: '桌面', count: 1 },
    ]);
    expect(groupSurfaceVersions(agy)).toEqual([
      {
        surface: 'cli',
        surfaceLabel: 'CLI',
        version: '1.5.25',
        path: 'C:/Users/demo/AppData/Local/agy/bin/agy.exe',
      },
      {
        surface: 'desktop',
        surfaceLabel: '桌面',
        version: '44.9.1',
        path: 'C:/Users/demo/AppData/Local/Programs/antigravity/Antigravity.exe',
      },
    ]);
  });

  it('maps all antigravity/dsh scopes and scope reason codes', () => {
    expect(scopeLabel('antigravity-surface:cli:C:/agy')).toBe(
      'Antigravity 运行表面',
    );
    expect(scopeLabel('antigravity-project:workspace:C:/repo')).toBe(
      'Antigravity 项目',
    );
    expect(scopeLabel('deepseek-harness-profiles:C:/dsh')).toBe(
      'DeepSeek Harness 配置档案',
    );
    expect(scopeLabel('deepseek-harness-runtime:inst1')).toBe(
      'DeepSeek Harness 运行时',
    );
    expect(scopeReasonLabel('invalid_asset_text')).toBe(
      '部分资产文本含非法字符',
    );
  });
});
