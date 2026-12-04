import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  listAgentReleases: vi.fn(),
  createEnrollmentToken: vi.fn(),
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return {
    ...actual,
    listAgentReleases: api.listAgentReleases,
    createEnrollmentToken: api.createEnrollmentToken,
  };
});

import InstallAgentDrawer from './install-drawer';

function drawer() {
  return (
    <AntApp>
      <InstallAgentDrawer open onClose={() => {}} />
    </AntApp>
  );
}

beforeEach(async () => {
  await page.viewport(1280, 960);
  vi.clearAllMocks();
  api.listAgentReleases.mockResolvedValue({
    items: [
      {
        version: '0.6.0',
        os: 'darwin',
        arch: 'arm64',
        artifact: 'axivow-agent-0.6.0-darwin-arm64.tar.gz',
        file_sha256: 'a'.repeat(64),
        signing_identity: 'release-key',
        min_agent_version: '0.5.0',
        release_notes: '',
      },
    ],
  });
  api.createEnrollmentToken.mockResolvedValue({
    code: 'ONCE-CODE-123',
    expires_at: '2026-12-04T00:15:00Z',
  });
});

describe('InstallAgentDrawer', () => {
  it('keeps the one-line command free of the enrollment code', async () => {
    await render(drawer());
    await expect
      .element(page.getByText(/curl -fsSL .*install\/agent\.sh/))
      .toBeVisible();

    const command = document.querySelector('.install-command pre');
    expect(command?.textContent).toBe(
      `curl -fsSL ${window.location.origin}/api/v1/install/agent.sh | sudo sh`,
    );

    await page.getByRole('button', { name: '生成注册码' }).click();
    await expect.element(page.getByText('ONCE-CODE-123')).toBeVisible();

    // 注册码单独展示供用户粘贴，但不写入命令（避免 shell 历史/进程列表泄露）。
    const generated = document.querySelector('.install-command pre');
    expect(generated?.textContent).not.toContain('ONCE-CODE-123');
    expect(generated?.textContent).not.toContain('sh -s --');
  });

  it('does not pass the code through Windows environment variables', async () => {
    api.listAgentReleases.mockResolvedValue({
      items: [
        {
          version: '0.6.0',
          os: 'windows',
          arch: 'amd64',
          artifact: 'axivow-agent-0.6.0-windows-amd64.zip',
          file_sha256: 'b'.repeat(64),
          signing_identity: 'local-unsigned',
          min_agent_version: '0.5.0',
          release_notes: '',
        },
      ],
    });
    await render(drawer());
    await page.getByText('Windows', { exact: true }).click();
    await expect
      .element(page.getByText(/irm .*install\/agent\.ps1/))
      .toBeVisible();

    const command = document.querySelector('.install-command pre');
    expect(command?.textContent).toBe(
      `irm ${window.location.origin}/api/v1/install/agent.ps1 | iex`,
    );
    expect(command?.textContent).not.toContain('$env:');
    expect(command?.textContent).not.toContain('AXIVOW_ENROLLMENT_CODE');
  });
});
