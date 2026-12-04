import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  ConversationPage,
  RuntimeEndpoint,
  SessionTrace,
} from '@/services/axivow/runtime';
import type { SessionPageItem } from '../types';
import SessionWorkspace from './SessionWorkspace';

const api = vi.hoisted(() => ({
  getSessionTrace: vi.fn(),
  getSessionConversation: vi.fn(),
  listRuntimeEndpoints: vi.fn(),
  openSessionStream: vi.fn(),
  getSessionEvent: vi.fn(),
}));

vi.mock('@/services/axivow/runtime', () => api);
vi.mock('@/services/axivow/alerts', () => ({
  listRuntimeAlerts: vi.fn().mockResolvedValue({ total: 2, items: [] }),
}));

const profile = {
  profile_id: 'claude-classic',
  agent_product: 'claude-code',
  family: 'claude',
  verified: true,
  fidelity: 'L2' as const,
  hook_surface: 'settings-hooks',
  profile_version: '1',
  pairing: {
    turn_boundary: 'prompt_stop',
    tool_pairing: 'native_id',
    subagent_pairing: 'task',
  },
  events: [
    { name: 'SessionStart', role: 'session_start' as const, node_kind: 'session' as const },
    { name: 'UserPromptSubmit', role: 'turn_start' as const, node_kind: 'turn' as const },
    {
      name: 'PreToolUse',
      role: 'tool_start' as const,
      pair_with: 'PostToolUse',
      node_kind: 'tool' as const,
    },
    { name: 'PostToolUse', role: 'tool_end' as const, node_kind: 'tool' as const },
    { name: 'Stop', role: 'turn_end' as const, node_kind: 'turn' as const },
    { name: 'SessionEnd', role: 'session_end' as const, node_kind: 'session' as const },
  ],
};

function trace(overrides: Partial<SessionTrace> = {}): SessionTrace {
  return {
    session: {
      id: 'session-1',
      endpoint_id: 'endpoint-1',
      os_user_id: 'dev',
      agent_instance_id: 'instance-1',
      agent_product: 'claude-code',
      native_session_id: 'native-1',
      status: 'active',
      title: 'Refactor auth flow',
      started_at: '2026-01-01T00:00:00.000Z',
      last_event_at: '2026-01-01T00:02:00.000Z',
      cwd: '/work/repo',
      surface: 'cli',
      product_version: '1.2.3',
    },
    spans: [
      {
        span_id: 'turn-1',
        trace_id: 'trace-1',
        session_id: 'session-1',
        name: 'Turn 1',
        kind: 'turn',
        status: 'ok',
        started_at: '2026-01-01T00:00:00.000Z',
        ended_at: '2026-01-01T00:01:00.000Z',
      },
      {
        span_id: 'tool-1',
        trace_id: 'trace-1',
        session_id: 'session-1',
        parent_span_id: 'turn-1',
        name: 'Read',
        kind: 'tool',
        status: 'ok',
        started_at: '2026-01-01T00:00:10.000Z',
        ended_at: '2026-01-01T00:00:12.000Z',
      },
    ],
    events: [
      {
        event_id: 'event-1',
        sequence: 1,
        agent_product: 'claude-code',
        surface: 'hook',
        native_event_name: 'UserPromptSubmit',
        observed_at: '2026-01-01T00:00:00.000Z',
      },
      {
        event_id: 'event-2',
        sequence: 2,
        agent_product: 'claude-code',
        surface: 'hook',
        native_event_name: 'UnknownFamilyEvent',
        observed_at: '2026-01-01T00:00:30.000Z',
      },
    ],
    policy_decisions: [
      {
        event_id: 'event-3',
        action: 'deny',
        rule_id: 'rule-1',
        control_point: 'pre_tool_use',
        execution_status: 'observed',
        observed_at: '2026-01-01T00:00:20.000Z',
      },
    ],
    trace_profiles: [profile],
    interval_profile_id: 'claude-classic',
    runs: [],
    ...overrides,
  };
}

function sessionItem(overrides: Partial<SessionPageItem> = {}): SessionPageItem {
  return {
    ...trace().session,
    hostname: 'dev-mac',
    risk_count: 2,
    blocked_count: 1,
    coverage_gap_count: 3,
    profile_id: 'claude-classic',
    fidelity: 'L2',
    trust: 'trusted',
    ...overrides,
  };
}

function conversation(): ConversationPage {
  return {
    session_id: 'session-1',
    items: [],
    coverage: {
      prompt: 'observed',
      assistant_text: 'not_observed',
      tool_io: 'observed',
    },
  };
}

