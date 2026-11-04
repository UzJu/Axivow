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
  getCredentialStatus: vi.fn(),
  putCredential: vi.fn(),
  navigate: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  request: api.request,
  useNavigate: () => api.navigate,
  useSearchParams: () => [new URLSearchParams(), () => {}],
  Link: ({ to, children }: { to: string; children: unknown }) => (
    <a href={to}>{children as never}</a>
  ),
}));

vi.mock('@/services/axivow/gateway', () => ({
  listProviders: api.listProviders,
  replaceProviders: api.replaceProviders,
  replaceRoutes: api.replaceRoutes,
  publishPolicy: api.publishPolicy,
  getCredentialStatus: api.getCredentialStatus,
  putCredential: api.putCredential,
}));

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listProviders.mockResolvedValue({ items: [] });
  api.request.mockResolvedValue({ items: [] });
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
});
