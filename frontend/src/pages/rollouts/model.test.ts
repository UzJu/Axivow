import { describe, expect, it } from 'vitest';
import type { AgentRollout, RolloutWave } from '@/services/axivow/rollouts';
import {
  availableRolloutActions,
  currentWave,
  formatWindow,
  ROLLOUT_STATUS_LABELS,
  TARGET_STATUS_LABELS,
  WAVE_STATUS_LABELS,
} from './model';

function rollout(overrides: Partial<AgentRollout> = {}): AgentRollout {
  return {
    id: 'r1',
    target_version: '0.5.0',
    rollback_version: '0.4.6',
    status: 'active',
    scope: { type: 'group', group_ids: ['g1'] },
    failure_threshold: 0.1,
    auto_advance: false,
    window_start: null,
    window_end: null,
    pause_reason: '',
    created_at: '2026-11-22T00:00:00Z',
    started_at: null,
    completed_at: null,
    ...overrides,
  };
}

function wave(overrides: Partial<RolloutWave> = {}): RolloutWave {
  return {
    id: 'w1',
    rollout_id: 'r1',
    seq: 1,
    percent: 10,
    status: 'pending',
    started_at: null,
    completed_at: null,
    ...overrides,
  };
}

describe('formatWindow', () => {
  it('reports an unbounded window as 不限', () => {
    expect(formatWindow(null, null)).toBe('不限');
  });
});

describe('currentWave', () => {
  it('prefers the active wave, then the latest completed one', () => {
    const waves = [
      wave({ id: 'w1', seq: 1, percent: 10, status: 'completed' }),
      wave({ id: 'w2', seq: 2, percent: 40, status: 'active' }),
    ];
    expect(currentWave(waves)?.seq).toBe(2);
    expect(currentWave([waves[0]])?.seq).toBe(1);
    expect(currentWave([])).toBeUndefined();
    expect(currentWave(undefined)).toBeUndefined();
  });
});

describe('availableRolloutActions', () => {
  it('offers start before the first wave and promote after it', () => {
    expect(availableRolloutActions(rollout())).toEqual([
      'start',
      'pause',
      'abort',
      'rollback',
    ]);
    expect(
      availableRolloutActions(rollout({ started_at: '2026-11-23T01:00:00Z' })),
    ).toEqual(['promote', 'pause', 'abort', 'rollback']);
  });

  it('offers resume only when paused and hides actions on terminal plans', () => {
    expect(
      availableRolloutActions(
        rollout({ status: 'paused', started_at: '2026-11-23T01:00:00Z' }),
      ),
    ).toEqual(['resume', 'abort', 'rollback']);
    expect(
      availableRolloutActions(
        rollout({ status: 'completed', started_at: '2026-11-23T01:00:00Z' }),
      ),
    ).toEqual(['rollback']);
    expect(availableRolloutActions(rollout({ status: 'aborted' }))).toEqual([]);
    expect(availableRolloutActions(null)).toEqual([]);
  });

  it('does not offer plan rollback without a rollback version', () => {
    expect(
      availableRolloutActions(
        rollout({ status: 'completed', rollback_version: '' }),
      ),
    ).toEqual([]);
  });
});

describe('status labels', () => {
  it('covers every backend rollout, wave and target state', () => {
    expect(Object.keys(ROLLOUT_STATUS_LABELS)).toHaveLength(5);
    expect(Object.keys(WAVE_STATUS_LABELS)).toHaveLength(5);
    expect(Object.keys(TARGET_STATUS_LABELS)).toHaveLength(10);
  });
});