function endpoints(): { items: RuntimeEndpoint[] } {
  return {
    items: [
      {
        id: 'endpoint-1',
        hostname: 'dev-mac',
        os: 'darwin',
        architecture: 'arm64',
        status: 'online',
        capabilities: [
          {
            agent_product: 'claude-code',
            capability: 'hook:trust',
            state: 'supported',
            reason: 'signed adapter',
          },
          {
            agent_product: 'claude-code',
            capability: 'hook:install',
            state: 'supported',
          },
        ],
      },
    ],
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  api.getSessionTrace.mockResolvedValue(trace());
  api.getSessionConversation.mockResolvedValue(conversation());
  api.listRuntimeEndpoints.mockResolvedValue(endpoints());
  api.openSessionStream.mockReturnValue(() => {});
});

describe('SessionWorkspace', () => {
  it('renders the header and overview from trace data without fabricating unobserved text', async () => {
    await render(
      <AntApp>
        <SessionWorkspace
          sessionId="session-1"
          session={sessionItem()}
        />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('heading', { name: 'Refactor auth flow' }))
      .toBeVisible();
    await expect.element(page.getByText('/work/repo').first()).toBeVisible();
    await expect
      .element(page.getByText('dev', { exact: true }).first())
      .toBeVisible();
    await expect.element(page.getByText('2 风险')).toBeVisible();
    await expect.element(page.getByText('1 阻断')).toBeVisible();
    await expect.element(page.getByText('3 缺口')).toBeVisible();
    await expect.element(page.getByText('claude-classic · L2')).toBeVisible();

    for (const section of [
      '会话摘要',
      '活动摘要',
      '最近活动',
      '可观测画像',
      '覆盖边界',
      '风险提示',
      '相关入口',
    ]) {
      await expect.element(page.getByText(section, { exact: true })).toBeVisible();
    }

    // 未采集的助手正文被显式标记，而不是生成占位正文。
    await expect
      .element(page.getByText('not_observed').first())
      .toBeVisible();
    await expect.element(page.getByText('策略判定')).toBeVisible();
  });

  it('honours initialView and reaches the events table', async () => {
    await render(
      <AntApp>
        <SessionWorkspace
          sessionId="session-1"
          session={sessionItem()}
          initialView="events"
        />
      </AntApp>,
    );

    await expect
      .element(page.getByText('UnknownFamilyEvent'))
      .toBeVisible();
    await expect
      .element(page.getByText('活动摘要'))
      .not.toBeInTheDocument();
  });

  it('renders all eight first-level tabs', async () => {
    await page.viewport(1680, 1000);
    await render(
      <AntApp>
        <SessionWorkspace sessionId="session-1" session={sessionItem()} />
      </AntApp>,
    );
    await expect
      .element(page.getByRole('heading', { name: 'Refactor auth flow' }))
      .toBeVisible();

    for (const label of [
      '概览',
      '对话',
      '执行图',
      '瀑布',
      '时间线',
      '事件',
      '策略',
      '覆盖',
    ]) {
      await expect.element(page.getByRole('tab', { name: label })).toBeVisible();
    }

    await page.getByRole('tab', { name: '覆盖' }).click();
    await expect
      .element(page.getByText(/覆盖来自「Profile 声明/))
      .toBeVisible();
  });

  it('shows unknown summaries for deep links without list context', async () => {
    await render(
      <AntApp>
        <SessionWorkspace sessionId="session-1" />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('heading', { name: 'Refactor auth flow' }))
      .toBeVisible();
    await expect.element(page.getByText('风险未上报')).toBeVisible();
    await expect.element(page.getByText('阻断未上报')).toBeVisible();
    await expect.element(page.getByText('缺口未上报')).toBeVisible();
  });

  it('prefers the list-projected title when the trace does not carry one', async () => {
    api.getSessionTrace.mockResolvedValue(
      trace({ session: { ...trace().session, title: undefined } }),
    );
    await render(
      <AntApp>
        <SessionWorkspace
          sessionId="session-1"
          session={sessionItem({ title: 'List projected title' })}
        />
      </AntApp>,
    );

    await expect
      .element(page.getByRole('heading', { name: 'List projected title' }))
      .toBeVisible();
  });

  it('does not generate a graph for products without a trace profile', async () => {
    api.getSessionTrace.mockResolvedValue(
      trace({ trace_profiles: [], interval_profile_id: undefined }),
    );
    await render(
      <AntApp>
        <SessionWorkspace
          sessionId="session-1"
          session={sessionItem()}
          initialView="graph"
        />
      </AntApp>,
    );

    await expect
      .element(page.getByText('该产品尚未接入执行链路画像'))
      .toBeVisible();
  });
});
