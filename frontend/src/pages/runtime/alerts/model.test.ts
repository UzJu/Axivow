import { describe, expect, it } from 'vitest';
import {
  agentProductLabel,
  alertSession,
  categoryLabel,
  conclusionMeta,
  detectionMethodMeta,
  effectMeta,
  formatAlertTime,
  resultMeta,
  ruleDetection,
  ruleModeMeta,
  ruleTitle,
  severityMeta,
  statusMeta,
  traceLink,
} from './model';

describe('effectMeta', () => {
  it('only marks enforced as applied', () => {
    expect(effectMeta('enforced')).toMatchObject({
      label: '已生效',
      color: 'green',
    });
    expect(effectMeta('enforced').note).toBeUndefined();
  });

  it('does not treat written or missing effects as safe', () => {
    expect(effectMeta('emitted_deny').label).toContain('未回执');
    expect(effectMeta('emitted_deny').note).toContain('不能视为已拦截');
    expect(effectMeta('not_applied').label).toBe('策略未应用');
    expect(effectMeta('not_applied').note).toContain('不能据此判定未执行');
    expect(effectMeta(undefined).label).toBe('效果未确认');
    expect(effectMeta(undefined).note).toContain('不代表已拦截或安全');
  });

  it('keeps unrecognised effects explicitly unknown', () => {
    expect(effectMeta('partially_applied').label).toBe(
      'partially_applied（未识别）',
    );
    expect(effectMeta('partially_applied').note).toBeTruthy();
    expect(effectMeta('unknown').label).toBe('效果未确认');
  });
});

describe('status and severity metadata', () => {
  it('labels known values', () => {
    expect(statusMeta('open').label).toBe('待处理');
    expect(statusMeta('false_positive').label).toBe('误报');
    expect(severityMeta('high').label).toBe('高危');
  });

  it('does not hide unknown values', () => {
    expect(statusMeta('weird').label).toContain('未识别');
    expect(statusMeta(undefined).label).toBe('状态未知');
    expect(severityMeta('weird').label).toBe('weird');
  });
});

describe('traceLink', () => {
  it('uses the internal runtime session id for the trace route', () => {
    expect(
      traceLink({
        endpoint_id: 'ep-1',
        session_id: 'native-1',
        runtime_session_id: 'runtime-1',
      }),
    ).toEqual({
      to: '/runtime/sessions/runtime-1',
      label: '查看会话 trace',
    });
  });

  it('never treats the native session id as an internal session uuid', () => {
    expect(traceLink({ endpoint_id: 'ep-1', session_id: 'native-1' })).toEqual({
      to: '/runtime/sessions/terminals/ep-1',
      label: '查看终端会话',
    });
    expect(traceLink({ session_id: 'native-1' })).toBeNull();
  });

  it('falls back to the terminal and then to no link', () => {
    expect(traceLink({ endpoint_id: 'ep-1' })).toEqual({
      to: '/runtime/sessions/terminals/ep-1',
      label: '查看终端会话',
    });
    expect(traceLink(undefined)).toBeNull();
  });
});

describe('alertSession', () => {
  it('prefers the internal runtime session id and links to its trace', () => {
    expect(
      alertSession({
        endpoint_id: 'ep-1',
        session_id: 'native-1',
        runtime_session_id: 'runtime-12345678',
      }),
    ).toEqual({
      id: 'runtime-12345678',
      label: 'runtime-…',
      link: { to: '/runtime/sessions/runtime-12345678', label: '查看会话 trace' },
    });
  });

  it('keeps the native id visible but only links to the terminal', () => {
    expect(
      alertSession({ endpoint_id: 'ep-1', session_id: 'native-1' }),
    ).toEqual({
      id: 'native-1',
      label: 'native-1…',
      link: { to: '/runtime/sessions/terminals/ep-1', label: '查看终端会话' },
    });
  });

  it('marks an alert without any session ref as unrelated', () => {
    expect(alertSession(undefined)).toEqual({
      id: '',
      label: '未关联',
      link: null,
    });
  });
});

describe('formatAlertTime', () => {
  it('formats valid timestamps and leaves unknown values visible', () => {
    expect(formatAlertTime('2026-11-01T00:10:00Z')).toContain('2026-11-01');
    expect(formatAlertTime(undefined)).toBe('—');
    expect(formatAlertTime('not-a-time')).toBe('not-a-time');
  });
});

