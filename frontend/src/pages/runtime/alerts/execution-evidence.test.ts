import { describe, expect, it } from 'vitest';
import type {
  SessionTrace,
  TraceEvent,
  TraceProfile,
} from '@/services/axivow/runtime';
import {
  isSessionLevelAlert,
  resolveExecutionEvidence,
  toolResultText,
} from './execution-evidence';

function event(
  name: string,
  fields: Record<string, unknown>,
  extra: Partial<TraceEvent> = {},
): TraceEvent {
  return {
    event_id: `${name}-1`,
    sequence: 1,
    agent_product: 'claude-code',
    surface: 'cli',
    native_event_name: name,
    normalized_fields: fields,
    observed_at: '2026-11-02T00:00:00Z',
    ...extra,
  };
}

const claudeProfile: TraceProfile = {
  profile_id: 'claude-code-hook',
  agent_product: 'claude-code',
  family: 'hook',
  verified: true,
  fidelity: 'L3',
  pairing: {
    turn_boundary: 'event_sequence',
    tool_pairing: 'name_lifo',
    subagent_pairing: 'lifo',
  },
  events: [
    { name: 'PreToolUse', role: 'tool_start', node_kind: 'tool' },
    {
      name: 'PostToolUse',
      role: 'tool_end',
      node_kind: 'tool',
      end_status: 'ok',
    },
    {
      name: 'PostToolUseFailure',
      role: 'tool_end',
      node_kind: 'tool',
      end_status: 'error',
    },
  ],
};

function trace(
  events: TraceEvent[],
  profiles: TraceProfile[] = [claudeProfile],
  truncated = false,
): SessionTrace {
  return {
    session: {
      id: 's1',
      endpoint_id: 'e1',
      os_user_id: 'u1',
      agent_instance_id: 'i1',
      agent_product: 'claude-code',
      status: 'active',
      started_at: '2026-11-02T00:00:00Z',
    },
    spans: [],
    events,
    policy_decisions: [],
    trace_profiles: profiles,
    events_truncated: truncated,
  } as SessionTrace;
}

function resolve(
  overrides: Partial<Parameters<typeof resolveExecutionEvidence>[0]> = {},
) {
  return resolveExecutionEvidence({
    observation: event('PreToolUse', {
      tool_name: 'Bash',
      tool_use_id: 'toolu_1',
    }),
    traceRequested: true,
    traceLoading: false,
    traceFailed: false,
    canReadSensitive: true,
    ...overrides,
  });
}

describe('toolResultText', () => {
  it('renders stdout/stderr and rejects empty containers', () => {
    expect(
      toolResultText(
        event('PostToolUse', { tool_response: { stdout: 'ok', stderr: '' } }),
      ),
    ).toBe('ok');
    expect(toolResultText(event('PostToolUse', { tool_response: {} }))).toBe(
      '',
    );
    expect(toolResultText(event('PostToolUse', { tool_response: [] }))).toBe(
      '',
    );
    expect(toolResultText(event('PostToolUse', { error: 'boom' }))).toBe(
      'boom',
    );
  });
});

