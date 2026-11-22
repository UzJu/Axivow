import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  getRollout: vi.fn(),
  listRolloutTargets: vi.fn(),
  rolloutAction: vi.fn(),
  permissions: ['endpoints:read', 'endpoints:update'] as string[],
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: { currentUser: { permissions: api.permissions } },
  }),
  useParams: () => ({ id: 'r1' }),
  useNavigate: () => vi.fn(),
}));

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return {
    ...actual,
    getRollout: api.getRollout,
    listRolloutTargets: api.listRolloutTargets,
    rolloutAction: api.rolloutAction,
  };
});

import RolloutDetailPage from './detail';

const rollout = {
  id: 'r1',
  target_version: '0.5.0',
  rollback_version: '0.4.6',
  status: 'active',
  scope: { type: 'group', group_ids: ['g1'] },
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: null,
  window_end: null,
  pause_reason: '',
  created_at: '2026-11-22T00:00:00Z',
  started_at: '2026-11-22T01:00:00Z',
  completed_at: null,
};

const detail = {
  rollout,
  waves: [
    {
      id: 'w1',
      rollout_id: 'r1',
      seq: 1,
      percent: 10,
      status: 'completed',
      started_at: '2026-11-22T01:00:00Z',
      completed_at: '2026-11-22T01:20:00Z',
    },
    {
      id: 'w2',
      rollout_id: 'r1',
      seq: 2,
      percent: 40,
      status: 'active',
      started_at: '2026-11-22T01:20:00Z',
      completed_at: null,
    },
  ],
  target_counts: { pending: 1, verified: 3, failed: 1 },
};

const target = {
  id: 't1',
  rollout_id: 'r1',
  wave_id: 'w2',
  endpoint_id: 'ep-1',
  os: 'darwin',
  arch: 'arm64',
  from_version: '0.4.6',
  status: 'failed',
  stage: 'applying',
  error_code: 'artifact_missing',
  error_detail: '下载制品 404',
  action_id: 'a1',
  offered_at: null,
  restarted_at: null,
  verified_at: null,
  updated_at: '2026-11-22T02:00:00Z',
};

beforeEach(async () => {
  await page.viewport(1440, 1200);
  vi.clearAllMocks();
  api.permissions = ['endpoints:read', 'endpoints:update'];
  api.getRollout.mockResolvedValue(detail);
  api.listRolloutTargets.mockResolvedValue({
    items: [target],
    next_cursor: null,
    total: 1,
  });
  api.rolloutAction.mockResolvedValue({
    ...detail,
    rollout: {
      ...rollout,
      status: 'paused',
      pause_reason: '窗口外暂停',
    },
  });
});

describe('RolloutDetailPage', () => {
  it('renders waves, overall target counts and target rows from the detail APIs', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0').first()).toBeVisible();
    // 波次来自详情 waves：序号与比例都能看到。
    await expect.element(page.getByText('第 1 波').first()).toBeVisible();
    await expect.element(page.getByText('第 2 波').first()).toBeVisible();
    await expect.element(page.getByText('40%')).toBeVisible();
    // 进度与汇总来自 target_counts，而不是每波伪造计数。
    await expect
      .element(page.getByText('3/5 已验证，1 失败', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByText('已验证 3')).toBeVisible();
    await expect.element(page.getByText('ep-1')).toBeVisible();
    await expect.element(page.getByText('artifact_missing')).toBeVisible();
    await expect.element(page.getByText('darwin/arm64')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /推进下一波/ }))
      .toBeVisible();
    // API 不返回每波 target 计数，页面不能编造“N 台 / 已验证 N”。
    await expect
      .element(page.getByRole('columnheader', { name: '已验证' }))
      .not.toBeInTheDocument();
  });

  it('hides action buttons without endpoints:update', async () => {
    api.permissions = ['endpoints:read'];
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('ep-1')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /暂\s*停/ }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /推进下一波/ }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /计划级回滚/ }))
      .not.toBeInTheDocument();
  });

  it('does not read the plan without endpoints:read', async () => {
    api.permissions = ['endpoints:update'];
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('无权访问')).toBeVisible();
    expect(api.getRollout).not.toHaveBeenCalled();
    expect(api.listRolloutTargets).not.toHaveBeenCalled();
  });

  it('requires a reason before pausing and posts it', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: /暂\s*停/ }).click();
    await page.getByRole('button', { name: '确认执行' }).click();
    await expect.element(page.getByText('请填写原因')).toBeVisible();
    expect(api.rolloutAction).not.toHaveBeenCalled();

    await page.getByPlaceholder('操作原因（写入审计）').fill('窗口外暂停');
    await page.getByRole('button', { name: '确认执行' }).click();
    await expect
      .element(page.getByText('暂停请求已提交', { exact: false }))
      .toBeVisible();
    expect(api.rolloutAction).toHaveBeenCalledWith('r1', 'pause', {
      reason: '窗口外暂停',
    });
    // 动作响应本身是详情信封，页面直接用它刷新，而不是只发 toast。
    await expect.element(page.getByText('计划已暂停')).toBeVisible();
  });

  it('surfaces the 501 rollback error instead of a success toast', async () => {
    api.rolloutAction.mockRejectedValue({
      response: {
        data: {
          code: 'not_implemented',
          message: '计划级回滚尚未实现（HTTP 501）',
        },
      },
    });
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: /计划级回滚/ }).click();
    await page.getByPlaceholder('操作原因（写入审计）').fill('发布事故回滚');
    await page.getByRole('button', { name: '确认执行' }).click();

    await expect
      .element(page.getByText('计划级回滚尚未实现（HTTP 501）'))
      .toBeVisible();
    await expect
      .element(page.getByText('计划级回滚请求已提交', { exact: false }))
      .not.toBeInTheDocument();
  });
});
