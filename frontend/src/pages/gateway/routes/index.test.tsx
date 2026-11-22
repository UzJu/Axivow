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
  request: vi.fn(),
  listProviders: vi.fn(),
  replaceProviders: vi.fn(),
  replaceRoutes: vi.fn(),
  publishPolicy: vi.fn(),
  getPolicyStatus: vi.fn(),
  getCredentialStatus: vi.fn(),
  putCredential: vi.fn(),
  navigate: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  request: api.request,
  useNavigate: () => api.navigate,
  useSearchParams: () => [new URLSearchParams(), () => {}],
  // 页面按 gateway:write 控制写按钮；测试默认授予写权限。
  useModel: () => ({
    initialState: {
      currentUser: { permissions: ['gateway:read', 'gateway:write'] },
    },
  }),
  Link: ({ to, children }: { to: string; children: unknown }) => (
    <a href={to}>{children as never}</a>
  ),
}));

vi.mock('@/services/axivow/gateway', () => ({
  listProviders: api.listProviders,
  replaceProviders: api.replaceProviders,
  replaceRoutes: api.replaceRoutes,
  publishPolicy: api.publishPolicy,
  getPolicyStatus: api.getPolicyStatus,
  getCredentialStatus: api.getCredentialStatus,
  putCredential: api.putCredential,
}));

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listProviders.mockResolvedValue({ items: [] });
  api.request.mockResolvedValue({ items: [] });
  api.getPolicyStatus.mockResolvedValue({
    version: 'v1',
    published_at: '2026-11-01T00:00:00Z',
    dirty: false,
  });
});

describe('GatewayRoutesPage', () => {
  it('shows empty states when no provider or route exists', async () => {
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );
    await expect
      .element(page.getByRole('heading', { name: '尚未配置 Provider' }))
      .toBeVisible();
    await expect
      .element(page.getByRole('heading', { name: '尚未配置路由' }))
      .toBeVisible();
  });

  it('shows real route fields and no fabricated rate-limit or enabled columns', async () => {
    api.request.mockResolvedValue({
      items: [
        {
          hosts: ['api.openai.com'],
          paths: ['/v1/chat/completions'],
          protocol: 'openai',
          provider: 'openai-prod',
          streaming_profile: 'experience',
          auth_mode: 'virtual',
        },
      ],
    });
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );

    await expect.element(page.getByText('openai-prod')).toBeVisible();
    await expect.element(page.getByText('虚拟 Key')).toBeVisible();
    await expect.element(page.getByText('已发布 v1')).toBeVisible();
    await expect.element(page.getByText('限流')).not.toBeInTheDocument();
    await expect.element(page.getByText('启用')).not.toBeInTheDocument();
    await expect.element(page.getByText('RPM')).not.toBeInTheDocument();
  });

  it('warns about unpublished changes and clears the warning after publishing', async () => {
    api.getPolicyStatus.mockResolvedValue({
      version: 'v1',
      published_at: null,
      dirty: true,
    });
    api.publishPolicy.mockResolvedValue({
      revision: 2,
      version: 'v2',
      signature: 'sig',
    });
    await render(
      <AntApp>
        <GatewayRoutesPage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('有未发布变更，网关尚未生效'))
      .toBeVisible();

    api.getPolicyStatus.mockResolvedValue({
      version: 'v2',
      published_at: '2026-11-12T00:00:00Z',
      dirty: false,
    });
    await page.getByRole('button', { name: '发布到网关' }).click();

    await expect
      .element(page.getByText('策略已发布：版本 v2'))
      .toBeVisible();
    await expect
      .element(page.getByText('有未发布变更，网关尚未生效'))
      .not.toBeInTheDocument();
  });
});
