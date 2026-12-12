import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  getSessionTreePage: vi.fn(),
}));

vi.mock('@/services/axivow/runtime', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/runtime')>();
  return { ...actual, getSessionTreePage: api.getSessionTreePage };
});

import ObservabilityPage from './index';

const endpoint = (index: number) => ({
  endpoint_id: `e${index}`,
  hostname: `host-${index}`,
  status: 'online',
  os: 'darwin',
  agent_version: '0.6.2',
  last_seen_at: '2026-12-12T00:00:00Z',
  users: [
    {
      os_user_id: '501',
      agents: [
        {
          agent_product: 'claude-code',
          agent_instance_id: `i${index}`,
          sessions: [],
          session_count: 1,
          active_count: 0,
        },
      ],
      session_count: 1,
      active_count: 0,
    },
  ],
  session_count: 1,
  active_count: 0,
  risk_count: 0,
  blocked_count: 0,
  coverage_gap_count: 0,
});

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.getSessionTreePage.mockImplementation(
    async (params: {
      limit?: number;
      endpoint_limit: number;
      endpoint_offset: number;
    }) => ({
      endpoints: Array.from({ length: 10 }, (_, index) =>
        endpoint(params.endpoint_offset + index),
      ),
      total_endpoints: 25,
      total_sessions: 25,
      active_sessions: 3,
      risk_count: 2,
      blocked_count: 1,
      coverage_gap_count: 4,
      generated_at: '2026-12-12T00:00:00Z',
    }),
  );
});

describe('ObservabilityPage', () => {
  it('pages endpoints on the server instead of slicing one response', async () => {
    await render(
      <AntApp>
        <ObservabilityPage />
      </AntApp>,
    );

    await expect.element(page.getByText('host-0')).toBeVisible();
    expect(api.getSessionTreePage).toHaveBeenCalledWith({
      limit: 100,
      endpoint_limit: 10,
      endpoint_offset: 0,
    });

    await page.getByTitle('2').click();

    await expect.element(page.getByText('host-10')).toBeVisible();
    expect(api.getSessionTreePage).toHaveBeenCalledWith({
      limit: 100,
      endpoint_limit: 10,
      endpoint_offset: 10,
    });
  });
});
