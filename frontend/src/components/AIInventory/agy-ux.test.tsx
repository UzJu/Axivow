import { App } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import EndpointsPage from '@/pages/endpoints';
import type {
  EndpointAsset,
  EndpointInventory,
} from '@/pages/endpoints/service';
import {
  AgentGroupCard,
  CoverageTable,
  DiscoveryScopeTable,
  EndpointInventoryView,
  InventoryStats,
  ProductTag,
} from './index';
import { groupAgents } from './model';
import { ProductVersions } from './product-versions';

const mocks = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('@umijs/max', async (original) => {
  const { useState } = await import('react');
  return {
    ...(await original<typeof import('@umijs/max')>()),
    request: mocks.request,
    useSearchParams: () => useState(() => new URLSearchParams()),
  };
});

function makeAsset(overrides: Partial<EndpointAsset>): EndpointAsset {
  return {
    asset_id: 'a1',
    asset_type: 'agent',
    name: 'Agent',
    source_scope: 'antigravity-install:C:/agy',
    source_key: 'install',
    source_path: 'C:/agy/agy.exe',
    permission_state: 'observed',
    state: 'observed',
    agent_product: 'antigravity',
    ...overrides,
  };
}

describe('AIInventory agy & UX enhancements', () => {
  it('renders multi-surface versions on AgentGroupCard and marks config-only', async () => {
    const groups = groupAgents([
      makeAsset({
        asset_id: 'agy-cli',
        source_path: 'C:/Users/demo/AppData/Local/agy/bin/agy.exe',
        metadata: { surface: 'cli', product_version: '1.5.25' },
      }),
      makeAsset({
        asset_id: 'agy-desktop',
        source_path: 'C:/Users/demo/AppData/Local/Programs/antigravity/Antigravity.exe',
        metadata: { surface: 'desktop', product_version: '44.9.1' },
      }),
      makeAsset({
        asset_id: 'cline-cfg',
        asset_type: 'prompt',
        name: '.clinerules',
        agent_product: 'cline',
        source_path: 'C:/repo/.clinerules',
        metadata: {},
      }),
    ]);
    const agy = groups.find((g) => g.id === 'antigravity');
    const cline = groups.find((g) => g.id === 'cline');
    if (!agy || !cline) throw new Error('expected antigravity and cline groups');
    render(
      <App>
        <AgentGroupCard group={agy} />
        <AgentGroupCard group={cline} />
      </App>,
    );
    await expect.element(page.getByText('CLI v1.5.25')).toBeVisible();
    await expect.element(page.getByText('桌面 v44.9.1')).toBeVisible();
    await expect.element(page.getByText('仅配置')).toBeVisible();
  });

  it('renders ProductTag with icons for antigravity and qoder-cn and config-only badge', async () => {
    render(
      <App>
        <ProductTag product="antigravity" />
        <ProductTag product="qoder-cn" installState="config-only" />
      </App>,
    );
    await expect.element(page.getByText('Antigravity')).toBeVisible();
    await expect.element(page.getByText('Qoder CLI（国内版）')).toBeVisible();
    await expect.element(page.getByText('仅配置')).toBeVisible();
  });

  it('groups identical coverage gaps in CoverageTable', async () => {
    const gaps = [
      makeAsset({
        asset_id: 'g1',
        asset_type: 'skill',
        name: 'broken-skill',
        permission_state: 'permission_denied',
        source_scope: 'antigravity-skills',
        source_path: '/a/SKILL.md',
        metadata: { reason: 'EACCES' },
      }),
      makeAsset({
        asset_id: 'g2',
        asset_type: 'skill',
        name: 'broken-skill',
        permission_state: 'permission_denied',
        source_scope: 'antigravity-skills',
        source_path: '/b/SKILL.md',
        metadata: { reason: 'EACCES' },
      }),
    ];
    render(
      <App>
        <CoverageTable assets={gaps} />
      </App>,
    );
    await expect.element(page.getByText('×2')).toBeVisible();
    await expect.element(page.getByText('2 / 2 条（已折叠为 1 组）')).toBeVisible();
  });

  it('renders ProductTag inside DiscoveryScopeTable and shows Risk tab by default in EndpointInventoryView', async () => {
    mocks.request.mockResolvedValue({ items: [] });
    const inventory: EndpointInventory = {
      endpoint: {
        id: 'ep-1',
        hostname: 'win-host',
        os: 'windows',
        architecture: 'amd64',
        status: 'online',
        agent_version: '0.5.0',
      } as EndpointInventory['endpoint'],
      assets: [
        makeAsset({
          asset_id: 'agy-cli',
          metadata: { surface: 'cli', product_version: '1.5.25' },
        }),
        makeAsset({
          asset_id: 'cline-cfg',
          asset_type: 'prompt',
          name: '.clinerules',
          agent_product: 'cline',
        }),
      ],
      coverage: [],
      probes: [],
      discovery_scopes: [
        {
          agent_product: 'antigravity',
          scope_key: 'user:~/.gemini/config',
          kind: 'home',
          path: 'C:/Users/demo/.gemini/config',
          complete: true,
          asset_count: 3,
          reason: '',
          observed_at: '2026-12-06T00:00:00Z',
        },
      ],
    };
    render(
      <App>
        <EndpointInventoryView inventory={inventory} />
        <DiscoveryScopeTable scopes={inventory.discovery_scopes ?? []} />
        <InventoryStats
          endpoints={1}
          agents={2}
          installedAgents={1}
          configOnlyAgents={1}
        />
      </App>,
    );
    await expect.element(page.getByRole('tab', { name: '风险' })).toBeVisible();
    await expect.element(page.getByText('已安装 1 · 仅配置 1').first()).toBeVisible();
  });

  it('shows multi-surface fallback and missing channel notice in ProductVersions', async () => {
    const inventory: EndpointInventory = {
      endpoint: {
        id: 'ep-2',
        hostname: 'win-host-2',
        os: 'windows',
        architecture: 'amd64',
        status: 'online',
        agent_version: '0.5.0',
      } as EndpointInventory['endpoint'],
      assets: [
        makeAsset({
          asset_id: 'agy-cli',
          source_path: 'C:/agy/agy.exe',
          metadata: { surface: 'cli', product_version: '1.5.25' },
        }),
        makeAsset({
          asset_id: 'agy-desktop',
          source_path: 'C:/Programs/antigravity/Antigravity.exe',
          metadata: { surface: 'desktop', product_version: '44.9.1' },
        }),
      ],
      coverage: [],
      probes: [],
    };
    render(
      <App>
        <ProductVersions inventory={inventory} />
      </App>,
    );
    await expect.element(page.getByText('已安装版本（本机安装面）')).toBeVisible();
    await expect.element(page.getByText('1.5.25')).toBeVisible();
    await expect.element(page.getByText('44.9.1')).toBeVisible();
    await expect
      .element(page.getByText('Antigravity：暂无官方渠道对比'))
      .toBeVisible();
  });

  it('folds AI Agent tags on EndpointsPage and includes Antigravity in filter', async () => {
    mocks.request.mockImplementation(async (url: string) => {
      if (url === '/api/v1/inventory/stats') {
        return {
          endpoints: 1,
          status_counts: { online: 1 },
          agent_products: ['antigravity', 'claude-code', 'codex'],
          unattributed: 0,
          components: { skill: 1 },
          model_total: 0,
          model_relay: 0,
          model_classes: {},
        };
      }
      if (url.startsWith('/api/v1/endpoints/inventory-summary')) {
        return {
          items: [
            {
              endpoint_id: 'ep-1',
              assets: [
                makeAsset({
                  asset_id: 'a1',
                  agent_product: 'antigravity',
                  metadata: { surface: 'cli', product_version: '1.5.25' },
                }),
                makeAsset({
                  asset_id: 'a2',
                  agent_product: 'claude-code',
                  metadata: { surface: 'cli', product_version: '2.1.0' },
                }),
                makeAsset({
                  asset_id: 'a3',
                  asset_type: 'prompt',
                  name: 'AGENTS.md',
                  agent_product: 'codex',
                }),
              ],
              coverage: [],
              scopes: [],
            },
          ],
        };
      }
      if (url.startsWith('/api/v1/endpoints')) {
        return {
          items: [
            {
              id: 'ep-1',
              hostname: 'agy-host',
              os: 'windows',
              architecture: 'amd64',
              status: 'online',
              agent_version: '0.5.0',
              last_heartbeat_at: '2026-12-06T00:00:00Z',
              spool_depth: 0,
            },
          ],
          next_cursor: null,
          total: 1,
        };
      }
      return { items: [] };
    });
    await page.viewport(1280, 900);
    render(
      <App>
        <EndpointsPage />
      </App>,
    );
    await expect.element(page.getByRole('button', { name: 'agy-host' })).toBeVisible();
    await expect.element(page.getByText('+1')).toBeVisible();
  });

  it('renders DiscoveryScopeTable with localized invalid_asset_text reason', async () => {
    render(
      <App>
        <DiscoveryScopeTable
          scopes={[
            {
              agent_product: 'deepseek-harness',
              scope_key: 'deepseek-harness-profile:C:/dsh/profiles/default',
              kind: 'profile',
              path: 'C:/dsh/profiles/default',
              complete: false,
              asset_count: 1,
              reason: 'invalid_asset_text',
              observed_at: '2026-12-06T00:00:00Z',
            },
          ]}
        />
      </App>,
    );
    await expect.element(page.getByText('部分资产文本含非法字符')).toBeVisible();
  });
});
