import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  createRollout: vi.fn(),
  listAgentReleases: vi.fn(),
  listEndpointGroups: vi.fn(),
  onCreated: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: {
      currentUser: {
        permissions: ['endpoints:read', 'endpoints:update'],
      },
    },
  }),
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, listAgentReleases: api.listAgentReleases };
});

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return { ...actual, createRollout: api.createRollout };
});

vi.mock('./service', () => ({
  listEndpointGroups: api.listEndpointGroups,
}));

import CreateWizard, {
  buildCreateInput,
  PreflightScopeSummary,
  PreflightWaveTable,
} from './create-wizard';

const rollout = {
  id: 'r9',
  target_version: '0.5.0',
  rollback_version: '',
  status: 'active',
  scope: { type: 'group', group_ids: ['g1'] },
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: null,
  window_end: null,
  pause_reason: '',
  created_at: '2026-11-22T00:00:00Z',
  started_at: null,
  completed_at: null,
};

function preview(waveCounts: number[], total = 2) {
  return {
    total,
    by_os: { darwin: total },
    by_arch: { arm64: total },
    by_version: { '0.4.6': total },
    waves: waveCounts.map((endpoints, index) => ({
      seq: index + 1,
      endpoints,
    })),
  };
}

beforeEach(async () => {
  await page.viewport(1280, 1400);
  vi.resetAllMocks();
  api.listAgentReleases.mockResolvedValue({
    items: [
      { version: '0.5.0', os: 'darwin', arch: 'arm64' },
      { version: '0.4.6', os: 'darwin', arch: 'arm64' },
    ],
  });
  api.listEndpointGroups.mockResolvedValue({
    items: [
      { id: 'g1', name: '办公区 Mac', created_at: '2026-11-01T00:00:00Z' },
    ],
    next_cursor: null,
  });
  api.createRollout.mockResolvedValue({
    ok: false,
    issues: [
      {
        code: 'artifact_missing',
        message: 'windows/arm64 缺少 0.5.0 制品',
        endpoint_ids: ['ep-1', 'ep-2'],
      },
    ],
    preview: null,
  });
});

async function selectScope() {
  await page.getByRole('combobox', { name: '目标版本' }).click();
  await page.getByText('v0.5.0', { exact: true }).click();
  await page.getByRole('combobox', { name: '设备组' }).click();
  await page.getByText('办公区 Mac', { exact: true }).click();
  await userEvent.keyboard('{Escape}');
}

async function goToPreflight() {
  await selectScope();
  await page.getByRole('button', { name: '下一步' }).click();
  await expect
    .element(page.getByRole('spinbutton', { name: '第 1 批比例' }))
    .toBeVisible();
  await page.getByRole('button', { name: '下一步' }).click();
}

describe('buildCreateInput', () => {
  it('converts percent threshold to a fraction and keeps dry_run explicit', () => {
    const input = buildCreateInput(
      {
        target_version: '0.5.0',
        group_ids: ['g1'],
        waves: [{ percent: 10 }, { percent: 90 }],
        failure_threshold: 10,
        auto_advance: false,
      },
      true,
    );
    expect(input.failure_threshold).toBeCloseTo(0.1);
    expect(input.scope).toEqual({ type: 'group', group_ids: ['g1'] });
    expect(input.dry_run).toBe(true);
    expect(input.window_start).toBeUndefined();
  });
});

