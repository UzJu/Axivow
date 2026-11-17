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
import GatewayAppsPage, { filterKeys } from './index';

const api = vi.hoisted(() => ({
  listKeys: vi.fn(),
  getUsage: vi.fn(),
  createKey: vi.fn(),
  disableKey: vi.fn(),
  request: vi.fn(),
  navigate: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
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
  api.disableKey.mockResolvedValue({ published: true });
  api.createKey.mockResolvedValue({
    key: { key_id: 'k2', app_id: 'new-app' },
    secret: 'axg_secret',
    published: true,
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
    await expect
      .element(page.getByRole('tab', { name: '虚拟 Key 接入' }))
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
    await expect
      .element(page.getByText('保留客户端原始 Header', { exact: false }))
      .toBeVisible();
  });

  it('reports a successful disable together with its publish', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /禁\s*用/ }).first().click();
    await page.getByRole('button', { name: /禁\s*用/ }).last().click();
    await expect.element(page.getByText('已禁用并发布')).toBeVisible();
  });

  it('shows the backend error instead of a success message when disable publish fails', async () => {
    api.disableKey.mockRejectedValue({
      response: { data: { error: 'publish_failed' } },
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /禁\s*用/ }).first().click();
    await page.getByRole('button', { name: /禁\s*用/ }).last().click();
    await expect
      .element(
        page.getByText('禁用失败：自动发布到网关失败（publish_failed），变更未生效'),
      )
      .toBeVisible();
    await expect.element(page.getByText('已禁用并发布')).not.toBeInTheDocument();
  });

  it('reports that a new key was created and published', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /创建 Key/ }).click();
    await page.getByPlaceholder('例如 support-bot').fill('new-app');
    await page
      .getByRole('dialog')
      .getByRole('button', { name: /创\s*建/ })
      .click();
    await expect
      .element(page.getByText('Key 已创建并发布到网关'))
      .toBeVisible();
  });

  it('does not report missing routes when the routes request fails', async () => {
    api.request.mockImplementation((url: string) =>
      url.includes('routes')
        ? Promise.reject({ response: { status: 500 } })
        : Promise.resolve({ items: [] }),
    );
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('real-e2e')).toBeVisible();
    await expect
      .element(page.getByText('还没有配置转发路由'))
      .not.toBeInTheDocument();
  });

  it('shows load errors and retry instead of an empty state or fake zero usage', async () => {
    api.listKeys.mockRejectedValue({
      response: { data: { error: 'keys_unavailable' } },
    });
    api.getUsage.mockRejectedValue({
      response: { data: { error: 'usage_unavailable' } },
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('加载虚拟 Key 失败'))
      .toBeVisible();
    await expect
      .element(page.getByText('keys_unavailable', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('尚未创建虚拟 Key'))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByText('用量接口加载失败', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByRole('button', { name: /重\s*试/ })).toBeVisible();
    await expect
      .element(
        page.getByText('配额按网关实例计算，多副本有效总量 = 单实例配额 × 副本数。'),
      )
      .toBeVisible();
  });

  it('applies the group filter even when the search box is empty', () => {
    const items = [
      { key_id: 'k1', app_id: 'app-a', group: 'group-a' },
      { key_id: 'k2', app_id: 'app-b', group: 'group-b' },
    ];
    expect(filterKeys(items, '', 'group-b').map((item) => item.key_id)).toEqual(
      ['k2'],
    );
    expect(filterKeys(items, '', '')).toHaveLength(2);
    expect(filterKeys(items, 'app-a', 'group-b')).toHaveLength(0);
  });
});
