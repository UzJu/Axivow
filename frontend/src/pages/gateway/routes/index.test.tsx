import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import GatewayRoutesPage from './index';

vi.mock('antd-style', () => ({
  createStyles: () => () => ({
    styles: new Proxy({}, { get: () => '' }),
    cx: (...args: unknown[]) => args.filter(Boolean).join(' '),
    theme: {},
  }),
}));

const api = vi.hoisted(() => ({
  listRoutes: vi.fn(),
  listProviders: vi.fn(),
  replaceProviders: vi.fn(),
  replaceRoutes: vi.fn(),
  publishPolicy: vi.fn(),
  getPolicyStatus: vi.fn(),
  getCredentialStatus: vi.fn(),
  putCredential: vi.fn(),
  navigate: vi.fn(),
  searchParams: new URLSearchParams(),
}));

const intl = {
  formatMessage: (
    descriptor: { id: string; defaultMessage?: string },
    values?: Record<string, string | number>,
  ) => {
    let text = descriptor.defaultMessage ?? descriptor.id;
    if (values) {
      for (const [key, value] of Object.entries(values)) {
        text = text.replaceAll(`{${key}}`, String(value));
      }
    }
    return text;
  },
};

vi.mock('@umijs/max', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@umijs/max')>();
  return {
    ...actual,
    useNavigate: () => api.navigate,
    useSearchParams: () => [api.searchParams, vi.fn()],
    // 页面按 gateway:write 控制写按钮；测试默认授予写权限。
    useModel: () => ({
      initialState: {
        currentUser: { permissions: ['gateway:read', 'gateway:write'] },
      },
    }),
    Link: ({ to, children }: { to: string; children: unknown }) => (
      <a href={to}>{children as never}</a>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
    getLocale: () => 'zh-CN',
  };
});

vi.mock('@/services/axivow/gateway', () => ({
  listRoutes: api.listRoutes,
  listProviders: api.listProviders,
  replaceProviders: api.replaceProviders,
  replaceRoutes: api.replaceRoutes,
  publishPolicy: api.publishPolicy,
  getPolicyStatus: api.getPolicyStatus,
  getCredentialStatus: api.getCredentialStatus,
  putCredential: api.putCredential,
}));

const sampleRoute = {
  hosts: ['127.0.0.1', 'localhost'],
  paths: ['/v1/messages'],
  protocol: 'anthropic',
  provider: 'deepseek',
  streaming_profile: 'experience',
  auth_mode: 'virtual' as const,
};

const sampleProvider = {
  id: 'deepseek',
  base_url: 'https://api.deepseek.com/anthropic',
  auth_header: 'x-api-key',
  credential_ref: 'deepseek',
};

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.searchParams = new URLSearchParams();
  api.listProviders.mockResolvedValue({ items: [] });
  api.listRoutes.mockResolvedValue({ items: [] });
  api.getCredentialStatus.mockResolvedValue({ configured: true });
  api.getPolicyStatus.mockResolvedValue({
    version: '2',
    published_at: '2026-12-05T20:33:30+08:00',
    dirty: false,
  });
});

describe('GatewayRoutesPage', () => {
  it('shows a single empty state when no provider or route exists', async () => {
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );
    await expect.element(page.getByText('还没有路由')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /添加上游服务/ }).first())
      .toBeVisible();

    await page.getByRole('tab', { name: '上游服务' }).click();
    await expect
      .element(page.getByRole('table').getByText('还没有上游服务'))
      .toBeVisible();
  });

  it('renders the configured route with readable entry, upstream and protocol', async () => {
    api.listProviders.mockResolvedValue({ items: [sampleProvider] });
    api.listRoutes.mockResolvedValue({ items: [sampleRoute] });
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );

    const table = page.getByRole('table');
    await expect.element(table.getByText('127.0.0.1, localhost')).toBeVisible();
    await expect.element(table.getByText('/v1/messages')).toBeVisible();
    await expect.element(table.getByText('deepseek')).toBeVisible();
    await expect
      .element(table.getByText('https://api.deepseek.com/anthropic'))
      .toBeVisible();
    await expect.element(table.getByText('上游 API 地址')).toBeVisible();
    await expect.element(table.getByText('Anthropic')).toBeVisible();
    await expect.element(table.getByText('虚拟 Key')).toBeVisible();
    await expect.element(table.getByText('流畅')).toBeVisible();
    await expect.element(page.getByText('已发布 · 版本 #2')).toBeVisible();
    await expect.element(page.getByText('experience')).not.toBeInTheDocument();
    await expect.element(page.getByText('限流')).not.toBeInTheDocument();
    await expect.element(page.getByText('启用')).not.toBeInTheDocument();
  });

  it('shows unpublished changes in the toolbar and publishes after confirmation', async () => {
    api.listProviders.mockResolvedValue({ items: [sampleProvider] });
    api.listRoutes.mockResolvedValue({ items: [sampleRoute] });
    api.getPolicyStatus.mockResolvedValueOnce({
      version: '2',
      published_at: '2026-12-05T20:33:30+08:00',
      dirty: true,
    });
    api.getPolicyStatus.mockResolvedValue({
      version: '3',
      published_at: '2026-12-05T21:00:00+08:00',
      dirty: false,
    });
    api.publishPolicy.mockResolvedValue({
      revision: 3,
      version: '3',
      signature: 'sig',
    });
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );

    await expect.element(page.getByText('有未发布变更')).toBeVisible();
    await page.getByRole('button', { name: /发\s*布/ }).click();
    await expect.element(page.getByText('发布配置')).toBeVisible();
    await page.getByRole('button', { name: '确认发布' }).click();

    await expect.element(page.getByText('发布成功：版本 #3')).toBeVisible();
    await expect.element(page.getByText('已发布 · 版本 #3')).toBeVisible();
    await expect
      .element(page.getByText('有未发布变更'))
      .not.toBeInTheDocument();
  });

  it('opens the upstream tab and links back to routes filtered by provider', async () => {
    api.listProviders.mockResolvedValue({ items: [sampleProvider] });
    api.listRoutes.mockResolvedValue({ items: [sampleRoute] });
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );

    await page.getByRole('tab', { name: '上游服务' }).click();
    await expect
      .element(page.getByRole('table').getByText('已配置'))
      .toBeVisible();
    await expect
      .element(page.getByRole('table').getByText('1 条'))
      .toBeVisible();
    await page.getByRole('button', { name: /1 条/ }).click();
    await expect
      .element(page.getByRole('table').getByText('/v1/messages'))
      .toBeVisible();
  });

  it('preselects the passthrough filter from the URL', async () => {
    api.searchParams = new URLSearchParams('auth_mode=passthrough');
    api.listProviders.mockResolvedValue({ items: [sampleProvider] });
    api.listRoutes.mockResolvedValue({
      items: [
        sampleRoute,
        {
          ...sampleRoute,
          auth_mode: 'passthrough',
          paths: ['/v1/passthrough'],
        },
      ],
    });
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('table').getByText('/v1/passthrough'))
      .toBeVisible();
    await expect
      .element(page.getByRole('table').getByText('/v1/messages'))
      .not.toBeInTheDocument();
    expect(api.navigate).toHaveBeenCalledWith('/gateway/routes', {
      replace: true,
    });
  });
});
