import { App as AntApp } from 'antd';
import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { DiscoveryScope } from '@/pages/endpoints/service';
import { DiscoveryScopeTable } from './discovery-scopes';

function scope(overrides: Partial<DiscoveryScope>): DiscoveryScope {
  return {
    agent_product: 'cline',
    scope_key: 'k',
    kind: 'home',
    path: '/home/u',
    complete: true,
    asset_count: 0,
    reason: '',
    observed_at: '2026-12-06T00:00:00Z',
    ...overrides,
  };
}

describe('DiscoveryScopeTable outcome labels', () => {
  it('renders platform limitations and gaps separately', async () => {
    await render(
      <AntApp>
        <DiscoveryScopeTable
          scopes={[
            scope({ scope_key: 'a', outcome: 'unsupported', complete: false, reason: 'platform' }),
            scope({ scope_key: 'b', outcome: 'not_applicable', complete: false, reason: 'not installed' }),
            scope({ scope_key: 'c', complete: false, reason: 'read failed' }),
          ]}
        />
      </AntApp>,
    );
    await expect.element(page.getByText('平台不支持')).toBeVisible();
    await expect.element(page.getByText('不适用')).toBeVisible();
    await expect.element(page.getByText('部分')).toBeVisible();
  });
});