describe('rule context labels', () => {
  it('maps product names and keeps unknown products verbatim', () => {
    expect(agentProductLabel('claude-code')).toBe('Claude Code');
    expect(agentProductLabel('qoder-cn')).toBe('Qoder CN');
    expect(agentProductLabel('workbuddy')).toBe('WorkBuddy');
    expect(agentProductLabel('custom-agent')).toBe('custom-agent');
    expect(agentProductLabel(undefined)).toBe('');
  });

  it('labels categories but never guesses missing values', () => {
    expect(categoryLabel('command')).toBe('命令');
    expect(categoryLabel('injection')).toBe('注入');
    expect(categoryLabel('other-category')).toBe('other-category');
    expect(categoryLabel(undefined)).toBe('未上报');
  });

  it('labels rule modes and detection methods', () => {
    expect(ruleModeMeta('observe').label).toBe('观察');
    expect(ruleModeMeta('block').label).toBe('拦截');
    expect(ruleModeMeta(undefined).label).toBe('未上报');
    expect(ruleModeMeta('unknown').label).toBe('unknown');
    expect(detectionMethodMeta('deterministic').label).toContain(
      'deterministic',
    );
    expect(detectionMethodMeta('heuristic').label).toContain('heuristic');
    expect(detectionMethodMeta(undefined).label).toBe('未上报');
  });

  it('resolves rule title and detection from the catalog with ID fallback', () => {
    const catalog = new Map([
      [
        'rule-1',
        {
          id: 'rule-1',
          title: '执行危险命令',
          category: 'command',
          severity: 'high',
          detection: {
            method: 'deterministic' as const,
            signals: ['危险命令'],
            limitations: ['仅匹配已知模式'],
          },
        },
      ],
    ]);
    expect(ruleTitle('rule-1', catalog)).toBe('执行危险命令');
    expect(ruleTitle('missing-rule', catalog)).toBe('missing-rule');
    expect(ruleTitle('rule-1')).toBe('rule-1');
    expect(ruleTitle(undefined, catalog)).toBe('无规则命中');
    expect(ruleDetection('rule-1', catalog)?.signals).toEqual(['危险命令']);
    expect(ruleDetection('missing-rule', catalog)).toBeUndefined();
  });
});

describe('conclusionMeta', () => {
  it('describes actual blocking and redaction', () => {
    expect(
      conclusionMeta({
        decision_action: 'denied',
        control_point: 'PreToolUse',
        effect_status: 'enforced',
      }),
    ).toMatchObject({
      title: '已阻断',
      description: 'Axivow 在 PreToolUse 阻止了该操作。',
      tone: 'success',
    });
    expect(
      conclusionMeta({
        decision_action: 'redacted',
        control_point: 'PostToolUse',
        effect_status: 'enforced',
      }),
    ).toMatchObject({ title: '已改写', tone: 'success' });
  });

  it('does not claim blocking for observe-mode decisions', () => {
    expect(
      conclusionMeta({
        decision_action: 'would_block',
        control_point: 'PreToolUse',
        effect_status: 'observed',
      }),
    ).toMatchObject({ title: '未实际阻断', tone: 'warning' });
    expect(
      conclusionMeta({
        decision_action: 'would_redact',
        control_point: 'PreToolUse',
        effect_status: 'observed',
      }),
    ).toMatchObject({ title: '未实际改写（观察模式）', tone: 'warning' });
  });

  it('marks missing decisions as unconfirmed instead of guessing', () => {
    const unknown = conclusionMeta({
      decision_action: '',
      control_point: '',
      effect_status: 'observed',
    });
    expect(unknown.title).toBe('执行结果未确认');
    expect(unknown.description).toContain('仅观察');
    expect(unknown.tone).toBe('info');

    const missing = conclusionMeta({
      decision_action: undefined,
      control_point: undefined,
      effect_status: '',
    });
    expect(missing.title).toBe('执行结果未确认');
    expect(missing.description).toContain('未上报');
  });
});

describe('resultMeta', () => {
  it('uses short labels consistent with the conclusion bar', () => {
    expect(
      resultMeta({
        decision_action: 'denied',
        control_point: 'PreToolUse',
        effect_status: 'enforced',
      }),
    ).toMatchObject({ label: '已阻断', color: 'green' });
    expect(
      resultMeta({
        decision_action: 'would_block',
        control_point: 'PreToolUse',
        effect_status: 'observed',
      }).label,
    ).toBe('未实际阻断');
    expect(
      resultMeta({
        decision_action: 'redacted',
        control_point: 'PreToolUse',
        effect_status: 'enforced',
      }).label,
    ).toBe('已改写');
    expect(
      resultMeta({
        decision_action: 'would_redact',
        control_point: 'PreToolUse',
        effect_status: 'observed',
      }).label,
    ).toBe('未实际改写');
  });

  it('falls back to effect status when the decision is missing or unknown', () => {
    expect(
      resultMeta({
        decision_action: '',
        control_point: '',
        effect_status: 'unknown',
      }).label,
    ).toBe('效果未确认');
    expect(
      resultMeta({
        decision_action: 'weird',
        control_point: '',
        effect_status: 'observed',
      }).label,
    ).toBe('仅观察');
    expect(
      resultMeta({
        decision_action: '',
        control_point: '',
        effect_status: 'not_applied',
      }).label,
    ).toBe('执行结果未知');
  });
});
