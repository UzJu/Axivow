import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import { AgentVersion, TargetVersion } from './version-cell';

describe('AgentVersion', () => {
  it('prefixes numeric versions and shows a dash when missing', async () => {
    const view = await render(<AgentVersion version="0.4.6" />);
    await expect.element(page.getByText('v0.4.6')).toBeVisible();
    await view.unmount();
    await render(<AgentVersion />);
    await expect.element(page.getByText('—')).toBeVisible();
  });
});

describe('TargetVersion', () => {
  it('marks a target as confirmed only when it matches the actual version', async () => {
    const view = await render(<TargetVersion actual="0.5.0" target="0.5.0" />);
    await expect.element(page.getByText('已确认')).toBeVisible();
    await view.unmount();

    await render(<TargetVersion actual="0.4.6" target="0.5.0" />);
    await expect.element(page.getByText('下发中')).toBeVisible();
    await expect.element(page.getByText('已确认')).not.toBeInTheDocument();
  });

  it('shows a dash when no rollout targets this endpoint', async () => {
    await render(<TargetVersion actual="0.4.6" target={null} />);
    await expect.element(page.getByText('—')).toBeVisible();
  });

  it('shows the agent-reported upgrade stage and terminal status', async () => {
    const view = await render(
      <TargetVersion
        actual="0.7.8"
        target="0.7.9"
        upgrade={{
          action_id: 'a1',
          target_version: '0.7.9',
          status: 'dispatched',
          stage: 'downloading',
        }}
      />,
    );
    await expect.element(page.getByText(/v0\.7\.9/)).toBeVisible();
    await expect.element(page.getByText('下载中')).toBeVisible();
    await view.unmount();

    await render(
      <TargetVersion
        actual="0.7.8"
        target="0.7.9"
        upgrade={{
          action_id: 'a1',
          target_version: '0.7.9',
          status: 'failed',
          stage: 'verifying',
          reason: '签名校验失败',
        }}
      />,
    );
    await expect.element(page.getByText('升级失败')).toBeVisible();
  });
});
