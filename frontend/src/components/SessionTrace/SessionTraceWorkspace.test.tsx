import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  ConversationPage,
  SessionTrace,
} from '@/services/axivow/runtime';
import SessionTraceWorkspace from './SessionTraceWorkspace';

const trace: SessionTrace = {
  session: {
    id: 'session-1',
    endpoint_id: 'endpoint-1',
    os_user_id: 'dev',
    agent_instance_id: 'instance-1',
    agent_product: 'claude-code',
    status: 'active',
    started_at: '2026-01-01T00:00:00.000Z',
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
  ],
  policy_decisions: [
    {
      event_id: 'event-2',
      action: 'deny',
      rule_id: 'rule-1',
      control_point: 'pre_tool_use',
      execution_status: 'observed',
      observed_at: '2026-01-01T00:00:20.000Z',
    },
  ],
  trace_profiles: [
    {
      profile_id: 'claude-classic',
      agent_product: 'claude-code',
      family: 'claude',
      verified: true,
      fidelity: 'L2',
      pairing: {
        turn_boundary: 'prompt_stop',
        tool_pairing: 'native_id',
        subagent_pairing: 'task',
      },
      events: [
        { name: 'UserPromptSubmit', role: 'turn_start', node_kind: 'turn' },
        { name: 'Stop', role: 'turn_end', node_kind: 'turn' },
      ],
    },
  ],
  runs: [],
};

const conversation: ConversationPage = {
  session_id: 'session-1',
  items: [],
};

describe('SessionTraceWorkspace', () => {
  it('keeps the legacy metadata, tab order and policy view', async () => {
    await page.viewport(1680, 1000);
    await render(
      <SessionTraceWorkspace trace={trace} conversation={conversation} />,
    );

    await expect.element(page.getByText('会话信息')).toBeVisible();
    for (const label of [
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

    await page.getByRole('tab', { name: '策略' }).click();
    await expect.element(page.getByText('deny')).toBeVisible();
    await expect.element(page.getByText('pre_tool_use')).toBeVisible();
  });
});