describe('PreflightScopeSummary', () => {
  it('shows skipped already-on-version endpoints from the preview count', async () => {
    await render(
      <PreflightScopeSummary
        result={{
          ok: true,
          issues: [],
          preview: { ...preview([1], 1), excluded_already_on_version: 2 },
        }}
      />,
    );
    // 候选终端与系统/架构/来源版本明细一致（后端 preview.total 已排除版本达标端点）；
    // 排除终端只计入 excluded_already_on_version 数量。
    await expect.element(page.getByText('1 台').first()).toBeVisible();
    await expect.element(page.getByText('2 台').first()).toBeVisible();
    await expect.element(page.getByText('3 台')).not.toBeInTheDocument();
    await expect
      .element(page.getByText('端点已在目标版本 · 2 台', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('自动跳过', { exact: false }))
      .toBeVisible();
  });

  it('shows candidates, upgradable and excluded counts with reasons', async () => {
    await render(
      <PreflightScopeSummary
        result={{
          ok: false,
          issues: [
            {
              code: 'already_on_version',
              message: '端点版本已不低于目标版本',
              endpoint_ids: ['ep-1', 'ep-2'],
            },
          ],
          preview: preview([0, 1, 1]),
        }}
      />,
    );
    await expect.element(page.getByText('候选终端')).toBeVisible();
    await expect.element(page.getByText('可升级终端')).toBeVisible();
    await expect.element(page.getByText('排除终端')).toBeVisible();
    await expect
      .element(page.getByText('端点已在目标版本 · 2 台', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('预检未通过', { exact: false }))
      .toBeVisible();
  });
});

describe('PreflightWaveTable', () => {
  it('marks a zero-target wave in place', async () => {
    await render(
      <PreflightWaveTable
        waves={[
          { seq: 1, percent: 10, endpoints: 0 },
          { seq: 2, percent: 40, endpoints: 1 },
        ]}
      />,
    );
    await expect.element(page.getByText('第 1 批')).toBeVisible();
    await expect.element(page.getByText('无目标终端').first()).toBeVisible();
    await expect.element(page.getByText('0 台').first()).toBeVisible();
    await expect.element(page.getByText('1 台')).toBeVisible();
  });
});

describe('CreateWizard', () => {
  it('runs dry_run at the confirm step and blocks creation when preflight fails', async () => {
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await goToPreflight();

    await expect
      .element(page.getByText('预检未通过', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('缺少目标版本制品', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('影响 2 台端点', { exact: false }))
      .toBeVisible();

    expect(api.createRollout.mock.calls[0][0]).toMatchObject({
      dry_run: true,
      target_version: '0.5.0',
      scope: { type: 'group', group_ids: ['g1'] },
      auto_advance: true,
    });
    await expect
      .element(page.getByRole('button', { name: '创建计划' }))
      .toBeDisabled();
    expect(api.onCreated).not.toHaveBeenCalled();
  });

  it('creates with dry_run=false after a clean preflight and shows 0/1/1', async () => {
    api.createRollout
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: preview([0, 1, 1]),
      })
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: null,
        rollout,
      });
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await goToPreflight();

    await expect.element(page.getByText('预检通过')).toBeVisible();
    // 2 台终端按 10/40/50 预检时，第 1 批为 0 台。
    await expect.element(page.getByText('无目标终端').last()).toBeVisible();
    await expect.element(page.getByText('0 台').last()).toBeVisible();
    await expect
      .element(page.getByText('第 1 批无目标终端', { exact: false }))
      .toBeVisible();

    await page.getByRole('button', { name: '创建计划' }).click();
    await expect
      .element(page.getByText('升级计划已创建', { exact: false }))
      .toBeVisible();
    expect(api.createRollout.mock.calls[1][0]).toMatchObject({
      dry_run: false,
      target_version: '0.5.0',
    });
    expect(api.onCreated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'r9' }),
    );
  });

  it('offers an explicit 50/50 split and requires a new preflight', async () => {
    api.createRollout
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: preview([0, 1, 1]),
      })
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: preview([1, 1]),
      });
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await goToPreflight();
    await expect
      .element(page.getByText('第 1 批无目标终端', { exact: false }))
      .toBeVisible();

    // 任何比例调整都由用户点击确认。
    await page.getByRole('button', { name: '改为两批各 50%' }).click();
    const first = page.getByRole('spinbutton', { name: '第 1 批比例' });
    await expect.element(first).toBeVisible();
    expect((first.elements()[0] as HTMLInputElement).value).toBe('50');

    await page.getByRole('button', { name: '下一步' }).click();
    await expect
      .element(page.getByText('预检通过', { exact: false }))
      .toBeVisible();
    expect(api.createRollout).toHaveBeenCalledTimes(2);
    // 50/50 下 2 台终端分为 1/1。
    expect(page.getByText('1 台').elements().length).toBeGreaterThanOrEqual(2);
  });

  it('discards a preflight response that lands after the form changed', async () => {
    let resolvePreflight: (value: unknown) => void = () => {};
    api.createRollout.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolvePreflight = resolve;
        }),
    );
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await goToPreflight();
    await vi.waitFor(() => expect(api.createRollout).toHaveBeenCalledTimes(1));

    await page.getByRole('spinbutton', { name: '第 1 批比例' }).fill('20');
    resolvePreflight({
      ok: true,
      issues: [],
      preview: preview([1, 1]),
    });

    await vi.waitFor(() =>
      expect(page.getByText('预检通过').elements()).toHaveLength(0),
    );
    await expect
      .element(page.getByRole('button', { name: '创建计划' }))
      .not.toBeInTheDocument();
    expect(api.createRollout).toHaveBeenCalledTimes(1);
  });

  it('shows issues from a 400 rollout_preflight_failed rejection', async () => {
    api.createRollout.mockRejectedValueOnce({
      response: {
        data: {
          code: 'rollout_preflight_failed',
          message: 'preflight failed',
          details: {
            issues: [
              {
                code: 'conflicting_rollout',
                message: 'ep-7 已在其他升级计划中',
                endpoint_ids: ['ep-7'],
              },
            ],
          },
        },
      },
    });
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await goToPreflight();

    await expect
      .element(
        page.getByText('端点已参与其他进行中的升级计划', { exact: false }),
      )
      .toBeVisible();
    await expect
      .element(page.getByText('ep-7 已在其他升级计划中', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '创建计划' }))
      .toBeDisabled();
    expect(api.createRollout).toHaveBeenCalledTimes(1);
    expect(api.onCreated).not.toHaveBeenCalled();
  });

  it('blocks preflight when wave percentages do not sum to 100', async () => {
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await selectScope();
    await page.getByRole('button', { name: '下一步' }).click();
    await page.getByRole('spinbutton', { name: '第 1 批比例' }).fill('20');
    await page.getByRole('button', { name: '下一步' }).click();

    await expect
      .element(page.getByText(/当前合计 \d+%，必须等于 100%/))
      .toBeVisible();
    expect(api.createRollout).not.toHaveBeenCalled();
  });
});
