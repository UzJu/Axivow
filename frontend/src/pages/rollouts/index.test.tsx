import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  listRollouts: vi.fn(),
  listAgentReleases: vi.fn(),
  navigate: vi.fn(),
  permissions: ['endpoints:read', 'endpoints:update'] as string[],
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: { currentUser: { permissions: api.permissions } },
  }),
  useNavigate: () => api.navigate,
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, listAgentReleases: api.listAgentReleases };
});

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return {
    ...actual,
    listRollouts: api.listRollouts,
  };
});

import RolloutsPage from './index';

const baseRollout = {
  scope: { type: 'group', group_ids: ['g1'] },
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: null,
  window_end: null,
  created_at: '2026-11-22T00:00:00Z',
  completed_at: null,
  group_names: ['办公区 Mac'],
} as const;

const activeRollout = {
  ...baseRollout,
  id: 'r1',
  target_version: '0.5.0',
  rollback_version: '0.4.6',
  status: 'active',
  pause_reason: '',
  created_by: 'admin',
  started_at: '2026-11-22T01:00:00Z',
  target_counts: { pending: 1, offered: 1, verified: 0, failed: 0 },
  waves: [
    {
      id: 'w1',
      rollout_id: 'r1',
      seq: 1,
      percent: 50,
      status: 'active' as const,
      started_at: '2026-11-22T01:00:00Z',
      completed_at: null,
      target_count: 2,
      verified_count: 0,
      failed_count: 0,
    },
  ],
};

const pausedRollout = {
  ...baseRollout,
  id: 'r2',
  target_version: '0.6.0',
  status: 'paused',
  pause_reason: 'failure_threshold_exceeded',
  started_at: '2026-11-22T02:00:00Z',
  target_counts: { pending: 2, verified: 0, failed: 0 },
  waves: [
    {
      id: 'w2',
      rollout_id: 'r2',
      seq: 1,
      percent: 50,
      status: 'active' as const,
      started_at: '2026-11-22T02:00:00Z',
      completed_at: null,
      target_count: 2,
      verified_count: 0,
      failed_count: 0,
    },
  ],
};

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.permissions = ['endpoints:read', 'endpoints:update'];
  api.listRollouts.mockImplementation(
    async (params: { status?: string; target_version?: string } = {}) => {
      const items = [activeRollout, pausedRollout].filter(
        (item) =>
          (!params.status || item.status === params.status) &&
          (!params.target_version ||
            item.target_version === params.target_version),
      );
      return { items, next_cursor: null, total: items.length };
    },
  );
  api.listAgentReleases.mockResolvedValue({
    items: [
      { version: '0.5.0', os: 'darwin', arch: 'arm64' },
      { version: '0.6.0', os: 'darwin', arch: 'arm64' },
    ],
  });
});

describe('RolloutsPage', () => {
  it('renders progress and group names straight from the list response', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect.element(page.getByText('v0.6.0')).toBeVisible();
    await expect.element(page.getByText('进行中')).toBeVisible();
    await expect.element(page.getByText('已暂停')).toBeVisible();
    // 设备组名称与终端数都来自列表项，不再请求详情或设备组目录。
    await expect.element(page.getByText('办公区 Mac').first()).toBeVisible();
    await expect.element(page.getByText('目标终端 2 台').first()).toBeVisible();
    await expect
      .element(page.getByText('第 1 批进行中 · 1 待投递'))
      .toBeVisible();
    await expect
      .element(page.getByText('失败率超过阈值，已自动暂停'))
      .toBeVisible();
    await expect
      .element(page.getByText('0/2 已验证 · 1 待投递 · 1 已投递 · 0 失败'))
      .toBeVisible();
    expect(api.listRollouts).toHaveBeenCalledTimes(1);
    await expect
      .element(page.getByRole('button', { name: /创建升级计划/ }))
      .toBeVisible();
  });

  it('shows a placeholder when the list omits progress', async () => {
    api.listRollouts.mockResolvedValue({
      items: [{ ...activeRollout, target_counts: undefined, waves: undefined }],
      next_cursor: null,
    });
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect.element(page.getByText('目标终端 —').first()).toBeVisible();
    await expect
      .element(page.getByRole('columnheader', { name: '验证进度' }))
      .toBeVisible();
    await expect
      .element(page.getByText('/ 已验证', { exact: false }))
      .not.toBeInTheDocument();
  });

  it('filters by target version on the server', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('v0.6.0')).toBeVisible();

    await page.getByRole('combobox', { name: '目标版本' }).click();
    await page.getByText('v0.5.0', { exact: true }).last().click();

    await expect
      .element(page.getByText('失败率超过阈值，已自动暂停'))
      .not.toBeInTheDocument();
    expect(api.listRollouts).toHaveBeenCalledWith(
      expect.objectContaining({ target_version: '0.5.0', limit: 10 }),
    );
  });

  it('hides the create entry without endpoints:update', async () => {
    api.permissions = ['endpoints:read'];
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /创建升级计划/ }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /查\s*看/ }).first())
      .toBeVisible();
  });

  it('shows an explicit empty state when there are no plans', async () => {
    api.listRollouts.mockResolvedValue({
      items: [],
      next_cursor: null,
      total: 0,
    });
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('还没有升级计划')).toBeVisible();
    await expect
      .element(page.getByText('升级计划加载失败'))
      .not.toBeInTheDocument();
  });

  it('reports a load failure instead of an empty plan list', async () => {
    api.listRollouts.mockRejectedValue(new Error('rollouts_unavailable'));
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('升级计划加载失败')).toBeVisible();
    await expect
      .element(page.getByText('rollouts_unavailable', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('还没有升级计划'))
      .not.toBeInTheDocument();
  });

  it('keeps the primary action and columns on a narrow viewport', async () => {
    await page.viewport(820, 900);
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('button', { name: /创建升级计划/ }))
      .toBeVisible();
    await expect
      .element(page.getByRole('columnheader', { name: '目标版本' }))
      .toBeVisible();
    await expect.element(page.getByText('v0.5.0')).toBeVisible();
  });

  it('navigates to the plan detail on 查看', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );
    await page
      .getByRole('button', { name: /查\s*看/ })
      .first()
      .click();
    expect(api.navigate).toHaveBeenCalledWith('/inventory/rollouts/r1');
  });
});
