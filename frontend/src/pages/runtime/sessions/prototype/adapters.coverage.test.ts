import { describe, expect, it } from 'vitest';
import { selectProfiles } from '@/components/SessionTrace/profiles';
import type { SessionTrace } from '@/services/axivow/runtime';
import { activeProfiles, buildCoverage } from './adapters';

const hookProfile = {
  profile_id: 'claude-code-hook',
  agent_product: 'claude-code',
  hook_surface: 'cli',
  events: [
    { name: 'PreToolUse', role: 'tool_start', node_kind: 'tool' },
    { name: 'SessionStart', role: 'session_start', node_kind: 'session' },
    { name: 'UserPromptSubmit', role: 'turn_start', node_kind: 'turn' },
    { name: 'Stop', role: 'turn_end', node_kind: 'turn' },
    { name: 'WorktreeCreate', role: 'point', node_kind: 'event' },
  ],
};

const modsProfile = {
  profile_id: 'claude-code-mods',
  agent_product: 'claude-code',
  hook_surface: 'plugin',
  events: [
    { name: 'tool.call', role: 'point', node_kind: 'event' },
    { name: 'session.start', role: 'session_start', node_kind: 'session' },
  ],
};

function makeTrace(overrides: Partial<SessionTrace> = {}): SessionTrace {
  return {
    session: {
      id: 's1',
      endpoint_id: 'e1',
      os_user_id: '1000',
      agent_instance_id: 'a1',
      agent_product: 'claude-code',
      status: 'active',
      started_at: '2026-12-10T00:00:00Z',
      product_version: '2.1.316',
      surface: 'cli',
    },
    spans: [],
    events: [
      {
        event_id: 'ev1',
        native_event_name: 'PreToolUse',
        observed_at: '2026-12-10T00:00:01Z',
      },
    ],
    policy_decisions: [],
    trace_profiles: [hookProfile, modsProfile],
    interval_profile_id: 'claude-code-hook',
    ...overrides,
  } as unknown as SessionTrace;
}

describe('buildCoverage', () => {
  it('只统计会话实际使用的接入面，不把 Mods 事件计入 Hook 会话', () => {
    const trace = makeTrace();
    const profiles = activeProfiles(trace, selectProfiles(trace));
    expect(profiles.map((profile) => profile.profile_id)).toEqual([
      'claude-code-hook',
    ]);
    const rows = buildCoverage(trace);
    expect(rows.map((row) => row.source)).not.toContain('tool.call');
    expect(rows.filter((row) => row.state === 'reported')).toHaveLength(1);
    expect(rows.filter((row) => row.state === 'not-reported')).toHaveLength(
      hookProfile.events.length - 1,
    );
  });

  it('覆盖只按实际观测判定：收到即已上报，未收到即未上报', () => {
    const rows = buildCoverage(makeTrace());
    const stateOf = (source: string) =>
      rows.find((row) => row.source === source)?.state;
    expect(stateOf('PreToolUse')).toBe('reported');
    expect(stateOf('SessionStart')).toBe('not-reported');
    expect(stateOf('UserPromptSubmit')).toBe('not-reported');
    expect(stateOf('Stop')).toBe('not-reported');
    expect(stateOf('WorktreeCreate')).toBe('not-reported');
  });

  it('无法判断接入面时保留全部 Profile，隐藏潜在缺口', () => {
    const trace = makeTrace({
      session: {
        ...makeTrace().session,
        surface: undefined,
      } as SessionTrace['session'],
      interval_profile_id: undefined,
      events: [],
    });
    expect(
      activeProfiles(trace, selectProfiles(trace)).map(
        (profile) => profile.profile_id,
      ),
    ).toEqual(['claude-code-hook', 'claude-code-mods']);
  });
});
