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
  const scopes = [
    scope({ scope_key: 'a', outcome: 'unsupported', complete: false, reason: 'platform' }),
    scope({ scope_key: 'b', outcome: 'not_applicable', complete: false, reason: 'not installed' }),
    scope({ scope_key: 'c', complete: false, reason: 'read failed' }),
    scope({ scope_key: 'd', complete: true }),
  ];

  it('renders complete and partial statuses with scope reasons', async () => {
    await render(
      <AntApp>
        <DiscoveryScopeTable scopes={scopes} />
      </AntApp>,
    );
    await expect.element(page.getByText('platform', { exact: true })).toBeVisible();
    await expect.element(page.getByText('not installed', { exact: true })).toBeVisible();
    await expect.element(page.getByText('read failed', { exact: true })).toBeVisible();
    await expect.element(page.getByText('部分', { exact: true }).first()).toBeVisible();
    await expect.element(page.getByText('完整', { exact: true })).toBeVisible();
  });

  it('marks incomplete scopes with is-gap and complete scopes with is-ok', async () => {
    await render(
      <AntApp>
        <DiscoveryScopeTable scopes={scopes} />
      </AntApp>,
    );
    const partial = page.getByText('部分', { exact: true }).first().element() as HTMLElement;
    const partialSignal = partial.closest('.inventory-signal') as HTMLElement | null;
    expect(partialSignal?.className).toContain('is-gap');

    const complete = page.getByText('完整', { exact: true }).element() as HTMLElement;
    const completeSignal = complete.closest('.inventory-signal') as HTMLElement | null;
    expect(completeSignal?.className).toContain('is-ok');
  });
});
