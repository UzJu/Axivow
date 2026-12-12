import { describe, expect, it } from 'vitest';
import type { AlertJudgmentSummary } from '@/services/axivow/alerts';
import { judgmentDisplay, recommendedActionLabel } from './judgment-ui';

function summary(
  overrides: Partial<AlertJudgmentSummary> = {},
): AlertJudgmentSummary {
  return {
    judgment_id: 'j-1',
    status: 'succeeded',
    verdict: 'suspicious',
    risk_score: 64,
    confidence: 0.82,
    recommended_action: 'review',
    trigger_kind: 'policy_decision',
    shadow: false,
    created_at: '2026-11-01T00:10:00Z',
    stale: false,
    ...overrides,
  };
}

describe('judgmentDisplay', () => {
  it('treats a missing judgment as untested, not safe', () => {
    const display = judgmentDisplay(null);
    expect(display.label).toBe('未研判');
    expect(display.color).toBe('default');
    expect(display.note).toContain('不代表没有风险');
    expect(display.hasVerdict).toBe(false);
  });

  it('separates failed from undetermined', () => {
    const failed = judgmentDisplay(
      summary({
        status: 'failed',
        verdict: undefined,
        error_code: 'model_timeout',
      }),
    );
    expect(failed.label).toBe('研判失败');
    expect(failed.failed).toBe(true);
    expect(failed.color).toBe('red');
    expect(failed.errorCode).toBe('model_timeout');
    expect(failed.hasVerdict).toBe(false);

    const failedUndetermined = judgmentDisplay(
      summary({
        status: 'undetermined',
        verdict: undefined,
        error_code: 'invalid_model_output',
      }),
    );
    expect(failedUndetermined.label).toBe('研判失败');
    expect(failedUndetermined.failed).toBe(true);
    expect(failedUndetermined.color).toBe('orange');

    const undetermined = judgmentDisplay(
      summary({ status: 'undetermined', verdict: undefined }),
    );
    expect(undetermined.label).toBe('不可判定');
    expect(undetermined.failed).toBe(false);
    expect(undetermined.color).toBe('default');
    expect(undetermined.note).toContain('不代表没有风险');
  });

  it('labels budget skips without implying a conclusion', () => {
    const display = judgmentDisplay(
      summary({ status: 'skipped_budget', verdict: undefined }),
    );
    expect(display.label).toBe('预算跳过');
    expect(display.hasVerdict).toBe(false);
  });

  it('labels risk-gate skips as not analyzed, not undetermined', () => {
    const display = judgmentDisplay(
      summary({ status: 'skipped_budget', error_code: 'risk_gate_skipped' }),
    );
    expect(display.label).toBe('未分析 · 低风险跳过');
    expect(display.hasVerdict).toBe(false);
  });

  it('never calls a benign verdict safe', () => {
    const display = judgmentDisplay(summary({ verdict: 'benign' }));
    expect(display.label).toBe('模型未发现风险');
    expect(display.color).toBe('green');
    expect(display.hasVerdict).toBe(true);
    expect(display.note).toContain('不代表安全');
  });

  it('maps suspicious and malicious verdicts', () => {
    expect(judgmentDisplay(summary({ verdict: 'suspicious' })).label).toBe(
      '可疑',
    );
    expect(judgmentDisplay(summary({ verdict: 'malicious' })).label).toBe(
      '恶意',
    );
    expect(judgmentDisplay(summary({ verdict: 'malicious' })).color).toBe(
      'red',
    );
  });

  it('keeps shadow and stale as separate flags', () => {
    const display = judgmentDisplay(summary({ shadow: true, stale: true }));
    expect(display.shadow).toBe(true);
    expect(display.stale).toBe(true);
    expect(display.label).toBe('可疑');
  });

  it('does not present a succeeded-but-undetermined verdict as a conclusion', () => {
    const display = judgmentDisplay(summary({ verdict: 'undetermined' }));
    expect(display.label).toBe('不可判定');
    expect(display.hasVerdict).toBe(false);
  });
});

describe('recommendedActionLabel', () => {
  it('translates known actions and preserves unknown values', () => {
    expect(recommendedActionLabel('allow')).toBe('建议允许');
    expect(recommendedActionLabel('review')).toBe('建议复核');
    expect(recommendedActionLabel('block')).toBe('建议阻断');
    expect(recommendedActionLabel('')).toBe('未提供');
    expect(recommendedActionLabel('quarantine')).toBe('quarantine');
  });
});
