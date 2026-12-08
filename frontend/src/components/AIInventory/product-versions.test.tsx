import { expect, it } from 'vitest';
import { render } from 'vitest-browser-react';
import { App } from 'antd';
import { page } from 'vitest/browser';
import { ProductVersions } from './product-versions';
import type { EndpointInventory } from '@/pages/endpoints/service';

it('renders user-helper version source label', async () => {
  const inventory: EndpointInventory = {
    endpoint: {
      id: 'ep-1',
      hostname: 'test-host',
      os: 'windows',
      architecture: 'amd64',
      status: 'online',
      agent_version: '0.5.0',
    } as EndpointInventory['endpoint'],
    assets: [],
    coverage: [],
    probes: [],
    runtime_versions_status: 'observed',
    runtime_versions: [
      {
        agent_product: 'antigravity',
        agent_instance_id: 'instance-1',
        session_id: 'session-1',
        surface: 'cli',
        product_version: '1.5.26',
        version_source: 'user-helper',
        observed_at: '2026-12-07T00:00:00Z',
      },
    ],
  };
  render(
    <App>
      <ProductVersions inventory={inventory} />
    </App>,
  );
  await expect
    .element(page.getByText('用户态 Helper 采集'))
    .toBeVisible();
});

it('renders unknown channel status with clear hint', async () => {
  const inventory: EndpointInventory = {
    endpoint: {
      id: 'ep-2',
      hostname: 'test-host-2',
      os: 'linux',
      architecture: 'arm64',
      status: 'online',
      agent_version: '0.5.0',
    } as EndpointInventory['endpoint'],
    assets: [],
    coverage: [],
    probes: [],
    channel_versions: [
      {
        agent_product: 'deepseek-harness',
        distribution: 'cli',
        channel: 'npm',
        version: '',
        status: 'unknown',
        checked_at: '2026-12-07T00:00:00Z',
      },
    ],
  };
  render(
    <App>
      <ProductVersions inventory={inventory} />
    </App>,
  );
  await expect
    .element(page.getByText('暂无公开版本源'))
    .toBeVisible();
});
