import { describe, expect, it } from 'vitest';
import type { RuntimeJudgment } from '@/services/axivow/judgments';
import { highestSeverity, severityOfJudgment } from './adapters';
import type { Judgment, SecurityLevel } from './types';

function runtimeJudgment(
  overrides: Partial<RuntimeJudgment> = {},
): RuntimeJudgment {
  return {
    judgment_id: 'j1',
    event_id: 'e1',
    status: 'succeeded',
    verdict: 'benign',
    risk_score: 0,
    confidence: 0.7,
    categories: [],
    evidence: [],
    trigger_kind: 'session_end',
    shadow: false,
    cache_hit: false,
    input_tokens: 0,
    output_tokens: 0,
    latency_ms: 0,
    created_at: '2026-12-08T10:59:52Z',
    updated_at: '2026-12-08T10:59:52Z',
    ...overrides,
  };
}

function judgment(severity: SecurityLevel, id = 'j'): Judgment {
  return {
    id,
    title: '',
    severity,
    summary: '',
    observedAt: '',
    turnIndex: 0,
    relatedItemIds: [],
    evidence: [],
  };
}

describe('judgment severity', () => {
  it('undetermined, failed and skipped are not low risk', () => {
    expect(
      severityOfJudgment(
        runtimeJudgment({ status: 'undetermined', verdict: 'undetermined' }),
      ),
    ).toBe('unknown');
    expect(severityOfJudgment(runtimeJudgment({ status: 'failed' }))).toBe(
      'unknown',
    );
    expect(
      severityOfJudgment(runtimeJudgment({ status: 'skipped_budget' })),
    ).toBe('unknown');
  });

  it('keeps determinate verdicts on their risk levels', () => {
    expect(
      severityOfJudgment(
        runtimeJudgment({ verdict: 'malicious', risk_score: 80 }),
      ),
    ).toBe('high');
    expect(
      severityOfJudgment(
        runtimeJudgment({ verdict: 'suspicious', risk_score: 45 }),
      ),
    ).toBe('medium');
    expect(
      severityOfJudgment(
        runtimeJudgment({ verdict: 'benign', risk_score: 10 }),
      ),
    ).toBe('low');
  });

  it('does not let an undetermined judgment win the session risk', () => {
    expect(highestSeverity([])).toBeUndefined();
    expect(highestSeverity([judgment('unknown')])).toBe('unknown');
    expect(highestSeverity([judgment('unknown'), judgment('low', 'j2')])).toBe(
      'low',
    );
    expect(
      highestSeverity([
        judgment('unknown'),
        judgment('medium', 'j2'),
        judgment('low', 'j3'),
      ]),
    ).toBe('medium');
  });
});
