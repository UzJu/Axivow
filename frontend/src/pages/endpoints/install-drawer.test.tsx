import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  listAgentReleases: vi.fn(),
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return {
    ...actual,
    listAgentReleases: api.listAgentReleases,
  };
});

const service = vi.hoisted(() => ({
  getInstallSettings: vi.fn(),
  rotateInstallKey: vi.fn(),
  publishAgentReleaseBundle: vi.fn(),
}));

vi.mock('./service', () => service);

import InstallAgentDrawer from './install-drawer';

const INSTALL_KEY = 'axik_testprefix_secretvalue';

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
  service.getInstallSettings.mockResolvedValue({
    key: INSTALL_KEY,
    prefix: 'testprefix',
    name: '默认安装密钥',
    created_at: '2026-12-05T00:00:00Z',
  });
  service.rotateInstallKey.mockResolvedValue({
    key: 'axik_rotated_secretvalue',
    prefix: 'rotated',
    name: '默认安装密钥',
    created_at: '2026-12-05T00:00:00Z',
  });
});

describe('InstallAgentDrawer', () => {
  it('shows the deployment command with the reusable install key and no generate step', async () => {
    await render(drawer());
    await expect.element(page.getByText(/--install-key axik_/)).toBeVisible();

    const command = document.querySelector('.install-command pre');
    expect(command?.textContent).toBe(
      `curl -fsSL ${window.location.origin}/api/v1/install/agent.sh | sudo sh -s -- --install-key ${INSTALL_KEY}`,
    );
    const buttons = Array.from(document.querySelectorAll('button')).map(
      (button) => button.textContent,
    );
    expect(buttons).not.toContain('生成注册码');
    expect(buttons).not.toContain('批量生成');
  });

  it('passes the install key as a parameter without environment variables on Windows', async () => {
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
    await expect.element(page.getByText(/-InstallKey axik_/)).toBeVisible();

    const command = document.querySelector('.install-command pre');
    expect(command?.textContent).toContain(`-InstallKey ${INSTALL_KEY}`);
    expect(command?.textContent).toContain('?download=1');
    expect(command?.textContent).not.toContain('$env:');
    expect(command?.textContent).not.toContain('Read-Host');
  });
});
