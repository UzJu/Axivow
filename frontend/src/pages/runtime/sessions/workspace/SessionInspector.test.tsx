import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SessionTrace } from '@/services/axivow/runtime';
import SessionInspector from './SessionInspector';

const state = vi.hoisted(() => ({ permissions: [] as string[] }));

vi.mock('@umijs/max', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@umijs/max')>();
  return {
    ...actual,
    useModel: () => ({
      initialState: { currentUser: { permissions: state.permissions } },
    }),
  };
});

vi.mock('@/services/axivow/runtime', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/runtime')>();
  return { ...actual, getSessionEvent: vi.fn() };
});

const trace: SessionTrace = {
  session: {
    id: 'session-1',
    endpoint_id: 'endpoint-1',
    os_user_id: 'dev',
    agent_instance_id: 'instance-1',
    agent_product: 'claude-code',
    native_session_id: 'native-1',
    status: 'active',
    started_at: '2026-01-01T00:00:00.000Z',
    last_event_at: '2026-01-01T00:02:00.000Z',
    cwd: '/work/repo',
    surface: 'cli',
  },
  spans: [],
  events: [],
  policy_decisions: [],
  trace_profiles: [],
};

beforeEach(() => {
  state.permissions = [];
});

describe('SessionInspector', () => {
  it('shows an explicit permission prompt instead of an empty risk tab', async () => {
    await render(
      <AntApp>
        <SessionInspector
          trace={trace}
          activeTab="risk"
        />
      </AntApp>,
    );

    await expect
      .element(page.getByText(/没有 AI 研判权限/).first())
      .toBeVisible();
    // 策略判定属于运行时事实，不因研判权限缺失而被隐藏。
    await expect.element(page.getByText('最近策略判定')).toBeVisible();

  });

  it('shows the permission prompt for detection and memory tabs', async () => {
    const { rerender } = await render(
      <AntApp>
        <SessionInspector
          trace={trace}
          activeTab="detection"
        />
      </AntApp>,
    );
    await expect
      .element(page.getByText('没有查看研判结论的权限').first())
      .toBeVisible();

    await rerender(
      <AntApp>
        <SessionInspector
          trace={trace}
          activeTab="memory"
        />
      </AntApp>,
    );
    await expect
      .element(page.getByText('没有查看研判结论的权限').last())
      .toBeVisible();
  });
});
