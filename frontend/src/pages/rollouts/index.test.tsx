import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  listRollouts: vi.fn(),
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

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return { ...actual, listRollouts: api.listRollouts };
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
};

const pausedRollout = {
  ...baseRollout,
  id: 'r2',
  target_version: '0.6.0',
  status: 'paused',
  pause_reason: '错误率超过阈值',
  started_at: '2026-11-22T02:00:00Z',
};

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.permissions = ['endpoints:read', 'endpoints:update'];
  api.listRollouts.mockResolvedValue({
    items: [activeRollout, pausedRollout],
    next_cursor: null,
    total: 2,
  });
});

describe('RolloutsPage', () => {
  it('renders only list API data: status, versions and pause reason', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect.element(page.getByText('v0.4.6')).toBeVisible();
    await expect.element(page.getByText('进行中')).toBeVisible();
    await expect.element(page.getByText('已暂停')).toBeVisible();
    await expect.element(page.getByText('错误率超过阈值')).toBeVisible();
    // 列表项不返回波次与目标计数，缺失字段显示占位而不是推断进度。
    await expect.element(page.getByText('—').first()).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /创建升级计划/ }))
      .toBeVisible();
  });

  it('does not fabricate progress or wave data the list API does not return', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect.element(page.getByRole('progressbar')).not.toBeInTheDocument();
    await expect.element(page.getByText('已验证')).not.toBeInTheDocument();
    await expect.element(page.getByText('个失败')).not.toBeInTheDocument();
    await expect.element(page.getByText(/第 2 波/)).not.toBeInTheDocument();
    await expect
      .element(page.getByRole('columnheader', { name: '进度' }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('columnheader', { name: '当前波次' }))
      .not.toBeInTheDocument();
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