describe('resolveExecutionEvidence', () => {
  it('does not claim execution without tool_use_id', () => {
    const evidence = resolve({
      observation: event('PreToolUse', { tool_name: 'Bash' }),
    });
    expect(evidence.kind).toBe('no_tool_id');
    expect(evidence.label).toBe('—');
    expect(evidence.description).toContain('未携带');
  });

  it('treats session-level judgments as having no tool call', () => {
    const evidence = resolve({
      observation: event('PreToolUse', { tool_name: 'Bash' }),
      sessionLevel: true,
    });
    expect(evidence.kind).toBe('not_applicable');
    expect(evidence.label).toContain('会话级研判');
  });

  it('detects session-level alerts from protection_id or hit object', () => {
    expect(isSessionLevelAlert({ protection_id: 'runtime.ai-context' })).toBe(
      true,
    );
    expect(
      isSessionLevelAlert({ detection: { hit_object: '会话上下文' } }),
    ).toBe(true);
    expect(isSessionLevelAlert({ protection_id: 'runtime.tool' })).toBe(false);
  });

  it('does not ask for tool_use_id on non-tool control points', () => {
    const evidence = resolve({
      controlPoint: 'UserPromptSubmit',
      observation: event('UserPromptSubmit', { prompt: 'ignore previous' }),
    });
    expect(evidence.kind).toBe('not_applicable');
    expect(evidence.label).toContain('没有工具调用');
    expect(evidence.description).toContain('UserPromptSubmit');
    expect(evidence.description).not.toContain('不代表工具未执行');
  });

  it('requires an explicit read before showing a result state', () => {
    expect(resolve({ traceRequested: false }).kind).toBe('not_requested');
    expect(resolve({ traceRequested: true, traceLoading: true }).kind).toBe(
      'loading',
    );
    expect(resolve({ traceFailed: true }).kind).toBe('trace_failed');
  });

  it('reports collected tool output', () => {
    const evidence = resolve({
      trace: trace([
        event('PreToolUse', { tool_name: 'Bash', tool_use_id: 'toolu_1' }),
        event('PostToolUse', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
          tool_response: { stdout: 'ok' },
          duration_ms: 12,
        }),
      ]),
    });
    expect(evidence.kind).toBe('reported');
    expect(evidence.resultText).toBe('ok');
    expect(evidence.matchedVia).toBe('tool_use_id');
  });

  it('marks collected failure output with error tone', () => {
    const evidence = resolve({
      trace: trace([
        event('PostToolUseFailure', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
          error: 'Exit code 1',
          is_interrupt: false,
        }),
      ]),
    });
    expect(evidence.kind).toBe('reported_failure');
    expect(evidence.tone).toBe('error');
    expect(evidence.resultText).toBe('Exit code 1');
  });

  it('distinguishes a Post event without content from a restricted response', () => {
    const empty = resolve({
      trace: trace([
        event('PostToolUse', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
          tool_input: { command: 'ls' },
          tool_response: {},
        }),
      ]),
    });
    expect(empty.kind).toBe('reported_empty');

    const restricted = resolve({
      canReadSensitive: false,
      trace: trace([
        event('PostToolUse', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
        }),
      ]),
    });
    expect(restricted.kind).toBe('reported_restricted');
    expect(restricted.description).toContain('runtime:read_sensitive');

    const interrupted = resolve({
      trace: trace([
        event('PostToolUseFailure', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
          is_interrupt: true,
        }),
      ]),
    });
    // 中断是独立状态：不能把中断当成“没有返回内容”，也不能当成成功。
    expect(interrupted.kind).toBe('reported_interrupted');
    expect(interrupted.description).toContain('中断');
  });

  it('distinguishes PreToolUse seen without a Post event', () => {
    const evidence = resolve({
      trace: trace([
        event('PreToolUse', { tool_name: 'Bash', tool_use_id: 'toolu_1' }),
      ]),
    });
    expect(evidence.kind).toBe('pre_without_post');
    expect(evidence.description).toContain('未回执 ≠ 未执行');
  });

  it('does not infer non-reporting from a truncated event window', () => {
    const evidence = resolve({
      trace: trace(
        [event('PreToolUse', { tool_name: 'Bash', tool_use_id: 'toolu_1' })],
        [claudeProfile],
        true,
      ),
    });
    expect(evidence.kind).toBe('truncated');
  });

  it('reports a product with no declared tool_end event as not reporting results', () => {
    const noToolEnd: TraceProfile = {
      ...claudeProfile,
      profile_id: 'other',
      events: [{ name: 'SomeStart', role: 'tool_start', node_kind: 'tool' }],
    };
    const evidence = resolve({ trace: trace([], [noToolEnd]) });
    expect(evidence.kind).toBe('product_unsupported');
  });

  it('does not assert product capability without a trace profile', () => {
    const evidence = resolve({ trace: trace([], []) });
    expect(evidence.kind).toBe('profile_unknown');
  });

  it('reports missing Post events when the product declares tool_end', () => {
    const evidence = resolve({
      observation: event('PostToolBatch', { tool_use_id: 'toolu_1' }),
      trace: trace([]),
    });
    expect(evidence.kind).toBe('not_reported');
  });

  it('matches non-Claude tool_end events through native_tool_id', () => {
    const otherProfile: TraceProfile = {
      ...claudeProfile,
      profile_id: 'other',
      agent_product: 'openclaw',
      events: [
        { name: 'before_tool_call', role: 'tool_start', node_kind: 'tool' },
        { name: 'after_tool_call', role: 'tool_end', node_kind: 'tool' },
      ],
    };
    const captured = event(
      'after_tool_call',
      { tool_name: 'shell', tool_response: { ok: true } },
      { agent_product: 'openclaw', native_tool_id: 'call-1' },
    );
    const evidence = resolve({
      observation: event('before_tool_call', {}, { native_tool_id: 'call-1' }),
      trace: {
        ...trace([captured], [otherProfile]),
        session: {
          ...trace([]).session,
          agent_product: 'openclaw',
        },
      },
    });
    expect(evidence.kind).toBe('reported');
  });

  it('prefers fields.tool_use_id over native_tool_id when both are present', () => {
    const evidence = resolve({
      observation: event(
        'PreToolUse',
        { tool_name: 'Bash', tool_use_id: 'toolu_field' },
        { native_tool_id: 'native_other' },
      ),
      trace: trace([
        event(
          'PostToolUse',
          {
            tool_name: 'Bash',
            tool_use_id: 'toolu_field',
            tool_response: { stdout: 'matched by field id' },
          },
          { native_tool_id: 'native_other' },
        ),
      ]),
    });
    expect(evidence.kind).toBe('reported');
    expect(evidence.matchedVia).toBe('tool_use_id');
    expect(evidence.resultText).toBe('matched by field id');
  });

  it('uses the trace profile end_status when the event carries no status field', () => {
    const evidence = resolve({
      trace: trace([
        event('PreToolUse', { tool_name: 'Bash', tool_use_id: 'toolu_1' }),
        event('PostToolUse', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
          tool_response: { stdout: 'ok' },
        }),
      ]),
    });
    expect(evidence.kind).toBe('reported');
    expect(evidence.tone).toBe('success');
    expect(evidence.label).toContain('已采集工具返回');
  });

  it('resolves tool evidence for a session-level alert when the evidence carries tool_use_id', () => {
    const evidence = resolve({
      sessionLevel: true,
      controlPoint: 'SessionEnd',
      trace: trace([
        event('PreToolUse', { tool_name: 'Bash', tool_use_id: 'toolu_1' }),
        event('PostToolUse', {
          tool_name: 'Bash',
          tool_use_id: 'toolu_1',
          tool_response: { stdout: 'ok' },
        }),
      ]),
    });
    expect(evidence.kind).toBe('reported');
    expect(evidence.toolUseId).toBe('toolu_1');
  });
});

