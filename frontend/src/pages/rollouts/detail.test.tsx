import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  getRollout: vi.fn(),
  listRolloutTargets: vi.fn(),
  rolloutAction: vi.fn(),
  listEndpointGroups: vi.fn(),
  listUserReferences: vi.fn(),
  permissions: [
    'endpoints:read',
    'endpoints:update',
    'references:read',
  ] as string[],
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

vi.mock('@/services/axivow/references', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/references')>();
  return {
    ...actual,
    listUserReferences: api.listUserReferences,
  };
});

vi.mock('./service', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./service')>();
  return {
    ...actual,
    listEndpointGroups: api.listEndpointGroups,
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
  created_by: 'u1',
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
      target_count: 1,
      verified_count: 1,
      failed_count: 0,
    },
    {
      id: 'w2',
      rollout_id: 'r1',
      seq: 2,
      percent: 40,
      status: 'active',
      started_at: '2026-11-22T01:20:00Z',
      completed_at: null,
      target_count: 2,
      verified_count: 0,
      failed_count: 1,
    },
    {
      id: 'w3',
      rollout_id: 'r1',
      seq: 3,
      percent: 50,
      status: 'pending',
      started_at: null,
      completed_at: null,
      target_count: 0,
      verified_count: 0,
      failed_count: 0,
    },
  ],
  target_counts: { pending: 1, verified: 1, failed: 1 },
};

const targets = [
  {
    id: 't1',
    rollout_id: 'r1',
    wave_id: 'w2',
    endpoint_id: 'ep-1',
    hostname: 'mac-failed',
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
  },
  {
    id: 't2',
    rollout_id: 'r1',
    wave_id: 'w1',
    endpoint_id: 'ep-2',
    hostname: 'mac-verified',
    os: 'darwin',
    arch: 'arm64',
    from_version: '0.4.6',
    status: 'verified',
    stage: 'applying',
    action_id: 'a2',
    offered_at: '2026-11-22T01:01:00Z',
    restarted_at: '2026-11-22T01:05:00Z',
    verified_at: '2026-11-22T01:10:00Z',
    updated_at: '2026-11-22T01:10:00Z',
  },
  {
    id: 't3',
    rollout_id: 'r1',
    wave_id: 'w2',
    endpoint_id: 'ep-3',
    hostname: 'linux-pending',
    os: 'linux',
    arch: 'amd64',
    from_version: '0.4.6',
    status: 'pending',
    action_id: '',
    offered_at: null,
    restarted_at: null,
    verified_at: null,
    updated_at: '2026-11-22T01:21:00Z',
  },
];

beforeEach(async () => {
  await page.viewport(1440, 1400);
  vi.clearAllMocks();
  api.permissions = ['endpoints:read', 'endpoints:update', 'references:read'];
  api.getRollout.mockResolvedValue(detail);
  api.listRolloutTargets.mockImplementation(
    async (_id: string, params: { wave_id?: string; status?: string } = {}) => {
      const items = targets.filter(
        (target) =>
          (!params.wave_id || target.wave_id === params.wave_id) &&
          (!params.status || target.status === params.status),
      );
      return { items, next_cursor: null, total: items.length };
    },
  );
  api.listEndpointGroups.mockResolvedValue({
    items: [
      { id: 'g1', name: '办公区 Mac', created_at: '2026-11-01T00:00:00Z' },
    ],
    next_cursor: null,
  });
  api.listUserReferences.mockResolvedValue({
    items: [
      {
        id: 'u1',
        username: 'admin',
        display_name: '管理员',
        role: 'platform_admin',
        disabled: false,
      },
    ],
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
  it('renders summary, accurate progress, per-wave stats and terminal stages', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0').first()).toBeVisible();
    await expect.element(page.getByText('办公区 Mac')).toBeVisible();
    await expect.element(page.getByText('管理员')).toBeVisible();
    await expect.element(page.getByText('第 1 批').first()).toBeVisible();
    await expect.element(page.getByText('40%').first()).toBeVisible();
    // 进度只来自 target_counts：verified 才计入已验证。
    await expect
      .element(page.getByText('1/3 已验证 · 1 待投递 · 1 失败'))
      .toBeVisible();
    // 批次台数与已验证/失败由服务端批次统计直接返回；0 台批次就地标注。
    await expect.element(page.getByText('无目标终端')).toBeVisible();
    await expect
      .element(page.getByText('1 / 0', { exact: false }))
      .toBeVisible();
    // 终端优先显示主机名；没有名称时回退到端点 ID。
    await expect.element(page.getByText('mac-failed')).toBeVisible();
    await expect.element(page.getByText('artifact_missing')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /推进下一批/ }))
      .toBeVisible();
  });

  it('filters the terminal table by clicking a wave', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );
    await expect.element(page.getByText('mac-verified')).toBeVisible();

    // 第 2 批只包含失败和待投递终端，已验证的 mac-verified 属于第 1 批。
    await page.getByRole('row', { name: /40%/ }).click();
    await expect
      .element(page.getByText('mac-verified'))
      .not.toBeInTheDocument();
    await expect.element(page.getByText('mac-failed')).toBeVisible();
    await expect.element(page.getByText('筛选中')).toBeVisible();
    // 批次筛选由服务端 wave_id 参数执行，不在前端过滤整表。
    expect(api.listRolloutTargets).toHaveBeenCalledWith(
      'r1',
      expect.objectContaining({ wave_id: 'w2' }),
    );
  });

  it('explains an active plan with zero delivered targets without fabricating a cause', async () => {
    api.getRollout.mockResolvedValue({
      ...detail,
      target_counts: { pending: 3 },
    });
    api.listRolloutTargets.mockResolvedValue({
      items: targets.map((target) => ({ ...target, status: 'pending' })),
      next_cursor: null,
    });
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect
      .element(
        page.getByText('第 2 批已激活，但尚无终端进入投递', { exact: false }),
      )
      .toBeVisible();
    await expect
      .element(page.getByText('接口未返回具体调度原因', { exact: false }))
      .toBeVisible();
  });

  it('opens a receipt drawer with the full error and timestamps', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );
    await expect.element(page.getByText('mac-failed')).toBeVisible();
    await page.getByText('mac-failed').click();

    await expect.element(page.getByText('终端执行回执')).toBeVisible();
    await expect
      .element(page.getByText('下载制品 404', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByText('a1', { exact: false })).toBeVisible();
  });

  it('renders the summary and terminal table on a narrow viewport', async () => {
    await page.viewport(820, 1000);
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('计划摘要')).toBeVisible();
    await expect
      .element(page.getByRole('columnheader', { name: '当前阶段' }))
      .toBeVisible();
    await expect.element(page.getByText('mac-failed')).toBeVisible();
  });

  it('hides action buttons without endpoints:update', async () => {
    api.permissions = ['endpoints:read', 'references:read'];
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('mac-failed')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /暂\s*停/ }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /推进下一批/ }))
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
    // 动作响应本身就是详情信封，页面直接用它刷新。
    await expect
      .element(page.getByText('计划已暂停：窗口外暂停', { exact: false }))
      .toBeVisible();
  });

  it('surfaces the rollback rejection instead of a success toast', async () => {
    api.rolloutAction.mockRejectedValue({
      response: {
        data: {
          code: 'no_verified_targets',
          message: '没有可回滚的已验证端点',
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
      .element(page.getByText('没有可回滚的已验证端点'))
      .toBeVisible();
    await expect
      .element(page.getByText('计划级回滚请求已提交', { exact: false }))
      .not.toBeInTheDocument();
  });
});
