import { expect, it, vi } from 'vitest';
import { App } from 'antd';
import EndpointsPage from '@/pages/endpoints';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { EndpointInventory } from '@/pages/endpoints/service';

const mocks = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('@umijs/max', async (original) => {
  const { useState } = await import('react');
  return {
    ...(await original<typeof import('@umijs/max')>()),
    request: mocks.request,
    useSearchParams: () => useState(() => new URLSearchParams()),
  };
});

it('loads versions only from the endpoint drawer version tab', async () => {
  const observed = '2026-12-04T17:00:00Z';
  const runtime = {
    agent_product: 'codex',
    surface: 'cli',
    protocol_version: 'v1',
    observed_at: observed,
  };
  const endpoint = {
    id: 'machine-a', hostname: 'fixture-machine', os: 'windows',
    architecture: 'amd64', status: 'online', agent_version: '0.4.1',
  } as EndpointInventory['endpoint'];
  const base: EndpointInventory = {
    endpoint,
    assets: [], coverage: [], probes: [],
  };
  const inventory: EndpointInventory = {
    ...base,
    install_versions: ['2.1.328', '2.1.329'].map((version) => ({
      id: version,
      agent_product: 'claude-code',
      surface: 'cli',
      location: `D:/install/${version}/claude.exe`,
      canonical: true,
      identity_source: 'claude-signed-pe',
      version_source: 'claude-npm-manifest',
      observed_at: observed,
      time_source: 'endpoint',
      product_version: version,
    })),
    runtime_versions_status: 'observed',
    runtime_versions: [
      {
        ...runtime,
        session_id: 'session-a',
        agent_instance_id: 'a',
        product_version: '0.173.0',
      },
      {
        ...runtime,
        session_id: 'session-b',
        agent_instance_id: 'b',
        product_version: '0.174.0',
      },
      {
        ...runtime,
        session_id: 'session-c',
        agent_instance_id: 'c',
        agent_product: 'kilocode',
      },
    ],
    channel_versions: [
      {
        agent_product: 'codex',
        distribution: 'cli',
        channel: 'latest',
        version: '0.175.0',
        status: 'cached',
        confirmed_at: observed,
        checked_at: '2026-12-04T18:00:00Z',
      },
    ],
  };
  let resolveVersions!: (value: EndpointInventory) => void;
  const delayed = new Promise<EndpointInventory>((resolve) => { resolveVersions = resolve; });
  const defaultURL = '/api/v1/endpoints/machine-a/inventory';
  const versionsURL = `${defaultURL}?include_versions=true&include_probes=false`;
  mocks.request.mockImplementation(async (url: string) => {
    switch (url) {
      case '/api/v1/inventory/stats': return { status_counts: {}, model_classes: {} };
      case '/api/v1/endpoints': return { items: [endpoint], next_cursor: null, total: 1 };
      case defaultURL: return base;
      case versionsURL: return delayed;
      default: return { items: [] };
    }
  });
  await page.viewport(1440, 1000);
  render(<App><EndpointsPage /></App>);
  await page.getByRole('button', { name: 'fixture-machine' }).click();
  const drawer = page.getByRole('dialog');
  await expect.element(drawer.getByRole('tab', { name: '资产 · 0 个产品' })).toBeVisible();
  const inventoryURLs = () => mocks.request.mock.calls.map(([url]) => url)
    .filter((url) => url.startsWith(defaultURL));
  expect(inventoryURLs()).toEqual([defaultURL]);
  await drawer.getByRole('tab', { name: 'Agent 版本' }).click();
  await expect.element(drawer.getByText('正在加载版本')).toBeVisible();
  expect(inventoryURLs()).toEqual([defaultURL, versionsURL]);
  resolveVersions(inventory);
  for (const text of [
    'Axivow Agent 0.4.1',
    'D:/install/2.1.328/claude.exe',
    'D:/install/2.1.329/claude.exe',
    '2.1.328',
    '2.1.329',
    '0.173.0',
    '0.174.0',
    '0.175.0',
    'v1',
    '未知',
    '缓存，上游查询失败',
  ]) {
    await expect
      .element(drawer.getByText(text, { exact: true }).first())
      .toBeVisible();
  }
});
