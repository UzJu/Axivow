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
  PreflightPanel,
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
  waves: [],
};

beforeEach(async () => {
  await page.viewport(1280, 1400);
  vi.clearAllMocks();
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

describe('PreflightPanel', () => {
  it('lists issue labels and affected endpoints without fabricating a preview', async () => {
    await render(
      <PreflightPanel
        result={{
          ok: false,
          issues: [
            {
              code: 'below_min_source_version',
              message: '0.3.0 低于最低来源版本 0.4.0',
              endpoint_ids: ['ep-3'],
            },
          ],
          preview: null,
        }}
      />,
    );
    await expect
      .element(page.getByText('当前版本低于最低升级来源版本', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('影响 1 台端点', { exact: false }))
      .toBeVisible();
    // 没有 preview 时不渲染任何伪造的数量。
    expect(page.getByText('共', { exact: false }).elements()).toHaveLength(0);
  });

  it('renders the real preview shape: per-wave endpoint counts and totals', async () => {
    await render(
      <PreflightPanel
        result={{
          ok: true,
          issues: [],
          preview: {
            total: 3,
            by_os: { darwin: 3 },
            by_arch: { arm64: 3 },
            by_version: { '0.4.6': 3 },
            waves: [
              { seq: 1, endpoints: 1 },
              { seq: 2, endpoints: 1 },
              { seq: 3, endpoints: 1 },
            ],
          },
        }}
      />,
    );
    await expect.element(page.getByText('共 3 台端点')).toBeVisible();
    await expect.element(page.getByText('darwin × 3')).toBeVisible();
    await expect.element(page.getByText('第 3 波')).toBeVisible();
    await expect.element(page.getByText('1 台').first()).toBeVisible();
  });
});

describe('CreateWizard', () => {
  it('runs dry_run first and blocks creation when preflight fails', async () => {
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await expect
      .element(page.getByRole('combobox', { name: '目标版本' }))
      .toBeVisible();
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();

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
    });
    const createButton = page.getByRole('button', { name: '创建升级计划' });
    await expect.element(createButton).toBeDisabled();
    expect(api.onCreated).not.toHaveBeenCalled();
  });

  it('creates with dry_run=false after a clean preflight', async () => {
    api.createRollout
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: {
          total: 3,
          by_os: { darwin: 3 },
          by_arch: { arm64: 3 },
          by_version: { '0.4.6': 3 },
          waves: [
            { seq: 1, endpoints: 1 },
            { seq: 2, endpoints: 1 },
            { seq: 3, endpoints: 1 },
          ],
        },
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
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();

    await expect.element(page.getByText('预检通过')).toBeVisible();
    await expect
      .element(page.getByText('darwin × 3', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('第 3 波', { exact: false }))
      .toBeVisible();

    await page.getByRole('button', { name: '创建升级计划' }).click();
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
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();

    await expect
      .element(
        page.getByText('端点已参与其他进行中的升级计划', { exact: false }),
      )
      .toBeVisible();
    await expect
      .element(page.getByText('ep-7 已在其他升级计划中', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '创建升级计划' }))
      .toBeDisabled();
    expect(api.createRollout).toHaveBeenCalledTimes(1);
    expect(api.onCreated).not.toHaveBeenCalled();
  });

  it('re-disables create and drops the old snapshot after editing a field', async () => {
    api.createRollout.mockResolvedValueOnce({
      ok: true,
      issues: [],
      preview: {
        total: 1,
        by_os: { darwin: 1 },
        by_arch: { arm64: 1 },
        by_version: { '0.4.6': 1 },
        waves: [{ seq: 1, endpoints: 1 }],
      },
    });
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();
    await expect.element(page.getByText('预检通过')).toBeVisible();
    const createButton = page.getByRole('button', { name: '创建升级计划' });
    await expect.element(createButton).toBeEnabled();

    await page.getByRole('spinbutton', { name: '第 1 波比例' }).fill('20');

    await expect.element(createButton).toBeDisabled();
    await expect.element(page.getByText('预检通过')).not.toBeInTheDocument();
    expect(api.createRollout).toHaveBeenCalledTimes(1);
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
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();
    await vi.waitFor(() => expect(api.createRollout).toHaveBeenCalledTimes(1));

    await page.getByRole('spinbutton', { name: '第 1 波比例' }).fill('20');
    resolvePreflight({
      ok: true,
      issues: [],
      preview: {
        total: 1,
        by_os: { darwin: 1 },
        by_arch: { arm64: 1 },
        by_version: { '0.4.6': 1 },
        waves: [{ seq: 1, endpoints: 1 }],
      },
    });

    await vi.waitFor(() =>
      expect(page.getByText('预检通过').elements()).toHaveLength(0),
    );
    await expect
      .element(page.getByRole('button', { name: '创建升级计划' }))
      .toBeDisabled();
    expect(api.createRollout).toHaveBeenCalledTimes(1);
  });

  it('discards an in-flight preflight after the wizard is closed and reopened', async () => {
    let resolvePreflight: (value: unknown) => void = () => {};
    api.createRollout.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolvePreflight = resolve;
        }),
    );
    const view = await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();
    await vi.waitFor(() => expect(api.createRollout).toHaveBeenCalledTimes(1));

    await view.rerender(
      <AntApp>
        <CreateWizard
          open={false}
          onClose={() => {}}
          onCreated={api.onCreated}
        />
      </AntApp>,
    );
    await view.rerender(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    resolvePreflight({
      ok: true,
      issues: [],
      preview: {
        total: 1,
        by_os: { darwin: 1 },
        by_arch: { arm64: 1 },
        by_version: { '0.4.6': 1 },
        waves: [{ seq: 1, endpoints: 1 }],
      },
    });

    await vi.waitFor(() =>
      expect(page.getByText('预检通过').elements()).toHaveLength(0),
    );
    await expect
      .element(page.getByRole('button', { name: '创建升级计划' }))
      .toBeDisabled();
  });

  it('blocks preflight when wave percentages do not sum to 100', async () => {
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await selectScope();
    await page.getByRole('spinbutton', { name: '第 1 波比例' }).fill('20');
    await page.getByRole('button', { name: /预\s*检/ }).click();

    await expect
      .element(page.getByText(/当前合计 \d+%，必须等于 100%/))
      .toBeVisible();
    expect(api.createRollout).not.toHaveBeenCalled();
    await expect
      .element(page.getByRole('button', { name: '创建升级计划' }))
      .toBeDisabled();
  });
});
