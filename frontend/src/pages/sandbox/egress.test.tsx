import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import SandboxEgressPage from './egress';

const api = vi.hoisted(() => ({
  getRuntimeOptions: vi.fn(),
  listEgressPolicies: vi.fn(),
  createEgressPolicy: vi.fn(),
  updateEgressPolicy: vi.fn(),
  deleteEgressPolicy: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useAccess: () => ({ canSandboxWorkers: true, canFindings: true }),
  Link: () => null,
}));

vi.mock('@/services/axivow/sandboxes', () => ({
  getRuntimeOptions: api.getRuntimeOptions,
  listEgressPolicies: api.listEgressPolicies,
  createEgressPolicy: api.createEgressPolicy,
  updateEgressPolicy: api.updateEgressPolicy,
  deleteEgressPolicy: api.deleteEgressPolicy,
}));

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listEgressPolicies.mockResolvedValue([]);
});

describe('SandboxEgressPage', () => {
  it('explains the fixed deny-all egress of a single-machine skill sandbox instead of calling the manager', async () => {
    api.getRuntimeOptions.mockResolvedValue({
      runtimes: ['runc'],
      default: 'runc',
      manager_configured: false,
      skill_runner_configured: true,
    });

    await render(
      <AntApp>
        <SandboxEgressPage />
      </AntApp>,
    );

    await expect
      .element(
        page.getByText(/当前部署未包含 Sandbox Manager 与 Egress Gateway/),
      )
      .toBeVisible();
    expect(api.listEgressPolicies).not.toHaveBeenCalled();
    await expect.element(page.getByText('新建策略')).not.toBeInTheDocument();
  });

  it('lists manager-backed egress policies when the sandbox manager is configured', async () => {
    api.getRuntimeOptions.mockResolvedValue({
      runtimes: ['runc'],
      default: 'runc',
      manager_configured: true,
      skill_runner_configured: true,
    });
    api.listEgressPolicies.mockResolvedValue([
      {
        id: 'policy-1',
        name: 'python-package-install',
        rules: [
          { host: 'pypi.org', port: 443, protocol: 'tcp', action: 'allow' },
        ],
        updated_at: '2026-12-11T00:00:00Z',
      },
    ]);

    await render(
      <AntApp>
        <SandboxEgressPage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('python-package-install'))
      .toBeVisible();
    await expect.element(page.getByText('新建策略')).toBeVisible();
    expect(api.listEgressPolicies).toHaveBeenCalledTimes(1);
  });
});