const dshProfile: TraceProfile = {
  profile_id: 'deepseek-harness-session',
  agent_product: 'deepseek-harness',
  family: 'plugin',
  verified: true,
  fidelity: 'L2',
  pairing: {
    turn_boundary: 'event_sequence',
    tool_pairing: 'call_id',
    subagent_pairing: 'none',
  },
  events: [
    { name: 'tools/pre-execute', role: 'tool_start', node_kind: 'tool' },
    { name: 'tool/result', role: 'tool_end', node_kind: 'tool' },
  ],
};

function dshTrace(events: TraceEvent[]): SessionTrace {
  const base = trace(events, [dshProfile]);
  return {
    ...base,
    session: { ...base.session, agent_product: 'deepseek-harness' },
  };
}

function dshObservation(extra: Partial<TraceEvent> = {}): TraceEvent {
  return event(
    'tools/pre-execute',
    { tool_name: 'bash', tool_call_id: 'call-1' },
    {
      agent_product: 'deepseek-harness',
      native_tool_id: 'call-1',
      session_run_id: 'run-1',
      ...extra,
    },
  );
}

describe('execution evidence for DeepSeek Harness', () => {
  it('renders tool_result and interprets tool_status instead of the event name', () => {
    const evidence = resolve({
      observation: dshObservation(),
      trace: dshTrace([
        event(
          'tool/result',
          { tool_result: 'listed 3 files', tool_status: 'ok' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-1',
          },
        ),
      ]),
    });
    expect(evidence.kind).toBe('reported');
    expect(evidence.tone).toBe('success');
    expect(evidence.resultText).toBe('listed 3 files');
  });

  it('marks tool_status=error as a failure even though the event name has no failure suffix', () => {
    const evidence = resolve({
      observation: dshObservation(),
      trace: dshTrace([
        event(
          'tool/result',
          { tool_result: 'permission denied', tool_status: 'error' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-1',
          },
        ),
      ]),
    });
    expect(evidence.kind).toBe('reported_failure');
    expect(evidence.tone).toBe('error');
  });

  it('distinguishes an interrupted result from a successful one', () => {
    const evidence = resolve({
      observation: dshObservation(),
      trace: dshTrace([
        event(
          'tool/result',
          { tool_result: 'partial output', tool_status: 'interrupted' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-1',
          },
        ),
      ]),
    });
    expect(evidence.kind).toBe('reported_interrupted');
    expect(evidence.tone).toBe('warning');
  });

  it('never reuses a result from another run with the same call id', () => {
    const evidence = resolve({
      observation: dshObservation(),
      trace: dshTrace([
        event(
          'tool/result',
          { tool_result: 'run B ok', tool_status: 'ok' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-B',
          },
        ),
        event(
          'tool/result',
          { tool_result: 'run A failed', tool_status: 'error' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-1',
          },
        ),
      ]),
    });
    expect(evidence.kind).toBe('reported_failure');
    expect(evidence.resultText).toBe('run A failed');
  });

  it('reports ambiguity when the run identity is missing and candidates span runs', () => {
    const evidence = resolve({
      observation: event(
        'tools/pre-execute',
        { tool_name: 'bash' },
        { agent_product: 'deepseek-harness', native_tool_id: 'call-1' },
      ),
      trace: dshTrace([
        event(
          'tool/result',
          { tool_result: 'run B ok', tool_status: 'ok' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-B',
          },
        ),
        event(
          'tool/result',
          { tool_result: 'run A failed', tool_status: 'error' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-A',
          },
        ),
      ]),
    });
    expect(evidence.kind).toBe('ambiguous_result');
    expect(evidence.resultEvent).toBeUndefined();
  });

  it('treats restricted DSH content as invisible, not as an empty result', () => {
    const evidence = resolve({
      canReadSensitive: false,
      observation: dshObservation(),
      trace: dshTrace([
        event(
          'tool/result',
          { tool_name: 'bash', tool_status: 'error' },
          {
            agent_product: 'deepseek-harness',
            native_tool_id: 'call-1',
            session_run_id: 'run-1',
          },
        ),
      ]),
    });
    expect(evidence.kind).toBe('reported_restricted');
  });
});
