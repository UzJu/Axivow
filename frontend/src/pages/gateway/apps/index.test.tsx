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
  createKey: vi.fn(),
  disableKey: vi.fn(),
  listAudit: vi.fn(),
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
  createKey: api.createKey,
  disableKey: api.disableKey,
  listAudit: api.listAudit,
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
  api.disableKey.mockResolvedValue({ published: true });
  api.listAudit.mockResolvedValue({ items: [] });
  api.createKey.mockResolvedValue({
    key: { key_id: 'k2', app_id: 'new-app' },
    secret: 'axg_secret',
    published: true,
  });
  api.request.mockImplementation(() => Promise.resolve({ items: [] }));
});

describe('GatewayAppsPage', () => {
  it('shows the real key and the missing-route hint when no route exists', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('real-e2e')).toBeVisible();
    await expect.element(page.getByText('k1').first()).toBeVisible();
    await expect.element(page.getByText('转发路由未配置')).toBeVisible();
    await expect
      .element(page.getByRole('tab', { name: '虚拟 Key' }))
      .toBeVisible();
  });

  it('switches to the passthrough route table', async () => {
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

  it('filters request records by the selected passthrough route', async () => {
    api.request.mockImplementation((url: string) => {
      if (url.includes('providers')) {
        return Promise.resolve({
          items: [
            { id: 'deepseek', base_url: 'https://api.deepseek.com/anthropic' },
          ],
        });
      }
      if (url.includes('routes')) {
        return Promise.resolve({
          items: [
            {
              id: 'rt_deepseek',
              hosts: ['*'],
              paths: ['/v1/messages'],
              protocol: 'anthropic',
              provider: 'deepseek',
              auth_mode: 'passthrough',
            },
          ],
        });
      }
      return Promise.resolve({ items: [] });
    });

    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByText('透传接入').click();
    await page.getByRole('button', { name: '查看请求' }).click();
    expect(api.navigate).toHaveBeenCalledWith(
      '/gateway/requests?route_id=rt_deepseek&route_label=deepseek',
    );
  });

  it('queries recent requests by route id in the route drawer', async () => {
    api.request.mockImplementation((url: string) => {
      if (url.includes('providers')) {
        return Promise.resolve({
          items: [
            { id: 'deepseek', base_url: 'https://api.deepseek.com/anthropic' },
          ],
        });
      }
      if (url.includes('routes')) {
        return Promise.resolve({
          items: [
            {
              id: 'rt_deepseek',
              hosts: ['*'],
              paths: ['/v1/messages'],
              protocol: 'anthropic',
              provider: 'deepseek',
              auth_mode: 'passthrough',
            },
          ],
        });
      }
      return Promise.resolve({ items: [] });
    });

    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByText('透传接入').click();
    await page.getByRole('button', { name: '接入示例' }).click();
    await expect.element(page.getByText('接入示例 · deepseek')).toBeVisible();
    await vi.waitFor(() =>
      expect(api.listAudit).toHaveBeenCalledWith({
        route_id: 'rt_deepseek',
        limit: 1,
      }),
    );
    await page.getByRole('button', { name: '查看请求记录' }).click();
    expect(api.navigate).toHaveBeenCalledWith(
      '/gateway/requests?route_id=rt_deepseek&route_label=deepseek',
    );
  });

  it('reports a successful disable together with its publish', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '更多操作' }).first().click();
    await page.getByText('禁用', { exact: true }).last().click();
    await page
      .getByRole('dialog')
      .getByRole('button', { name: /禁\s*用/ })
      .click();
    await expect.element(page.getByText('已禁用并发布')).toBeVisible();
  });

  it('shows the key name and impact before disabling, and the backend error on failure', async () => {
    api.disableKey.mockRejectedValue({
      response: { data: { error: 'publish_failed' } },
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '更多操作' }).first().click();
    await page.getByText('禁用', { exact: true }).last().click();
    await expect
      .element(page.getByText('禁用 Key「k1」？').last())
      .toBeVisible();
    await expect
      .element(page.getByText('HTTP 401 invalid_api_key', { exact: false }))
      .toBeVisible();
    await page
      .getByRole('dialog')
      .getByRole('button', { name: /禁\s*用/ })
      .click();
    await expect
      .element(
        page.getByText(
          '禁用失败：自动发布到网关失败（publish_failed），变更未生效',
        ),
      )
      .toBeVisible();
    await expect
      .element(page.getByText('已禁用并发布'))
      .not.toBeInTheDocument();
  });

  it('opens an Anthropic example with Base URL, path, model and no requests', async () => {
    api.listKeys.mockResolvedValue({
      items: [
        {
          key_id: 'k-deepseek',
          name: 'deepseek-test',
          app_id: 'local-app',
          group: 'local',
          allowed_models: ['deepseek-v4-flash'],
        },
      ],
    });
    api.request.mockImplementation((url: string) => {
      if (url.includes('providers')) {
        return Promise.resolve({
          items: [{ id: 'deepseek', base_url: 'https://api.deepseek.com/v1' }],
        });
      }
      if (url.includes('routes')) {
        return Promise.resolve({
          items: [
            {
              hosts: ['*'],
              paths: ['/v1/messages'],
              protocol: 'anthropic',
              provider: 'deepseek',
              auth_mode: 'virtual',
            },
          ],
        });
      }
      return Promise.resolve({ items: [] });
    });
    api.listAudit.mockResolvedValue({ items: [] });

    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '接入示例' }).click();

    await expect
      .element(page.getByText('接入示例 · deepseek-test'))
      .toBeVisible();
    await expect
      .element(
        page.getByText('https://<gateway-host>:8443', { exact: false }).first(),
      )
      .toBeVisible();
    await expect.element(page.getByText('未读取到部署地址')).toBeVisible();
    await expect.element(page.getByText('anthropic').first()).toBeVisible();
    await expect.element(page.getByText('/v1/messages').first()).toBeVisible();
    await expect
      .element(page.getByText('deepseek-v4-flash').first())
      .toBeVisible();
    await expect.element(page.getByText('Anthropic SDK')).toBeVisible();
    await expect.element(page.getByText('暂无请求')).toBeVisible();
    await expect.element(page.getByText('Key 信息')).toBeVisible();
  });

  it('shows the latest request failure in the drawer', async () => {
    api.listAudit.mockResolvedValue({
      items: [
        {
          event_id: 'evt-1',
          occurred_at: '2026-12-01T10:00:00Z',
          http_status: 502,
          decision: 'allow',
          model: 'gpt-5',
          latency_ms: 1200,
        },
      ],
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '接入示例' }).click();
    await expect.element(page.getByText('最近请求失败')).toBeVisible();
    await expect.element(page.getByText('502')).toBeVisible();
  });

  it('navigates directly to requests filtered by the current Key ID', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '查看请求' }).click();
    expect(api.navigate).toHaveBeenCalledWith(
      '/gateway/requests?q=k1&scope=key',
    );
  });

  it('shows a disabled key without management actions', async () => {
    api.listKeys.mockResolvedValue({
      items: [
        {
          key_id: 'k-off',
          name: 'disabled-test',
          allowed_models: ['gpt-5'],
          disabled: true,
        },
      ],
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('已禁用')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '更多操作' }))
      .not.toBeInTheDocument();
  });

  it('reports that a new key was created and published', async () => {
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /创建虚拟 Key/ }).click();
    await page.getByPlaceholder('例如 support-bot').fill('new-app');
    await page
      .getByRole('dialog')
      .getByRole('button', { name: /创\s*建/ })
      .click();
    await expect
      .element(page.getByText('Key 已创建并发布到网关'))
      .toBeVisible();
    await expect.element(page.getByText('虚拟 Key 已创建')).toBeVisible();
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
      .element(page.getByText('转发路由未配置'))
      .not.toBeInTheDocument();
  });

  it('shows load errors and retry instead of an empty state', async () => {
    api.listKeys.mockRejectedValue({
      response: { data: { error: 'keys_unavailable' } },
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('加载虚拟 Key 失败')).toBeVisible();
    await expect
      .element(page.getByText('keys_unavailable', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('创建后在此管理 Key', { exact: false }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /用量与健康/ }))
      .toBeVisible();
  });

  it('explains when a route path cannot be mapped to a protocol', async () => {
    api.request.mockImplementation((url: string) => {
      if (url.includes('routes')) {
        return Promise.resolve({
          items: [
            {
              hosts: ['*'],
              paths: ['/custom-endpoint'],
              provider: 'custom',
              auth_mode: 'virtual',
            },
          ],
        });
      }
      return Promise.resolve({ items: [] });
    });
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '接入示例' }).click();
    await expect
      .element(page.getByText('无法从路由确认协议', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('认证头：', { exact: false }))
      .not.toBeInTheDocument();
  });

  it('shows a fallback message when the request record query fails', async () => {
    api.listAudit.mockRejectedValue({});
    await render(
      <AntApp>
        <GatewayAppsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '接入示例' }).click();
    await expect.element(page.getByText('查询失败')).toBeVisible();
    await expect.element(page.getByText('请求记录加载失败')).toBeVisible();
  });

  it('applies group and status filters even when the search box is empty', () => {
    const items = [
      { key_id: 'k1', app_id: 'app-a', group: 'group-a' },
      { key_id: 'k2', app_id: 'app-b', group: 'group-b' },
      {
        key_id: 'k3',
        app_id: 'app-c',
        group: 'group-b',
        expires_at: '2020-01-01T00:00:00Z',
      },
    ];
    expect(filterKeys(items, '', 'group-b').map((item) => item.key_id)).toEqual(
      ['k2', 'k3'],
    );
    expect(filterKeys(items, '', '')).toHaveLength(3);
    expect(filterKeys(items, 'app-a', 'group-b')).toHaveLength(0);
    expect(
      filterKeys(items, '', '', 'expired').map((item) => item.key_id),
    ).toEqual(['k3']);
    expect(filterKeys(items, '', '', 'enabled')).toHaveLength(2);
  });
});
