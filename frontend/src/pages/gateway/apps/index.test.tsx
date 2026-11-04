import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';

vi.mock('antd-style', () => ({
  createStyles: () => () => ({
    styles: new Proxy({}, { get: () => '' }),
    cx: (...args: unknown[]) => args.filter(Boolean).join(' '),
    theme: {},
  }),
}));

import { render } from 'vitest-browser-react';
import GatewayAppsPage from './index';

const api = vi.hoisted(() => ({
  listKeys: vi.fn(),
  getUsage: vi.fn(),
  createKey: vi.fn(),
  disableKey: vi.fn(),
  request: vi.fn(),
  navigate: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  request: api.request,
  useNavigate: () => api.navigate,
}));

vi.mock('@/services/axivow/gateway', () => ({
  listKeys: api.listKeys,
  getUsage: api.getUsage,
  createKey: api.createKey,
  disableKey: api.disableKey,
}));

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listKeys.mockResolvedValue({
    items: [
      {
        key_id: 'k1',
        app_id: 'real-e2e',
        allowed_models: ['gpt-5'],
        disabled: false,
      },
    ],
  });
  api.getUsage.mockResolvedValue({
    requests: 12,
    tokens: 340,
    ttft_ms: 200,
    blocked: 1,
  });
  api.request.mockImplementation((url: string) =>
    Promise.resolve({ items: url.includes('providers') ? [] : [] }),
  );
});

describe('GatewayAppsPage', () => {
  it('shows the real key and the upstream setup warning when no route exists', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('real-e2e')).toBeVisible();
    await expect.element(page.getByText('k1').first()).toBeVisible();
    await expect.element(page.getByText('还没有配置转发路由')).toBeVisible();
    await expect.element(page.getByText('接入流程')).toBeVisible();
    await expect
      .element(page.getByText('0 条', { exact: false }))
      .toBeVisible();
  });

  it('switches to the passthrough explanation', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByText('透传接入').click();
    await expect.element(page.getByText('还没有透传路由')).toBeVisible();
    await expect.element(page.getByText('保留客户端原始 Header', { exact: false })).toBeVisible();
  });
});
