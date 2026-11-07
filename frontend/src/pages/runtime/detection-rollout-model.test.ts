import { describe, expect, it } from 'vitest';
import {
  gateReasonLabel,
  isRolloutExpiringSoon,
  isRolloutScheduled,
  rolloutWindowState,
} from './detection-rollout-model';

const NOW = Date.parse('2026-11-07T12:00:00Z');

function row(
  overrides: {
    enabled?: boolean;
    effective_from?: string | null;
    effective_to?: string | null;
  } = {},
) {
  return {
    enabled: overrides.enabled ?? true,
    effective_from:
      overrides.effective_from === undefined
        ? '2026-11-01T00:00:00Z'
        : (overrides.effective_from ?? ''),
    effective_to:
      overrides.effective_to === undefined ? null : overrides.effective_to,
  };
}

describe('rolloutWindowState', () => {
  it('treats a Go zero effective_from as immediately effective', () => {
    expect(
      rolloutWindowState(row({ effective_from: '0001-01-01T00:00:00Z' }), NOW),
    ).toBe('active');
  });

  it('reports scheduled, active, expired and disabled windows', () => {
    expect(
      rolloutWindowState(row({ effective_from: '2026-11-08T00:00:00Z' }), NOW),
    ).toBe('scheduled');
    expect(rolloutWindowState(row(), NOW)).toBe('active');
    expect(
      rolloutWindowState(row({ effective_to: '2026-11-07T11:00:00Z' }), NOW),
    ).toBe('expired');
    expect(rolloutWindowState(row({ enabled: false }), NOW)).toBe('disabled');
  });
});

describe('isRolloutExpiringSoon', () => {
  it('flags active rows ending within seven days only', () => {
    expect(
      isRolloutExpiringSoon(row({ effective_to: '2026-11-10T12:00:00Z' }), NOW),
    ).toBe(true);
    expect(
      isRolloutExpiringSoon(row({ effective_to: '2026-12-01T12:00:00Z' }), NOW),
    ).toBe(false);
    expect(
      isRolloutExpiringSoon(
        row({ enabled: false, effective_to: '2026-11-10T12:00:00Z' }),
        NOW,
      ),
    ).toBe(false);
  });

  it('does not treat scheduled rows as expiring', () => {
    expect(
      isRolloutExpiringSoon(
        row({
          effective_from: '2026-11-08T00:00:00Z',
          effective_to: '2026-11-10T00:00:00Z',
        }),
        NOW,
      ),
    ).toBe(false);
    expect(
      isRolloutScheduled(row({ effective_from: '2026-11-08T00:00:00Z' }), NOW),
    ).toBe(true);
  });
});

describe('gateReasonLabel', () => {
  it('maps known backend reasons and falls back to the raw code', () => {
    expect(gateReasonLabel('control_alerts_nonzero')).toBe(
      '对照组产生了告警，实验隔离失效',
    );
    expect(gateReasonLabel('future_reason')).toBe('future_reason');
  });
});
