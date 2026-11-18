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
import ToolGrantsPage from './index';

const api = vi.hoisted(() => ({
  listToolGrants: vi.fn(),
  createToolGrant: vi.fn(),
  revokeToolGrant: vi.fn(),
  setSearchParams: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: { currentUser: { permissions: ['tools:write'] } },
  }),
  useSearchParams: () => [new URLSearchParams(), api.setSearchParams],
  // phase-1 的页面额外拉取 Agent 实例 / 产品建议；这里返回空列表即可。
  request: async () => ({ items: [] }),
}));

vi.mock('@/services/axivow/tool-grants', () => ({
  listToolGrants: api.listToolGrants,
  createToolGrant: api.createToolGrant,
  revokeToolGrant: api.revokeToolGrant,
}));

const baseGrant = {
  id: 'g1',
  principal_type: 'agent' as const,
  principal_id: 'install-1',
  product: 'claude-code',
  tool_pattern: 'Bash',
  allowed_actions: ['execute' as const],
  effect: 'allow' as const,
  resource_scope: {},
  constraints: { ttl_seconds: 600 },
  source: 'policy' as const,
  expires_at: '2026-11-14T02:00:00Z',
  created_at: '2026-11-13T01:00:00Z',
};

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listToolGrants.mockResolvedValue({ items: [baseGrant] });
  api.createToolGrant.mockResolvedValue({
    ...baseGrant,
    id: 'g2',
    expires_at: '2026-11-14T03:00:00Z',
  });
});

describe('ToolGrantsPage TTL wording', () => {
  it('shows the server-computed expiry in the list, not only the TTL', async () => {
    await render(
      <AntApp>
        <ToolGrantsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('install-1').first()).toBeVisible();
    // 列表展示最终到期时间（由后端计算），而不是用户填写的 TTL。
    await expect.element(page.getByText(/11-1[34]/).first()).toBeVisible();
  });

  it('labels TTL as the grant validity and points at the expiry column', async () => {
    await render(
      <AntApp>
        <ToolGrantsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /新建授权|创建授权/ }).click();
    await expect
      .element(page.getByText(/TTL 是授权有效期/))
      .toBeVisible();
    await expect
      .element(page.getByText(/最终到期以列表/))
      .toBeVisible();
  });

});
