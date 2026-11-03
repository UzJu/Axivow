import { describe, expect, it } from 'vitest';
import {
  isSynchronousJudgment,
  judgmentOriginLabel,
  judgmentToSummary,
  judgmentTriggerKindLabel,
  type RuntimeJudgment,
} from '@/services/axivow/judgments';

function judgment(overrides: Partial<RuntimeJudgment> = {}): RuntimeJudgment {
  return {
    judgment_id: 'j-1',
    alert_id: 'alert-1',
    event_id: 'evt-1',
    status: 'succeeded',
    verdict: 'suspicious',
    risk_score: 50,
    confidence: 0.8,
    categories: [],
    evidence: [],
    rationale: '需要复核',
    trigger_kind: 'policy_decision',
    shadow: false,
    cache_hit: false,
    input_tokens: 0,
    output_tokens: 0,
    latency_ms: 10,
    created_at: '2026-11-01T00:00:00Z',
    updated_at: '2026-11-01T00:00:00Z',
    ...overrides,
  };
}

describe('judgment origin', () => {
  it('treats judgments without an alert id as synchronous fallbacks', () => {
    expect(isSynchronousJudgment(judgment({ alert_id: null }))).toBe(true);
    expect(isSynchronousJudgment(judgment({ alert_id: undefined }))).toBe(true);
    expect(judgmentOriginLabel(judgment({ alert_id: null }))).toBe('同步兜底');
  });

  it('treats alert-linked judgments as alert judgments', () => {
    expect(isSynchronousJudgment(judgment())).toBe(false);
    expect(judgmentOriginLabel(judgment())).toBe('告警研判');
  });
});

describe('judgmentTriggerKindLabel', () => {
  it('maps known trigger kinds and preserves unknown ones', () => {
    expect(judgmentTriggerKindLabel('policy_decision')).toBe('策略命中');
    expect(judgmentTriggerKindLabel('session_end')).toBe('会话结束');
    expect(judgmentTriggerKindLabel('custom')).toBe('custom');
    expect(judgmentTriggerKindLabel(undefined)).toBe('未上报');
  });
});

describe('judgmentToSummary', () => {
  it('drops detail-only fields without inventing a rationale', () => {
    const summary = judgmentToSummary(judgment());
    expect(summary).toEqual({
      judgment_id: 'j-1',
      status: 'succeeded',
      verdict: 'suspicious',
      risk_score: 50,
      confidence: 0.8,
      recommended_action: undefined,
      trigger_kind: 'policy_decision',
      error_code: undefined,
      shadow: false,
      created_at: '2026-11-01T00:00:00Z',
      stale: false,
    });
    expect(summary).not.toHaveProperty('rationale');
  });
});
